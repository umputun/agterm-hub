package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge/activity"
	"github.com/umputun/agterm-hub/app/inbox/internal/parallel"
	"github.com/umputun/agterm-hub/app/store"
)

// forges with a list
const (
	GitHub = "github"
	GitLab = "gitlab"
)

const (
	// a checkout can get an origin while its session is open
	settleAgain = time.Minute
	monthTries  = 10 * time.Minute
)

const (
	errGone    = store.RefusedError("It is not in the list any more")
	errChanged = store.RefusedError("Not hidden. It changed since you saw it")
	errPicture = store.RefusedError("There is no such picture")
)

// repoName is owner/app, two words with one slash.
var repoName = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)

// isRepo tells whether a text is owner/name at GitHub. A stranger can have written it, and in a path of the API dots
// alone would lead out of the repos.
func isRepo(text string) bool {
	owner, name, _ := strings.Cut(text, "/")
	return repoName.MatchString(text) && strings.Trim(owner, ".") != "" && strings.Trim(name, ".") != ""
}

// Options are what a Manager works with.
type Options struct {
	Database string // of the lists, a file of its own
	Pictures string // a folder of its own
	Run      Runner
	Client   Doer // for jev and for titles from Gitea
	Settings Settings
	Places   chan struct{}                     // for the agents that judge, as many as can at once over all lists
	Text     func(name string) (string, error) // a replaceable text by its name
	Drafted  func() ([]int64, error)           // the items with an unsent text in any window, which are never deleted
	// Now is the present time in the zone the days begin in, that of this Mac at the start of the program when it is nil
	Now func() time.Time
}

// View is what a window has open.
type View struct {
	Sessions []string // the folder of each top-level session on this Mac that counts for the forges
	Projects []string // other checkouts work can start in
}

func (v View) equal(o View) bool {
	return slices.Equal(v.Sessions, o.Sessions) && slices.Equal(v.Projects, o.Projects)
}

// Manager has the lists of all windows. Two windows at one forge share its checks.
type Manager struct {
	opts   Options
	items  *items
	titles *titles
	agents chan struct{}
	jevs   chan struct{}
	now    func() time.Time

	ctx    context.Context //nolint:containedctx // of the work in the background, which ends with Close
	cancel context.CancelFunc
	wg     sync.WaitGroup
	months sync.Mutex // held while numbers of a month are counted
	hiding sync.Mutex // that of the shelf

	mu        sync.Mutex
	set       Settings
	windows   map[string]*window
	addresses map[string]string    // of the checkouts that have one
	searched  []string             // the checkouts in the folders of the settings
	tops      []string             // those of these folders that were looked through
	homeless  map[string]time.Time // when a checkout without an origin was last looked at
	clocks    map[string]*clock
	tools     map[string]tool // by host
	naming    bool
}

// clock says when a forge is checked next.
type clock struct {
	opened  bool // the user opened its list once, and nothing is read before
	next    time.Time
	running bool
	again   bool // right after this one, which can have read it before a task finished
	month   time.Time
}

type window struct {
	view    View
	settled time.Time
	hosts   []string // of its sessions and of the settings, those of the forge with most sessions first
	code    *activity.Changes
	boards  map[string]board
}

// labels are what the page calls the list of each forge.
var labels = map[string]inbox.Labels{
	GitHub: {
		ID:      GitHub,
		Name:    "GitHub",
		Short:   "GH",
		Setting: "Judge for public repos",
		Opens:   "Open on GitHub",
		Start:   "Review",
		Work:    "review",
		Thing:   "project",
		Item:    "item",
		Kinds:   true,
	},
	GitLab: {
		ID:      GitLab,
		Name:    "GitLab",
		Short:   "GL",
		Setting: "Judge for GitLab",
		Opens:   "Open on GitLab",
		Start:   "Review",
		Work:    "review",
		Thing:   "ticket",
		Item:    "ticket",
	},
}

