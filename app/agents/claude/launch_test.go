package claude

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	agentmocks "github.com/umputun/agterm-hub/app/agents/mocks"
	"github.com/umputun/agterm-hub/app/config"
)

func with(set config.Settings) *Agent {
	return New(Params{Settings: func() config.Settings { return set }, Home: "/home/user"})
}

func TestAgent_CommandStartsAndResumes(t *testing.T) {
	for _, tt := range []struct{ mode, start, resume string }{
		{"", "claude2 --fast", "claude2 --fast --resume abab-1"},
		{"own", "claude2 --fast", "claude2 --fast --resume abab-1"},
		{"plan", "claude2 --fast --permission-mode plan", "claude2 --fast --permission-mode plan --resume abab-1"},
		{"a b", "claude2 --fast --permission-mode 'a b'", "claude2 --fast --permission-mode 'a b' --resume abab-1"},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			a := with(config.Settings{PermissionMode: tt.mode})
			assert.Equal(t, tt.start, a.Command(agents.Launch{Launcher: "claude2 --fast"}))
			assert.Equal(t, tt.resume, a.Command(agents.Launch{Launcher: "claude2 --fast", ConversationID: "abab-1"}))
		})
	}
}

func TestAgent_SupervisorHasItsOwnModel(t *testing.T) {
	for _, tt := range []struct{ model, effort, want string }{
		{"", "", "claude"},
		{"", "low", "claude --effort low"},
		{"sonnet", "", "claude --model sonnet"},
		{"opus[1m]", "medium", "claude --model 'opus[1m]' --fallback-model sonnet --effort medium"},
	} {
		a := with(config.Settings{Claude: []string{"claude"}, SupervisorModel: tt.model, SupervisorEffort: tt.effort, PermissionMode: "plan"})
		got, err := a.Supervisor("claude", agents.Brief{})
		require.NoError(t, err)
		assert.Equal(t, tt.want, got.Command)
	}
}

func TestAgent_FilesOfASupervisor(t *testing.T) {
	a := with(config.Settings{Claude: []string{"claude"}})
	got, err := a.Supervisor("claude", agents.Brief{Rules: "the rules", Chats: "the chats"})
	require.NoError(t, err)
	settings := got.Files[".claude/settings.json"]
	assert.JSONEq(t, `{"env":{"AGTERM_STATUS_WRAPPER":"/usr/bin/true"},"permissions":{"allow":["Read","Grep","Glob"]}}`, settings)
	assert.Equal(t, map[string]string{"CLAUDE.md": "the rules", ".claude/agents/chat.md": chatHead + "the chats", ".claude/settings.json": settings}, got.Files)
}

func TestAgent_Readiness(t *testing.T) {
	a := with(config.Settings{})
	const box = "────\n❯ \n────\n"
	for _, tt := range []struct {
		name, screen string
		column       int
		want         agents.Readiness
	}{
		{"nothing yet", "", 2, agents.Starting},
		{"an input box", box, 2, agents.Ready},
		{"a text in its box", box, 5, agents.Starting},
		{"a menu", " Pick one:\n ❯ 1. Yes\n   2. No\n", 2, agents.Starting},
		{"a hint in its box", "❯ Try something\n", 2, agents.Ready},
		{"a menu under an input box", "❯ hi\n ❯ 1. Yes\n", 2, agents.Starting},
		{"the question about the folder", "❯ 1. Yes, I trust this folder\n  2. No, exit\n", 2, agents.AsksTrust},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := a.Readiness(t.Context(), &agentmocks.TerminalMock{TextFunc: func(context.Context) (string, error) { return tt.screen, nil },
				CaretFunc: func(context.Context) (int, error) { return tt.column, nil }})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
	_, err := a.Readiness(t.Context(), &agentmocks.TerminalMock{TextFunc: func(context.Context) (string, error) { return "", assert.AnError }})
	require.ErrorIs(t, err, assert.AnError)
	_, err = a.Readiness(t.Context(), &agentmocks.TerminalMock{TextFunc: func(context.Context) (string, error) { return box, nil },
		CaretFunc: func(context.Context) (int, error) { return 0, assert.AnError }})
	require.ErrorIs(t, err, assert.AnError)
}

func TestAgent_AsksTrustGoesByTheTextAlone(t *testing.T) {
	a := with(config.Settings{})
	assert.True(t, a.AsksTrust(" Trust this folder?\n ❯ No, exit\n   Yes, I trust this folder\n"))
	assert.False(t, a.AsksTrust("────\n❯ \n────\n"))
	assert.False(t, a.AsksTrust(""))
}

func TestAgent_KnowsTheAccountOfAProgram(t *testing.T) {
	a := with(config.Settings{Claude: []string{"work=~/.work", "claude2 --fast = ~/.claude2", "node /opt/tools/cli.js=~/.cli"},
		SupervisorCommand: "python3 /opt/boss", PermissionMode: "plan"})
	for _, tt := range []struct {
		name         string
		args         []string
		runs         bool
		start, again string
	}{
		{"a shell", nil, false, "work", ""},
		{"an account with its arguments", []string{"/bin/sh", "/opt/claude2", "--resume", "x"}, true, "claude2 --fast", "claude2 --fast --permission-mode plan"},
		{"the program behind any of them", []string{"claude", "-c"}, true, "work", "work --permission-mode plan"},
		{"a script behind a runtime", []string{"node", "/opt/tools/cli.js", "-c"}, true, "node /opt/tools/cli.js", "node /opt/tools/cli.js --permission-mode plan"},
		{"the runtime alone", []string{"node"}, false, "work", ""},
		{"another script of it", []string{"node", "/opt/server.js"}, false, "work", ""},
		{"the supervisor", []string{"/opt/Python.app/Contents/MacOS/Python", "/opt/boss"}, true, "work", ""},
		{"another program", []string{"vim", "claude2"}, false, "work", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.runs, a.Runs(tt.args))
			start, err := a.Launcher(t.Context(), tt.args, nil)
			require.NoError(t, err)
			assert.Equal(t, tt.start, start)
			assert.Equal(t, tt.again, a.Again("", tt.args))
		})
	}
}

