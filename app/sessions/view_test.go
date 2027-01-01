package sessions

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

func TestCenter_ViewTakesThePlaceOfTheLastOne(t *testing.T) {
	r := newRig(t)
	c := r.center(func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{overlay(pageURL, "left")} })
	require.NoError(t, c.OpenView(t.Context(), agterm.Overlay{URL: "https://example.com/", Browse: true, Pane: agterm.Right, SizePercent: 10}))
	size := func() []any {
		s, _ := r.app.Session(c.hub.Session)
		return []any{s.Overlays[1].Pane, s.Overlays[1].SizePercent}
	}
	assert.Equal(t, []any{"", 95}, size())
	r.set.PanelSize = 60
	require.NoError(t, c.OpenView(t.Context(), agterm.Overlay{Markdown: "/tmp/a.md"}))
	assert.Equal(t, []string{pageURL, "/tmp/a.md"}, r.pages(c))
	assert.Equal(t, []any{"", 60}, size())
	require.NoError(t, c.OpenView(t.Context(), agterm.Overlay{Folder: "/home/user/app"}))
	assert.Equal(t, []string{pageURL, "/home/user/app"}, r.pages(c))
	require.NoError(t, c.CloseView(t.Context(), r.node(t, c.hub.Session)))
	require.NoError(t, c.CloseView(t.Context(), r.node(t, c.hub.Session)))
	assert.Equal(t, []string{pageURL}, r.pages(c))
}

func TestCenter_RevmuxPageIsSmallerThanOtherPanels(t *testing.T) {
	page := "http://127.0.0.1:4200/" + strings.Repeat("A2", 13) + "/"
	tests := []struct {
		name        string
		url         string
		panel, want int
	}{
		{name: "revmux", url: page, panel: 95, want: 85},
		{name: "revmux with smaller panels", url: page, panel: 60, want: 60},
		{name: "other page of this Mac", url: "http://127.0.0.1:4200/", panel: 95, want: 95},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			r.set.PanelSize = tt.panel
			c := r.center(nil)
			require.NoError(t, c.OpenView(t.Context(), agterm.Overlay{URL: tt.url}))
			s, _ := r.app.Session(c.hub.Session)
			require.Len(t, s.Overlays, 1)
			assert.Equal(t, tt.want, s.Overlays[0].SizePercent)
		})
	}
}

func TestCenter_ViewLeavesWhatTheUserOpened(t *testing.T) {
	r := newRig(t)
	c := r.center(func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{Kind: "text", Source: "/tmp/his.txt"}} })
	require.ErrorContains(t, c.OpenView(t.Context(), agterm.Overlay{URL: "https://example.com/"}), "open it over the page: ")
	assert.Equal(t, []string{"/tmp/his.txt"}, r.pages(c))
}

func TestCenter_RevmuxPageOfAnEarlierServerIsClosed(t *testing.T) {
	r := newRig(t)
	c := r.center(func(s *agtermtest.Session) {
		s.Overlays = []agtermtest.Overlay{overlay("http://127.0.0.1:4200/"+strings.Repeat("A2", 13)+"/", "")}
	})
	r.app.Fail(agtermtest.Fault{Cmd: "session.overlay.close", Refuse: "busy"})
	require.EqualError(t, c.OpenView(t.Context(), agterm.Overlay{Text: "/tmp/a.txt"}), "close the last view: busy")
	require.NoError(t, c.OpenView(t.Context(), agterm.Overlay{Text: "/tmp/a.txt"}))
	assert.Equal(t, []string{"/tmp/a.txt"}, r.pages(c))
	r.app.Close(c.hub.Session)
	require.ErrorIs(t, c.OpenView(t.Context(), agterm.Overlay{Text: "/tmp/a.txt"}), errClosed)
	r.app.Fail(agtermtest.Fault{Cmd: "tree", Refuse: "busy"})
	require.ErrorContains(t, c.OpenView(t.Context(), agterm.Overlay{Text: "/tmp/a.txt"}), "busy")
}

func TestCenter_ViewTakesThePlaceOfASession(t *testing.T) {
	for _, remote := range []bool{false, true} {
		r := newRig(t)
		c := r.center(nil)
		shown := r.app.AddSession(agtermtest.Session{})
		require.NoError(t, c.OpenView(t.Context(), agterm.Overlay{Shown: shown, TitleBar: true}))
		s, _ := r.app.Session(c.hub.Session)
		require.Len(t, s.Overlays, 1)
		assert.Equal(t, []any{shown, 95, true}, []any{s.Overlays[0].Source, s.Overlays[0].SizePercent, s.Overlays[0].TitleBar})
		r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Overlays[0].Remote = remote })
		require.NoError(t, c.OpenView(t.Context(), agterm.Overlay{Text: "/tmp/a.txt"}))
		assert.Equal(t, []string{"/tmp/a.txt"}, r.pages(c))
	}
}