// board is a list with what it was read at.
type board struct {
	rev     uint64
	drafted []int64
	list    inbox.List
}

// New opens the lists. Nothing is read from a forge before the first Tick after its list was opened, see Check.
func New(ctx context.Context, opts Options) (*Manager, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	db, err := openItems(ctx, opts.Database)
	if err != nil {
		return nil, err
	}
	m := &Manager{
		opts:      opts,
		items:     db,
		now:       opts.Now,
		agents:    opts.Places,
		jevs:      make(chan struct{}, jevAtOnce),
		set:       opts.Settings,
		windows:   map[string]*window{},
		addresses: map[string]string{},
		homeless:  map[string]time.Time{},
		clocks:    map[string]*clock{GitHub: {}, GitLab: {}},
		tools:     map[string]tool{},
	}
	opened, err := db.opened(ctx)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	for _, forge := range opened {
		if own := m.clocks[forge]; own != nil {
			own.opened = true
		}
	}
	m.ctx, m.cancel = context.WithCancel(context.WithoutCancel(ctx))
	m.titles = &titles{
		run:     opts.Run,
		client:  opts.Client,
		hosts:   m.hosts,
		address: m.Address,
		now:     func() time.Time { return m.now() },
		known:   map[Named]string{},
		wait:    map[Named]time.Duration{},
		again:   map[Named]time.Time{},
	}
	return m, nil
}

// Close ends what runs in the background and closes the lists.
func (m *Manager) Close() error {
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	return m.items.Close()
}

// Set takes changed settings, and has both forges read again.
func (m *Manager) Set(set Settings) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set = set
	for _, own := range m.windows {
		own.settled = time.Time{}
	}
	for _, own := range m.clocks {
		own.next, own.again = time.Time{}, own.running
	}
}

func (m *Manager) hosts() Hosts {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set.Hosts
}

// Settle takes what a window has open and finds the forges it has a list of. The first time it also looks if their
// programs can be used.
func (m *Manager) Settle(ctx context.Context, name string, view View) {
	m.mu.Lock()
	own := m.windows[name]
	first := own == nil
	if first {
		own = &window{
			boards: map[string]board{},
			code:   &activity.Changes{Run: m.opts.Run, Checkout: Checkout, Now: func() time.Time { return m.now() }},
		}
		m.windows[name] = own
	}
	settled := own.view.equal(view) && m.now().Before(own.settled.Add(settleAgain))
	m.mu.Unlock()
	if settled {
		return
	}
	addresses := make([]string, 0, len(view.Sessions))
	for _, folder := range view.Sessions {
		addresses = append(addresses, m.Address(ctx, folder))
	}
	for _, folder := range view.Projects {
		m.Address(ctx, folder)
	}
	m.mu.Lock()
	hosts := m.set.hostsOf(addresses)
	m.mu.Unlock()
	if first {
		m.lookFirst(ctx, hosts)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	own.view = View{Sessions: slices.Clone(view.Sessions), Projects: slices.Clone(view.Projects)}
	own.hosts, own.settled = hosts, m.now()
	// Close waits for all that runs, so nothing may start after it
	if m.ctx.Err() == nil {
		m.lookAgain()
	}
}

// Leave forgets a window that closed.
func (m *Manager) Leave(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.windows, name)
}

// Address is where the checkout of a folder is from, as github.com/owner/app, and "" for a folder outside of any or one
// with no origin.
func (m *Manager) Address(ctx context.Context, folder string) string {
	if folder == "" {
		return ""
	}
	checkout := Checkout(folder)
	if checkout == "" {
		return ""
	}
	m.mu.Lock()
	known, looked := m.addresses[checkout], m.homeless[checkout]
	m.mu.Unlock()
	if known != "" || m.now().Before(looked.Add(settleAgain)) {
		return known
	}
	address := Address(origin(ctx, m.opts.Run, checkout))
	m.mu.Lock()
	defer m.mu.Unlock()
	if address != "" {
		m.addresses[checkout] = address
		delete(m.homeless, checkout)
		return address
	}
	// a caller that gave up says nothing about the checkout
	if ctx.Err() == nil {
		m.homeless[checkout] = m.now()
	}
	return ""
}

