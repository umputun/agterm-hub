package agterm

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

func TestClient_TreeHasEverythingThatIsOpen(t *testing.T) {
	app := agtermtest.Start(t)
	window := app.Window()
	parent := app.AddSession(agtermtest.Session{Workspace: "dev", Name: "app", Cwd: "/home/user/app", Selected: true,
		Left:  agtermtest.Pane{ID: paneID, Foreground: []string{"claude", "--model", "opus"}, Mail: make([]agtermtest.Mail, 2)},
		Right: &agtermtest.Pane{Shell: "fish", Lead: "follower", Device: "phone", Mail: make([]agtermtest.Mail, 1)}, Mirrors: 1,
		Status: "active", StatusPane: "right", StatusBlink: true, StatusChangedAt: 7, ActivePanes: []string{"right"}})
	child := app.AddSession(agtermtest.Session{Workspace: "dev", Name: "fix", Parent: parent, Context: "app#5",
		SnoozedUntil: 9, SnoozeShowing: true, Flagged: true})
	outside := app.AddSession(agtermtest.Session{Name: "notes", RemoteHost: "example.com"})

	tree, err := New(app.Socket()).Tree(t.Context(), window)
	require.NoError(t, err)
	assert.Equal(t, "0.50.0", tree.App.Version)
	require.Len(t, tree.Sessions(), 3)
	got, ok := tree.Session(parent)
	require.True(t, ok)
	assert.Equal(t, "dev", got.Workspace)
	assert.Equal(t, "/home/user/app", got.Cwd)
	assert.True(t, got.Selected && got.TopLevel() && got.HasSplit && got.Works())
	assert.Equal(t, []string{"active", "right"}, []string{got.Status, got.StatusPane})
	assert.True(t, got.StatusBlink)
	assert.InDelta(t, 7, got.StatusChangedAt, 0)
	assert.Equal(t, paneID, got.PaneID(Left))
	assert.Equal(t, []string{"claude", "--model", "opus"}, got.Program(Left))
	assert.Empty(t, got.Shell(Left))
	assert.Empty(t, got.Program(Right))
	assert.Equal(t, "fish", got.Shell(Right))
	assert.Empty(t, got.PaneID(Scratch))
	assert.Equal(t, 3, got.Mail())
	assert.True(t, got.LedElsewhere(Right))
	assert.False(t, got.LedElsewhere(Left))

	require.Len(t, tree.Companions(parent), 1)
	under := tree.Companions(parent)[0]
	assert.Equal(t, child, under.ID)
	assert.Equal(t, "app#5", under.Context)
	assert.InDelta(t, 9, under.SnoozedUntil, 0)
	assert.True(t, under.SnoozeShowing)
	assert.True(t, under.Flagged && !got.Flagged)
	assert.False(t, under.TopLevel())
	assert.Empty(t, tree.Companions(""))

	remote, ok := tree.Session(outside)
	require.True(t, ok)
	assert.False(t, remote.TopLevel())
	assert.Empty(t, remote.Workspace)
	_, ok = tree.Session("other")
	assert.False(t, ok)
}

func TestClient_TreeWithATextFileOpen(t *testing.T) {
	// agterm sends an object for a text, which was read as a string
	app := agtermtest.Start(t)
	id := app.AddSession(agtermtest.Session{Overlays: []agtermtest.Overlay{{ID: "P1", Kind: "text", Source: "/home/user/app/a.log", Pane: Left}}})
	tree, err := New(app.Socket()).Tree(t.Context(), app.Window())
	require.NoError(t, err)
	s, ok := tree.Session(id)
	require.True(t, ok)
	require.Len(t, s.Pages, 1)
	assert.Equal(t, "P1", s.Pages[0].ID)
	assert.False(t, s.Vacant(Left))
}

