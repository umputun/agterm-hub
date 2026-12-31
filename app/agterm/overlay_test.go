package agterm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

func TestClient_PagesOverASession(t *testing.T) {
	app := agtermtest.Start(t)
	id := app.AddSession(agtermtest.Session{})
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	page, err := c.OpenOverlay(ctx, Overlay{Window: window, Session: id, Pane: Left, URL: "http://127.0.0.1:52011/", Chromeless: true})
	require.NoError(t, err)
	file, err := c.OpenOverlay(ctx, Overlay{Window: window, Session: id, Markdown: "/home/user/app/a.md", SizePercent: 95})
	require.NoError(t, err)
	require.NoError(t, c.HideOverlay(ctx, window, id, Left))

	tree, err := c.Tree(ctx, window)
	require.NoError(t, err)
	s, _ := tree.Session(id)
	assert.Equal(t, []Page{{ID: page, Pane: Left, URL: "http://127.0.0.1:52011/", State: "loading", Hidden: true},
		{ID: file, Markdown: "/home/user/app/a.md", State: "loading"}}, s.Pages)
	assert.Equal(t, []string{Left}, s.HiddenOverlays)
	tree, err = c.Tree(ctx, window)
	require.NoError(t, err)
	s, _ = tree.Session(id)
	assert.Equal(t, "loaded", s.Pages[0].State)

	_, err = c.OpenOverlay(ctx, Overlay{Window: window, Session: id, Image: "/home/user/app/a.png"})
	require.EqualError(t, err, "overlay already open")
	require.NoError(t, c.ShowOverlay(ctx, window, id, Left))
	require.NoError(t, c.CloseOverlay(ctx, window, id, Whole))
	require.EqualError(t, c.CloseOverlay(ctx, window, id, Whole), "no overlay")
	got, _ := app.Session(id)
	require.Len(t, got.Overlays, 1)
	assert.False(t, got.Overlays[0].Hidden)
}

func TestClient_ASessionOverAnother(t *testing.T) {
	app := agtermtest.Start(t)
	id, shown := app.AddSession(agtermtest.Session{}), app.AddSession(agtermtest.Session{})
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	page, err := c.OpenOverlay(ctx, Overlay{Window: window, Session: id, Shown: shown, TitleBar: true, SizePercent: 95})
	require.NoError(t, err)
	assert.Empty(t, page)
	got, _ := app.Session(id)
	assert.Equal(t, []agtermtest.Overlay{{Kind: "session", Source: shown, TitleBar: true, SizePercent: 95}}, got.Overlays)
	for _, remote := range []bool{false, true} {
		app.ChangeSession(id, func(s *agtermtest.Session) { s.Overlays[0].Remote = remote })
		tree, err := c.Tree(ctx, window)
		require.NoError(t, err)
		s, _ := tree.Session(id)
		assert.Equal(t, []any{shown, !remote}, []any{s.InPanel(), s.Overlay})
		other, _ := tree.Session(shown)
		assert.Empty(t, other.InPanel())
	}
}