// Title is the title an item has at its forge, "" until it was read. Those of older tasks are read after all others.
func (m *Manager) Title(item Named, older bool) string { return m.titles.of(item, older) }

// Code is what changed in the projects of a window on a day, none until it was counted, and whether that is still to
// come.
func (m *Manager) Code(name string, day activity.Day) (rows []activity.Code, due bool) {
	m.mu.Lock()
	own := m.windows[name]
	m.mu.Unlock()
	if own == nil {
		return []activity.Code{}, false
	}
	return own.code.Of(day)
}

// Name stands in the ids of the items at GitHub and GitLab, which have their numbers from one database.
func (m *Manager) Name() string { return "forge" }

// Tick starts what is due, in the background.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Close waits for all that runs, so nothing may start after it
	if m.ctx.Err() != nil {
		return
	}
	at := m.now()
	m.lookAgain()
	for _, forge := range m.forges() {
		own := m.clocks[forge]
		if !own.opened {
			continue
		}
		if !own.running && !at.Before(own.next) {
			own.running, own.again = true, false
			own.next = at.Add(time.Duration(max(1, m.set.Minutes)) * time.Minute)
			m.wg.Go(func() { m.checked(forge) })
		}
		if !at.Before(own.month) {
			own.month = at.Add(monthTries)
			m.wg.Go(func() { m.background("the month of "+forge, func() error { return m.month(m.ctx, forge) }) })
		}
	}
	if !m.naming {
		if due := m.titles.due(); len(due) > 0 {
			m.naming = true
			m.wg.Go(func() {
				m.background("the titles", func() error { m.titles.read(m.ctx, due); return nil })
				m.mu.Lock()
				defer m.mu.Unlock()
				m.naming = false
			})
		}
	}
	for _, own := range m.windows {
		if day, ok := own.code.Due(); ok {
			m.wg.Go(func() {
				var rows []activity.Code
				m.background("what changed in the code", func() error { rows = own.code.Read(m.ctx, day); return nil })
				own.code.Keep(day, rows)
			})
		}
	}
}

// background runs fn, whose failure must not end the program.
func (m *Manager) background(what string, fn func() error) {
	if err := parallel.Safely(fn); err != nil && m.ctx.Err() == nil {
		log.Printf("[WARN] %s: %v", what, err)
	}
}

// forges are those any window has a list of. The lock is held.
func (m *Manager) forges() []string {
	found := map[string]bool{}
	for _, own := range m.windows {
		for _, forge := range m.readable(own) {
			found[forge] = true
		}
	}
	return sorted(found)
}

// Check has a forge read again with the next Tick, or right after a check that runs already. The first call is the user
// opening its list, from which on it is read by itself. An unknown forge is ignored, and a press is no other check here.
func (m *Manager) Check(forge string, _ bool) {
	m.mu.Lock()
	own := m.clocks[forge]
	if own == nil {
		m.mu.Unlock()
		return
	}
	first := !own.opened
	own.opened, own.next, own.again = true, time.Time{}, own.running
	m.mu.Unlock()
	if first {
		m.background("a list that was opened", func() error { return m.items.open(m.ctx, forge) })
	}
}

