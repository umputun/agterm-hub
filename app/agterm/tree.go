package agterm

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sync"
)

// places of a pane and of what is open over it
const (
	Left    = "left"
	Right   = "right"
	Scratch = "scratch"
	// Whole is the place of an overlay over all panes of a session.
	Whole = ""
)

// states of a session. One that does nothing has the empty one.
const (
	StatusActive    = "active"
	StatusCompleted = "completed"
	StatusBlocked   = "blocked"
	StatusIdle      = "idle" // only to set it
)

const leadFollower = "follower"

// Window is a window of agterm, open or closed.
type Window struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Open   bool   `json:"open"`
	Active bool   `json:"active"`
}

// App says which agterm runs.
type App struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// Flag is whether agterm sent anything but nothing, for fields that hold an id or a list where only that counts.
type Flag bool

// UnmarshalJSON takes any value.
func (f *Flag) UnmarshalJSON(b []byte) error {
	*f = Flag(!slices.Contains([]string{"null", "false", "0", `""`, "[]", "{}"}, string(bytes.TrimSpace(b))))
	return nil
}

// Tree is what is open in one window.
type Tree struct {
	App        App         `json:"app"`
	Asks       Flag        `json:"askPending"` // a question of a script is open over the window
	Picks      Flag        `json:"pickPending"`
	Dashboard  Flag        `json:"dashboardMembers"`
	Zoomed     Flag        `json:"zoomedSurface"` // one pane fills the window
	Workspaces []Workspace `json:"workspaces"`
}

// Workspace is a group of sessions in the sidebar.
type Workspace struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Root     bool      `json:"root"` // the sessions outside of all workspaces, with no name
	Sessions []Session `json:"sessions"`
}

// Session is one row of the sidebar with its panes.
type Session struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Cwd        string `json:"cwd"`
	Context    string `json:"context"` // the text in the title bar, which can be a stranger's words
	Parent     string `json:"parent"`  // set for a companion
	Content    string `json:"content"` // "page" for a row that is a web page and has no terminal
	RemoteHost string `json:"remoteHost"`
	Workspace  string `json:"-"` // name of its workspace

	Selected     bool `json:"active"`
	HasSplit     bool `json:"hasSplit"` // also while the split is out of sight
	SplitFocused bool `json:"splitFocused"`
	ScratchShown bool `json:"scratch"`
	Asks         Flag `json:"ask"` // a dialog lies over its terminal

	Overlay        bool     `json:"overlay"` // something lies over the whole session, also while hidden
	PaneOverlays   []string `json:"paneOverlays"`
	HiddenOverlays []string `json:"hiddenOverlays"`
	Pages          []Page   `json:"htmlOverlays"`
	Panel          Panel    `json:"overlaySession"`
	RemoteOverlays []Panel  `json:"remoteOverlays"` // what another Mac shows over it, a page or a program with no session

	Foreground      []string `json:"foreground"`
	SplitForeground []string `json:"splitForeground"`
	LeftShell       string   `json:"foregroundShell"`
	RightShell      string   `json:"splitForegroundShell"`

	// what its agent reported last, also while an open review has agterm show the session as blocked
	Status          string   `json:"status"`
	StatusPane      string   `json:"statusPane"`
	StatusBlink     bool     `json:"statusBlink"`
	StatusChangedAt float64  `json:"statusChangedAt"`
	ActivePanes     []string `json:"activePanes"`

	Reviews       []OpenReview `json:"reviews"` // its own, also those shown over another session
	SnoozedUntil  float64      `json:"snoozedUntil"`
	SnoozeShowing bool         `json:"snoozeShowing"` // it is in the sidebar all the same
	Flagged       bool         `json:"flagged"`       // the user marked it for the flagged ones of the sidebar
	Presented     Flag         `json:"presenters"`    // a phone or another Mac shows it
	Surfaces      []Surface    `json:"surfaces"`
}

