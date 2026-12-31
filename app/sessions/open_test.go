package sessions

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

func TestSessions_OpenStartsClaudeUnderTheProject(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	r.set.Claude, r.set.PermissionMode = []string{"claude", "claude2=~/.claude2"}, "auto"
	hub := r.app.AddSession(agtermtest.Session{Cwd: app, Selected: true})
	r.app.AddSession(agtermtest.Session{Cwd: app, Workspace: "hub"})
	parent := r.app.AddSession(agtermtest.Session{Cwd: app, Left: agtermtest.Pane{Foreground: []string{"claude2", "--resume", "x"}},
		Right: &agtermtest.Pane{Foreground: []string{"codex"}}})
	got, err := r.Open(t.Context(), Opening{Place: r.at(), Hub: hub, Project: app, Title: "Fix the parser"})
	require.NoError(t, err)
	assert.Equal(t, parent, got.Parent)
	s, ok := r.app.Session(got.Session)
	require.True(t, ok)
	assert.Equal(t, []any{"Fix the parser", app, parent, "gray", []string{"icon", "name"}, false, got.PaneID},
		[]any{s.Name, s.Cwd, s.Parent, s.Tint, s.TintOn, s.Selected, s.Left.ID})
	assert.Equal(t, []string{"claude2", "--permission-mode", "auto"}, s.Left.Foreground)
	assert.Nil(t, s.Right, "the second agent is off")
	assert.Equal(t, []string{"session.companion.new", "session.restart"}, r.did())
}

func TestSessions_OpenStartsTheSecondAgentInASplit(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	r.set.PeerAgent = true
	r.app.AddSession(agtermtest.Session{Cwd: app, Right: &agtermtest.Pane{Foreground: []string{"codex", "resume"}}})
	got, err := r.Open(t.Context(), Opening{Place: r.at(), Project: app, Title: "Fix"})
	require.NoError(t, err)
	s, _ := r.app.Session(got.Session)
	require.NotNil(t, s.Right)
	assert.Equal(t, []string{"codex"}, s.Right.Foreground)
	assert.False(t, s.SplitFocused)
	assert.Equal(t, []string{"session.companion.new", "session.restart", "session.split", "session.restart", "session.focus"}, r.did())
}

func TestSessions_ProjectWithoutASessionGetsOne(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	r.set.SkipWorkspaces = []string{"reviews"}
	r.app.AddSession(agtermtest.Session{Cwd: app, Workspace: "reviews"})
	first, err := r.Open(t.Context(), Opening{Place: r.at(), Project: app, Title: "One"})
	require.NoError(t, err)
	second, err := r.Open(t.Context(), Opening{Place: r.at(), Project: app, Title: "Two"})
	require.NoError(t, err)
	assert.Equal(t, first.Parent, second.Parent)
	s, _ := r.app.Session(first.Parent)
	assert.Equal(t, []any{"app", app, "hub", "zsh", false}, []any{s.Name, s.Cwd, s.Workspace, s.Left.Shell, s.Selected})
	assert.Len(t, r.app.Requests("session.new"), 1)
}

func TestSessions_OpenLeavesNothingBehindWhenItFails(t *testing.T) {
	for _, tt := range []struct {
		cmd, want string
	}{
		{"session.new", "open a session for the project: no room"},
		{"session.companion.new", "open the session: no room"},
		{"session.restart", "start Claude in the session: no room"},
		{"session.split", "split the session: no room"},
		{"session.focus", "go back to the left pane: no room"},
	} {
		t.Run(tt.cmd, func(t *testing.T) {
			r := newRig(t)
			app := r.repo(t, "app")
			r.set.PeerAgent = true
			if tt.cmd != "session.new" {
				r.app.AddSession(agtermtest.Session{Cwd: app, Right: &agtermtest.Pane{Foreground: []string{"agy"}}})
			}
			before := len(r.app.Sessions())
			r.app.Fail(agtermtest.Fault{Cmd: tt.cmd, Refuse: "no room"})
			_, err := r.Open(t.Context(), Opening{Place: r.at(), Project: app, Title: "Fix"})
			require.EqualError(t, err, tt.want)
			assert.Len(t, r.app.Sessions(), before)
		})
	}
}

func TestSessions_OpenClosesItsSessionAlsoWhenNobodyWaitsAnyMore(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	r.app.AddSession(agtermtest.Session{Cwd: app})
	ctx, cancel := context.WithCancel(t.Context())
	r.onRun = func(string, string, string) { cancel() }
	_, err := r.Open(ctx, Opening{Place: r.at(), Project: app, Title: "Fix"})
	require.ErrorIs(t, err, context.Canceled)
	assert.Len(t, r.app.Sessions(), 1)
}

