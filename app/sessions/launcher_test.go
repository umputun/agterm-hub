package sessions

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/config"
)

func TestSessions_StartsTheAgentOfTheRightPaneAfresh(t *testing.T) {
	plain := config.Settings{Claude: []string{"work", "claude2"}, Codex: "codex2 --fast", Agy: "agy"}
	wrapped := config.Settings{Claude: []string{"claude"}, SupervisorCommand: "work claude", Codex: "work codex --fast", Agy: "agy"}
	script := config.Settings{Claude: []string{"claude"}, Codex: "/opt/tools/codex-session.py", Agy: "agy"}
	for _, tt := range []struct {
		name  string
		set   config.Settings
		right []string
		want  string
	}{
		{"a shell", plain, nil, ""},
		{"codex by its own name", plain, []string{"codex", "resume"}, "codex2 --fast"},
		{"codex by that of the settings", plain, []string{"codex2"}, "codex2 --fast"},
		{"agy", plain, []string{"agy"}, "agy"},
		{"one that works on tasks", plain, []string{"sh", "/opt/claude2", "x"}, "claude2 --again"},
		{"no agent", plain, []string{"htop"}, ""},
		{"codex behind the wrapper of the supervisor", wrapped, []string{"sh", "/opt/work", "codex", "resume"}, "work codex --fast"},
		{"codex in a framework of python", script, []string{"/opt/Python.app/Contents/MacOS/Python", "/opt/tools/codex-session.py", "resume", "x"}, "/opt/tools/codex-session.py"},
		{"codex in a python of a version", script, []string{"/usr/bin/python3.13", "/opt/tools/codex-session.py"}, "/opt/tools/codex-session.py"},
		{"a prompt that names codex", plain, []string{"claude2", "codex"}, "claude2 --again"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			settings := func() config.Settings { return tt.set }
			s := New(Params{Agents: agents.NewRegistry(anAgent(settings)), Home: "/home/user", Settings: settings})
			assert.Equal(t, tt.want, s.peer(agterm.Session{SplitForeground: tt.right}))
		})
	}
}

func TestSessions_TheAgentOfTheRightPaneIsToldByItsPane(t *testing.T) {
	settings := fixed("claude", "claude2")
	a := anAgent(settings)
	s := New(Params{Agents: agents.NewRegistry(a), Home: "/home/user", Settings: settings})
	right := []string{"sh", "/opt/claude2", "--resume", "x"}
	s.peer(agterm.Session{Foreground: []string{"claude"}, SplitForeground: right,
		Surfaces: []agterm.Surface{{PaneID: "P1", Kind: agterm.Left}, {PaneID: "P2", Kind: agterm.Right}}})
	require.Len(t, a.AgainCalls(), 1)
	assert.Equal(t, "P2", a.AgainCalls()[0].Pane)
	assert.Equal(t, right, a.AgainCalls()[0].Args)
}
