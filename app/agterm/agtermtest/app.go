package agtermtest

import (
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// App is the stand-in. It is safe for concurrent use, and what its methods give are copies.
type App struct {
	// OnCommand is called after a command was done and before its reply goes out, so a caller can play the program in a
	// pane that was opened, restarted or typed into. Set it before Listen. It may call every method of the App.
	OnCommand func(Command)
	// Settle is how many reads of the tree show a new pane without its terminal: no id, no lead, no shell. Set it before
	// Listen.
	Settle int

	mu       sync.Mutex
	windows  []Window
	sessions []*Session // in the order of the sidebar, over all windows
	reviews  []*Review  // in the order they were opened
	run      string
	seq      uint64
	events   []event
	requests []Request
	faults   []*Fault
	pid      int

	socket   string
	listener *net.UnixListener
	quit     chan struct{}
	conns    sync.WaitGroup
}

// Command is a command that was done.
type Command struct {
	Request
	Window  string // the full id, "" for a command about none
	Session string // of the session it was about, for a new one its id
	Pane    string // id of the pane it was about
}

// New makes a stand-in with one open window named main, which does not listen yet.
func New() *App {
	a := &App{run: newID(), pid: 4000}
	a.AddWindow(Window{Name: "main"})
	return a
}

func newID() string { return strings.ToUpper(uuid.NewString()) }

func now() float64 { return float64(time.Now().UnixMicro()) / 1e6 }

// Window is the id of the first window.
func (a *App) Window() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.windows[0].ID
}

// AddWindow adds a window and gives its id.
func (a *App) AddWindow(w Window) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w.ID == "" {
		w.ID = newID()
	}
	w.Workspaces, w.Dashboard = slices.Clone(w.Workspaces), slices.Clone(w.Dashboard)
	a.windows = append(a.windows, w)
	return w.ID
}

// ChangeWindow changes a window in place. It panics when there is none with this id.
func (a *App) ChangeWindow(id string, change func(*Window)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	change(must(a.window(id)))
}

// AddSession adds a session, with a terminal and a shell in its left pane unless it says otherwise, and gives its id.
// Its workspace is made when it is missing.
func (a *App) AddSession(s Session) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.add(s.clone(), 0).ID
}

func (a *App) add(s Session, settles int) *Session {
	if s.Window == "" {
		s.Window = a.windows[0].ID
	}
	if s.ID == "" {
		s.ID = newID()
	}
	if s.Name == "" {
		s.Name = "app"
	}
	if s.Cwd == "" {
		s.Cwd = "/tmp/app"
	}
	w := must(a.window(s.Window))
	if s.Workspace != "" && !slices.ContainsFunc(w.Workspaces, func(ws Workspace) bool { return ws.Name == s.Workspace }) {
		w.Workspaces = append(w.Workspaces, Workspace{ID: newID(), Name: s.Workspace})
	}
	for _, p := range s.panes() {
		a.fill(p, settles)
	}
	a.sessions = append(a.sessions, &s)
	if s.Selected {
		a.selectIn(&s)
	}
	return &s
}

// fill gives a pane what every live one has.
func (a *App) fill(p *Pane, settles int) {
	if p.ID == "" {
		p.ID = newID()
	}
	if p.Lead == "" {
		p.Lead = "leader"
	}
	if len(p.Foreground) == 0 && p.Shell == "" {
		p.Shell = "zsh"
	}
	if p.PID == 0 {
		a.pid++
		p.PID = a.pid
	}
	p.settles = settles
}

// Session is a session as it is now, false when it is closed.
func (a *App) Session(id string) (Session, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.session(id); s != nil {
		return s.clone(), true
	}
	return Session{}, false
}

// Sessions are all sessions in the order of the sidebar.
func (a *App) Sessions() []Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	res := make([]Session, 0, len(a.sessions))
	for _, s := range a.sessions {
		res = append(res, s.clone())
	}
	return res
}

// ChangeSession changes a session in place, as the user or a program in it does. It panics when there is none with this
// id.
func (a *App) ChangeSession(id string, change func(*Session)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := must(a.session(id))
	change(s)
	for _, p := range s.panes() {
		a.fill(p, p.settles)
	}
	a.showWaiting(s)
}

// Select shows a session in its window, as the user does.
func (a *App) Select(session string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.selectIn(must(a.session(session)))
}

// Close closes a session with its companions, as the user does.
func (a *App) Close(session string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closeSession(must(a.session(session)))
}

// AddReview opens a review in the session it names and gives its id. It panics when something is open there already.
func (a *App) AddReview(r Review) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	opened, err := a.open(r.clone(), 0)
	if err != nil {
		panic("agtermtest: " + err.Error())
	}
	return opened.ID
}

// Review is a review as it is now, also one that has ended.
func (a *App) Review(id string) (Review, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r := a.review(id); r != nil {
		return r.clone(), true
	}
	return Review{}, false
}

// ChangeReview changes an open review as the user does in it, which makes a new revision of it. It panics when there is
// none with this id.
func (a *App) ChangeReview(id string, change func(*Review)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := must(a.review(id))
	change(r)
	r.Revision++
	a.emitReview("review.changed", r)
}

// EndReview submits or cancels an open review as the user does on a screen. It panics when that is refused.
func (a *App) EndReview(id string, submit bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.end(must(a.review(id)), submit, "user", nil); err != nil {
		panic("agtermtest: " + err.Error())
	}
}

// Requests are the commands that came so far, those that were refused too, only with these names when some are given.
func (a *App) Requests(cmds ...string) []Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(a.requests), func(r Request) bool {
		return len(cmds) > 0 && !slices.Contains(cmds, r.Cmd)
	})
}

// ForgetRequests empties the list of commands.
func (a *App) ForgetRequests() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = nil
}

func (a *App) window(id string) *Window {
	i := slices.IndexFunc(a.windows, func(w Window) bool { return strings.EqualFold(w.ID, id) })
	if i < 0 {
		return nil
	}
	return &a.windows[i]
}

func (a *App) session(id string) *Session {
	i := slices.IndexFunc(a.sessions, func(s *Session) bool { return strings.EqualFold(s.ID, id) })
	if i < 0 {
		return nil
	}
	return a.sessions[i]
}

func (a *App) review(id string) *Review {
	i := slices.IndexFunc(a.reviews, func(r *Review) bool { return strings.EqualFold(r.ID, id) })
	if i < 0 {
		return nil
	}
	return a.reviews[i]
}

// must is for the test that names something which is not there.
func must[T any](found *T) *T {
	if found == nil {
		panic(fmt.Sprintf("agtermtest: no such %T", *new(T)))
	}
	return found
}
