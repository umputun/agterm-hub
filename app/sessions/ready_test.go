package sessions

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/sessions/mocks"
)

const trustScreen = " " + trusts + "\n"

// pane is what a supervisor shows after some time.
type pane struct {
	after  time.Duration
	runs   []string
	screen string
	column int
}

func play(steps ...pane) (*mocks.AgtermMock, site) {
	began := time.Now()
	m, w := still(agterm.Session{})
	now := func() pane {
		res := steps[0]
		for _, s := range steps {
			if time.Since(began) >= s.after {
				res = s
			}
		}
		return res
	}
	m.TreeFunc = func(context.Context, string) (agterm.Tree, error) {
		node := agterm.Session{ID: "S", Foreground: now().runs}
		if len(node.Foreground) == 0 {
			node.LeftShell = "zsh"
		}
		return agterm.Tree{Workspaces: []agterm.Workspace{{Sessions: []agterm.Session{node}}}}, nil
	}
	m.TextFunc = func(context.Context, agterm.TextRequest) (string, error) { return now().screen, nil }
	m.CursorFunc = func(context.Context, string, string, string) (int, error) { return now().column, nil }
	return m, w
}

func start() starting {
	return starting{agent: anAgent(fixed("claude2")), session: "S", command: "claude2 --supervise", awaited: true}
}

func TestSite_ReadyWaitsForTheInputBox(t *testing.T) {
	claude := []string{"sh", "/opt/claude2"}
	tests := []struct {
		name  string
		steps []pane
		took  time.Duration
		want  string
	}{
		{"its box", []pane{{}, {after: time.Second, runs: claude}, {after: 3 * time.Second, runs: claude, screen: box, column: 2}}, 3 * time.Second, ""},
		{"a prompt of the shell", []pane{{screen: "❯ ", column: 2}}, readyWait,
			"the supervisor did not start with claude2 --supervise. Try that command in a terminal, then open the hub again"},
		{"a program nobody knows", []pane{{runs: []string{"wrapper"}}}, readyWait,
			"the supervisor was not ready within 30 seconds. Look at what it asks in the session agterm-hub, then open the hub again"},
		{"no such command", []pane{{screen: "$ "}, {after: time.Second, screen: "zsh: command not found: claude2\n$ "}}, time.Second,
			"there is no command claude2 in your shell. Install the agent, or name the command that starts it in the settings of the hub"},
		{"another command is missing", []pane{{screen: "zsh: command not found: motd\n$ "}, {after: time.Second, runs: claude, screen: box, column: 2}}, time.Second, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, w := play(tt.steps...)
				began := time.Now()
				err := w.ready(t.Context(), start())
				if tt.want == "" {
					require.NoError(t, err)
				} else {
					require.EqualError(t, err, tt.want)
				}
				assert.Equal(t, tt.took, time.Since(began))
				assert.Empty(t, m.SelectSessionCalls())
				assert.Empty(t, m.CloseHUDCalls())
			})
		})
	}
}

func TestStarting_NoCommandIsMissingWhenItsNameCannotBeRead(t *testing.T) {
	s := starting{command: "claude 'x"}
	require.NoError(t, s.missing(agterm.Session{LeftShell: "zsh"}, "zsh: command not found: motd\n"))
}

func TestStarting_NamesTheCommandThatIsMissing(t *testing.T) {
	s, shell := starting{command: "node /opt/tools/cli.js --supervise"}, agterm.Session{LeftShell: "zsh"}
	require.ErrorContains(t, s.missing(shell, "zsh: command not found: node\n"), "there is no command node in your shell")
	require.NoError(t, s.missing(shell, "zsh: command not found: motd\n"))
	require.NoError(t, s.missing(agterm.Session{}, "zsh: command not found: node\n"))
}

func TestSite_ReadyHasTheUserAnswerWhatClaudeAsks(t *testing.T) {
	claude := []string{"claude2"}
	const late = "the supervisor was not ready within 10 minutes. Answer what it asks in the session agterm-hub, then open the hub again"
	asks := pane{runs: claude, screen: trustScreen, column: 2}
	tests := []struct {
		name  string
		steps []pane
		took  time.Duration
		want  string
	}{
		{"he trusts it", []pane{asks, {after: 5 * time.Minute, runs: claude, screen: box, column: 2}}, 5 * time.Minute, ""},
		{"he does not", []pane{asks, {after: time.Minute, screen: "$ "}}, time.Minute,
			"the supervisor ended before it was ready. Open the hub again, answer what it asks, and trust the folder of the hub"},
		{"he is away", []pane{asks}, askWait, late},
		{"a login before its box", []pane{{runs: claude, screen: "Pick a theme\n"}, {after: 3 * time.Minute, runs: claude, screen: box, column: 2}}, 3 * time.Minute, ""},
		{"a menu nobody answers", []pane{{runs: claude, screen: "Pick a theme\n", column: 2}}, readyWait + askWait, late},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, w := play(tt.steps...)
				began := time.Now()
				err := w.ready(t.Context(), start())
				if tt.want == "" {
					require.NoError(t, err)
				} else {
					require.EqualError(t, err, tt.want)
				}
				assert.Equal(t, tt.took, time.Since(began))
				assert.Len(t, m.SelectSessionCalls(), 1)
				require.Len(t, m.OpenHUDCalls(), 1)
				assert.Equal(t, askNote, m.OpenHUDCalls()[0].H.Detail)
				assert.Len(t, m.CloseHUDCalls(), 1)
			})
		})
	}
}

func TestSite_ReadyLeavesTheUserWhereHeIsWhenNobodyOpenedTheHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, w := play(pane{runs: []string{"claude2"}, screen: "Loading\n"})
		s := start()
		s.awaited = false
		began := time.Now()
		require.EqualError(t, w.ready(t.Context(), s),
			"the supervisor was not ready within 30 seconds. Look at what it asks in the session agterm-hub, then open the hub again")
		assert.Equal(t, readyWait, time.Since(began))
		assert.Empty(t, m.SelectSessionCalls())
		assert.Empty(t, m.OpenHUDCalls())
	})
}

func TestSite_ReadyDoesNotWaitForAQuestionNobodySees(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, w := play(pane{runs: []string{"claude2"}, screen: trustScreen})
		m.SelectSessionFunc = func(context.Context, string, string) error { return assert.AnError }
		err := w.ready(t.Context(), start())
		require.ErrorIs(t, err, assert.AnError)
		require.ErrorContains(t, err, "the supervisor asks something in the session agterm-hub. Answer it there")
		assert.Empty(t, m.OpenHUDCalls())
	})
}

func TestSite_ReadyEndsWithWhatItCannotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, w := play(pane{runs: []string{"claude2"}, screen: box})
		m.CursorFunc = func(context.Context, string, string, string) (int, error) { return 0, assert.AnError }
		require.ErrorIs(t, w.ready(t.Context(), start()), assert.AnError)
		m.TextFunc = func(context.Context, agterm.TextRequest) (string, error) { return "", assert.AnError }
		require.ErrorIs(t, w.ready(t.Context(), start()), assert.AnError)
		m.TreeFunc = func(context.Context, string) (agterm.Tree, error) { return agterm.Tree{}, nil }
		require.ErrorIs(t, w.ready(t.Context(), start()), errClosed)
	})
}
