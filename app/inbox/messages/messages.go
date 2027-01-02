package messages

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/internal/parallel"
	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/store"
)

//go:generate moq -out mocks/runner.go -pkg mocks -skip-ensure -fmt goimports . Runner

// listName is that of the list, in the ids of its requests and for its tab.
const listName = "messages"

// chatsAtOnce is how many chats are read side by side. How many judges run is up to Options.Places.
const chatsAtOnce = 4

// judgeGivesUp is after how many failures in a row the rest of a check is not asked for: the judge is missing, signed out
// or down.
const judgeGivesUp = 3

const (
	errGone    = store.RefusedError("It is not in the list any more")
	errChanged = store.RefusedError("Not hidden. It changed since you saw it")
)

// shownError is a failure in words the page shows. It has no word from a chat and none of a model.
type shownError string

func (e shownError) Error() string { return string(e) }

const (
	errBroke  = shownError("The check failed")
	errNoList = shownError("The list could not be read")
	errText   = shownError("The text for the judge cannot be read")
	errUnread = shownError("The judge gave no answer about it that can be used")
)

// sections of the list
const (
	sectionNeeds   = "needs"
	sectionWaiting = "waiting"
	sectionHidden  = "hidden"
	sectionGone    = "gone" // it is settled
)

var labels = inbox.Labels{
	ID:      listName,
	Name:    "Messages",
	Short:   "Msg",
	Setting: "Judge for messages",
	Opens:   "Open the message",
	Start:   "Start",
	Work:    "task",
	Thing:   "chat",
	Item:    "message",
	Places:  true,
}

// Runner runs a program of this Mac to its end.
type Runner interface {
	// Run returns what a command printed. One that failed is a proc.ExitError.
	Run(ctx context.Context, cmd proc.Command) ([]byte, error)
}

// Settings are those of the user that this package goes by.
type Settings struct {
	Command   string // of the adapter, for a shell. Without one there is no list
	Minutes   int    // between two checks
	Wait      int    // minutes that a request which is not complete is held at most, 0 for not at all
	Judge     Asker
	JudgeName string // for the user
	Model     string // of the judge, "" for its default
}

// Options are what a Manager works with.
type Options struct {
	Database string // of the chats, a file of its own
	Run      Runner
	Settings Settings
	Places   chan struct{}                     // for the agents that judge, as many as can at once over all lists
	Text     func(name string) (string, error) // a replaceable text by its name
	Drafted  func() ([]int64, error)           // the requests with an unsent text in any window, which are never deleted
	Now      func() time.Time                  // the present time, that of this Mac when it is nil
}

// Manager has the list of requests for all windows.
type Manager struct {
	opts Options
	book *book
	now  func() time.Time

	ctx    context.Context //nolint:containedctx // of the work in the background, which ends with Close
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	set      Settings
	windows  map[string]*window
	clock    clock
	versions map[int64]int64 // of the requests, as they were at the rev of the book
	rev      uint64
}

// clock says when the chats are read next.
type clock struct {
	opened  bool // the user opened the list once, and nothing is read before
	running bool
	pressed bool // the next check is one the user asked for, which holds nothing back
	next    time.Time
	again   bool               // right after the check that runs
	stop    context.CancelFunc // of the check that runs
	prune   time.Time          // when old messages are deleted next
}

type window struct {
	folders []string // its projects
	rev     uint64
	drafted []int64
	list    *inbox.List // nil until it was read
	read    []float64   // for each row, up to when the judge knows its chat
}

// New opens the list. Nothing is read from a chat before the first Tick after the list was opened, see Check.
func New(ctx context.Context, opts Options) (*Manager, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	db, err := openBook(ctx, opts.Database)
	if err != nil {
		return nil, err
	}
	last, err := db.state(ctx)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	m := &Manager{opts: opts, book: db, now: opts.Now, set: opts.Settings, windows: map[string]*window{}}
	m.clock.opened = last.Opened
	m.ctx, m.cancel = context.WithCancel(context.WithoutCancel(ctx))
	return m, nil
}

// Close ends what runs in the background and closes the list.
func (m *Manager) Close() error {
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	if err := m.book.Close(); err != nil {
		return fmt.Errorf("close the messages: %w", err)
	}
	return nil
}