// Panel is the other session whose terminals lie over a session.
type Panel struct {
	Session string `json:"session"`
}

// Surface is one terminal of a session.
type Surface struct {
	Kind            string `json:"kind"`
	PaneID          string `json:"paneID"` // "" until the terminal exists
	Lead            string `json:"lead"`   // leader when this Mac has its keyboard, "" as long as nobody knows
	Device          string `json:"device"`
	PendingMessages int    `json:"pendingMessages"`
}

// Page is a page, a file or a review open over a session. One of URL to Review says what it shows, none for a text file.
type Page struct {
	ID       string `json:"id"`
	Pane     string `json:"pane"` // "" for one over the whole session
	URL      string `json:"url"`
	File     string `json:"file"`
	Image    string `json:"image"`
	Markdown string `json:"markdown"`
	Document string `json:"document"`
	PDF      string `json:"pdf"`
	Review   string `json:"review"`
	State    string `json:"state"` // loading, loaded or failed
	Error    string `json:"error"`
	Title    string `json:"title"`
	Remote   bool   `json:"remote"` // another device shows it
	Hidden   bool   `json:"hidden"`
}

// OpenReview is a review as its session lists it.
type OpenReview struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Kind      string  `json:"kind"`
	Pane      string  `json:"pane"`
	Open      int     `json:"open"` // questions without an answer
	Notes     int     `json:"notes"`
	Tag       string  `json:"tag"`
	Later     float64 `json:"later"`     // when the user put it aside, 0 when he did not
	ShownOver string  `json:"shownOver"` // the other session it lies over
	Hidden    bool    `json:"hidden"`
	Waiting   bool    `json:"waiting"` // no screen shows it
}

// UnmarshalJSON reads a session with the status its agent reported.
func (s *Session) UnmarshalJSON(b []byte) error {
	type plain Session
	read := struct {
		*plain
		Reported     string `json:"reportedStatus"`
		ReportedPane string `json:"reportedStatusPane"`
	}{plain: (*plain)(s)}
	if err := json.Unmarshal(b, &read); err != nil {
		return err //nolint:wrapcheck // json adds the place itself
	}
	if len(s.Reviews) > 0 {
		s.Status, s.StatusPane, s.StatusBlink = read.Reported, read.ReportedPane, false
	}
	if s.Status == StatusIdle {
		s.Status = ""
	}
	return nil
}

// Sessions are all sessions of the window in the order of the sidebar.
func (t Tree) Sessions() []Session {
	res := []Session{}
	for _, ws := range t.Workspaces {
		res = append(res, ws.Sessions...)
	}
	return res
}

// Session finds a session by its id.
func (t Tree) Session(id string) (Session, bool) {
	for _, ws := range t.Workspaces {
		for _, s := range ws.Sessions {
			if s.ID == id {
				return s, true
			}
		}
	}
	return Session{}, false
}

// Companions are the sessions under a session.
func (t Tree) Companions(session string) []Session {
	return slices.DeleteFunc(t.Sessions(), func(s Session) bool { return session == "" || s.Parent != session })
}

// ReviewOver is the id of the review that another session has over this one, "" for none.
func (t Tree) ReviewOver(session string) string {
	for _, s := range t.Sessions() {
		for _, r := range s.Reviews {
			if session != "" && r.ShownOver == session {
				return r.ID
			}
		}
	}
	return ""
}

// Covered tells whether something lies over the whole window.
func (t Tree) Covered() bool { return bool(t.Asks || t.Picks || t.Dashboard || t.Zoomed) }

// PageCovered tells whether something lies over the page on the left pane of a session, so that no key reaches it.
func (t Tree) PageCovered(s Session) bool {
	return t.Covered() || s.ScratchShown || bool(s.Asks) || s.UnderPanel() ||
		s.Overlay && !slices.Contains(s.HiddenOverlays, "session")
}

