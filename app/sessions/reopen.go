package sessions

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/store"
)

var errNoLog = refused("Its conversation cannot be found, so it could not go on later")

// Reopen is how the conversation of a task at work can be opened again, read from its session while that is there.
func (s *Sessions) Reopen(node agterm.Session, task store.Task) (store.Reopen, error) {
	a, err := s.p.Agents.Get(task.Agent)
	if err != nil {
		return store.Reopen{}, err //nolint:wrapcheck // it names the agent
	}
	lines := a.Launchers(task.Conversation)
	if len(lines) == 0 {
		return store.Reopen{}, errNoLog
	}
	// a command that cannot be told from its process is that of the account the conversation is with
	run := lines[0]
	left, err := a.Launcher(context.Background(), node.Program(agterm.Left), nil)
	if err != nil {
		return store.Reopen{}, err //nolint:wrapcheck // words for the user
	}
	if slices.Contains(lines, left) {
		run = left
	}
	cwd, err := a.Folder(task.Conversation)
	if err != nil {
		return store.Reopen{}, fmt.Errorf("find the folder of the conversation: %w", err)
	}
	return store.Reopen{
		Conversation: task.Conversation,
		Launcher:     run,
		Peer:         s.peer(node),
		Cwd:          topOf(cmp.Or(cwd, node.Cwd, task.Project), task.Project),
	}, nil
}