func TestClient_WindowsAndTheirNames(t *testing.T) {
	app := agtermtest.Start(t)
	c, ctx := New(app.Socket()), t.Context()
	closed := app.AddWindow(agtermtest.Window{Name: "work", Closed: true})
	windows, err := c.Windows(ctx)
	require.NoError(t, err)
	assert.Equal(t, []Window{{ID: app.Window(), Name: "main", Open: true, Active: true}, {ID: closed, Name: "work"}}, windows)

	for id, want := range map[string]string{closed: "work", rowID: ""} {
		name, nerr := c.WindowName(ctx, id)
		require.NoError(t, nerr)
		assert.Equal(t, want, name)
	}
	_, err = c.Tree(ctx, closed)
	require.ErrorContains(t, err, "window not open")
	require.NoError(t, c.SelectWindow(ctx, closed))
	assert.Equal(t, closed, app.Window())
	_, err = c.Tree(ctx, closed)
	require.NoError(t, err)

	app.Quit()
	_, err = c.WindowName(ctx, closed)
	require.Error(t, err)
}

func TestSession_StatusUnderAReviewIsThatOfItsAgent(t *testing.T) {
	const review = `"reviews":[{"id":"V1","later":1798560000.5}]`
	tbl := []struct {
		name, line, status, pane string
		blink                    bool
	}{
		{"none", `{}`, "", "", false},
		{"idle", `{"status":"idle"}`, "", "", false},
		{"its own question", `{"status":"blocked","statusPane":"left","statusBlink":true}`, "blocked", "left", true},
		{"at work under a review", `{"status":"blocked","statusBlink":true,"reportedStatus":"active","reportedStatusPane":"right",` + review + `}`,
			"active", "right", false},
		{"idle under a review", `{"status":"blocked","statusPane":"left","reportedStatus":"idle",` + review + `}`, "", "", false},
		{"one that says nothing under a review", `{"status":"blocked",` + review + `}`, "", "", false},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			var s Session
			require.NoError(t, json.Unmarshal([]byte(tt.line), &s))
			assert.Equal(t, tt.status, s.Status)
			assert.Equal(t, tt.pane, s.StatusPane)
			assert.Equal(t, tt.blink, s.StatusBlink)
		})
	}
	var s Session
	require.Error(t, json.Unmarshal([]byte(`{"name":5}`), &s))
}

func TestFlag_AnythingButNothing(t *testing.T) {
	for value, want := range map[string]Flag{`null`: false, `false`: false, `""`: false, `[]`: false, `{}`: false, `0`: false,
		`true`: true, `"P1"`: true, `["P1"]`: true, `{"id":"P1"}`: true} {
		var tree Tree
		require.NoError(t, json.Unmarshal([]byte(`{"askPending":`+value+`}`), &tree))
		assert.Equal(t, want, tree.Asks, value)
		assert.Equal(t, bool(want), tree.Covered(), value)
	}
}

func TestTree_WhatLiesOverThePage(t *testing.T) {
	hub := agtermtest.Session{Selected: true, Overlays: []agtermtest.Overlay{
		{ID: "P1", Pane: "left", Kind: "url", Source: "http://127.0.0.1:1/", State: "loaded"}}}
	over := func(change func(*agtermtest.Session)) func(*agtermtest.App, string) {
		return func(app *agtermtest.App, id string) { app.ChangeSession(id, change) }
	}
	window := func(change func(*agtermtest.Window)) func(*agtermtest.App, string) {
		return func(app *agtermtest.App, _ string) { app.ChangeWindow(app.Window(), change) }
	}
	program := agtermtest.Overlay{ID: "O1"}
	hidden := agtermtest.Overlay{ID: "O1", Hidden: true}
	panel := agtermtest.Overlay{Kind: "session", Source: "S1"}
	away := agtermtest.Overlay{Kind: "session", Source: "S1", Hidden: true}
	remote := agtermtest.Overlay{Kind: "session", Source: "S1", Remote: true}
	tbl := []struct {
		name           string
		change         func(*agtermtest.App, string)
		covered, front bool
	}{
		{"nothing", func(*agtermtest.App, string) {}, false, true},
		{"a program", over(func(s *agtermtest.Session) { s.Overlays = append(s.Overlays, program) }), true, false},
		{"a hidden program", over(func(s *agtermtest.Session) { s.Overlays = append(s.Overlays, hidden) }), false, true},
		{"a session", over(func(s *agtermtest.Session) { s.Overlays = append(s.Overlays, panel) }), true, false},
		{"a hidden session", over(func(s *agtermtest.Session) { s.Overlays = append(s.Overlays, away) }), false, true},
		{"a session shown on another Mac", over(func(s *agtermtest.Session) { s.Overlays = append(s.Overlays, remote) }), true, false},
		{"the scratch", over(func(s *agtermtest.Session) { s.Scratch, s.ScratchShown = &agtermtest.Pane{}, true }), true, false},
		{"a dialog", over(func(s *agtermtest.Session) { s.Asks = "Q1" }), true, false},
		{"another pane", over(func(s *agtermtest.Session) { s.Right, s.SplitFocused = &agtermtest.Pane{}, true }), false, false},
		{"the page is hidden", over(func(s *agtermtest.Session) { s.Overlays[0].Hidden = true }), false, false},
		{"another session", func(app *agtermtest.App, _ string) { app.AddSession(agtermtest.Session{Selected: true}) }, false, false},
		{"a question over the window", window(func(w *agtermtest.Window) { w.Asks = "Q1" }), true, false},
		{"a picker", window(func(w *agtermtest.Window) { w.Picks = "Q1" }), true, false},
		{"the grid", window(func(w *agtermtest.Window) { w.Dashboard = []string{"P1"} }), true, false},
		{"one large pane", window(func(w *agtermtest.Window) { w.Zoomed = "P1" }), true, false},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			app := agtermtest.Start(t)
			id := app.AddSession(hub)
			tt.change(app, id)
			tree, err := New(app.Socket()).Tree(t.Context(), app.Window())
			require.NoError(t, err)
			s, _ := tree.Session(id)
			assert.Equal(t, tt.covered, tree.PageCovered(s))
			assert.Equal(t, tt.front, tree.PageInFront(s))
		})
	}
}