// PageInFront tells whether the page on the left pane of a session has the keyboard of its window.
func (t Tree) PageInFront(s Session) bool {
	return s.Selected && !s.SplitFocused && !slices.Contains(s.HiddenOverlays, Left) && !t.PageCovered(s)
}

// InPanel is the session that a panel over this one shows, here or on the Mac that leads it, "" without a panel.
func (s Session) InPanel() string {
	for _, p := range append([]Panel{s.Panel}, s.RemoteOverlays...) {
		if p.Session != "" {
			return p.Session
		}
	}
	return ""
}

// UnderPanel tells whether a panel with another session is in sight over this one.
func (s Session) UnderPanel() bool {
	return s.InPanel() != "" && !slices.Contains(s.HiddenOverlays, "session")
}

// TopLevel tells whether it is a terminal of this Mac that stands under no other session.
func (s Session) TopLevel() bool { return s.Parent == "" && s.Content == "" && s.RemoteHost == "" }

// Surface is the terminal at a place of the session.
func (s Session) Surface(place string) (Surface, bool) {
	i := slices.IndexFunc(s.Surfaces, func(sf Surface) bool { return sf.Kind == place })
	if i < 0 {
		return Surface{}, false
	}
	return s.Surfaces[i], true
}

// PaneID is the id of the pane at a place, "" until its terminal exists.
func (s Session) PaneID(place string) string {
	sf, _ := s.Surface(place)
	return sf.PaneID
}

// Program is what runs in the left or the right pane, as a list of arguments. It is empty for a shell and while
// nobody knows.
func (s Session) Program(place string) []string {
	if place == Right {
		return s.SplitForeground
	}
	return s.Foreground
}

// Shell is the shell that has the left or the right pane, "" for a program and while nobody knows.
func (s Session) Shell(place string) string {
	if place == Right {
		return s.RightShell
	}
	return s.LeftShell
}

// Covered tells whether a program, a page or a dialog lies over a pane, whose screen does not show it.
func (s Session) Covered(place string) bool {
	return s.Overlay || bool(s.Asks) || slices.Contains(s.PaneOverlays, place)
}

// OpenProgram is the place of a program that lies in sight over the session, or over one of its panes: no page, no review
// and no other session. agterm does not tell whether it waits for input or only shows something.
func (s Session) OpenProgram() (place string, ok bool) {
	page := func(place string) bool {
		return slices.ContainsFunc(s.Pages, func(p Page) bool { return p.Pane == place && !p.Remote })
	}
	if s.Overlay && s.InPanel() == "" && !page(Whole) && !slices.Contains(s.HiddenOverlays, "session") {
		return Whole, true
	}
	for _, at := range s.PaneOverlays {
		if !page(at) && !slices.Contains(s.HiddenOverlays, at) {
			return at, true
		}
	}
	return "", false
}

// PageOver is the place of a page that lies in sight over the session, no review and no program. One that covers this pane
// comes before one over the other pane.
func (s Session) PageOver(pane string) (place string, ok bool) {
	seen := func(p Page) bool { return p.Review == "" && !p.Hidden }
	i := slices.IndexFunc(s.Pages, func(p Page) bool { return seen(p) && (p.Pane == Whole || p.Pane == pane) })
	if i < 0 {
		i = slices.IndexFunc(s.Pages, seen)
	}
	if i < 0 {
		return "", false
	}
	return s.Pages[i].Pane, true
}

// Vacant tells whether a page can open over a pane: nothing is open there or over the session, also out of sight.
func (s Session) Vacant(place string) bool {
	return !s.Overlay && s.InPanel() == "" && !slices.Contains(s.PaneOverlays, place) &&
		!slices.ContainsFunc(s.Pages, func(p Page) bool { return p.Pane == Whole || p.Pane == place })
}

// LedElsewhere tells whether a phone or another Mac has the keyboard of a pane, and a page would open there.
func (s Session) LedElsewhere(place string) bool {
	sf, _ := s.Surface(place)
	return bool(s.Presented) && sf.Lead == leadFollower
}

