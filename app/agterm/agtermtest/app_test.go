package agtermtest

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApp_OnCommandPlaysTheProgram(t *testing.T) {
	var mu sync.Mutex
	var seen []Command
	app := Start(t, func(a *App) {
		a.OnCommand = func(c Command) {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, c)
			if c.Cmd == "session.type" {
				a.ChangeSession(c.Session, func(s *Session) { s.Left.Screen = "got " + c.Args["text"].(string) })
			}
		}
	})
	id := done(t, app, "session.new", "", `{"cwd":"/home/user/app","name":"app"}`)["id"].(string)
	done(t, app, "session.type", id, `{"text":"go"}`)
	send(t, app, "session.type", "other", `{"text":"go"}`)
	assert.Equal(t, "got go", done(t, app, "session.text", id, `{}`)["text"])
	s, _ := app.Session(id)
	require.Len(t, seen, 3)
	assert.Equal(t, []string{app.Window(), id, s.Left.ID}, []string{seen[0].Window, seen[0].Session, seen[0].Pane})
	assert.Equal(t, s.Left.ID, seen[1].Pane)
}

func TestApp_GivesCopies(t *testing.T) {
	app := New()
	id := app.AddSession(Session{Right: &Pane{Foreground: []string{"codex"}}, Scratch: &Pane{}, Workspace: "dev", Selected: true})
	s, _ := app.Session(id)
	s.Right.Foreground[0] = "claude"
	again, _ := app.Session(id)
	assert.Equal(t, []string{"codex"}, again.Right.Foreground)
	assert.Equal(t, "app", again.Name)

	app.ChangeSession(id, func(s *Session) { s.Right.Foreground, s.Right.Shell = nil, "fish" })
	again, _ = app.Session(id)
	assert.Equal(t, "fish", again.Right.Shell)

	other := app.AddSession(Session{})
	app.Select(other)
	again, _ = app.Session(id)
	assert.False(t, again.Selected)
	app.Close(other)
	assert.Len(t, app.Sessions(), 1)
	_, there := app.Session(other)
	assert.False(t, there)
}

func TestApp_ReviewOfTheUser(t *testing.T) {
	app := New()
	session := app.AddSession(Session{})
	id := app.AddReview(Review{Session: session, Cards: []Card{{Text: "Merge it?", Options: []Option{{Label: "Yes"}}}}})
	assert.Panics(t, func() { app.EndReview(id, true) })
	app.ChangeReview(id, func(r *Review) { r.Replies["A1"] = Reply{Picks: []string{"Yes"}} })
	app.EndReview(id, true)
	r, there := app.Review(id)
	require.True(t, there)
	assert.Equal(t, []any{"submitted", "user", 1}, []any{r.State, r.By, r.Revision})
	s, _ := app.Session(session)
	assert.Empty(t, s.Overlays)
	_, there = app.Review("other")
	assert.False(t, there)
}

func TestApp_PanicsOnATestThatIsWrong(t *testing.T) {
	app := New()
	assert.PanicsWithValue(t, "agtermtest: no such agtermtest.Session", func() { app.Select("other") })
	assert.Panics(t, func() { app.ChangeWindow("other", func(*Window) {}) })
	id := app.AddSession(Session{Overlays: []Overlay{{Kind: "url"}}})
	assert.PanicsWithValue(t, "agtermtest: overlay already open", func() { app.AddReview(Review{Session: id}) })
	assert.Panics(t, func() { app.AddReview(Review{Session: "other"}) })
}