func TestSessions_OpenSaysThatNoCommandIsSet(t *testing.T) {
	r := newRig(t)
	r.set.Claude = nil
	_, err := r.Open(t.Context(), Opening{Place: r.at(), Project: "/tmp/app"})
	require.EqualError(t, err, "no command for Claude Code is set. Name the one that starts it in the settings of the hub, such as claude")
	assert.Empty(t, r.app.Requests())
}

func TestSessions_PausedTaskGoesOnAsItWas(t *testing.T) {
	r := newRig(t)
	app, tree := r.repo(t, "app"), t.TempDir()
	r.set.Claude, r.set.AccountFull, r.set.LimitsCommand = []string{"claude", "claude2=~/.claude2"}, 95, "limits"
	r.app.AddSession(agtermtest.Session{Cwd: app})
	for cwd, want := range map[string]string{tree: tree, "/tmp/gone/tree": app} {
		how := &store.Reopen{Conversation: "abab-1", Launcher: "claude2", Peer: "agy", Cwd: cwd}
		got, err := r.Open(t.Context(), Opening{Place: r.at(), Project: app, Title: "Fix", How: how})
		require.NoError(t, err)
		s, _ := r.app.Session(got.Session)
		assert.Equal(t, want, s.Cwd)
		assert.Equal(t, []string{"claude2", "--resume", "abab-1"}, s.Left.Foreground)
		assert.Equal(t, []string{"agy"}, s.Right.Foreground)
	}
}

func TestSite_SplitWithoutAShellIsAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, w := still(agterm.Session{ID: "S"})
		require.EqualError(t, w.startPeer(t.Context(), "S", "codex"), "the companion's split shell did not start")
		assert.Empty(t, m.RestartCalls())
	})
}

func TestSessions_CodexRunsAloneAndKeepsItsThread(t *testing.T) {
	r := newRig(t)
	r.p.Program = "/opt/a folder/agterm-hub"
	app := r.repo(t, "app")
	r.set.TaskExecutor, r.set.Codex, r.set.PermissionMode, r.set.PeerAgent = "codex", "codex --no-daemon", "auto", true
	r.app.AddSession(agtermtest.Session{Cwd: app, Right: &agtermtest.Pane{Foreground: []string{"claude"}}})
	o := Opening{Place: r.at(), Project: app, Title: "fix the parser"}
	got, err := r.Open(t.Context(), o)
	require.NoError(t, err)
	assert.Equal(t, r.set.Codex, got.Codex)
	s, _ := r.app.Session(got.Session)
	assert.Nil(t, s.Right)
	line := strings.Join(s.Left.Foreground, " ")
	assert.True(t, strings.HasPrefix(line, "codex "))
	assert.Equal(t, 1, strings.Count(line, "--no-daemon"))
	assert.Contains(t, line, "hooks.UserPromptSubmit")
	assert.NotContains(t, line, "--permission-mode")
	assert.NotContains(t, line, o.Title)
	const id = "00000000-1234-7000-8000-123456789abc"
	path := filepath.Join(t.TempDir(), "rollout-date-"+id+".jsonl")
	file(t, path, "")
	task := store.Task{Project: app, Codex: got.Codex, Conversation: id}
	r.set.Codex = "other"
	how, err := r.Reopen(agterm.Session{Cwd: app}, path, task)
	require.NoError(t, err)
	r.set.TaskExecutor = "claude"
	assert.Equal(t, "codex --no-daemon", how.Launcher)
	o.How = &how
	resumed, err := r.Open(t.Context(), o)
	require.NoError(t, err)
	s, _ = r.app.Session(resumed.Session)
	assert.Nil(t, s.Right)
	assert.Contains(t, strings.Join(s.Left.Foreground, " "), " resume "+id+" ")
	task.Conversation = "other"
	_, err = r.Reopen(agterm.Session{}, path, task)
	require.ErrorIs(t, err, errNoLog)
}

func TestSessions_NoCodexDoesNotStartClaude(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	r.set.TaskExecutor, r.set.Codex = "codex", " "
	_, err := r.Open(t.Context(), Opening{Place: r.at(), Project: app})
	require.ErrorContains(t, err, "no command for Codex")
	assert.Empty(t, r.app.Requests("session.companion.new"))
}

func TestSessions_PackageLaunchersCannotStartACodexTask(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	r.set.TaskExecutor, r.set.Codex = "codex", "npx @openai/codex"
	_, err := r.Open(t.Context(), Opening{Place: r.at(), Project: app})
	require.ErrorContains(t, err, "Package launchers")
	assert.Empty(t, r.app.Requests("session.companion.new"))
}