// Set takes changed settings, and has the chats read again. A check that runs ends, since it would go on to give the chats
// to a judge the user took them from.
func (m *Manager) Set(set Settings) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.clock.running {
		m.clock.stop()
	}
	m.set = set
	m.clock.next, m.clock.again = time.Time{}, m.clock.running
}

// Settle takes the folders of the projects a window has. The judge can name those of all windows.
func (m *Manager) Settle(name string, folders []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	own := m.windows[name]
	if own == nil {
		own = &window{}
		m.windows[name] = own
	}
	if !slices.Equal(own.folders, folders) {
		own.folders, own.list = slices.Clone(folders), nil
	}
}

// Leave forgets a window that closed.
func (m *Manager) Leave(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.windows, name)
}

// Name stands in the ids of the requests.
func (m *Manager) Name() string { return listName }

// Check has the chats read with the next Tick, or right after a check that runs already. One the user pressed for shows
// what was held back too, and tries the chats again that were given up on. The first call is the user opening the list, from
// which on it is read by itself. Another list than this is ignored.
func (m *Manager) Check(list string, pressed bool) {
	if list != listName {
		return
	}
	m.mu.Lock()
	first := !m.clock.opened
	// a press stays one until its check starts, also when the list is opened again meanwhile
	m.clock.opened, m.clock.pressed = true, m.clock.pressed || pressed
	m.clock.next, m.clock.again = time.Time{}, m.clock.running
	m.mu.Unlock()
	if first {
		if err := m.book.open(m.ctx); err != nil {
			log.Printf("[WARN] %v", err)
		}
	}
}

// Tick starts what is due, in the background.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Close waits for all that runs, so nothing may start after it
	if m.ctx.Err() != nil || m.clock.running {
		return
	}
	at := m.now()
	prune := !at.Before(m.clock.prune)
	// with no window there are no projects, and a request is judged once
	check := m.set.Command != "" && m.clock.opened && len(m.windows) > 0 && !at.Before(m.clock.next)
	if !prune && !check {
		return
	}
	pressed := check && m.clock.pressed
	m.clock.running, m.clock.again = true, false
	if prune {
		m.clock.prune = at.Add(24 * time.Hour)
	}
	if check {
		m.clock.pressed, m.clock.next = false, at.Add(time.Duration(max(1, m.set.Minutes))*time.Minute)
	}
	set := m.set
	ctx, stop := context.WithCancel(m.ctx)
	m.clock.stop = stop
	m.wg.Go(func() {
		defer stop()
		var held time.Time
		if prune {
			m.prune(at)
		}
		if check {
			held = m.checked(ctx, set, at, pressed)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.clock.running = false
		m.clock.pressed = m.clock.pressed || pressed && ctx.Err() != nil
		if !held.IsZero() && held.Before(m.clock.next) {
			m.clock.next = held
		}
		if m.clock.again {
			m.clock.next, m.clock.again = time.Time{}, false
		}
	})
}

func (m *Manager) prune(at time.Time) {
	err := parallel.Safely(func() error {
		drafted, err := m.opts.Drafted()
		if err != nil {
			// a request could be deleted under a text
			return fmt.Errorf("old messages stay: %w", err)
		}
		return m.book.prune(m.ctx, drafted, seconds(at))
	})
	if err != nil && m.ctx.Err() == nil {
		log.Printf("[WARN] %v", err)
	}
}

// checked is one check, with how it went in the list. It tells when the wait of a request that is held is over, the zero
// time for none.
func (m *Manager) checked(ctx context.Context, set Settings, began time.Time, pressed bool) time.Time {
	until := began
	own := round{set: set, at: seconds(began), hold: seconds(began.Add(time.Duration(set.Wait) * time.Minute)), pressed: pressed}
	if pressed || set.Wait <= 0 {
		// nothing is held that long
		until, own.hold = began.AddDate(1, 0, 0), 0
	}
	err := parallel.Safely(func() error { return m.check(ctx, own) })
	if ctx.Err() != nil {
		return time.Time{}
	}
	failure := ""
	if err != nil {
		log.Printf("[WARN] the check of the messages: %v", err)
		failure = errBroke.Error()
		if own, ok := errors.AsType[shownError](err); ok {
			failure = own.Error()
		}
	}
	next, err := m.book.end(m.ctx, failure, seconds(began), seconds(until))
	if err != nil {
		log.Printf("[WARN] %v", err)
	}
	if next == 0 {
		return time.Time{}
	}
	return moment(next)
}

