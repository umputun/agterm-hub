package agterm

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

func TestClient_ReadsAPane(t *testing.T) {
	app := agtermtest.Start(t)
	id := app.AddSession(agtermtest.Session{Left: agtermtest.Pane{ID: paneID, Scrollback: "one\ntwo\n", Screen: "three\n\u276f \n\n", Cursor: 2},
		Right: &agtermtest.Pane{Screen: "codex 1", Live: func(screen string) string { return strings.Replace(screen, "1", "2", 1) }}})
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	for want, r := range map[string]TextRequest{
		"three\n\u276f \n\n":           {Pane: paneID},
		"codex 2":                      {Pane: Right},
		"one\ntwo\nthree\n\u276f \n\n": {Pane: Left, All: true},
		"three\n\u276f":                {Pane: Left, Lines: 2},
	} {
		r.Window, r.Session = window, id
		got, err := c.Text(ctx, r)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	for pane, want := range map[string]int{paneID: 2, Left: 2, Right: 0} {
		column, err := c.Cursor(ctx, window, id, pane)
		require.NoError(t, err)
		assert.Equal(t, want, column)
	}
	_, err := c.Cursor(ctx, window, id, Scratch)
	require.EqualError(t, err, "surface not available: surface:"+id+":scratch")
	_, err = c.Text(ctx, TextRequest{Window: window, Session: id, Pane: rowID})
	require.EqualError(t, err, "unknown pane id: "+rowID)
}

func TestClient_TypedKeyEndsTheQuestion(t *testing.T) {
	app := agtermtest.Start(t)
	id := app.AddSession(agtermtest.Session{Left: agtermtest.Pane{ID: paneID}, Right: &agtermtest.Pane{}})
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	require.NoError(t, c.SetStatus(ctx, Status{Window: window, Session: id, Pane: Right, Status: StatusActive}))
	require.NoError(t, c.SetStatus(ctx, Status{Window: window, Session: id, Pane: Left, Status: StatusBlocked, Blink: true}))
	s, _ := app.Session(id)
	assert.Equal(t, "blocked", s.Status)
	assert.True(t, s.StatusBlink)

	require.NoError(t, c.Type(ctx, Input{Window: window, Session: id, Pane: paneID, Text: "1"}))
	s, _ = app.Session(id)
	assert.Equal(t, []string{"active", "right"}, []string{s.Status, s.StatusPane})
	require.EqualError(t, c.SetStatus(ctx, Status{Window: window, Session: id, Status: "busy"}), "invalid status")
}

func TestClient_OpensSessions(t *testing.T) {
	app := agtermtest.Start(t, func(a *agtermtest.App) { a.Settle = 1 })
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	parent, err := c.NewSession(ctx, NewSession{Window: window, Workspace: "hub", Cwd: "/home/user/app", Name: "app", Select: true})
	require.NoError(t, err)
	child, err := c.NewCompanion(ctx, NewCompanion{Window: window, Parent: parent, Cwd: "/home/user/app", Name: "fix",
		Tint: "gray", TintOn: []string{"icon"}})
	require.NoError(t, err)
	nephew, err := c.NewCompanion(ctx, NewCompanion{Window: window, Parent: child, Name: "test"})
	require.NoError(t, err)

	tree, err := c.Tree(ctx, window)
	require.NoError(t, err)
	s, _ := tree.Session(parent)
	assert.Equal(t, "hub", s.Workspace)
	assert.True(t, s.Selected)
	assert.Empty(t, s.PaneID(Left), "no terminal yet")
	require.Len(t, tree.Companions(parent), 2)
	tree, err = c.Tree(ctx, window)
	require.NoError(t, err)
	s, _ = tree.Session(nephew)
	assert.NotEmpty(t, s.PaneID(Left))
	assert.Equal(t, "zsh", s.Shell(Left))

	_, err = c.NewSession(ctx, NewSession{Window: rowID})
	require.EqualError(t, err, "no such window: "+rowID)
	silent, _ := replying(t, `{"ok":true,"result":{}}`)
	_, err = silent.NewSession(ctx, NewSession{Window: window})
	require.EqualError(t, err, "agterm gave a broken answer")
}

func TestClient_ArrangesSessions(t *testing.T) {
	app := agtermtest.Start(t)
	first, second := app.AddSession(agtermtest.Session{Name: "a", Selected: true}), app.AddSession(agtermtest.Session{Name: "b"})
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	require.NoError(t, c.MoveSession(ctx, window, second, "top"))
	require.NoError(t, c.SelectSession(ctx, window, second))
	require.NoError(t, c.RenameSession(ctx, window, second, "fix"))
	require.NoError(t, c.Split(ctx, window, second))
	require.NoError(t, c.FocusPane(ctx, window, second, Left))
	require.NoError(t, c.HideScratch(ctx, window, second))
	require.NoError(t, c.OpenHUD(ctx, HUD{Window: window, Session: second, Message: "answer here"}))
	require.EqualError(t, c.FocusPane(ctx, window, first, Left), "session has no split")
	require.EqualError(t, c.FocusPane(ctx, window, second, Scratch), "no such pane: scratch")

	all := app.Sessions()
	assert.Equal(t, []string{second, first}, []string{all[0].ID, all[1].ID})
	assert.True(t, all[0].Selected && !all[1].Selected)
	assert.Equal(t, "fix", all[0].Name)
	assert.True(t, all[0].Right != nil && !all[0].SplitFocused)
	assert.Equal(t, "answer here", all[0].HUD)
	require.NoError(t, c.CloseHUD(ctx, window, second))
	s, _ := app.Session(second)
	assert.Empty(t, s.HUD)
}

func TestClient_SnoozesASession(t *testing.T) {
	app := agtermtest.Start(t)
	parent := app.AddSession(agtermtest.Session{})
	child := app.AddSession(agtermtest.Session{Parent: parent})
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	until := time.Now().Add(time.Hour)
	for _, id := range []string{parent, child} {
		require.NoError(t, c.Snooze(ctx, window, id, until))
		s, _ := app.Session(id)
		assert.InDelta(t, float64(until.UnixMilli())/1000, s.SnoozedUntil, 0.001)
		assert.Equal(t, "never", s.SnoozeWake)
	}
	require.NoError(t, c.Unsnooze(ctx, window, child))
	for _, id := range []string{parent, child} {
		s, _ := app.Session(id)
		assert.Zero(t, s.SnoozedUntil)
	}
	require.EqualError(t, c.Snooze(ctx, window, child, time.Now().Add(-time.Hour)), "--until must be a time in the future")
}

func TestClient_ClosesSessions(t *testing.T) {
	app := agtermtest.Start(t)
	parent := app.AddSession(agtermtest.Session{Selected: true})
	child := app.AddSession(agtermtest.Session{Parent: parent})
	other := app.AddSession(agtermtest.Session{})
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	require.EqualError(t, c.CloseChecked(ctx, window, parent), "session companions changed; read tree before retrying")
	require.NoError(t, c.CloseChecked(ctx, window, parent, child))
	assert.Len(t, app.Sessions(), 1)
	s, _ := app.Session(other)
	assert.True(t, s.Selected)

	require.NoError(t, c.CloseUndoable(ctx, window, other))
	var refusal *RefusedError
	require.ErrorAs(t, c.CloseSession(ctx, window, other), &refusal)
	assert.True(t, refusal.Gone())
}

func TestClient_RestartsAPane(t *testing.T) {
	app := agtermtest.Start(t)
	id := app.AddSession(agtermtest.Session{Status: "active", StatusPane: "left", ActivePanes: []string{"left"},
		Left: agtermtest.Pane{ID: paneID, Screen: "old", Mail: []agtermtest.Mail{{ID: "M1"}}}})
	before, _ := app.Session(id)
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	receipt, err := c.Restart(ctx, Restart{Window: window, Session: id, Pane: Left, Command: "claude --model opus"})
	require.NoError(t, err)
	after, _ := app.Session(id)
	assert.Equal(t, Restarted{PaneID: paneID, OldPID: before.Left.PID, NewPID: after.Left.PID}, receipt)
	assert.NotEqual(t, before.Left.PID, after.Left.PID)
	assert.Equal(t, []string{"claude", "--model", "opus"}, after.Left.Foreground)
	assert.Empty(t, after.Left.Screen+after.Left.Shell+after.Status)
	assert.Empty(t, after.Left.Mail)
}

func TestClient_RestartThatEndedTheOldProgramIsUnknown(t *testing.T) {
	for text, ended := range map[string]bool{
		"the old shell ended, but the new one did not come up":                             true,
		"session.restart: the surface failed; nothing was started and the pane was closed": true,
		"the pane's attachment to its shell could not be confirmed; nothing was changed":   false,
	} {
		app := agtermtest.Start(t)
		id := app.AddSession(agtermtest.Session{})
		app.Fail(agtermtest.Fault{Cmd: "session.restart", Refuse: text})
		_, err := New(app.Socket()).Restart(t.Context(), Restart{Window: app.Window(), Session: id, Pane: Left, Command: "claude"})
		unknown, isUnknown := errors.AsType[*UnknownError](err)
		assert.Equal(t, ended, isUnknown, text)
		if ended {
			assert.Equal(t, "session.restart", unknown.Cmd)
		}
		require.EqualError(t, err, strings.TrimPrefix(text, "session.restart: "))
	}
}

func TestClient_TellsTheUser(t *testing.T) {
	app := agtermtest.Start(t)
	id := app.AddSession(agtermtest.Session{})
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	require.EqualError(t, c.Notify(ctx, Notice{Window: window, Session: id, Title: "hub"}), "notify requires a body")
	require.NoError(t, c.Notify(ctx, Notice{Window: window, Session: id, Title: "hub", Body: "it failed"}))
	require.NoError(t, c.RunKey(ctx, window, id, "agterm-hub"))
	require.NoError(t, c.Paste(ctx, Input{Window: window, Session: id, Pane: Left, Text: "a\nb"}))
}