// checked is one check, with how it went in the list.
func (m *Manager) checked(forge string) {
	began := now()
	failure := ""
	err := parallel.Safely(func() error { return m.check(m.ctx, forge) })
	if m.ctx.Err() == nil {
		if err != nil {
			log.Printf("[WARN] the check of %s: %v", forge, err)
			failure = shown(err, errBroke)
		}
		if err = m.items.end(m.ctx, forge, failure, began); err != nil {
			log.Printf("[WARN] %v", err)
		}
		if forge == GitHub {
			m.background("what waits for a release", func() error { return m.renew(m.ctx) })
		}
	}
	// a check reads all threads that changed, which is far more than the program holds otherwise
	debug.FreeOSMemory()

	m.mu.Lock()
	defer m.mu.Unlock()
	own := m.clocks[forge]
	own.running = false
	if failure == "" {
		// the first one waits for the repos of a check, and month itself keeps to its hour
		own.month = time.Time{}
	}
	if own.again {
		own.next, own.again = time.Time{}, false
	}
}

func (m *Manager) check(ctx context.Context, forge string) error {
	m.search(ctx)
	drafted, err := m.opts.Drafted()
	if err != nil {
		// an item could be deleted under a text
		log.Printf("[WARN] items that are gone stay: %v", err)
	} else if err := m.items.prune(ctx, forge, drafted); err != nil {
		return err
	}
	if forge == GitHub {
		return m.github().check(ctx)
	}
	return m.checkLabs(ctx)
}

func (m *Manager) bench() bench {
	m.mu.Lock()
	defer m.mu.Unlock()
	return bench{items: m.items, client: m.opts.Client, text: m.opts.Text, set: m.set, agents: m.agents, jevs: m.jevs}
}

// github are the repos to watch: those of the settings, else those of the sessions of all windows.
func (m *Manager) github() *gitHub {
	seats, known := m.bench(), m.known()
	res := &gitHub{
		run:    m.opts.Run,
		items:  m.items,
		bench:  seats,
		shelf:  m.shelf(),
		own:    len(seats.set.Repos) > 0,
		folder: func(repo string) string { return known.at[strings.ToLower(githubHost+"/"+repo)] },
	}
	repos := seats.set.Repos
	if !res.own {
		for _, address := range known.open {
			if repo, ok := strings.CutPrefix(address, githubHost+"/"); ok {
				repos = append(repos, repo)
			}
		}
	}
	for _, repo := range repos {
		if !isRepo(repo) {
			log.Printf("[WARN] %q is no repo at GitHub", repo)
			continue
		}
		if !slices.ContainsFunc(res.repos, func(one string) bool { return strings.EqualFold(one, repo) }) {
			res.repos = append(res.repos, repo)
		}
	}
	return res
}

// labs are the GitLab hosts of the settings that a session is at.
func (m *Manager) labs() []*lab {
	seats, known := m.bench(), m.known()
	var res []*lab
	for _, host := range seats.set.Hosts.GitLab {
		if !slices.ContainsFunc(known.open, func(address string) bool { return strings.HasPrefix(address, host+"/") }) {
			continue
		}
		res = append(res, &lab{
			run:     m.opts.Run,
			items:   m.items,
			host:    host,
			bench:   seats,
			uploads: uploads{dir: m.opts.Pictures},
			folder:  func(project string) string { return known.start(host, project) },
		})
	}
	return res
}

// checkLabs reads each GitLab. One that fails keeps its items and stops no other.
func (m *Manager) checkLabs(ctx context.Context) error {
	labs := m.labs()
	hosts, failures := make([]string, len(labs)), make([]error, len(labs))
	for i, one := range labs {
		hosts[i], failures[i] = one.host, one.check(ctx)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("check GitLab: %w", ctx.Err())
	}
	if len(labs) == 0 || !slices.ContainsFunc(failures, func(err error) bool { return err == nil }) {
		if len(labs) == 0 {
			return errGitLab
		}
		return failures[0]
	}
	if err := m.items.forget(ctx, GitLab, hosts); err != nil {
		return err
	}
	for i, failure := range failures {
		if failure == nil {
			continue
		}
		if err := m.items.fail(ctx, report{Forge: GitLab, Repo: hosts[i]}, shown(failure, errGitLab)); err != nil {
			return err
		}
	}
	return nil
}