// round is what one check goes by.
type round struct {
	set     Settings
	at      float64 // when it began
	hold    float64 // until when a request that is not complete waits, 0 for not at all
	pressed bool    // the user asked for it
}

// check reads what is new and has the judge asked about each chat with news.
func (m *Manager) check(ctx context.Context, r round) error {
	if r.pressed {
		if err := m.book.again(ctx); err != nil {
			return err
		}
	}
	last, err := m.book.state(ctx)
	if err != nil {
		return err
	}
	cursor := last.Cursor
	if last.Command != r.set.Command {
		cursor = ""
	}
	got, err := (&feed{run: m.opts.Run, command: r.set.Command}).read(ctx, cursor)
	if err != nil {
		return err
	}
	for _, one := range got.refused {
		log.Printf("[WARN] the program for the chats: %s", one)
	}
	if err = m.book.save(ctx, got, r.at); err != nil {
		return err
	}
	due, err := m.book.due(ctx, r.at)
	if err != nil || len(due) == 0 {
		return err
	}
	rules, err := m.opts.Text(textJudge)
	if err != nil {
		log.Printf("[WARN] %v", err)
		return errText
	}
	own := reader{
		book:   m.book,
		round:  r,
		places: m.opts.Places,
		sorter: sorter{
			user:     cmp.Or(got.user, last.User),
			rules:    rules,
			model:    r.set.Model,
			projects: m.projects(),
			since:    r.at - newsFor.Seconds(),
		},
	}
	if err = parallel.Do(ctx, len(due), chatsAtOnce, func(ctx context.Context, n int) error { return own.read(ctx, due[n]) }); err != nil {
		return err
	}
	if own.failed.Load() {
		return shownError(r.set.JudgeName + " could not be asked about the chats")
	}
	return nil
}

// reader has the judge read the chats of one check.
type reader struct {
	round
	book   *book
	places chan struct{}
	sorter sorter

	failed atomic.Bool  // the judge gave no answer at least once
	inRow  atomic.Int32 // how often since its last answer
}

// read finds the requests of one chat, of its oldest news first. A judge that fails at it is no error, since that can be
// up to this chat alone.
func (r *reader) read(ctx context.Context, c chat) error {
	for more := true; more; {
		var err error
		if more, err = r.part(ctx, c); err != nil {
			return err
		}
	}
	return nil
}

// part has the judge asked once, and tells if the chat has more news than fit into the question.
func (r *reader) part(ctx context.Context, c chat) (more bool, err error) {
	if r.inRow.Load() >= judgeGivesUp {
		return false, nil
	}
	if err = r.book.fill(ctx, &c, r.at); err != nil {
		return false, err
	}
	ask, err := r.sorter.question(c)
	if err != nil {
		return false, err
	}
	answer, err := r.ask(ctx, ask)
	if ctx.Err() != nil {
		return false, fmt.Errorf("ask the judge: %w", ctx.Err())
	}
	if err != nil {
		log.Printf("[WARN] the judge of the messages: %s", proc.Tail(err))
		r.failed.Store(true)
		r.inRow.Add(1)
		return false, r.book.tried(ctx, c.ID, r.at)
	}
	r.inRow.Store(0)
	changes, err := r.sorter.apply(c, json.RawMessage(answer))
	if err != nil {
		log.Printf("[WARN] an answer about a chat cannot be used: %v", err)
		return false, r.book.unusable(ctx, c.ID, r.at)
	}
	return c.more, r.book.judged(ctx, c, changes, r.round)
}

