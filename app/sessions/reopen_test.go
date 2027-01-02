package sessions

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/store"
)

func TestSessions_ReopenKeepsTheAccountOfTheLog(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	r.set.Claude = []string{"claude", "claude2=~/.claude2", "fast=~/.claude2"}
	tree := filepath.Join(app, ".claude", "worktrees", "fix")
	file(t, filepath.Join(tree, ".git"), "gitdir: "+app+"/.git/worktrees/fix")
	r.talks = map[string]talk{"abab-1": {[]string{"claude2", "fast"}, filepath.Join(tree, "docs")}, "abab-2": {[]string{"claude"}, ""}}
	for _, tt := range []struct {
		name, conversation string
		node               agterm.Session
		want               store.Reopen
	}{
		{"its own command", "abab-1", agterm.Session{Foreground: []string{"sh", "/opt/fast"}, SplitForeground: []string{"codex", "x"}},
			store.Reopen{Conversation: "abab-1", Launcher: "fast", Peer: "codex", Cwd: tree}},
		{"a command that does not tell its account", "abab-1", agterm.Session{Foreground: []string{"claude"}},
			store.Reopen{Conversation: "abab-1", Launcher: "claude2", Cwd: tree}},
		{"a conversation without a folder", "abab-2", agterm.Session{Cwd: filepath.Join(app, "docs")},
			store.Reopen{Conversation: "abab-2", Launcher: "claude", Cwd: app}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := r.Reopen(tt.node, store.Task{Agent: "claude", Project: app, Conversation: tt.conversation})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSessions_ReopenRefusesWhatItCannotFindLater(t *testing.T) {
	r := newRig(t)
	r.talks = map[string]talk{"abab-2": {folder: r.code}}
	for name, conversation := range map[string]string{"gone": "abab-3", "no account": "abab-2", "none": ""} {
		_, err := r.Reopen(agterm.Session{}, store.Task{Agent: "claude", Conversation: conversation})
		require.EqualError(t, err, "Its conversation cannot be found, so it could not go on later", name)
	}
}
