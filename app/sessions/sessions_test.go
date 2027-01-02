package sessions

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	agentmocks "github.com/umputun/agterm-hub/app/agents/mocks"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/sessions/mocks"
	"github.com/umputun/agterm-hub/app/store"
)

const box = "────────────\n❯ \n────────────\n"

// rig is a Sessions at a stand-in of agterm, whose panes play the programs that are started in them.
type rig struct {
	*Sessions

	app    *agtermtest.App
	set    *config.Settings
	status string // what the hooks know of the supervisor
	rules  string
	talks  map[string]talk
	code   string                 // folder with the projects
	limits func() (string, error) // what the command of the limits prints
	onRun  func(id, pane, command string)
	bare   bool // nothing was set up yet
}

func newRig(t *testing.T) *rig {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	r := &rig{rules: "the rules", code: filepath.Join(root, "code"),
		set: &config.Settings{Claude: []string{"claude"}, Codex: "codex", Agy: "agy", WorkerAgent: "claude", SupervisorAgent: "claude", NewProjects: "hub", PanelSize: 95}}
	r.app = agtermtest.Start(t, func(a *agtermtest.App) { a.Settle = 1; a.OnCommand = r.play })
	settings := func() config.Settings { return *r.set }
	home := filepath.Join(root, "home")
	coder := anAgent(settings)
	coder.StatusFunc = func(string) string { return r.status }
	coder.LaunchersFunc = func(conversation string) []string { return r.talks[conversation].launchers }
	coder.FolderFunc = func(conversation string) (string, error) { return r.talks[conversation].folder, nil }
	r.Sessions = New(Params{
		Agents:   agents.NewRegistry(coder),
		Agterm:   func(socket string) Agterm { return agterm.New(socket) },
		Settings: settings,
		Words:    &mocks.WordsMock{BriefFunc: func(agents.Agent) agents.Brief { return agents.Brief{Rules: r.rules, Chats: "the chats"} }},
		Folder:   filepath.Join(root, "state"), Home: home,
		Ready: func(context.Context) bool { return !r.bare },
		Run: func(context.Context, string) ([]byte, error) {
			out, err := r.limits()
			return []byte(out), err
		}})
	return r
}

const (
	trusts       = "Trust this folder?"
	errNoCommand = store.RefusedError("no command for the agent is set")
)

type talk struct {
	launchers []string
	folder    string
}

func anAgent(set func() config.Settings) *agentmocks.AgentMock {
	find := func(args []string) (config.Account, bool, error) {
		accounts := set().Accounts("")
		if len(accounts) == 0 {
			return config.Account{}, false, errNoCommand
		}
		if i := slices.IndexFunc(accounts, func(a config.Account) bool { return config.NameOf(a.Line) == config.Program(args) }); i >= 0 {
			return accounts[i], true, nil
		}
		return accounts[0], false, nil
	}
	instead := func(l agents.Limits) map[string]string {
		res := map[string]string{}
		for _, own := range set().Accounts("") {
			for _, other := range set().Accounts("") {
				if l.Used[own.Name] >= l.Full && l.Used[other.Name] < l.Full {
					res[own.Name] = other.Name
				}
			}
		}
		return res
	}
	return &agentmocks.AgentMock{
		NameFunc: func() string { return "claude" },
		RunsFunc: func(args []string) bool {
			_, ok, _ := find(args)
			return ok || config.Program(args) != "" && config.Program(args) == config.NameOf(set().SupervisorCommand)
		},
		LauncherFunc: func(ctx context.Context, args []string, limits func(context.Context) (agents.Limits, error)) (string, error) {
			own, _, err := find(args)
			if err != nil || limits == nil {
				return own.Line, err
			}
			if l, err := limits(ctx); err == nil && instead(l)[own.Name] != "" {
				return instead(l)[own.Name], nil
			}
			return own.Line, nil
		},
		InsteadFunc: instead,
		AgainFunc: func(_ string, args []string) string {
			if own, ok, _ := find(args); ok {
				return own.Line + " --again"
			}
			return ""
		},
		CommandFunc: func(l agents.Launch) string {
			if l.ConversationID == "" {
				return l.Launcher
			}
			return l.Launcher + " --resume " + l.ConversationID
		},
		SupervisorFunc: func(had string, b agents.Brief) (agents.Supervisor, error) {
			own, _, err := find(config.Command(had))
			if err != nil {
				return agents.Supervisor{}, err
			}
			line := cmp.Or(set().SupervisorCommand, own.Line) + " --supervise" + set().SupervisorModel
			return agents.Supervisor{Command: line, Files: map[string]string{"RULES.md": b.Rules, "agents/chat.md": b.Chats}}, nil
		},
		AsksTrustFunc: func(text string) bool { return strings.Contains(text, trusts) },
		ReadinessFunc: readiness,
	}
}

