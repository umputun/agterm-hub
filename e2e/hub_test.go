//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/ctl"
	hubs "github.com/umputun/agterm-hub/app/hub"
	"github.com/umputun/agterm-hub/app/hub/mocks"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	machine = "mac"
	noTask  = 1 << 40 // a task no window has
)

// setup is how the hub of a test differs from the usual one.
type setup struct {
	settings map[string]string // by name, as in the settings file
	name     string            // of the window
	// looks is how often the server looks at what is due by itself: the forges, the titles of PRs, how a task ran.
	// It never does unless a test names a time
	looks time.Duration
	// unopened has the lists of GitHub and GitLab as at the first start, when nothing is checked before the user opens one
	unopened bool
}

// hub is one test's own server with a stand-in of agterm, a record and a window named w.window. Its session has the
// supervisor, a Claude that is idle and listens.
type hub struct {
	*world
	t *testing.T
}

type world struct {
	root     string // the temporary folder of all of it
	app      agterm
	window   string
	boss     *claude
	front    *front
	programs *programs
	config   *config.Config

	record *store.Store // to read what the server wrote
	pen    *store.Store // to write past the server, see change
	db     *sqlx.DB     // the same record, for times and other old things
	items  *sqlx.DB

	params hubs.Params
	stop   func() error
	server string // the address of the page at the server itself
	opened bool   // a page was open already

	mu      sync.Mutex
	pages   []*page            // that are open
	claudes map[string]*claude // by session
	keys    map[string]func(string)
}

// newHub starts a server for a test, which runs beside others from here on.
func newHub(t *testing.T, more ...setup) *hub {
	t.Helper()
	t.Parallel()
	turns <- struct{}{}
	t.Cleanup(func() { <-turns })
	var s setup
	if len(more) > 0 {
		s = more[0]
	}
	if s.looks == 0 {
		s.looks = time.Hour
	}
	// the folder of a test is too long for the path of a socket
	root, err := os.MkdirTemp("", "hub") //nolint:usetesting // see above
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, err = filepath.EvalSymlinks(root)
	require.NoError(t, err)

	h := &hub{t: t, world: &world{root: root, claudes: map[string]*claude{}, keys: map[string]func(string){}, programs: &programs{}}}
	h.app = agterm{agtermtest.Start(t, func(a *agtermtest.App) { a.OnCommand = h.play })}
	h.window = h.app.Window()
	if s.name != "" {
		h.app.ChangeWindow(h.window, func(w *agtermtest.Window) { w.Name = s.name })
	}
	h.config, err = config.Load(filepath.Join(root, "config"))
	require.NoError(t, err)
	for name, value := range s.settings {
		require.NoError(t, h.config.Set(name, &value))
	}
	h.params = hubs.Params{Folder: filepath.Join(root, "state"), Home: filepath.Join(root, "home"), Machine: machine, Program: "/bin/agterm-hub",
		Version: "test", Config: h.config, Run: h.programs, Client: h.programs, Looks: s.looks}
	h.params.Setup = func(string, string) hubs.Setup { return &mocks.SetupMock{ReadyFunc: func() bool { return true }} }
	require.NoError(t, os.MkdirAll(h.params.Folder, 0o700))
	h.pen, err = store.Open(t.Context(), h.state(hubs.Record), machine)
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.pen.Close() })
	h.record, err = store.OpenReadOnly(t.Context(), h.state(hubs.Record))
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.record.Close() })
	h.db = h.sqlite(hubs.Record)

	h.session(agtermtest.Session{ID: "HUB", Name: "agterm-hub", Cwd: root, Selected: true})
	require.NoError(t, h.pen.SaveHub(t.Context(), store.Hub{Window: h.window, Machine: machine, Socket: h.app.Socket(), Session: idOf("HUB"), Pane: "P-HUB", Launcher: "claude", Agent: "claude"}))
	require.NoError(t, h.pen.SetMark(t.Context(), store.MarkAutopilot, true))
	h.front = newFront(t)
	h.front.settles = h.settles
	// before the page is open, so that it is left while its server still runs, also when a test starts another one
	t.Cleanup(func() {
		h.front.close()
		require.NoError(t, h.stop())
	})
	h.serve()
	h.items = h.sqlite("items.db")
	if !s.unopened {
		h.post("/api/check", map[string]any{"list": forge.GitHub})
		h.post("/api/check", map[string]any{"list": forge.GitLab})
	}
	h.boss = h.claude("HUB")
	h.boss.listen()
	return h
}

// at is the same hub for a subtest, whose failures and pages are its own.
func (h *hub) at(t *testing.T) *hub { return &hub{world: h.world, t: t} }