// Works tells whether a pane is at work, also after its turn while a command or an agent it started still runs.
func (s Session) Works() bool { return len(s.ActivePanes) > 0 || s.Status == StatusActive }

// Mail is the number of messages nobody took out of the mailboxes of its panes.
func (s Session) Mail() int {
	n := 0
	for _, sf := range s.Surfaces {
		n += sf.PendingMessages
	}
	return n
}

// Windows are all windows, the closed ones too.
func (c *Client) Windows(ctx context.Context) ([]Window, error) {
	res, err := ask[struct {
		Windows []Window `json:"windows"`
	}](ctx, c, request{Cmd: "window.list"})
	return res.Windows, err
}

// WindowName is the name of a window, "" for one without a name or that is not there.
func (c *Client) WindowName(ctx context.Context, window string) (string, error) {
	windows, err := c.Windows(ctx)
	if err != nil {
		return "", err
	}
	for _, w := range windows {
		if w.ID == window {
			return w.Name, nil
		}
	}
	return "", nil
}

// SelectWindow brings a window to the front, and opens it when it was closed.
func (c *Client) SelectWindow(ctx context.Context, window string) error {
	if window == "" {
		return &RefusedError{Cmd: "window.select", Text: "no window was named"}
	}
	_, err := c.call(ctx, request{Cmd: "window.select", Target: window})
	return err
}

// Tree reads what is open in a window. A read holds the thread that draws agterm's windows, so there is one at a time
// and callers that wait for it share the next one. Each gets a tree of its own, read after it asked.
func (c *Client) Tree(ctx context.Context, window string) (Tree, error) {
	if window == "" {
		return Tree{}, &RefusedError{Cmd: "tree", Text: "no window was named"}
	}
	raw, err := c.trees.wait(ctx, window, func(ctx context.Context) (json.RawMessage, error) {
		return c.call(ctx, request{Cmd: "tree", Args: args{Window: window}})
	})
	res, err := decode[struct {
		Tree *Tree `json:"tree"`
	}]("tree", raw, err)
	if err != nil {
		return Tree{}, err
	}
	if res.Tree == nil {
		return Tree{}, &UnknownError{Cmd: "tree", Err: errBroken}
	}
	for _, ws := range res.Tree.Workspaces {
		for i := range ws.Sessions {
			ws.Sessions[i].Workspace = ws.Name
		}
	}
	return *res.Tree, nil
}

// treeReads lets one read of a tree go out at a time.
type treeReads struct {
	turn chan struct{} // holds one value while a read is on its way
	mu   sync.Mutex
	next map[string]*treeRead // by window, the read that did not go out yet
}

type treeRead struct {
	done chan struct{}
	raw  json.RawMessage
	err  error
}

func newTreeReads() *treeReads {
	return &treeReads{turn: make(chan struct{}, 1), next: map[string]*treeRead{}}
}

// wait gives the answer of the next read of the window. One that is on its way already can be from before what the
// caller just did.
func (t *treeReads) wait(ctx context.Context, window string,
	read func(context.Context) (json.RawMessage, error)) (json.RawMessage, error) {
	t.mu.Lock()
	r := t.next[window]
	if r == nil {
		r = &treeRead{done: make(chan struct{})}
		t.next[window] = r
		// a caller that gives up must not take the answer from the others
		go t.run(context.WithoutCancel(ctx), window, r, read)
	}
	t.mu.Unlock()
	select {
	case <-r.done:
		return r.raw, r.err
	case <-ctx.Done():
		return nil, &UnknownError{Cmd: "tree", Err: ctx.Err()}
	}
}

func (t *treeReads) run(ctx context.Context, window string, r *treeRead,
	read func(context.Context) (json.RawMessage, error)) {
	t.turn <- struct{}{}
	t.mu.Lock()
	delete(t.next, window)
	t.mu.Unlock()
	r.raw, r.err = read(ctx)
	<-t.turn
	close(r.done)
}