// month counts the last 30 days of a forge once an hour, whichever window asks. After a failure the last count stays.
func (m *Manager) month(ctx context.Context, forge string) error {
	// the first check finds the repos
	checked, err := m.items.checked(ctx, forge)
	if err != nil || checked == 0 {
		return err
	}
	// what a check counts of it takes some seconds
	m.months.Lock()
	defer m.months.Unlock()
	due, err := m.items.tryMonth(ctx, forge, now())
	if err != nil || !due {
		return err
	}
	var year *inbox.Year
	last, err := m.items.month(ctx, forge)
	if err != nil {
		return err
	}
	if last != nil {
		year = last.Year
	}
	var counted *inbox.Month
	if forge == GitHub {
		folders, foldersErr := m.items.folders(ctx)
		if foldersErr != nil {
			return foldersErr
		}
		counted, err = activity.GitHub{API: monthAPI{run: m.opts.Run}, Folders: folders}.Month(ctx, m.now(), year)
	} else {
		labs := m.labs()
		hosts := make([]activity.Host, 0, len(labs))
		for _, one := range labs {
			hosts = append(hosts, one)
		}
		counted, err = activity.GitLab{Hosts: hosts}.Month(ctx, m.now(), year)
	}
	if err != nil {
		return fmt.Errorf("count the month: %w", err)
	}
	return m.items.keepMonth(ctx, forge, counted)
}

// renew counts again what the user changes himself, such as by a release, for which an hour is too long.
func (m *Manager) renew(ctx context.Context) error {
	// a month that is being counted ends with this part anyway
	if !m.months.TryLock() {
		return nil
	}
	defer m.months.Unlock()
	last, err := m.items.month(ctx, GitHub)
	if err != nil || last == nil || last.GitHubMonth == nil {
		return err
	}
	folders, err := m.items.folders(ctx)
	if err != nil {
		return err
	}
	counted, err := activity.GitHub{API: monthAPI{run: m.opts.Run}, Folders: folders}.Repos(ctx, m.now())
	if err != nil {
		return fmt.Errorf("count what waits: %w", err)
	}
	counted.People = last.People
	last.GitHubMonth = &counted
	return m.items.keepMonth(ctx, GitHub, last)
}

// checkouts are the known ones by their address.
type checkouts struct {
	open  []string          // addresses with a session, each once
	order []string          // all checkouts, those with a session first
	at    map[string]string // the first checkout of an address in lowercase
	from  map[string]string // the address of a checkout
	tops  []string          // the folders of the settings that were looked through
}

func (m *Manager) known() checkouts {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := checkouts{at: map[string]string{}, from: maps.Clone(m.addresses), tops: m.tops}
	names := sorted(m.windows)
	add := func(folder string, open bool) {
		checkout := Checkout(folder)
		address := m.addresses[checkout]
		if address == "" {
			return
		}
		if open && !slices.Contains(res.open, address) {
			res.open = append(res.open, address)
		}
		if !slices.Contains(res.order, checkout) {
			res.order = append(res.order, checkout)
		}
		if key := strings.ToLower(address); res.at[key] == "" {
			res.at[key] = checkout
		}
	}
	for _, name := range names {
		for _, folder := range m.windows[name].view.Sessions {
			add(folder, true)
		}
	}
	for _, name := range names {
		for _, folder := range m.windows[name].view.Projects {
			add(folder, false)
		}
	}
	for _, checkout := range m.searched {
		add(checkout, false)
	}
	return res
}

