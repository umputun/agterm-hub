package sessions

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

func atShell(s *agtermtest.Session) { s.Left = agtermtest.Pane{} }

func (r *rig) read(t *testing.T, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(r.router(r.app.Window()), name))
	require.NoError(t, err)
	return string(text)
}

// starts is how often a show of the page started a supervisor.
func (r *rig) starts(t *testing.T, c *Center) int {
	t.Helper()
	r.app.ForgetRequests()
	c.Show(t.Context())
	require.Empty(t, r.notices())
	return len(r.app.Requests("session.restart"))
}

func TestCenter_SupervisorStartsBeforeThePageCoversIt(t *testing.T) {
	r := newRig(t)
	r.set.Claude = []string{"claude", "claude2=~/.claude2"}
	c := r.center(atShell)
	c.hub.Launcher = "claude2"
	c.Show(t.Context())
	assert.Equal(t, []string{"restart left", "overlay.open left"}, r.acts())
	assert.Equal(t, "claude2 --supervise", r.app.Requests("session.restart")[0].Args["command"])
	assert.Equal(t, "the rules", r.read(t, "RULES.md"))
	assert.Equal(t, "the chats", r.read(t, "agents/chat.md"))
	st, err := os.Stat(r.router(r.app.Window()))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), st.Mode().Perm())
}

func TestCenter_ASupervisorBehindAnInterpreterIsKnown(t *testing.T) {
	r := newRig(t)
	r.status, r.set.SupervisorCommand = "idle", "node /opt/tools/cli.js"
	c := r.center(atShell)
	assert.Equal(t, []int{1, 0}, []int{r.starts(t, c), r.starts(t, c)})
	r.rules = "new rules"
	assert.Equal(t, []int{1, 0}, []int{r.starts(t, c), r.starts(t, c)})
	assert.Equal(t, []string{pageURL}, r.pages(c))
}

func TestCenter_PageStaysClosedOverASupervisorThatIsNotReady(t *testing.T) {
	r := newRig(t)
	c := r.center(atShell)
	r.onRun = func(id, _, _ string) {
		r.app.ChangeSession(id, func(s *agtermtest.Session) {
			s.Left.Foreground, s.Left.Shell, s.Left.Screen = nil, "zsh", "zsh: command not found: claude\n"
		})
	}
	c.Show(t.Context())
	assert.Equal(t, []string{"restart left", "notify"}, r.acts())
	assert.Equal(t, []string{"there is no command claude in your shell. Install the agent, or name the command that starts it in the settings of the hub"},
		r.notices())
	r.app.ForgetRequests()
	r.set.Claude = nil
	c.Show(t.Context())
	assert.Equal(t, []string{errNoCommand.Error()}, r.notices())
}

func TestCenter_PaneWhoseShellIsStillStartingGetsItsSupervisor(t *testing.T) {
	r := newRig(t)
	client := agterm.New(r.app.Socket())
	id, err := client.NewSession(t.Context(), agterm.NewSession{Window: r.app.Window(), Cwd: "/tmp", Name: "agterm-hub"})
	require.NoError(t, err)
	r.app.ForgetRequests()
	r.Center(store.Hub{Window: r.app.Window(), Socket: r.app.Socket(), Session: id, Agent: "claude"}, pageURL, "").Show(t.Context())
	assert.Equal(t, []string{"restart left", "overlay.open left"}, r.acts())
}

func TestCenter_RunningSupervisorIsStartedAgainOnlyWithAnotherSetup(t *testing.T) {
	r := newRig(t)
	r.set.Claude = []string{"claude", "claude2=~/.claude2"}
	c := r.center(atShell)
	assert.Equal(t, 1, r.starts(t, c))
	for _, tt := range []struct {
		name, status, rules string
		runs                []string
		want                int
	}{
		{"the same rules", "idle", "the rules", nil, 0},
		{"at work", "active", "new rules", nil, 0},
		{"at a dialog", "blocked", "new rules", nil, 0},
		{"no status", "", "new rules", nil, 0},
		{"another program", "idle", "new rules", []string{"vim", "/x/claude"}, 0},
		{"new rules", "idle", "new rules", []string{"sh", "/opt/claude"}, 1},
		{"started with those", "completed", "new rules", nil, 0},
		{"moved to another account", "idle", "new rules", []string{"claude2"}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r.status, r.rules = tt.status, tt.rules
			if tt.runs != nil {
				r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Left.Foreground = tt.runs })
			}
			assert.Equal(t, tt.want, r.starts(t, c))
			assert.Equal(t, []string{pageURL}, r.pages(c))
		})
	}
	assert.Equal(t, "new rules", r.read(t, "RULES.md"))
	r.set.SupervisorModel = "opus"
	assert.Equal(t, []int{1, 0}, []int{r.starts(t, c), r.starts(t, c)})
	require.NoError(t, os.WriteFile(c.startedWith(), []byte("{"), 0o600))
	assert.Equal(t, []int{1, 0}, []int{r.starts(t, c), r.starts(t, c)})
	require.NoError(t, os.Remove(c.startedWith()))
	assert.Equal(t, []int{1, 0}, []int{r.starts(t, c), r.starts(t, c)})
	r.set.Claude = nil
	assert.Equal(t, 0, r.starts(t, c))
}

