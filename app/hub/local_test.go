package hub

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/sessions"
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

func TestReported_ATextToAnotherSessionIsNoReport(t *testing.T) {
	// a session that answered a note counted as one that stopped without a word
	pattern := reported("/bin/agterm-hub")
	for line, want := range map[string]bool{"/bin/agterm-hub stage planning x": true, "'/bin/agterm-hub' finish x": true,
		"/bin/agterm-hub tell 5 x": false, "/bin/agterm-hub new app x y": false, "/bin/agterm-hub history": false} {
		assert.Equal(t, want, pattern.MatchString(line), line)
	}
}

func TestNow_IsInTheZoneOfThisMac(t *testing.T) {
	at := now()
	assert.Equal(t, at.Local().Format("15:04 -0700"), at.Format("15:04 -0700"))
	t.Setenv("TZ", "UTC")
	assert.NotNil(t, now().Location())
}

func TestFolders_TaskKeepsItsCodexHome(t *testing.T) {
	set := config.Settings{Codex: "CODEX_HOME=/new codex", Claude: []string{"claude"}}
	assert.Equal(t, []string{"/account [1]", "/home/.claude"}, folders(set, "/home", `env CODEX_HOME='/account [1]' codex`))
}
