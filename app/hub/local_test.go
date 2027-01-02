package hub

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
)

func TestPanes_AKeyGoesToThePaneThatWasRead(t *testing.T) {
	// the sides can change places between the look and the key
	app := agtermtest.Start(t)
	client := agterm.New(app.Socket())
	id := app.AddSession(agtermtest.Session{Left: agtermtest.Pane{ID: "P1", Screen: "one", Cursor: 1}, Right: &agtermtest.Pane{ID: "P2", Screen: "two", Cursor: 2}})
	p := panes{sessions.Terminal(client), client}
	at := screen.Pane{Window: app.Window(), Session: id, Slot: agterm.Left, ID: "P2"}
	text, err := p.Text(t.Context(), at)
	require.NoError(t, err)
	assert.Equal(t, "two", text)
	column, err := p.Caret(t.Context(), at)
	require.NoError(t, err)
	assert.Equal(t, 2, column)
	require.NoError(t, p.Type(t.Context(), at, "1"))
	typed := app.Requests("session.type")
	require.Len(t, typed, 1)
	assert.Equal(t, "P2", typed[0].Args["paneID"])
}

func TestParams_AOneOffRunStaysOnTheAccountOfTheSettings(t *testing.T) {
	home, folder := t.TempDir(), t.TempDir()
	for name, value := range map[string]string{"ANTHROPIC_BASE_URL": "x", "CLAUDE_CONFIG_DIR": "y", "OTHER": "z"} {
		t.Setenv(name, value)
	}
	write := func(claude string) Params {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, config.File), []byte("claude = "+claude+"\n"), 0o600))
		cfg, err := config.Load(dir)
		require.NoError(t, err)
		return Params{Config: cfg, Home: home}
	}
	const show = `printf '%s %s %s' "${ANTHROPIC_BASE_URL-none}" "${CLAUDE_CONFIG_DIR-none}" "$OTHER"`
	for name, tt := range map[string]struct {
		model proc.Model
		want  string
	}{
		"the usual folder": {write("sh").first(), "none none z"},
		"its own folder":   {write("sh=" + folder).first(), "none " + folder + " z"},
		"another agent":    {write("sh").model("sh", ""), "none none z"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := proc.Exec{}.Run(t.Context(), proc.Command{Args: []string{"-c", show}, Model: tt.model, Limit: time.Minute})
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(out))
		})
	}
}

func TestReported_ATextToAnotherSessionIsNoReport(t *testing.T) {
	// a session that answered a note counted as one that stopped without a word
	pattern := reported("/bin/agterm-hub")
	for line, want := range map[string]bool{"/bin/agterm-hub stage planning x": true, "'/bin/agterm-hub' finish x": true,
		"/bin/agterm-hub --caller claude stage planning x": true, "'/bin/agterm-hub' --caller robot-2 finish x": true,
		"/bin/agterm-hub --caller claude tell 5 x": false, "/bin/agterm-hub --caller finish x": false,
		"/bin/agterm-hub tell 5 x": false, "/bin/agterm-hub new app x y": false, "/bin/agterm-hub history": false,
		"/bin/agterm-hub message": false, "/bin/agterm-hub --caller claude message": false} {
		assert.Equal(t, want, pattern.MatchString(line), line)
	}
}

func TestServer_TheUnsentTextsOfAListAreThoseOfAllWindows(t *testing.T) {
	record, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"), "mac")
	require.NoError(t, err)
	defer record.Close()
	for window, item := range map[string]string{"W1": "forge/5", "W2": "other/5", "W3": "forge/7"} {
		require.NoError(t, record.SaveHub(t.Context(), store.Hub{Window: window}))
		require.NoError(t, record.SaveDraft(t.Context(), store.Draft{Window: window, View: store.ViewAttention, Item: item, Text: "a"}))
		require.NoError(t, record.SaveDraft(t.Context(), store.Draft{Window: window, View: store.ViewAttention, Item: "forge/9"}))
		require.NoError(t, record.SaveDraft(t.Context(), store.Draft{Window: window, View: store.ViewAttention, Text: "over the list"}))
	}
	s := &Server{store: record}
	forges, err := s.drafted("forge")
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{5, 7}, forges)
	other, err := s.drafted("other")
	require.NoError(t, err)
	assert.Equal(t, []int64{5}, other)
}

func TestNow_IsInTheZoneOfThisMac(t *testing.T) {
	at := now()
	assert.Equal(t, at.Local().Format("15:04 -0700"), at.Format("15:04 -0700"))
	t.Setenv("TZ", "UTC")
	assert.NotNil(t, now().Location())
}
