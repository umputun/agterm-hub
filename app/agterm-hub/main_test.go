package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/ctl/mocks"
	"github.com/umputun/agterm-hub/app/hub"
	"github.com/umputun/agterm-hub/app/setup"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	asProgram   = "AGTERM_HUB_TEST_PROGRAM"
	releaseFile = "release" // beside a copy of the binary, what it says of itself
)

// TestMain lets the binary of the tests stand for the program, so that a test can start it as a process of its own.
func TestMain(m *testing.M) {
	if os.Getenv(asProgram) != "" {
		if file, err := filepath.EvalSymlinks(os.Args[0]); err == nil {
			if release, err := os.ReadFile(filepath.Join(filepath.Dir(file), releaseFile)); err == nil { //nolint:gosec // beside the binary of the tests
				revision = string(release)
			}
		}
		main()
	}
	os.Exit(m.Run())
}

// clean gives an environment with folders of its own and nothing of the session the tests run in.
func clean(t *testing.T) (state string) {
	t.Helper()
	for _, one := range os.Environ() {
		name, _, _ := strings.Cut(one, "=")
		if strings.HasPrefix(name, "AGT_") || strings.HasPrefix(name, "AGTERM_") || strings.HasPrefix(name, "CLAUDE") {
			t.Setenv(name, "")
			require.NoError(t, os.Unsetenv(name))
		}
	}
	// the folder of a test can be too long for the path of a socket
	root, err := os.MkdirTemp("", "main")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("HOME", filepath.Join(root, "home"))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "home"), 0o700))
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("AGTERM_HUB_CONFIG", filepath.Join(root, "config"))
	t.Setenv("AGTERM_HUB_STATE", filepath.Join(root, "state"))
	t.Setenv(asProgram, "1")
	return filepath.Join(root, "state")
}

func do(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, failed bytes.Buffer
	code = run(t.Context(), args, strings.NewReader(stdin), &out, &failed)
	return code, out.String(), failed.String()
}

func TestRun_WithoutAServer(t *testing.T) {
	state := clean(t)
	tests := []struct {
		name        string
		args        []string
		code        int
		out, failed string
	}{
		{"version", []string{"--version"}, 0, "agterm-hub unknown\n", ""},
		{"nothing", nil, 1, "", "agterm-hub: a command is missing, see --help\n"},
		{"unknown", []string{"stagee"}, 1, "", "agterm-hub: there is no command stagee, see --help\n"},
		{"report", []string{"stage", "planning", "-x"}, 1, "", "agterm-hub: the hub does not run, so this is not recorded. Its key in agterm starts it\n"},
		{"add of a script", []string{"add", "Fix it"}, 0, "", ""},
		{"add with a flag it does not have", []string{"add", "--form", "x", "Fix it"}, 1, "", "agterm-hub: unknown flag `form'\n"},
		{"add without quotes", []string{"add", "Fix", "it"}, 1, "", "agterm-hub: the title is one word for a shell, so put it in quotes\n"},
		{"asks of a script", []string{"asks"}, 0, "", ""},
		{"lookup", []string{"tasks"}, 1, "", "agterm-hub: This window has no agterm-hub\n"},
		{"lookup with a flag", []string{"tasks", "--help"}, 1, "", "agterm-hub: Usage: tasks [WORDS]\n"},
		{"approval of nothing", []string{"approval", "R1"}, 1, "", "agterm-hub: This review was not approved in the hub\n"},
		{"restore of nothing", []string{"restore"}, 0, "", ""},
		{"stop of nothing", []string{"stop"}, 0, "", ""},
		{"open outside agterm", []string{"open"}, 1, "", "agterm-hub: run it in agterm, or press its key there\n"},
		{"judge without a link", []string{"judge"}, 1, "", "agterm-hub: the required argument `LINK` was not provided\n"},
		{"judge of something else", []string{"judge", "owner/app#5"}, 1, "", "agterm-hub: That is no link of a PR, an issue or a discussion\n"},
		{"messages without a program", []string{"messages"}, 1, "", "agterm-hub: no program is set. Name one, or put it into the setting messages-command\n"},
		{"hook", []string{"hook", "stop"}, 0, "", ""},
		{"control", []string{"ctl", "tasks"}, 2, "", "agterm-hub: the hub does not run. Its key in agterm starts it\n"},
		{"control of no task", []string{"ctl", "stop", "all"}, 1, "", "agterm-hub: all is no number of a task\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, failed := do(t, "{}", tt.args...)
			assert.Equal(t, []any{tt.code, tt.out, tt.failed}, []any{code, out, failed})
		})
	}
	code, out, _ := do(t, "", "--help")
	assert.Zero(t, code)
	assert.Contains(t, out, "setup")
	assert.Contains(t, out, "tasks [WORDS]")
	code, out, _ = do(t, "", "add", "--help")
	assert.Zero(t, code)
	assert.Contains(t, out, "--handoff")
	for _, args := range [][]string{{"ctl", "--help"}, {"ctl", "snooze", "--help"}} {
		code, out, _ = do(t, "", args...)
		assert.Zero(t, code)
		assert.Contains(t, out, "snooze")
	}
	assert.NoFileExists(t, filepath.Join(state, hub.Record))
}

