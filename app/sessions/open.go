package sessions

import (
	"context"
	"errors"
	"fmt"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/store"
)

// Opening is a task that gets a session.
type Opening struct {
	Place

	Hub     string // the session with the page, which no task goes under
	Agent   string // the name of the one that works on it
	Project string
	Title   string        // what the session is called
	How     *store.Reopen // of a task that was paused, nil for one that starts clean
}

// Opened is the session a task got.
type Opened struct {
	Session string
	PaneID  string // of the pane with its agent
	Parent  string
}

// Open starts the agents of a task in a session under that of its project, out of sight. It does not wait until they
// are ready, and closes what it made when it fails.
func (s *Sessions) Open(ctx context.Context, o Opening) (Opened, error) {
	with, err := s.p.Agents.Get(o.Agent)
	if err != nil {
		return Opened{}, err //nolint:wrapcheck // it names the agent
	}
	if o.How == nil {
		// before anything is opened for it. Work that goes on has a launcher of its own
		if _, err = with.Launcher(ctx, nil, nil); err != nil {
			return Opened{}, err //nolint:wrapcheck // words for the user
		}
	}
	w := s.at(o.Place)
	parent, err := s.parent(ctx, w, o)
	if err != nil {
		return Opened{}, err
	}
	run, err := s.commands(ctx, with, parent, o)
	if err != nil {
		return Opened{}, err
	}
	id, err := w.NewCompanion(ctx, agterm.NewCompanion{
		Window: w.window,
		Parent: parent.ID,
		Cwd:    run.cwd,
		Name:   o.Title,
		Tint:   tint,
		TintOn: []string{"icon", "name"},
	})
	if err != nil {
		return Opened{}, fmt.Errorf("open the session: %w", err)
	}
	pane, err := w.start(ctx, id, run)
	if err != nil {
		w.drop(ctx, id)
		return Opened{}, err
	}
	return Opened{Session: id, PaneID: pane, Parent: parent.ID}, nil
}

// commands are those that a session gets, and the folder they start in.
type commands struct {
	left, right string // right is "" for none
	cwd         string
}

func (s *Sessions) commands(ctx context.Context, with agents.Agent, parent agterm.Session, o Opening) (commands, error) {
	if o.How != nil {
		// its log is with its account, so it cannot move to one with more room
		res := commands{
			left:  with.Command(agents.Launch{Launcher: o.How.Launcher, ConversationID: o.How.Conversation}),
			right: o.How.Peer,
			cwd:   o.How.Cwd,
		}
		if !isDir(res.cwd) {
			// a worktree can be gone by then, and the conversation is found from any folder
			res.cwd = o.Project
		}
		return res, nil
	}
	line, err := with.Launcher(ctx, parent.Program(agterm.Left), s.limits())
	if err != nil {
		return commands{}, err //nolint:wrapcheck // words for the user
	}
	res := commands{left: with.Command(agents.Launch{Launcher: line}), cwd: o.Project}
	if s.p.Settings().PeerAgent {
		res.right = s.peer(parent)
	}
	return res, nil
}

// start runs the agents in a session that was just opened and gives the id of its left pane.
func (w site) start(ctx context.Context, id string, run commands) (string, error) {
	if err := w.attached(ctx, id); err != nil {
		return "", err
	}
	left := agterm.Restart{
		Window:  w.window,
		Session: id,
		Pane:    agterm.Left,
		Command: run.left,
	}
	if _, err := w.Restart(ctx, left); err != nil {
		return "", fmt.Errorf("start the agent in the session: %w", err)
	}
	if run.right != "" {
		if err := w.startPeer(ctx, id, run.right); err != nil {
			return "", err
		}
	}
	node, _, err := w.find(ctx, id)
	if err != nil {
		return "", err
	}
	pane := node.PaneID(agterm.Left)
	if pane == "" {
		return "", errors.New("the session closed as it was opened")
	}
	return pane, nil
}

func (w site) startPeer(ctx context.Context, id, command string) error {
	if err := w.Split(ctx, w.window, id); err != nil {
		return fmt.Errorf("split the session: %w", err)
	}
	// a restart before the shell of the split is up loses the command
	_, ok, err := w.until(ctx, id, func(n agterm.Session) bool { return n.Shell(agterm.Right) != "" })
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("the companion's split shell did not start")
	}
	right := agterm.Restart{
		Window:  w.window,
		Session: id,
		Pane:    agterm.Right,
		Command: command,
	}
	if _, err := w.Restart(ctx, right); err != nil {
		return fmt.Errorf("start the second agent: %w", err)
	}
	if err := w.FocusPane(ctx, w.window, id, agterm.Left); err != nil {
		return fmt.Errorf("go back to the left pane: %w", err)
	}
	return nil
}