func TestAgent_APlainClaudeRunsWithNoCommandSet(t *testing.T) {
	a := with(config.Settings{})
	assert.True(t, a.Runs([]string{"claude", "--resume", "x"}))
	assert.False(t, a.Runs([]string{"vim"}))
	assert.False(t, a.Runs(nil))
	assert.Empty(t, a.Again("", []string{"claude"}))
}

func TestAgent_AnAccountIsKnownByItsProgramFirst(t *testing.T) {
	second := config.Settings{Claude: []string{"claude", "claude2 --add-dir /a=~/.claude2"}, SupervisorCommand: "claude2", PermissionMode: "own"}
	wrapped := config.Settings{Claude: []string{"claude", "work one=/a", "work two=/b"}, SupervisorCommand: "work boss", PermissionMode: "own"}
	for _, tt := range []struct {
		name string
		set  config.Settings
		args []string
		want string
	}{
		{"the supervisor on the second account", second, []string{"claude2", "--resume", "x"}, "claude2 --add-dir /a"},
		{"one program for two accounts", wrapped, []string{"/bin/sh", "/opt/work", "two"}, "work two"},
		{"the supervisor behind it", wrapped, []string{"work", "boss"}, "work one"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := with(tt.set)
			assert.True(t, a.Runs(tt.args))
			start, err := a.Launcher(t.Context(), tt.args, nil)
			require.NoError(t, err)
			assert.Equal(t, []string{tt.want, tt.want}, []string{start, a.Again("", tt.args)})
		})
	}
}

func TestAgent_KnowsAnAccountByTheArgumentsOfItsProcess(t *testing.T) {
	a := with(config.Settings{Claude: []string{"claude", "work --account worker", "work --account boss", "work --account boss --fast"}, PermissionMode: "own"})
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"the first", []string{"work", "--account", "worker"}, "work --account worker"},
		{"the second with more behind it", []string{"/opt/work", "--account", "boss", "--resume", "x"}, "work --account boss"},
		{"the longest one", []string{"work", "--account", "boss", "--fast", "--resume", "x"}, "work --account boss --fast"},
		{"the script of a shell", []string{"/bin/sh", "-e", "/opt/work", "--account", "boss"}, "work --account boss"},
		{"a line for a shell", []string{"zsh", "-c", "exec work --account boss"}, "work --account boss"},
		{"no arguments", []string{"work"}, "work --account worker"},
		{"the same words later on", []string{"work", "say", "--account", "boss"}, "work --account worker"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			start, err := a.Launcher(t.Context(), tt.args, nil)
			require.NoError(t, err)
			assert.Equal(t, []string{tt.want, tt.want}, []string{start, a.Again("", tt.args)})
		})
	}
	homes := with(config.Settings{Claude: []string{"work first", "work --config /home/user/a", "work --config ~/b/", "work ~"}, PermissionMode: "own"})
	for want, args := range map[string][]string{
		"work --config /home/user/a": {"zsh", "-c", "exec work --config ~/a"},
		"work --config ~/b/":         {"/bin/sh", "/opt/work", "--config", "/home/user/b/", "--resume", "x"},
		"work ~":                     {"work", "/home/user"},
	} {
		start, err := homes.Launcher(t.Context(), args, nil)
		require.NoError(t, err)
		assert.Equal(t, []string{want, want}, []string{start, homes.Again("", args)})
	}
	bare := with(config.Settings{Claude: []string{"work one", "work"}, PermissionMode: "own"})
	assert.Equal(t, "work", bare.Again("", []string{"work", "--resume", "x"}))
	assert.Equal(t, "work one", bare.Again("", []string{"claude", "--resume", "x"}))
	variable := with(config.Settings{Claude: []string{`work --config="$HOME/c"`, "work ${HOME}", "work $HOME_DIR", "work"}, PermissionMode: "own"})
	for want, arg := range map[string]string{
		`work --config="$HOME/c"`: "--config=/home/user/c", "work ${HOME}": "/home/user", "work": "/home/user_DIR",
	} {
		assert.Equal(t, want, variable.Again("", []string{"work", arg, "--resume", "x"}))
	}
}

