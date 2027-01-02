// Package live tells what each session does now and whether it can take a text.
//
// A Reader reads agterm's tree once for a round or a request, and corrects it with what the hooks, the log and the screen of
// an agent say. It changes nothing in the record and types nothing into a session. What a task makes of its session is
// said by package rows, and what is sent there is up to the board.
package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
)

const panelSeconds = 5.0 // how long a panel is open before it counts as one that waits for the user

// Agterm has the sessions.
type Agterm interface {
	Tree(ctx context.Context, window string) (agterm.Tree, error)
}

// Dialogs knows the prompts on the screens of the sessions.
type Dialogs interface {
	Drawn(ctx context.Context, st screen.Status) bool
	// Fronted tells whether another prompt stands before the question of a pane.
	Fronted(ctx context.Context, p screen.Pane) bool
	Unsaid(ctx context.Context, st screen.Status) bool
	LeftOver(ctx context.Context, st screen.Status) bool
	// Midway is the pane whose prompt got a key and is still open.
	Midway(ctx context.Context, panes []screen.Pane) (screen.Pane, bool)
}

// Params is what a Reader needs.
type Params struct {
	Hub      store.Hub
	Agterm   Agterm
	Agents   *agents.Registry
	Dialogs  Dialogs
	Settings func() config.Settings
	Now      func() time.Time
	Since    float64 // when the server began, which the waiting hooks come back to within seconds
	// Shown is the prompt in the left pane of a session as the last round showed it, false when it showed none there. The
	// prompt can be empty although one was shown.
	Shown func(session string) (prompt string, waits bool)
}

// Reader reads the sessions of one window.
type Reader struct {
	p Params
	// panels is when a program was first seen over a session the user does not look at. One round or request at a time uses it
	panels map[string]float64
	// went is the results whose session the user went on with. It is used as panels is
	went map[int64]bool
}

// ErrNoHub ends a window: the hub's own session is not in agterm any more.
var ErrNoHub = errors.New("the session of the hub is gone")

// New makes a Reader.
func New(p Params) *Reader {
	return &Reader{p: p, panels: map[string]float64{}, went: map[int64]bool{}}
}

// Now is the time in seconds since 1970.
func (r *Reader) Now() float64 { return float64(r.p.Now().UnixNano()) / 1e9 }

// Look is agterm's tree as one round or one request read it, with its sessions corrected by what the hub knows better.
type Look struct {
	Tree     agterm.Tree
	Sessions map[string]*agterm.Session
	Light    string // what the hub's own row in the sidebar shows
}

// Read reads the tree.
func (r *Reader) Read(ctx context.Context) (*Look, error) {
	tree, err := r.p.Agterm.Tree(ctx, r.p.Hub.Window)
	if err != nil {
		return nil, fmt.Errorf("read the sessions: %w", err)
	}
	res := &Look{Tree: tree, Sessions: map[string]*agterm.Session{}}
	for _, s := range tree.Sessions() {
		if s.ID == r.p.Hub.Session {
			res.Light = cmp.Or(s.Status, agterm.StatusIdle)
			// its row in the sidebar says how the tasks stand, which is nothing about the supervisor
			s.Status, s.StatusPane, s.StatusBlink, s.ActivePanes = r.Boss().Status(s.ID), agterm.Left, false, nil
			if s.Status == agterm.StatusActive {
				s.ActivePanes = []string{agterm.Left}
			}
		}
		res.Sessions[s.ID] = &s
	}
	return res, nil
}

// Own is the hub's session in a look, nil when it is gone.
func (r *Reader) Own(l *Look) *agterm.Session { return l.Sessions[r.p.Hub.Session] }

// OnScreen tells whether the user has a session before them, by itself or in the panel over the page.
func (r *Reader) OnScreen(s *agterm.Session, l *Look) bool {
	if s.Selected {
		return true
	}
	own := l.Sessions[r.p.Hub.Session]
	if own == nil || own.InPanel() != s.ID || !own.UnderPanel() {
		return false
	}
	// what is selected here says nothing about the Mac that shows a panel of its own
	return own.Selected || own.Panel.Session == ""
}

// TopLevel is the user's own sessions of the window, those the hub opened last: no companion, no remote one and not the hub.
func (r *Reader) TopLevel(l *Look) []*agterm.Session {
	var own, opened []*agterm.Session
	for _, s := range l.Tree.Sessions() {
		switch {
		case s.ID == r.p.Hub.Session || !s.TopLevel():
		case s.Workspace == r.p.Settings().NewProjects:
			opened = append(opened, l.Sessions[s.ID])
		default:
			own = append(own, l.Sessions[s.ID])
		}
	}
	return append(own, opened...)
}

// Supervisor is the hub's own agent in the shape of a task.
func (r *Reader) Supervisor() store.Task {
	return store.Task{Window: r.p.Hub.Window, Session: r.p.Hub.Session, Pane: r.p.Hub.Pane, Conversation: r.Boss().Conversation(r.p.Hub.Pane), Agent: r.p.Hub.Agent, Title: "agterm-hub"}
}

// Boss is the agent that supervises this window.
func (r *Reader) Boss() agents.Agent { return r.p.Agents.Of(r.p.Hub.Agent) }

// Worker is the agent of a task. Without a name in it, as for the receiver of a message, it is the one in that pane now.
func (r *Reader) Worker(t store.Task) agents.Agent {
	if t.Agent != "" {
		return r.p.Agents.Of(t.Agent)
	}
	if a, _ := r.p.Agents.In(t.Pane); a != nil {
		return a
	}
	return r.p.Agents.Of("")
}