func TestCenter_AStartOfTheServerBringsTheNewRulesToo(t *testing.T) {
	// only the window where the key was pressed got them
	r := newRig(t)
	c := r.center(atShell)
	require.Equal(t, 1, r.starts(t, c))
	restore := func(rules, status string) int {
		r.rules, r.status = rules, status
		r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Overlays = nil })
		r.acts()
		before := len(r.app.Requests("session.restart"))
		c.Restore(t.Context())
		assert.Equal(t, []string{pageURL}, r.pages(c))
		return len(r.app.Requests("session.restart")) - before
	}
	assert.Equal(t, 0, restore("the rules", "idle"))
	assert.Equal(t, 0, restore("new rules", "active"))
	assert.Equal(t, 1, restore("new rules", "idle"))
	assert.Equal(t, 0, restore("new rules", "idle"))
}

func TestCenter_ARestoredPageCoversNoSupervisorThatFailed(t *testing.T) {
	r := newRig(t)
	c := r.center(atShell)
	require.Equal(t, 1, r.starts(t, c))
	r.rules, r.status = "new rules", "idle"
	file := overlay("file:///x.html", "left")
	r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{file} })
	before := len(r.app.Requests("session.restart"))
	c.Restore(t.Context())
	assert.Len(t, r.app.Requests("session.restart"), before, "it would close the file of the user")

	r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Overlays = nil })
	r.app.Fail(agtermtest.Fault{Cmd: "session.restart", Drop: true})
	c.Restore(t.Context())
	assert.Empty(t, r.pages(c))
}

func TestCenter_SupervisorOfACommandTheSettingsNoLongerHave(t *testing.T) {
	// regression: it counted as another program, so it was never replaced, and the page stayed closed over it
	for _, next := range []string{"", "boss2"} {
		r := newRig(t)
		r.status, r.set.SupervisorCommand = "idle", "boss"
		c := r.center(atShell)
		assert.Equal(t, 1, r.starts(t, c))
		r.set.SupervisorCommand = next
		r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Left.Foreground, s.Overlays = []string{"sh", "/opt/boss"}, nil })
		r.app.Fail(agtermtest.Fault{Cmd: "session.restart", Refuse: "nothing was changed"})
		c.Show(t.Context())
		assert.Equal(t, []string{pageURL}, r.pages(c))
		assert.Equal(t, "start the supervisor: nothing was changed", c.OldRules())
		assert.Equal(t, []int{1, 0}, []int{r.starts(t, c), r.starts(t, c)})
	}
}

func TestCenter_ASupervisorIsKnownByTheCommandItWasStartedWith(t *testing.T) {
	for _, tt := range []struct {
		had  string
		runs []string
		want bool
	}{
		{"work claude --fast", []string{"sh", "/opt/work", "claude"}, true},
		{"work claude", []string{"htop"}, false},
		{"", []string{"htop"}, false},
		{"work claude", nil, false},
	} {
		node := agterm.Session{Foreground: tt.runs}
		assert.Equal(t, tt.want, newRig(t).center(nil).runs(agents.Supervisor{Command: tt.had}, node), "%+v", tt)
	}
}

func TestCenter_EachWindowKnowsItsOwnSupervisor(t *testing.T) {
	r := newRig(t)
	r.status = "idle"
	one := r.center(atShell)
	window := r.app.AddWindow(agtermtest.Window{Name: "other"})
	id := r.app.AddSession(agtermtest.Session{Window: window})
	two := r.Center(store.Hub{Window: window, Socket: r.app.Socket(), Session: id, Agent: "claude"}, pageURL, "")
	assert.Equal(t, []int{1, 1}, []int{r.starts(t, one), r.starts(t, two)})
	r.rules = "new rules"
	assert.Equal(t, []int{1, 1, 0, 0}, []int{r.starts(t, one), r.starts(t, two), r.starts(t, one), r.starts(t, two)})
}

