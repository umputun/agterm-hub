// Package sessions opens, changes and closes sessions of agterm for the hub: those of the tasks, and the one with the
// supervisor and the page over it.
package sessions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
)

//go:generate moq -out mocks/agterm.go -pkg mocks -skip-ensure -fmt goimports . Agterm
//go:generate moq -out mocks/hooks.go -pkg mocks -skip-ensure -fmt goimports . Hooks
//go:generate moq -out mocks/words.go -pkg mocks -skip-ensure -fmt goimports . Words

const (
	poll        = 200 * time.Millisecond // each look holds the thread that draws agterm's windows
	paneWait    = 10 * time.Second       // until a pane that was just opened has its terminal
	cleanupWait = 10 * time.Second
	leader      = "leader"
	tint        = "gray"
)

// Agterm is what this package has agterm do.
type Agterm interface {
	Tree(ctx context.Context, window string) (agterm.Tree, error)
	NewSession(ctx context.Context, s agterm.NewSession) (string, error)
	NewCompanion(ctx context.Context, s agterm.NewCompanion) (string, error)
	Restart(ctx context.Context, r agterm.Restart) (agterm.Restarted, error)
	SelectSession(ctx context.Context, window, session string) error
	MoveSession(ctx context.Context, window, session, to string) error
	CloseSession(ctx context.Context, window, session string) error
	Split(ctx context.Context, window, session string) error
	FocusPane(ctx context.Context, window, session, pane string) error
	HideScratch(ctx context.Context, window, session string) error
	Text(ctx context.Context, r agterm.TextRequest) (string, error)
	Cursor(ctx context.Context, window, session, pane string) (int, error)
	OpenOverlay(ctx context.Context, o agterm.Overlay) (string, error)
	CloseOverlay(ctx context.Context, window, session, pane string) error
	ShowOverlay(ctx context.Context, window, session, pane string) error
	Notify(ctx context.Context, n agterm.Notice) error
	OpenHUD(ctx context.Context, h agterm.HUD) error
	CloseHUD(ctx context.Context, window, session string) error
}

// Hooks says what the hooks of the hub know of a supervisor.
type Hooks interface {
	// Status is active, blocked, completed or idle, "" while nobody knows.
	Status(session string) string
}

// Words are the rules of the supervisor and of the agents that answer its chats.
type Words interface {
	Supervisor() string
	Chat() string
}

// Params are what Sessions works with.
type Params struct {
	Program  string // path to the hub for a task hook
	Agterm   func(socket string) Agterm
	Settings func() config.Settings
	Hooks    Hooks
	Words    Words
	Folder   string                         // the state folder, which gets router/<window> for each supervisor
	Home     string                         // the home folder of the user
	Ready    func(ctx context.Context) bool // tells whether Claude Code has what a supervisor needs, see setup
	// Run gives what the command of the limits prints. Nil runs it in a shell.
	Run func(ctx context.Context, command string) ([]byte, error)
}

// Sessions opens the sessions of the tasks and of the hub in every window.
type Sessions struct {
	p Params

	mu       sync.Mutex
	projects map[string]gate // by window, for the one who looks for the session of a project or opens it
}

// New makes a Sessions.
func New(p Params) *Sessions {
	if p.Run == nil {
		p.Run = shell
	}
	return &Sessions{p: p, projects: map[string]gate{}}
}

// Place is a window of one agterm.
type Place struct {
	Window string
	Socket string
}

// site is a window with the agterm that has it.
type site struct {
	Agterm
	window string
}

func (s *Sessions) at(p Place) site { return site{Agterm: s.p.Agterm(p.Socket), window: p.Window} }

func (s *Sessions) project(window string) gate {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.projects[window] == nil {
		s.projects[window] = newGate()
	}
	return s.projects[window]
}

// find reads a session, false when it is not in the window.
func (w site) find(ctx context.Context, id string) (agterm.Session, bool, error) {
	tree, err := w.Tree(ctx, w.window)
	if err != nil {
		return agterm.Session{}, false, fmt.Errorf("read what is open in agterm: %w", err)
	}
	node, ok := tree.Session(id)
	return node, ok, nil
}

// until looks at a session until it is as wanted or a new pane had time enough, and gives it as it was last with whether it is so.
func (w site) until(ctx context.Context, id string, wanted func(agterm.Session) bool) (agterm.Session, bool, error) {
	for deadline := time.Now().Add(paneWait); ; {
		node, ok, err := w.find(ctx, id)
		if err != nil {
			return node, false, err
		}
		if ok && wanted(node) {
			return node, true, nil
		}
		if !time.Now().Before(deadline) {
			return node, false, nil
		}
		if err := pause(ctx); err != nil {
			return node, false, err
		}
	}
}

// attached waits until this Mac leads the left pane. A first attach that comes late can put a bare shell in the place
// of what a restart has started, and agterm restarts no pane without a lead.
func (w site) attached(ctx context.Context, id string) error {
	_, ok, err := w.until(ctx, id, leads)
	if err == nil && !ok {
		err = errors.New("the terminal of the session did not attach. The hub needs Live sessions in agterm, and `agterm-hub doctor` says whether they are on")
	}
	return err
}

// drop closes a session that was made in vain, also when the one who asked for it is gone.
func (w site) drop(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupWait)
	defer cancel()
	if err := w.CloseSession(ctx, w.window, id); err != nil {
		log.Printf("[WARN] close the session %s: %v", id, err)
	}
}

func leads(node agterm.Session) bool {
	sf, _ := node.Surface(agterm.Left)
	return sf.Lead == leader
}

func pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait for agterm: %w", ctx.Err())
	case <-time.After(poll):
		return nil
	}
}

// gate is a lock whose wait ends with a context.
type gate chan struct{}

func newGate() gate { return make(gate, 1) }

func (g gate) enter(ctx context.Context) error {
	select {
	case g <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for its turn: %w", ctx.Err())
	}
}

// try enters only when nobody is there.
func (g gate) try() bool {
	select {
	case g <- struct{}{}:
		return true
	default:
		return false
	}
}

func (g gate) leave() { <-g }

// shell runs a command line of the settings and gives what it prints.
func shell(ctx context.Context, command string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command) //nolint:gosec // the user's own setting
	cmd.WaitDelay = time.Second                               // a child of it can hold its output open
	res, err := cmd.Output()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		said := strings.Split(strings.TrimSpace(string(exit.Stderr)), "\n")
		if last := said[len(said)-1]; last != "" {
			return nil, fmt.Errorf("%w, %s", err, last)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("run it: %w", err)
	}
	return res, nil
}

func refused(text string) error { return store.RefusedError(text) }

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// firstOf is the first session with a value, false when none has it.
func firstOf(nodes []agterm.Session, has func(agterm.Session) bool) (agterm.Session, bool) {
	if i := slices.IndexFunc(nodes, has); i >= 0 {
		return nodes[i], true
	}
	return agterm.Session{}, false
}
