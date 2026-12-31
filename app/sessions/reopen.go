package sessions

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

var errNoLog = refused("Its conversation cannot be found, so it could not go on later")

// Reopen is how the conversation of a task at work can be opened again, read from its session while that is there. The
// log is that of its Claude, which lies with the account it runs on.
func (s *Sessions) Reopen(node agterm.Session, log string, task store.Task) (store.Reopen, error) {
	own, err := s.launchers()
	if err != nil {
		return store.Reopen{}, err
	}
	if task.Codex != "" {
		if task.Conversation == "" || transcript.CodexThread(log) != task.Conversation || !isFile(log) {
			return store.Reopen{}, errNoLog
		}
		return store.Reopen{Codex: true, Conversation: task.Conversation, Launcher: task.Codex,
			Cwd: transcript.Top(cmp.Or(node.Cwd, task.Project), task.Project)}, nil
	}
	holds := func(l config.Account) bool { return inside(filepath.Join(l.Folder, "projects"), log) }
	i := slices.IndexFunc(own.claude, holds)
	if i < 0 || task.Conversation == "" || strings.TrimSuffix(filepath.Base(log), ".jsonl") != task.Conversation || !isFile(log) {
		return store.Reopen{}, errNoLog
	}
	// a command that cannot be told from its process is that of the account the log is in
	run := own.claude[i]
	if left := own.fresh(node); holds(left) {
		run = left
	}
	cwd, err := transcript.Cwd(log)
	if err != nil {
		return store.Reopen{}, fmt.Errorf("find the folder of the conversation: %w", err)
	}
	return store.Reopen{Conversation: task.Conversation, Launcher: run.Line, Peer: own.peer(node),
		Cwd: transcript.Top(cmp.Or(cwd, node.Cwd, task.Project), task.Project)}, nil
}

// inside tells whether a file is in a folder, also when a link leads to one of them.
func inside(folder, file string) bool {
	return under(folder, file) || under(resolved(folder), resolved(file))
}

func under(folder, file string) bool {
	rel, err := filepath.Rel(folder, file)
	return err == nil && filepath.IsLocal(rel)
}

func resolved(path string) string {
	if at, err := filepath.EvalSymlinks(path); err == nil {
		return at
	}
	return path
}