func TestSession_CoveredAndVacantPanes(t *testing.T) {
	page := func(pane string) Session {
		return Session{PaneOverlays: []string{pane}, Pages: []Page{{ID: "P1", Pane: pane}}}
	}
	tbl := []struct {
		name            string
		s               Session
		covered, vacant bool
	}{
		{"nothing", Session{}, false, true},
		{"a page over it", page(Left), true, false},
		{"a page over the other pane", page(Right), false, true},
		{"a program over it", Session{PaneOverlays: []string{Left}}, true, false},
		{"something over the session", Session{Overlay: true}, true, false},
		{"a session shown on another Mac", Session{RemoteOverlays: []Panel{{Session: "S1"}}}, false, false},
		{"a page on another device", Session{Pages: []Page{{ID: "P1", Remote: true}}}, false, false},
		{"a dialog", Session{Asks: true}, true, true},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.covered, tt.s.Covered(Left))
			assert.Equal(t, tt.vacant, tt.s.Vacant(Left))
		})
	}
}

func TestSession_OpenProgram(t *testing.T) {
	program := func(pane string) agtermtest.Overlay { return agtermtest.Overlay{ID: "O1", Pane: pane} }
	tbl := []struct {
		name  string
		over  []agtermtest.Overlay
		place string
		open  bool
	}{
		{"nothing", nil, "", false},
		{"over the session", []agtermtest.Overlay{program(Whole)}, Whole, true},
		{"over a pane", []agtermtest.Overlay{program(Right)}, Right, true},
		{"beside a page", []agtermtest.Overlay{{ID: "P1", Pane: Left, Kind: "url", Source: "http://127.0.0.1:1/"}, program(Right)}, Right, true},
		{"out of sight", []agtermtest.Overlay{{ID: "O1", Hidden: true}}, "", false},
		{"out of sight over a pane", []agtermtest.Overlay{{ID: "O1", Pane: Left, Hidden: true}}, "", false},
		{"a page", []agtermtest.Overlay{{ID: "P1", Kind: "url", Source: "http://127.0.0.1:1/"}}, "", false},
		{"a review", []agtermtest.Overlay{{ID: "P1", Pane: Left, Kind: "review", Source: "R1"}}, "", false},
		{"another session", []agtermtest.Overlay{{Kind: "session", Source: "S1"}}, "", false},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			app := agtermtest.Start(t)
			id := app.AddSession(agtermtest.Session{Right: &agtermtest.Pane{}, Overlays: tt.over})
			tree, err := New(app.Socket()).Tree(t.Context(), app.Window())
			require.NoError(t, err)
			s, _ := tree.Session(id)
			place, open := s.OpenProgram()
			assert.Equal(t, []any{tt.place, tt.open}, []any{place, open})
		})
	}
}