func TestRun_NoCommandOfTheHubWaitsForAPermission(t *testing.T) {
	clean(t)
	for name, value := range map[string]string{"AGTERM_WINDOW_ID": "W1", "AGTERM_SESSION_ID": "S1", "AGTERM_PANE_ID": "P1", "CLAUDE_CODE_ENTRYPOINT": "cli"} {
		t.Setenv(name, value)
	}
	at, err := placeFrom("claude", os.Getenv)
	require.NoError(t, err)
	for _, line := range []string{"stage planning x", "look", "start 1 1 app x y", "tasks lexer", "task 7", "approval R1", "add x", "stop", "setup --yes", "ctl tasks", "ctl stop 7",
		"--caller claude stage planning x", "--caller claude stop", "--caller claude ctl stop 7", "--caller robot stage planning x", "--caller claude --caller claude look"} {
		payload, err := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "session_id": "C1", "tool_name": "Bash",
			"tool_input": map[string]string{"command": at.program + " " + line}})
		require.NoError(t, err)
		code, out, failed := do(t, string(payload), "hook", "tool")
		assert.Zero(t, code, failed)
		asks := slices.Contains([]string{"stop", "setup --yes", "--caller claude stop", "--caller robot stage planning x", "--caller claude --caller claude look"}, line) ||
			strings.Contains(line, "ctl ")
		assert.Equal(t, !asks, strings.Contains(out, `"permissionDecision":"allow"`), line)
	}
}

func TestPlace_NamesTheListsThereAreNot(t *testing.T) {
	clean(t)
	t.Setenv("PATH", t.TempDir())
	at, err := placeFrom("claude", os.Getenv)
	require.NoError(t, err)
	res, err := at.lists(t.Context())
	require.NoError(t, err)
	assert.Empty(t, res)
	require.NoError(t, os.MkdirAll(at.config, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(at.config, "config"), []byte("github-repos = owner/app\n"), 0o600))
	res, err = at.lists(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []setup.Check{{Name: "List of github.com", State: setup.Warn, Found: "The gh command is not installed",
		Changes: []setup.Change{{Kind: setup.Manual, About: "The page has no tab for it without that."}}}}, res)
}

func TestRun_ExportsWhatIsBuiltIn(t *testing.T) {
	state := clean(t)
	own := filepath.Join(filepath.Dir(state), "config")
	code, _, failed := do(t, "", "export", own)
	assert.Equal(t, 1, code)
	assert.Contains(t, failed, "the folder of your settings")
	assert.NoDirExists(t, own)
	require.NoError(t, os.Mkdir(own, 0o700))
	link := own + "-link"
	require.NoError(t, os.Symlink(own, link))
	code, _, _ = do(t, "", "export", link)
	assert.Equal(t, 1, code)

	to := filepath.Join(filepath.Dir(state), "built-in")
	code, out, _ := do(t, "", "export", to)
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "files written into "+to)
	assert.FileExists(t, filepath.Join(to, "config"))
	assert.FileExists(t, filepath.Join(to, "texts", "report.md"))
}