func (w *world) shows(p *page) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Contains(w.pages, p) {
		w.pages = append(slices.Clone(w.pages), p)
	}
}

func (w *world) leaves(p *page) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pages = slices.DeleteFunc(slices.Clone(w.pages), func(one *page) bool { return one == p })
}

// keepsPages waits until the record has the texts and the place of each open page.
func (w *world) keepsPages() {
	for _, p := range w.shown() {
		p.saves()
	}
}

// settles waits until each open page has what it asked for, so that the record has it too.
func (w *world) settles() {
	for _, p := range w.shown() {
		p.settles()
	}
}

func (w *world) shown() []*page {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pages
}

func (w *world) state(name string) string { return filepath.Join(w.params.Folder, name) }

func (h *hub) sqlite(name string) *sqlx.DB {
	h.t.Helper()
	db, err := sqlx.Open("sqlite", "file:"+h.state(name)+"?_pragma=busy_timeout(5000)")
	require.NoError(h.t, err)
	h.t.Cleanup(func() { _ = db.Close() })
	return db
}

// serve starts a server on the state folder and leads the page to it.
func (h *hub) serve() {
	h.t.Helper()
	h.app.ChangeSession("HUB", func(s *agtermtest.Session) { s.Overlays = nil })
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- hubs.Run(ctx, h.params) }()
	h.stop = sync.OnceValue(func() error {
		cancel()
		h.front.conns.CloseIdleConnections()
		return <-ended
	})
	h.eventually("the server has the page of the window", func() bool {
		select {
		case err := <-ended:
			ended <- err
			require.NoError(h.t, err)
		default:
		}
		s, _ := h.app.Session("HUB")
		if len(s.Overlays) != 1 {
			return false
		}
		h.server = s.Overlays[0].Source
		_, err := ctl.Run(ctx, h.socket(), ctl.Request{Name: ctl.Asks})
		return err == nil
	})
	require.NoError(h.t, h.front.to(h.server))
}

// restart ends the server and starts the next one on what it left. The page has to be loaded again.
func (h *hub) restart() {
	h.t.Helper()
	h.keepsPages()
	require.NoError(h.t, h.stop())
	h.serve()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.claudes {
		if c.leaves() {
			c.again()
		}
	}
}

func (w *world) socket() string { return hubs.Socket(w.params.Folder) }

// address is that of the page under test.
func (w *world) address() string {
	at, err := url.Parse(w.server)
	if err != nil {
		return ""
	}
	return w.front.base + "?" + at.RawQuery
}

// eventually waits for a state of the server or of agterm. Where a page is open, its untilHere has the server look too.
func (h *hub) eventually(what string, done func() bool) {
	h.t.Helper()
	require.Eventually(h.t, done, patience, 2*time.Millisecond, what)
}

// post sends a request as the page does, past the page.
func (h *hub) post(path string, body any) (code int, reply map[string]any) {
	h.t.Helper()
	code, reply, err := h.send(path, body)
	require.NoError(h.t, err)
	return code, reply
}