func readiness(ctx context.Context, t agents.Terminal) (agents.Readiness, error) {
	text, err := t.Text(ctx)
	switch {
	case err != nil:
		return agents.Starting, err //nolint:wrapcheck // as the terminal says it
	case strings.Contains(text, trusts):
		return agents.AsksTrust, nil
	case !strings.Contains(text, strings.TrimSpace(box)):
		return agents.Starting, nil
	}
	if column, err := t.Caret(ctx); err != nil || column != 2 {
		return agents.Starting, err //nolint:wrapcheck // as the terminal says it
	}
	return agents.Ready, nil
}

func fixed(commands ...string) func() config.Settings {
	return func() config.Settings { return config.Settings{Claude: commands} }
}

func (r *rig) play(c agtermtest.Command) {
	if c.Cmd != "session.restart" {
		return
	}
	pane, _ := c.Args["pane"].(string)
	command, _ := c.Args["command"].(string)
	r.app.ChangeSession(c.Session, func(s *agtermtest.Session) {
		if pane == agterm.Left {
			s.Left.Screen, s.Left.Cursor = box, 2
		}
	})
	if r.onRun != nil {
		r.onRun(c.Session, pane, command)
	}
}

func (r *rig) at() Place { return Place{Window: r.app.Window(), Socket: r.app.Socket()} }

// repo makes a checkout beside the other projects.
func (r *rig) repo(t *testing.T, name string) string {
	t.Helper()
	at := filepath.Join(r.code, name)
	file(t, filepath.Join(at, ".git", "HEAD"), "ref: refs/heads/master\n")
	return at
}

func file(t *testing.T, path, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
}

// node is a session as the tree has it.
func (r *rig) node(t *testing.T, id string) agterm.Session {
	t.Helper()
	node, ok, err := r.Sessions.at(r.at()).find(t.Context(), id)
	require.NoError(t, err)
	require.True(t, ok)
	return node
}

// did are the commands that changed something, in order.
func (r *rig) did() []string {
	res := []string{}
	for _, q := range r.app.Requests() {
		if q.Cmd != "tree" && q.Cmd != "session.text" && q.Cmd != "surface.cursor" {
			res = append(res, q.Cmd)
		}
	}
	return res
}

// still is an agterm in which nothing happens, for what waits in vain.
func still(node agterm.Session) (*mocks.AgtermMock, site) {
	m := &mocks.AgtermMock{
		TreeFunc: func(context.Context, string) (agterm.Tree, error) {
			return agterm.Tree{Workspaces: []agterm.Workspace{{Sessions: []agterm.Session{node}}}}, nil
		},
		TextFunc:          func(context.Context, agterm.TextRequest) (string, error) { return "", nil },
		CursorFunc:        func(context.Context, string, string, string) (int, error) { return 0, nil },
		SelectSessionFunc: func(context.Context, string, string) error { return nil },
		CloseSessionFunc:  func(context.Context, string, string) error { return nil },
		SplitFunc:         func(context.Context, string, string) error { return nil },
		OpenHUDFunc:       func(context.Context, agterm.HUD) error { return nil },
		CloseHUDFunc:      func(context.Context, string, string) error { return nil },
	}
	return m, site{Agterm: m, window: "W"}
}

func TestSite_AttachedGivesUpAfterTenSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, w := still(agterm.Session{ID: "S", Surfaces: []agterm.Surface{{Kind: agterm.Left, PaneID: "P"}}})
		began := time.Now()
		require.EqualError(t, w.attached(t.Context(), "S"), "the terminal of the session did not attach. The hub needs Live sessions in agterm, and `agterm-hub doctor` says whether they are on")
		assert.Equal(t, paneWait, time.Since(began))
		assert.LessOrEqual(t, len(m.TreeCalls()), 51)
	})
}

func TestSite_WaitEndsWithItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, w := still(agterm.Session{ID: "S"})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		began := time.Now()
		require.ErrorIs(t, w.attached(ctx, "S"), context.DeadlineExceeded)
		assert.Equal(t, time.Second, time.Since(began))
	})
}

func TestGate_WaitEndsWithItsContext(t *testing.T) {
	g := newGate()
	require.NoError(t, g.enter(t.Context()))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, g.enter(ctx), context.Canceled)
	g.leave()
	require.NoError(t, g.enter(t.Context()))
}

func TestShell_GivesWhatACommandPrints(t *testing.T) {
	out, err := shell(t.Context(), "printf one")
	require.NoError(t, err)
	assert.Equal(t, "one", string(out))
	_, err = shell(t.Context(), "echo first >&2; echo no key >&2; exit 3")
	require.EqualError(t, err, "exit status 3, no key")
	_, err = shell(t.Context(), "exit 4")
	require.EqualError(t, err, "run it: exit status 4")
}