func TestRun_SetupNamesWhatItCannotDoItself(t *testing.T) {
	clean(t)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("AGT_SOCKET", agtermtest.Start(t).Socket())
	code, out, failed := do(t, "n\n", "setup")
	require.Zero(t, code, failed)
	assert.Contains(t, out, "still missing: Claude Code: not found\n    Install Claude Code")
	assert.NotContains(t, out, "still missing: agterm:")
	assert.Contains(t, out, "There is nothing to change.")
}

func TestRun_TheKeyStartsAServerThatOutlivesIt(t *testing.T) {
	state := clean(t)
	app := agtermtest.Start(t, func(a *agtermtest.App) {
		a.OnCommand = func(c agtermtest.Command) {
			if c.Cmd == "session.restart" {
				a.ChangeSession(c.Session, func(s *agtermtest.Session) {
					s.Left.Foreground, s.Left.Shell, s.Left.Lead = []string{"claude"}, "", "leader"
					s.Left.Screen, s.Left.Cursor = "────────────\n❯ \n────────────\n", 2
				})
			}
		}
	})
	session := app.AddSession(agtermtest.Session{Name: "app", Cwd: os.Getenv("HOME"), Selected: true})
	node, _ := app.Session(session)
	t.Setenv("AGT_SOCKET", app.Socket())
	t.Setenv("AGT_WINDOW_ID", app.Window())
	t.Setenv("AGT_SESSION_ID", session)
	t.Setenv("AGTERM_PANE_ID", node.Left.ID)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "C1")
	t.Cleanup(func() { _ = hub.Stop(context.WithoutCancel(t.Context()), state) })
	said := func() string {
		data, _ := os.ReadFile(filepath.Join(state, "server.log"))
		return string(data)
	}

	code, _, failed := do(t, "", "open")
	require.Zero(t, code, failed+said())
	require.Eventually(t, func() bool { return len(app.Requests("session.overlay.open")) == 1 }, 10*time.Second, 10*time.Millisecond, said)
	code, out, failed := do(t, "", "add", "Fix the lexer")
	require.Zero(t, code, failed)
	assert.Contains(t, out, "task 1\n")
	code, out, _ = do(t, "", "task", "1")
	assert.Zero(t, code)
	assert.Contains(t, out, "Fix the lexer")

	code, _, failed = do(t, "", "restart")
	require.Zero(t, code, failed+said())
	require.Eventually(t, func() bool { return len(app.Requests("session.overlay.open")) == 2 }, 10*time.Second, 10*time.Millisecond, said)
	code, _, failed = do(t, "", "stop")
	require.Zero(t, code, failed+said())
	info, err := os.Stat(filepath.Join(state, "server.log"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

// release uses the folders of a cask, where the hub finds the link when Linux gives only the file.
func release(t *testing.T, link, version string) {
	t.Helper()
	folder := filepath.Join(filepath.Dir(filepath.Dir(link)), "Caskroom", "agterm-hub", version)
	require.NoError(t, os.MkdirAll(folder, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o700))
	self, err := os.Executable()
	require.NoError(t, err)
	data, err := os.ReadFile(self)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "agterm-hub"), data, 0o700)) //nolint:gosec // a program
	require.NoError(t, os.WriteFile(filepath.Join(folder, releaseFile), []byte("v"+version+"-abc1234-20260102T150405"), 0o600))
	_ = os.Remove(link)
	require.NoError(t, os.Symlink(filepath.Join(folder, "agterm-hub"), link))
}

func TestServer_GoesOnAsANewerReleaseInTheSameProcess(t *testing.T) {
	state := clean(t)
	own := filepath.Join(filepath.Dir(state), "config")
	require.NoError(t, os.MkdirAll(own, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(own, "config"), []byte("look-for-updates = false\n"), 0o600))
	app := agtermtest.Start(t)
	t.Setenv("AGTERM_SOCKET", app.Socket())
	link := filepath.Join(filepath.Dir(state), "bin", "agterm-hub")
	release(t, link, "1.2.0")
	server := exec.CommandContext(t.Context(), link, "server") //nolint:gosec // a copy of the binary of the tests
	var said bytes.Buffer
	server.Stdout, server.Stderr = &said, &said
	require.NoError(t, server.Start())
	serves := func(version string) func() bool {
		return func() bool {
			got, err := ctl.Run(t.Context(), hub.Socket(state), ctl.Request{Name: "version"})
			return err == nil && strings.HasPrefix(got, "v"+version+"-")
		}
	}
	require.Eventually(t, serves("1.2.0"), 10*time.Second, 10*time.Millisecond)

	release(t, link, "1.3.0")
	require.Eventually(t, func() bool {
		assert.True(t, hub.Held(state), "a report waits only for a server that has the folder")
		return serves("1.3.0")()
	}, 30*time.Second, time.Millisecond)
	require.NoError(t, hub.Stop(t.Context(), state))
	require.NoError(t, server.Wait(), "it is the process that was started")
	assert.Contains(t, said.String(), "goes on as the new version")
}