func (w *world) send(path string, body any) (code int, reply map[string]any, err error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	at := strings.Replace(w.server, "/?", path+"?", 1)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, at, bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	res, err := w.front.conns.RoundTrip(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	if data, err = io.ReadAll(res.Body); err == nil && len(data) > 0 {
		err = json.Unmarshal(data, &reply)
	}
	return res.StatusCode, reply, err
}

// round has the server look at everything now, in place of within 1.5 seconds. The page has the news with its next
// question, for which p.until asks by itself.
func (h *hub) round() {
	// any write ends with a round, and this one is refused before it writes
	_, _, _ = h.send("/api/separate", map[string]any{"entry": 0})
}

// change writes into the record past the server, for what is hard to come by otherwise, and has the server read it.
func (h *hub) change(write func(ctx context.Context, s *store.Store) error) {
	h.t.Helper()
	require.NoError(h.t, write(h.t.Context(), h.pen))
	h.reread()
}

// sql changes the record, such as when something was said.
func (h *hub) sql(query string, args ...any) {
	h.t.Helper()
	_, err := h.db.ExecContext(h.t.Context(), query, args...)
	require.NoError(h.t, err)
	h.reread()
}

// reread has the server drop what it remembers of the record: a write of its own does that, here of a draft that goes.
func (h *hub) reread() {
	h.t.Helper()
	box := store.Draft{Window: h.window, View: store.ViewTasks, Task: noTask}
	_, err := h.db.ExecContext(h.t.Context(), "INSERT OR REPLACE INTO drafts (window, view, task, text) VALUES (?, ?, ?, '')", h.window, box.View, box.Task)
	require.NoError(h.t, err)
	code, reply := h.post("/api/draft", box)
	require.Equal(h.t, http.StatusOK, code, reply)
}

func (h *hub) forgetPlace() {
	h.t.Helper()
	h.sql("DELETE FROM places WHERE window = ?", h.window)
}

// session adds a session to the window. One with no pane of its own has a Claude at its prompt in P-ID.
func (h *hub) session(s agtermtest.Session) {
	if s.Left.ID == "" {
		s.Left = atPrompt("P-" + s.ID)
	}
	s.Window = h.window
	h.app.AddSession(s)
}

func atPrompt(id string) agtermtest.Pane {
	return agtermtest.Pane{ID: id, Lead: "leader", Foreground: []string{"claude"}, Screen: "────────────\n❯ \n────────────\n", Cursor: 2}
}

// play is a Claude in each left pane that the server has one started in. It listens to its mail.
func (h *hub) play(c agtermtest.Command) {
	if c.Cmd == "session.type" || c.Cmd == "session.paste" {
		h.mu.Lock()
		do := h.keys[c.Session]
		h.mu.Unlock()
		if text, _ := c.Args["text"].(string); do != nil {
			do(text)
		}
	}
	s, _ := h.app.Session(c.Session)
	if c.Cmd != "session.restart" || c.Pane != s.Left.ID {
		return
	}
	h.app.ChangeSession(c.Session, func(s *agtermtest.Session) {
		s.Left.Screen, s.Left.Cursor = idleScreen, 2
	})
	command, _ := c.Args["command"].(string)
	go h.starts(c.Session, command).listen()
}

// checkout is the folder of a project named app or owner/app, whose origin is at that host, github.com by default.
func (h *hub) checkout(name string, host ...string) string {
	h.t.Helper()
	at, repo := "github.com", name
	if len(host) > 0 {
		at = host[0]
	}
	if !strings.Contains(name, "/") {
		repo = "owner/" + name
	}
	folder := filepath.Join(h.root, filepath.Base(name))
	require.NoError(h.t, os.MkdirAll(filepath.Join(folder, ".git"), 0o700))
	origin := fmt.Sprintf("[remote \"origin\"]\n\turl = https://%s/%s.git\n", at, repo)
	require.NoError(h.t, os.WriteFile(filepath.Join(folder, ".git", "config"), []byte(origin), 0o600))
	return folder
}

// project is the folder of a project without an origin.
func (h *hub) project(name string) string {
	h.t.Helper()
	folder := filepath.Join(h.root, name)
	require.NoError(h.t, os.MkdirAll(filepath.Join(folder, ".git"), 0o700))
	return folder
}

// work is a task whose session is at work: a companion that the hub opened, with a Claude in a turn. Mail for it waits
// until takes.
func (h *hub) work(session, title, project string) int64 {
	h.t.Helper()
	folder := h.project(project)
	h.session(agtermtest.Session{ID: session, Name: filepath.Base(folder), Cwd: folder})
	c := h.claude(session)
	c.talk(prompt("go"))
	var id int64
	h.change(func(ctx context.Context, s *store.Store) error {
		// in one write, or a round between two would give the text to the supervisor
		task, err := s.Hand(ctx, store.Task{Window: h.window, Agent: "claude", Session: idOf(session), Pane: c.pane, Conversation: c.conversation,
			Project: folder, Title: title, Opened: true}, title, "")
		if err != nil {
			return err
		}
		id = task.ID
		if _, err = h.db.ExecContext(ctx, "UPDATE messages SET delivered = created, out = 1 WHERE task = ?", id); err != nil {
			return err
		}
		_, err = h.db.ExecContext(ctx, "UPDATE log SET state = 'settled' WHERE task = ?", id)
		return err
	})
	return id
}

// trio are three tasks at work: one and three in app, two in web, in the sessions S1, S3 and S2.
func (h *hub) trio() (one, two, three int64) {
	h.t.Helper()
	return h.work("S1", "one", "app"), h.work("S2", "two", "web"), h.work("S3", "three", "app")
}

// three is the page with the trio.
func (h *hub) three() (p *page, one, two, three int64) {
	h.t.Helper()
	one, two, three = h.trio()
	return h.open(), one, two, three
}

func (h *hub) task(id int64) store.Task {
	h.t.Helper()
	h.settles()
	res, err := h.record.Task(h.t.Context(), h.window, id)
	require.NoError(h.t, err)
	return res
}

// tasks are all of the window.
func (h *hub) tasks() []store.Task {
	h.t.Helper()
	h.settles()
	res, err := h.record.Tasks(h.t.Context(), h.window)
	require.NoError(h.t, err)
	return res
}

func (h *hub) taskTitles() []string {
	h.t.Helper()
	res := []string{}
	for _, one := range h.tasks() {
		res = append(res, one.Title)
	}
	return res
}

// lines are those of a task.
func (h *hub) lines(task int64) []store.Entry {
	h.t.Helper()
	h.settles()
	res, err := h.record.Lines(h.t.Context(), h.window, task)
	require.NoError(h.t, err)
	return res
}

// entries are lines of the record.
func (h *hub) entries(anyOf ...store.Filter) []store.Entry {
	h.t.Helper()
	h.settles()
	res, err := h.record.Entries(h.t.Context(), h.window, anyOf...)
	require.NoError(h.t, err)
	return res
}

// newest is the last line of an author, with an id of 0 when there is none.
func (h *hub) newest(author string) store.Entry {
	h.t.Helper()
	all := h.entries(store.Filter{Authors: []string{author}})
	if len(all) == 0 {
		return store.Entry{}
	}
	return all[len(all)-1]
}

// draft is the text the record keeps for a box.
func (h *hub) draft(view string, chat, task int64) string {
	h.t.Helper()
	h.settles()
	res, err := h.record.Draft(h.t.Context(), store.Box{Window: h.window, View: view, Chat: chat, Task: task})
	require.NoError(h.t, err)
	return res.Text
}

// itemDraft is the text the record keeps for the box of an item, "" for the box over the list.
func (h *hub) itemDraft(id inbox.ID) string {
	h.t.Helper()
	return h.itemDrafts()[id]
}

// itemDrafts are the texts in the boxes of the items, and in the one over the list.
func (h *hub) itemDrafts() map[inbox.ID]string {
	h.t.Helper()
	h.settles()
	all, err := h.record.Drafts(h.t.Context(), h.window)
	require.NoError(h.t, err)
	res := map[inbox.ID]string{}
	for _, one := range all {
		if one.View == store.ViewAttention && one.Text != "" {
			res[inbox.ID(one.Item)] = one.Text
		}
	}
	return res
}

// drafts are the texts in the boxes of a view, by the chat.
func (h *hub) drafts(view string) map[int64]string {
	h.t.Helper()
	h.settles()
	all, err := h.record.Drafts(h.t.Context(), h.window)
	require.NoError(h.t, err)
	res := map[int64]string{}
	for _, one := range all {
		if one.View == view && one.Text != "" {
			res[one.Chat] = one.Text
		}
	}
	return res
}

func (h *hub) savedPlace() store.Place {
	h.t.Helper()
	h.settles()
	res, err := h.record.Place(h.t.Context(), h.window)
	require.NoError(h.t, err)
	return res
}

// savesPlace waits until the record has the place of the page as change makes it from that of a new one.
func (p *page) savesPlace(change func(*store.Place)) {
	p.t.Helper()
	want := store.NewPlace(p.h.window)
	change(&want)
	var last store.Place
	defer func() {
		if p.t.Failed() {
			p.t.Logf("the place is %+v, not %+v", last, want)
		}
	}()
	p.untilHere("the place is saved", func() bool { last = p.h.savedPlace(); return reflect.DeepEqual(last, want) })
}

// png is the smallest picture there is.
var png = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xff\xff?\x00\x05\xfe\x02\xfe\r\xefF\xb8\x00\x00\x00\x00IEND\xaeB`\x82")

// many are three completed tasks, one, two and three, of which the last day has the third alone, and one at work in S4.
func (h *hub) many() (ids [4]int64) {
	h.t.Helper()
	for n, title := range []string{"one", "two", "three", "at work"} {
		session := fmt.Sprintf("S%d", n+1)
		ids[n] = h.work(session, title, "app")
		if n == 3 {
			break
		}
		h.claude(session).run("finish", fmt.Sprintf("done %d", n+1))
		h.sql("UPDATE tasks SET reported = ?1, archived = ?1 WHERE id = ?2", store.Now()-float64(2-n)*2*24*3600, ids[n])
	}
	return ids
}

// pictures are the files of the pasted pictures.
func (h *hub) pictures() []string {
	h.t.Helper()
	res := []string{}
	require.NoError(h.t, filepath.WalkDir(h.state("images"), func(path string, one os.DirEntry, err error) error {
		if err == nil && !one.IsDir() {
			res = append(res, path)
		}
		return err
	}))
	return res
}