// start is where work on an issue of a project begins: its checkout, else the folder with the name of its namespace
// that holds another checkout of it, else the folder of the settings with checkouts from that host, else "".
func (c checkouts) start(host, project string) string {
	if own := c.at[strings.ToLower(host+"/"+project)]; own != "" {
		return own
	}
	space, _, _ := strings.Cut(project, "/")
	for _, checkout := range c.order {
		if !strings.HasPrefix(strings.ToLower(c.from[checkout]), strings.ToLower(host+"/"+space+"/")) {
			continue
		}
		for folder := filepath.Dir(checkout); folder != filepath.Dir(folder); folder = filepath.Dir(folder) {
			if strings.EqualFold(filepath.Base(folder), space) {
				return folder
			}
		}
	}
	for _, folder := range c.tops {
		if slices.ContainsFunc(c.order, func(at string) bool {
			return strings.HasPrefix(strings.ToLower(c.from[at]), strings.ToLower(host+"/")) && at != folder && inside(folder, at)
		}) {
			return folder
		}
	}
	return ""
}

// State is the list of each forge a window has one of, that of most sessions first. drafted are the items with an unsent
// text in this window, which stay in it also once they left their forge. worksOn says which task works on an item, by
// its Ref and by when the last check that worked began; 0 is none.
func (m *Manager) State(ctx context.Context, name string, drafted []int64, worksOn func(ref string, checked float64) int64) []inbox.List {
	res := m.lists(ctx, name, drafted)
	for i, list := range res {
		// a state that was given out is never changed
		res[i].Rows = append([]inbox.Item{}, list.Rows...)
		for n, one := range list.Rows {
			res[i].Rows[n].Task = worksOn(one.Ref, list.Checked)
		}
	}
	return res
}

func (m *Manager) lists(ctx context.Context, name string, drafted []int64) []inbox.List {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := []inbox.List{}
	own := m.windows[name]
	if own == nil {
		return res
	}
	for _, forge := range m.readable(own) {
		rev := m.items.Rev()
		last, ok := own.boards[forge]
		if !ok || last.rev != rev || !slices.Equal(last.drafted, drafted) {
			list, err := m.items.board(ctx, forge, name, drafted)
			if err != nil {
				// the tasks must show all the same
				log.Printf("[WARN] %v", err)
				res = append(res, inbox.List{
					Labels: labels[forge],
					Error:  errNoList.Error(),
					Unread: []inbox.Unread{},
					Rows:   []inbox.Item{},
				})
				continue
			}
			for i := range list.Rows {
				m.describe(&list.Rows[i], forge)
			}
			if forge == GitLab {
				// its reports are of hosts, which say nothing to the user
				list.Watched = len(list.Rows)
			}
			last = board{rev: rev, drafted: slices.Clone(drafted), list: list}
			own.boards[forge] = last
		}
		list := last.list
		list.Checking, list.Opened, list.Judge = m.clocks[forge].running, m.clocks[forge].opened, m.set.judges(forge)
		res = append(res, list)
	}
	return res
}

// describe gives an item of a forge its id and its Ref, and says what a task about it starts with. The lock is held.
func (m *Manager) describe(item *inbox.Item, forge string) {
	kind := item.Kind
	if kind == kindPR {
		kind = "PR"
	}
	about := fmt.Sprintf("%s %s %d", path.Base(item.Repo), kind, item.Number)
	item.About = strings.ToUpper(kind[:1]) + kind[1:] + " " + strconv.Itoa(item.Number)
	item.Tag = "#" + strconv.Itoa(item.Number)
	item.ID = inbox.NewID(m.Name(), item.Row)
	item.Begin = inbox.Begin{
		Title:    "Work on " + about,
		About:    about,
		Text:     "work-item",
		Typed:    "typed-item",
		NoFolder: "There is no checkout of " + item.Repo + " that the hub knows. Open a session in one, or name a folder that holds it in the settings",
	}
	if forge == GitHub {
		item.Begin.Title, item.Begin.Text = "Review "+about, "review-item"
	}
	item.Ref = m.set.Hosts.Ref(item.Host+"/"+item.Repo, item.Kind, strconv.Itoa(item.Number))
}