func TestSession_PageOver(t *testing.T) {
	page := func(pane string) agtermtest.Overlay {
		return agtermtest.Overlay{ID: "P" + pane, Pane: pane, Kind: "url", Source: "http://127.0.0.1:1/"}
	}
	hidden, remote := page(Whole), page(Whole)
	hidden.Hidden, remote.Remote = true, true
	tbl := []struct {
		name  string
		over  []agtermtest.Overlay
		place string
		open  bool
	}{
		{"nothing", nil, "", false},
		{"over the session", []agtermtest.Overlay{page(Whole)}, Whole, true},
		{"over the pane", []agtermtest.Overlay{page(Left), page(Right)}, Right, true},
		{"over the other pane", []agtermtest.Overlay{page(Left)}, "", false},
		{"out of sight", []agtermtest.Overlay{hidden}, "", false},
		{"on another device", []agtermtest.Overlay{remote}, "", false},
		{"a review", []agtermtest.Overlay{{ID: "P1", Kind: "review", Source: "R1"}}, "", false},
		{"a program", []agtermtest.Overlay{{ID: "O1"}}, "", false},
		{"a file of its own", []agtermtest.Overlay{{ID: "P1", Kind: "file", Source: "/home/user/app/plan.html"}}, Whole, true},
		{"a viewer", []agtermtest.Overlay{{ID: "P1", Kind: "pdf", Source: "/home/user/app/plan.pdf"}}, "", false},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			app := agtermtest.Start(t)
			id := app.AddSession(agtermtest.Session{Right: &agtermtest.Pane{}, Overlays: tt.over})
			tree, err := New(app.Socket()).Tree(t.Context(), app.Window())
			require.NoError(t, err)
			s, _ := tree.Session(id)
			place, open := s.PageOver(Right)
			assert.Equal(t, []any{tt.place, tt.open}, []any{place, open})
		})
	}
}

func TestTree_ReviewOverAnotherSession(t *testing.T) {
	app := agtermtest.Start(t)
	hub, task := app.AddSession(agtermtest.Session{}), app.AddSession(agtermtest.Session{Status: "active"})
	app.AddReview(agtermtest.Review{ID: "V1", Session: task, Title: "the plan", Tag: "draft", ShownOver: hub, Later: 5,
		Cards: []agtermtest.Card{{Text: "Merge it?"}}, Notes: []agtermtest.Note{{Text: "why"}}})
	tree, err := New(app.Socket()).Tree(t.Context(), app.Window())
	require.NoError(t, err)
	assert.Equal(t, "V1", tree.ReviewOver(hub))
	assert.Empty(t, tree.ReviewOver(task))
	assert.Empty(t, tree.ReviewOver(""))
	s, _ := tree.Session(task)
	assert.Equal(t, []OpenReview{{ID: "V1", Title: "the plan", Kind: "document", Open: 1, Notes: 1, Tag: "draft", Later: 5, ShownOver: hub}},
		s.Reviews)
	assert.Equal(t, StatusActive, s.Status)
	over, _ := tree.Session(hub)
	require.Len(t, over.Pages, 1)
	assert.Equal(t, "V1", over.Pages[0].Review)
}

func TestClient_TreeIsReadAfterTheCallerAsked(t *testing.T) {
	app := agtermtest.Start(t)
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	// the reply of the first read is from before the new session
	app.Fail(agtermtest.Fault{Cmd: "tree", After: 300 * time.Millisecond})
	first := make(chan Tree, 1)
	go func() {
		tree, _ := c.Tree(ctx, window)
		first <- tree
	}()
	require.Eventually(t, func() bool { return len(app.Requests("tree")) == 1 }, 5*time.Second, time.Millisecond)
	id, err := c.NewSession(ctx, NewSession{Window: window, Name: "app"})
	require.NoError(t, err)
	tree, err := c.Tree(ctx, window)
	require.NoError(t, err)
	_, ok := tree.Session(id)
	assert.True(t, ok)
	_, ok = (<-first).Session(id)
	assert.False(t, ok)
}