// ask gives the place back also when the judge breaks, since the other lists wait for the same ones.
func (r *reader) ask(ctx context.Context, p agents.Prompt) ([]byte, error) {
	select {
	case r.places <- struct{}{}:
		defer func() { <-r.places }()
		return r.set.Judge.Ask(ctx, p) //nolint:wrapcheck // read says it
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// projects are the folders of all windows by the names the judge gets: the name of the folder, with those above it where
// two have the same.
func (m *Manager) projects() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := map[string]bool{}
	for _, own := range m.windows {
		for _, folder := range own.folders {
			all[filepath.Clean(folder)] = true
		}
	}
	folders := slices.Sorted(maps.Keys(all))
	res := make(map[string]string, len(folders))
	for _, folder := range folders {
		parts := strings.Split(strings.Trim(folder, "/"), "/")
		for n := 1; n <= len(parts); n++ {
			name := path.Join(parts[len(parts)-n:]...)
			same := func(other string) bool { return other != folder && strings.HasSuffix(other, "/"+name) }
			if n == len(parts) || !slices.ContainsFunc(folders, same) {
				res[name] = folder
				break
			}
		}
	}
	return res
}

// State is the list of a window, none while no program is set. worksOn gives the unfinished task a request has there.
func (m *Manager) State(ctx context.Context, name string, drafted []int64, worksOn func(ref string, checked float64) int64) []inbox.List {
	list, read := m.list(ctx, name, drafted)
	if list == nil {
		return []inbox.List{}
	}
	// what the lock guards is never changed: another request can be reading it
	list.Rows = slices.Clone(list.Rows)
	for i, one := range list.Rows {
		// by its own chat: the check can have failed at another one
		list.Rows[i].Task = worksOn(one.Ref, read[i])
	}
	return []inbox.List{*list}
}

func (m *Manager) list(ctx context.Context, name string, drafted []int64) (list *inbox.List, read []float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	own := m.windows[name]
	if own == nil || m.set.Command == "" {
		return nil, nil
	}
	rev := m.book.Rev()
	if own.list == nil || own.rev != rev || !slices.Equal(own.drafted, drafted) {
		now, times, err := m.read(ctx, name, own.folders, drafted)
		if err != nil {
			// the tasks must show all the same
			log.Printf("[WARN] %v", err)
			return &inbox.List{Labels: labels, Error: errNoList.Error(), Unread: []inbox.Unread{}, Rows: []inbox.Item{}}, nil
		}
		own.list, own.read, own.rev, own.drafted = &now, times, rev, slices.Clone(drafted)
	}
	res := *own.list
	res.Checking, res.Opened, res.Judge = m.clock.running, m.clock.opened, m.set.JudgeName
	return &res, own.read
}

func (m *Manager) read(ctx context.Context, name string, folders []string, drafted []int64) (list inbox.List, read []float64, err error) {
	res := inbox.List{Labels: labels, Unread: []inbox.Unread{}, Rows: []inbox.Item{}}
	last, err := m.book.state(ctx)
	if err != nil {
		return inbox.List{}, nil, err
	}
	res.Checked, res.Error = last.Checked, last.Error
	if res.Watched, err = m.book.watched(ctx); err != nil {
		return inbox.List{}, nil, err
	}
	unread, err := m.book.unread(ctx)
	if err != nil {
		return inbox.List{}, nil, err
	}
	for _, chat := range unread {
		res.Unread = append(res.Unread, inbox.Unread{Repo: chat, Error: errUnread.Error()})
	}
	rows, err := m.book.rows(ctx, name, drafted)
	if err != nil {
		return inbox.List{}, nil, err
	}
	for _, one := range rows {
		item := one.item()
		if !slices.Contains(folders, item.Cwd) {
			item.Cwd = ""
		}
		res.Rows, read = append(res.Rows, item), append(read, one.Read)
	}
	return res, read, nil
}

// item is a request as all lists show their items.
func (r row) item() inbox.Item {
	id := inbox.NewID(listName, r.Number)
	number := strconv.FormatInt(r.Number, 10)
	about := r.Author
	if r.Kind != kindDirect {
		about += " in " + r.Name
	}
	res := inbox.Item{
		ID:  id,
		Row: r.Number,
		Begin: inbox.Begin{
			Title:    "Message " + number,
			About:    "message " + number,
			Text:     "work-message",
			Typed:    "typed-message",
			NoFolder: "Pick the project of this message first",
		},
		About:   about,
		Tag:     about,
		Kind:    "message",
		Number:  int(r.Number),
		Title:   r.Title,
		Author:  r.Author,
		Reason:  cmp.Or(r.Next, r.Summary),
		URL:     r.Link,
		Cwd:     cmp.Or(r.Picked, r.Suggested),
		Action:  r.Action,
		Owes:    r.Owes,
		At:      r.At,
		Changed: r.version(),
		New:     r.New,
		Section: sectionNeeds,
		Ref:     string(id),
	}
	switch {
	case r.Closed > 0:
		res.Section = sectionGone
	case r.Hidden:
		res.Section = sectionHidden
	case r.Action == actionWaiting:
		res.Section = sectionWaiting
	}
	return res
}

func (r request) version() string { return strconv.FormatInt(r.Version, 10) }

// Item is a request by its number, also one that is settled. Once it is deleted it is refused with a store.RefusedError.
func (m *Manager) Item(ctx context.Context, number int64) (inbox.Item, error) {
	one, err := m.request(ctx, number)
	if err != nil {
		return inbox.Item{}, err
	}
	return one.item(), nil
}

func (m *Manager) request(ctx context.Context, number int64) (row, error) {
	one, ok, err := m.book.row(ctx, number)
	if err != nil {
		return row{}, err
	}
	if !ok {
		return row{}, errGone
	}
	return one, nil
}

// Details is what the open request shows beside its row, with the chat around it. A task can still be at work on one that
// is settled, or after the user took the program out of the settings, so both have it too.
func (m *Manager) Details(ctx context.Context, number int64) (inbox.Details, error) {
	one, err := m.request(ctx, number)
	if err != nil {
		return inbox.Details{}, err
	}
	last, err := m.book.state(ctx)
	if err != nil {
		return inbox.Details{}, err
	}
	found, err := m.book.talk(ctx, one.request)
	if err != nil {
		return inbox.Details{}, err
	}
	talk := &inbox.Talk{
		Title:     one.Title,
		Chat:      one.Name,
		Kind:      one.Kind,
		Checked:   last.Brought,
		Posts:     []inbox.Said{},
		Truncated: found.truncated,
	}
	for _, said := range found.posts {
		files := []string{}
		if err = json.Unmarshal([]byte(said.Files), &files); err != nil {
			return inbox.Details{}, fmt.Errorf("read the files of a message: %w", err)
		}
		talk.Posts = append(talk.Posts, inbox.Said{
			ID:     said.ID,
			Thread: said.Thread,
			Author: said.Author,
			Text:   said.Text,
			URL:    said.Link,
			Files:  files,
			At:     said.At,
			Mine:   said.Mine,
			Own:    found.own[said.ID],
		})
	}
	return inbox.Details{
		ID:       inbox.NewID(listName, number),
		Changed:  one.version(),
		URL:      one.Link,
		More:     one.Summary,
		Talk:     talk,
		Pictures: []string{},
	}, nil
}

// Look keeps the version of a request that the user saw in a window.
func (m *Manager) Look(ctx context.Context, window string, number int64, changed string) error {
	if _, err := m.request(ctx, number); err != nil {
		return err
	}
	return m.book.look(ctx, window, number, changed)
}

// Hide hides a request in all windows until others write on it, or shows it again.
func (m *Manager) Hide(ctx context.Context, number int64, changed string, hide bool) error {
	one, err := m.request(ctx, number)
	if err != nil {
		return err
	}
	if one.Closed > 0 {
		return errGone
	}
	if !hide {
		return m.book.show(ctx, number)
	}
	ok, err := m.book.hide(ctx, number, changed, seconds(m.now()))
	if err != nil {
		return err
	}
	if !ok {
		return errChanged
	}
	return nil
}

// Version changes when others write on a request, also when that settles it. It is "" for one that is gone.
func (m *Manager) Version(number int64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rev := m.book.Rev(); m.versions == nil || m.rev != rev {
		found, err := m.book.versions(m.ctx)
		if err != nil {
			log.Printf("[WARN] %v", err)
			return ""
		}
		m.versions, m.rev = found, rev
	}
	if version, ok := m.versions[number]; ok {
		return strconv.FormatInt(version, 10)
	}
	return ""
}

// Pick keeps the project the user chose for a request. The caller has checked the folder.
func (m *Manager) Pick(ctx context.Context, number int64, folder string) error {
	ok, err := m.book.pick(ctx, number, folder)
	if err != nil {
		return err
	}
	if !ok {
		return errGone
	}
	return nil
}