func TestCenter_SupervisorThatCannotBeReplacedDoesNotKeepThePageClosed(t *testing.T) {
	// regression: agterm had no lead for the pane, and the page stayed closed over a supervisor that ran
	const refusal = "start the supervisor: nothing was changed"
	r := newRig(t)
	r.status = "idle"
	c := r.center(nil)
	for _, tt := range []struct {
		name, lead, why string
		told            int
	}{
		{"no lead", "unowned", "agterm does not show this Mac as the one that leads its pane", 1},
		{"led from another device", "follower", "agterm does not show this Mac as the one that leads its pane", 0},
		{"agterm refuses", "leader", refusal, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Left.Lead, s.Overlays = tt.lead, nil })
			r.app.ForgetRequests()
			r.app.Fail(agtermtest.Fault{Cmd: "session.restart", Times: -1, Refuse: "nothing was changed"})
			c.Show(t.Context())
			c.Show(t.Context())
			assert.Equal(t, []string{pageURL}, r.pages(c))
			assert.Equal(t, tt.why, c.OldRules())
			assert.Len(t, r.notices(), tt.told)
			for _, said := range r.notices() {
				assert.Equal(t, "The supervisor keeps its old rules: "+tt.why, said)
			}
		})
	}
	r.app.Recover()
	assert.Equal(t, 1, r.starts(t, c))
	assert.Empty(t, c.OldRules())
}

func TestCenter_OldRulesNobodyCanBeToldOfDoNotKeepThePageClosed(t *testing.T) {
	r := newRig(t)
	r.status = "idle"
	c := r.center(func(s *agtermtest.Session) { s.Left.Lead = "unowned" })
	r.app.Fail(agtermtest.Fault{Cmd: "notify", Refuse: "no notification"})
	c.Show(t.Context())
	assert.Equal(t, []string{pageURL}, r.pages(c))
}

func TestCenter_SupervisorThatMayBeNewIsNotTakenForTheOldOne(t *testing.T) {
	for _, tt := range []struct {
		name  string
		spoil func(r *rig, c *Center)
		want  string
	}{
		{"its setup is not saved", func(_ *rig, c *Center) { _ = os.MkdirAll(c.startedWith(), 0o700) }, "remember how the supervisor was started"},
		{"agterm does not answer", func(r *rig, _ *Center) { r.app.Fail(agtermtest.Fault{Cmd: "session.restart", Drop: true}) }, "start the supervisor"},
		{"it does not get ready", func(r *rig, _ *Center) {
			r.app.Fail(agtermtest.Fault{Cmd: "session.text", Refuse: "busy"})
		}, "look whether the supervisor is ready: read the screen of the session: busy"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			r.status = "idle"
			c := r.center(nil)
			tt.spoil(r, c)
			c.Show(t.Context())
			assert.Empty(t, r.pages(c))
			assert.Empty(t, c.OldRules())
			require.Len(t, r.notices(), 1)
			assert.Contains(t, r.notices()[0], tt.want)
		})
	}
}

func TestSessions_NewCenterStandsFirstInTheSidebar(t *testing.T) {
	r := newRig(t)
	r.set.Claude = []string{"claude", "claude2=~/.claude2"}
	r.app.AddSession(agtermtest.Session{})
	for launcher, pressed := range map[string]agterm.Session{"claude": {}, "claude2": {Foreground: []string{"sh", "/opt/claude2", "-c"}}} {
		h, err := r.NewCenter(t.Context(), r.app.Window(), r.app.Socket(), pressed)
		require.NoError(t, err)
		s, ok := r.app.Session(h.Session)
		require.True(t, ok)
		assert.Equal(t, store.Hub{Window: r.app.Window(), Socket: r.app.Socket(), Session: s.ID, Pane: s.Left.ID, Launcher: launcher, Agent: "claude"}, h)
		assert.Equal(t, []any{"agterm-hub", r.router(r.app.Window()), "", true}, []any{s.Name, s.Cwd, s.Workspace, s.Selected})
		assert.Equal(t, s.ID, r.app.Sessions()[0].ID)
	}
}

func TestSessions_NewCenterThatFails(t *testing.T) {
	r := newRig(t)
	r.app.Fail(agtermtest.Fault{Cmd: "session.move", Refuse: "busy"})
	h, err := r.NewCenter(t.Context(), r.app.Window(), r.app.Socket(), agterm.Session{})
	require.NoError(t, err, "its place in the sidebar is not worth a failure")
	r.app.Close(h.Session)
	r.app.Fail(agtermtest.Fault{Cmd: "tree", Refuse: "busy"})
	_, err = r.NewCenter(t.Context(), r.app.Window(), r.app.Socket(), agterm.Session{})
	require.ErrorContains(t, err, "busy")
	assert.Empty(t, r.app.Sessions())
	r.app.Fail(agtermtest.Fault{Cmd: "session.new", Refuse: "busy"})
	_, err = r.NewCenter(t.Context(), r.app.Window(), r.app.Socket(), agterm.Session{})
	require.EqualError(t, err, "open the session of the hub: busy")
	r.set.Claude = nil
	_, err = r.NewCenter(t.Context(), r.app.Window(), r.app.Socket(), agterm.Session{})
	require.ErrorIs(t, err, errNoCommand)
}