func TestAgent_StartsTheAccountOfThePaneAgain(t *testing.T) {
	home := t.TempDir()
	first, second := logOf(t, filepath.Join(home, ".claude"), "first", said), logOf(t, filepath.Join(home, ".claude2"), "second", said)
	logs := map[string]string{"first": first, "second": second, "gone": filepath.Join(filepath.Dir(second), "gone.jsonl")}
	const env = "CLAUDE_CONFIG_DIR=~/.claude2 claude"
	unnamed, named := []string{"claude", env}, []string{"claude", env + "=~/.claude2"}
	for _, tt := range []struct {
		name     string
		accounts []string
		pane     string
		args     []string
		want     string
	}{
		{"the first of two with no folder", unnamed, "P-first", []string{"claude"}, "claude"},
		{"the second of them", unnamed, "P-second", []string{"claude"}, "claude"},
		{"the first with its folder", named, "P-first", []string{"claude", "--resume", "first"}, "claude"},
		{"the second with its folder", named, "P-second", []string{"claude", "--resume", "second"}, env},
		{"a log that is gone", named, "P-gone", []string{"claude"}, "claude"},
		{"a pane nobody knows", named, "P-other", []string{"claude"}, "claude"},
		{"the program behind a wrapper", []string{"claude", "work=~/.claude2"}, "P-second", []string{"/usr/local/bin/claude"}, "work"},
		{"another account after it", []string{"claude", "claude2=~/.claude2"}, "P-first", []string{"claude2"}, "claude2"},
		{"another program", named, "P-second", []string{"htop"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			set := config.Settings{Claude: tt.accounts, PermissionMode: "plan"}
			a := told(t, Params{Settings: func() config.Settings { return set }, Home: home}, logs, "")
			if tt.want != "" {
				tt.want += " --permission-mode plan"
			}
			assert.Equal(t, tt.want, a.Again(tt.pane, tt.args))
		})
	}
}

func TestAgent_NewWorkLeavesAnAccountAtItsLimit(t *testing.T) {
	a := with(config.Settings{Claude: []string{"claude", "claude2", "claude3", "fast"}})
	for _, tt := range []struct {
		name, own string
		used      map[string]float64
		want      string
	}{
		{"room", "claude", map[string]float64{"claude": 94.9, "claude2": 1, "claude3": 1}, "claude"},
		{"full", "claude", map[string]float64{"claude": 95, "claude2": 94.9, "claude3": 1}, "claude2"},
		{"the second is full too", "claude", map[string]float64{"claude": 95, "claude2": 95, "claude3": 1}, "claude3"},
		{"a later one is full", "claude3", map[string]float64{"claude": 1, "claude2": 1, "claude3": 95}, "claude"},
		{"all are full", "claude2", map[string]float64{"claude": 95, "claude2": 95, "claude3": 95}, "claude2"},
		{"no number of its own", "claude", map[string]float64{"claude2": 1, "claude3": 1}, "claude"},
		{"no number of another", "claude", map[string]float64{"claude": 95, "claude3": 1}, "claude3"},
		{"no number of any other", "claude", map[string]float64{"claude": 95}, "claude"},
		{"one without an account of the limits", "fast", map[string]float64{"claude": 95, "claude2": 1}, "fast"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := agents.Limits{Used: tt.used, Full: 95}
			got, err := a.Launcher(t.Context(), []string{tt.own}, func(context.Context) (agents.Limits, error) { return l, nil })
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			if tt.want != tt.own {
				assert.Equal(t, tt.want, a.Instead(l)[tt.own])
			}
		})
	}
	got, err := a.Launcher(t.Context(), []string{"claude2"}, func(context.Context) (agents.Limits, error) { return agents.Limits{}, assert.AnError })
	require.NoError(t, err)
	assert.Equal(t, "claude2", got, "limits that cannot be read change nothing")
	_, err = with(config.Settings{}).Launcher(t.Context(), nil, nil)
	require.EqualError(t, err, "no command for Claude Code is set. Name the one that starts it in the settings of the hub, such as claude")
}

func TestAgent_CommandOfTheSupervisor(t *testing.T) {
	for _, tt := range []struct{ had, command, want string }{
		{"claude2", "", "claude2"},
		{"gone", "", "claude"},
		{"claude2", "boss --fast", "boss --fast"},
	} {
		got, err := with(config.Settings{Claude: []string{"claude", "claude2=~/.claude2"}, SupervisorCommand: tt.command}).Supervisor(tt.had, agents.Brief{})
		require.NoError(t, err)
		assert.Equal(t, tt.want, got.Command)
	}
}

func TestQuoted(t *testing.T) {
	for text, want := range map[string]string{"plan": "plan", "claude-opus-5-6[1m]": "'claude-opus-5-6[1m]'", "a'b; c": `'a'\''b; c'`, "": "''"} {
		assert.Equal(t, want, quoted(text))
	}
}