func TestPlaceFrom_TakesTheSessionFromAgterm(t *testing.T) {
	env := map[string]string{"AGTERM_WINDOW_ID": "W1", "AGTERM_SESSION_ID": "S1", "AGTERM_PANE_ID": "P1", "AGTERM_PANE": "left", "AGTERM_SOCKET": "/a",
		"CLAUDE_CODE_SESSION_ID": "C1", "CLAUDE_CODE_ENTRYPOINT": "cli", "AGTERM_HUB_STATE": "/state"}
	p, err := placeFrom("claude", func(name string) string { return env[name] })
	require.NoError(t, err)
	assert.Equal(t, store.Caller{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1"}, p.caller)
	assert.Equal(t, []string{"left", "cli", "/a", "/state"}, []string{p.slot, p.entrypoint, p.socket, p.state})
	assert.True(t, strings.HasSuffix(p.config, "/.config/agterm-hub"), p.config)

	env = map[string]string{"AGT_WINDOW_ID": "W2", "AGT_SESSION_ID": "S2", "AGT_SOCKET": "/b", "AGTERM_WINDOW_ID": "W1"}
	p, err = placeFrom("claude", func(name string) string { return env[name] })
	require.NoError(t, err)
	assert.Equal(t, store.Caller{Window: "W2", Session: "S2"}, p.caller)
	assert.Equal(t, "/b", p.socket)
}

func TestLoginPath_AsksTheShellOfTheUser(t *testing.T) {
	clean(t)
	profile := filepath.Join(os.Getenv("HOME"), ".profile")
	require.NoError(t, os.WriteFile(profile, []byte("echo hello\nexport PATH=/mine:$PATH\n"), 0o600)) //nolint:gosec // a folder of the test
	assert.True(t, strings.HasPrefix(loginPath(t.Context(), "/bin/sh"), "/mine:"))
	assert.Empty(t, loginPath(t.Context(), "/usr/bin/false"))
	assert.Equal(t, "/a:/b:/c", joined("/a:/b", "/b::/c:/a"))
	assert.Equal(t, "/c", joined("", "/c"))
	assert.Equal(t, []string{"HOME=/h", "AGTERM_HUB_STATE=/s"},
		ofNoSession([]string{"HOME=/h", "AGTERM_SOCKET=/a", "AGT_WINDOW_ID=W", "AGTERM_HUB_STATE=/s", "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=C"}))
}

func TestRun_AReportWaitsForTheNextServer(t *testing.T) {
	state := clean(t)
	require.NoError(t, os.MkdirAll(state, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(state, hub.Record), nil, 0o600))
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	time.AfterFunc(2*awayStep, func() {
		l, err := ctl.Listen(ctx, hub.Socket(state))
		if err != nil {
			served <- err
			return
		}
		served <- ctl.Serve(ctx, l, says{})
	})
	code, out, failed := do(t, "", "stage", "planning", "x")
	assert.Equal(t, []any{0, "stage heard\n", ""}, []any{code, out, failed})
	cancel()
	require.NoError(t, <-served)
}

func TestRun_ControlTellsAScriptHowItWent(t *testing.T) {
	state := clean(t)
	require.NoError(t, os.MkdirAll(state, 0o700))
	tests := []struct {
		name        string
		said        string
		err         error
		code        int
		out, failed string
	}{
		{"done", `{"tasks":[{"task":1}]}`, nil, 0, `{"tasks":[{"task":1}]}` + "\n", ""},
		{"one refused", `{"tasks":[{"task":1},{"task":2,"error":"It is hidden"}]}`, nil, 1,
			`{"tasks":[{"task":1},{"task":2,"error":"It is hidden"}]}` + "\n", "agterm-hub: task 2: It is hidden\n"},
		{"refused", "", store.RefusedError("There is no task 1"), 1, "", "agterm-hub: There is no task 1\n"},
		{"failed", "", errors.New("broken"), 1, "", "agterm-hub: broken\n"},
		{"starting", "", ctl.ErrStarting, 2, "", "agterm-hub: agterm-hub is still starting. Try again in a moment\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			l, err := ctl.Listen(ctx, hub.Socket(state))
			require.NoError(t, err)
			served := make(chan error, 1)
			go func() {
				served <- ctl.Serve(ctx, l, heard(func(ctl.Request) (string, error) { return tt.said, tt.err }))
			}()
			code, out, failed := do(t, "", "ctl", "stop", "1", "2")
			assert.Equal(t, []any{tt.code, tt.out, tt.failed}, []any{code, out, failed})
			cancel()
			require.NoError(t, <-served)
		})
	}
	l, err := net.Listen("unix", hub.Socket(state))
	require.NoError(t, err)
	defer l.Close()
	go func() {
		if conn, err := l.Accept(); err == nil {
			_ = conn.Close()
		}
	}()
	code, out, failed := do(t, "", "ctl", "tasks")
	assert.Equal(t, []any{2, ""}, []any{code, out}, failed)
}

func TestRun_ANewTaskIsForTheFolderAsItIsFromHere(t *testing.T) {
	state := clean(t)
	require.NoError(t, os.MkdirAll(state, 0o700))
	here := t.TempDir()
	t.Chdir(here)
	ctx, cancel := context.WithCancel(t.Context())
	l, err := ctl.Listen(ctx, hub.Socket(state))
	require.NoError(t, err)
	served := make(chan error, 1)
	go func() {
		served <- ctl.Serve(ctx, l, heard(func(r ctl.Request) (string, error) { return strings.Join(r.Args, " "), nil }))
	}()
	code, out, failed := do(t, "", "ctl", "new", "--project", "sub/../app", "--title", "fix it", "--help")
	assert.Equal(t, []any{0, "--project=" + filepath.Join(here, "app") + " --title=fix it --help\n", ""}, []any{code, strings.TrimPrefix(out, "new "), failed})
	cancel()
	require.NoError(t, <-served)
}

func heard(say func(r ctl.Request) (string, error)) ctl.Handler {
	return &mocks.HandlerMock{CommandFunc: func(_ context.Context, r ctl.Request) (string, error) { return say(r) }}
}

type says struct{}

func (says) Serve(context.Context, net.Conn, json.RawMessage) {}

func (says) Command(_ context.Context, r ctl.Request) (string, error) { return r.Name + " heard", nil }

func TestCallerIn(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		caller string
		rest   []string
		failed bool
	}{
		{"nothing", nil, "claude", nil, false},
		{"instructions from before the flag", []string{"finish", "done"}, "claude", []string{"finish", "done"}, false},
		{"its name", []string{"--caller", "robot", "finish", "done"}, "robot", []string{"finish", "done"}, false},
		{"only in front", []string{"finish", "--caller", "robot"}, "claude", []string{"finish", "--caller", "robot"}, false},
		{"no name", []string{"--caller"}, "", nil, true},
		{"an empty name", []string{"--caller", "", "finish"}, "", nil, true},
		{"a flag for a name", []string{"--caller", "--yes"}, "", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caller, rest, err := callerIn(tt.args)
			assert.Equal(t, tt.failed, err != nil)
			assert.Equal(t, tt.caller, caller)
			assert.Equal(t, tt.rest, rest)
		})
	}
}

func TestRun_ACallerThatThisVersionDoesNotKnow(t *testing.T) {
	clean(t)
	code, out, failed := do(t, "", "--caller", "robot", "stage", "planning", "x")
	assert.Equal(t, 1, code)
	assert.Empty(t, out)
	assert.Contains(t, failed, `no such agent: "robot"`)
}