// Item is an item by its id. It is refused with a store.RefusedError once it is deleted.
func (m *Manager) Item(ctx context.Context, id int64) (inbox.Item, error) {
	one, err := m.entry(ctx, id)
	if err != nil {
		return inbox.Item{}, err
	}
	res := inbox.Item{
		Row:     one.ID,
		Kind:    one.Kind,
		Number:  one.Number,
		Title:   one.Title,
		Author:  one.Author,
		Reason:  one.Reason,
		URL:     one.URL,
		Repo:    one.Repo,
		Host:    one.Host,
		Cwd:     one.Cwd,
		Action:  one.Action,
		Owes:    one.Owes,
		At:      one.At,
		Changed: one.Changed,
		Section: one.Section,
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.describe(&res, one.Forge)
	return res, nil
}

func (m *Manager) entry(ctx context.Context, id int64) (entry, error) {
	one, ok, err := m.items.item(ctx, id)
	if err != nil {
		return entry{}, err
	}
	if !ok {
		return entry{}, errGone
	}
	return one, nil
}

// Details is what the open item shows beside its row.
func (m *Manager) Details(ctx context.Context, id int64) (inbox.Details, error) {
	one, copies, err := m.pictures(ctx, id)
	if err != nil {
		return inbox.Details{}, err
	}
	res := inbox.Details{
		ID:       inbox.NewID(m.Name(), one.ID),
		Changed:  one.Changed,
		URL:      one.URL,
		More:     one.More,
		Pictures: append([]string{}, sorted(copies)...),
	}
	if one.Thread != "" {
		if err = json.Unmarshal([]byte(one.Thread), &res.Thread); err != nil {
			return inbox.Details{}, fmt.Errorf("read a thread: %w", err)
		}
	}
	return res, nil
}

// pictures is an item with the copies of the pictures in it by their address there.
func (m *Manager) pictures(ctx context.Context, id int64) (one entry, copies map[string]string, err error) {
	if one, err = m.entry(ctx, id); err != nil {
		return entry{}, nil, err
	}
	copies = map[string]string{}
	if one.Uploads != "" {
		if err = json.Unmarshal([]byte(one.Uploads), &copies); err != nil {
			return entry{}, nil, fmt.Errorf("read the pictures of an item: %w", err)
		}
	}
	return one, copies, nil
}

// Picture is one that the thread of the item names, by its address there, with its type.
func (m *Manager) Picture(ctx context.Context, id int64, address string) (data []byte, kind string, err error) {
	_, copies, err := m.pictures(ctx, id)
	if err != nil {
		return nil, "", err
	}
	data, kind, err = uploads{dir: m.opts.Pictures}.read(copies[address])
	if err != nil {
		return nil, "", errPicture
	}
	return data, kind, nil
}

func (m *Manager) shelf() shelf {
	m.mu.Lock()
	defer m.mu.Unlock()
	return shelf{mu: &m.hiding, folder: m.set.HiddenFolder, home: m.set.Home}
}

// Hide hides an item for as long as it is as the user saw it, or shows it again.
func (m *Manager) Hide(ctx context.Context, id int64, changed string, hide bool) error {
	own := m.shelf()
	own.mu.Lock()
	defer own.mu.Unlock()
	one, err := m.entry(ctx, id)
	if err != nil {
		return err
	}
	if one.Section == sectionGone {
		return errGone
	}
	if hide && one.Changed != changed {
		return errChanged
	}
	if own.folder != "" && one.Forge == GitHub {
		at := ""
		if hide {
			at = changed
		}
		if err = own.hide(one, at); err != nil {
			return err
		}
	}
	if !hide {
		return m.items.show(ctx, id)
	}
	ok, err := m.items.hide(ctx, id, changed)
	if err == nil && !ok {
		return errChanged
	}
	return err
}

// Look keeps the version of an item the user saw in a window. It is new again there once the item changes.
func (m *Manager) Look(ctx context.Context, name string, id int64, changed string) error {
	return m.items.look(ctx, name, id, changed)
}
