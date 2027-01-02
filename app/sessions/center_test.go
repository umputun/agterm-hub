package sessions

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	pageURL  = "http://127.0.0.1:4100/?t=new"
	staleURL = "http://127.0.0.1:9/?t=old"
)

// overlay is a page over the hub.
func overlay(url, pane string) agtermtest.Overlay {
	return agtermtest.Overlay{Kind: "url", Source: url, Pane: pane}
}

// center adds the session of a hub with a supervisor at work, and gives its Center.
func (r *rig) center(change func(*agtermtest.Session)) *Center {
	s := agtermtest.Session{Name: "agterm-hub", Left: agtermtest.Pane{Foreground: []string{"claude", "--effort", "low"}, Screen: box, Cursor: 2}}
	if change != nil {
		change(&s)
	}
	id := r.app.AddSession(s)
	return r.Center(store.Hub{Window: r.app.Window(), Socket: r.app.Socket(), Session: id, Launcher: "claude", Agent: "claude"}, pageURL, staleURL)
}

// acts are the commands that changed something, with the pane or the mode each was for.
func (r *rig) acts() []string {
	res := []string{}
	for _, q := range r.app.Requests() {
		if q.Cmd == "tree" || q.Cmd == "session.text" || q.Cmd == "surface.cursor" {
			continue
		}
		pane, _ := q.Args["pane"].(string)
		mode, _ := q.Args["mode"].(string)
		res = append(res, strings.TrimSpace(strings.TrimPrefix(q.Cmd, "session.")+" "+pane+mode))
	}
	return res
}

func (r *rig) pages(c *Center) []string {
	s, _ := r.app.Session(c.hub.Session)
	res := make([]string, 0, len(s.Overlays))
	for _, o := range s.Overlays {
		res = append(res, o.Source)
	}
	return res
}

func (r *rig) notices() []string {
	told := r.app.Requests("notify")
	res := make([]string, 0, len(told))
	for _, q := range told {
		body, _ := q.Args["body"].(string)
		res = append(res, body)
	}
	return res
}

func TestCenter_ShowOpensThePageShowsItOrLeavesItAlone(t *testing.T) {
	const opened, shown = "overlay.open left", "overlay.show left"
	hide := func(o agtermtest.Overlay) agtermtest.Overlay { o.Hidden = true; return o }
	revmux := "http://127.0.0.1:9/" + strings.Repeat("K7", 13) + "/"
	tests := []struct {
		name   string
		change func(*agtermtest.Session)
		want   []string
	}{
		{"closed", nil, []string{opened}},
		{"open", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{overlay(pageURL, "left")} }, []string{}},
		{"hidden", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{hide(overlay(pageURL, "left"))} }, []string{shown}},
		{"a page of an earlier server", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{overlay(staleURL, "left")} },
			[]string{"overlay.close left", opened}},
		{"one that covers the whole session", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{hide(overlay(staleURL, ""))} },
			[]string{"overlay.close", opened}},
		{"with a revmux page over it", func(s *agtermtest.Session) {
			s.Overlays = []agtermtest.Overlay{overlay(staleURL, "left"), overlay(revmux, "")}
		}, []string{"overlay.close left", "overlay.close", opened}},
		{"beside pages of others", func(s *agtermtest.Session) {
			s.Right = &agtermtest.Pane{}
			s.Overlays = []agtermtest.Overlay{overlay("http://127.0.0.1:9/?t=other", ""), overlay("file:///x.html", "right")}
		}, []string{"focus left", opened}},
		{"under the scratch terminal", func(s *agtermtest.Session) { s.Scratch, s.ScratchShown = &agtermtest.Pane{}, true },
			[]string{"scratch off", opened}},
		{"in a split", func(s *agtermtest.Session) { s.Right = &agtermtest.Pane{} }, []string{"focus left", opened}},
		{"in a split with a session over it", func(s *agtermtest.Session) {
			s.Right, s.Overlays = &agtermtest.Pane{}, []agtermtest.Overlay{overlay(pageURL, "left"), {Kind: "session", Source: "S1"}}
		}, []string{}},
		{"in a split with a hidden session over it", func(s *agtermtest.Session) {
			s.Right = &agtermtest.Pane{}
			s.Overlays = []agtermtest.Overlay{overlay(pageURL, "left"), {Kind: "session", Source: "S1", Hidden: true}}
		}, []string{"focus left"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			c := r.center(tt.change)
			c.Show(t.Context())
			assert.Equal(t, tt.want, r.acts())
			assert.Contains(t, r.pages(c), pageURL)
			assert.Empty(t, c.stale)
			assert.False(t, c.Showing())
		})
	}
}

func TestCenter_PageStandsOnThePaneWithoutAStrip(t *testing.T) {
	r := newRig(t)
	c := r.center(nil)
	c.Show(t.Context())
	s, _ := r.app.Session(c.hub.Session)
	require.Len(t, s.Overlays, 1)
	o := s.Overlays[0]
	assert.Equal(t, []any{"left", true, true, true, 0, false}, []any{o.Pane, o.Chromeless, o.JavaScript, o.CtrlTab, o.SizePercent, o.Navigation})
}

func TestCenter_OldPageThatDidNotCloseIsTriedAgain(t *testing.T) {
	r := newRig(t)
	c := r.center(func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{overlay(staleURL, "")} })
	r.app.Fail(agtermtest.Fault{Cmd: "session.overlay.close", Refuse: "busy"})
	c.Show(t.Context())
	assert.Equal(t, []string{staleURL}, r.pages(c))
	assert.Equal(t, []string{"close the old page: busy"}, r.notices())
	c.Show(t.Context())
	assert.Equal(t, []string{pageURL}, r.pages(c))
}

func TestCenter_ShowLeavesAReviewOfAnotherSessionInItsPlace(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		r := newRig(t)
		c := r.center(nil)
		from := r.app.AddSession(agtermtest.Session{})
		review := r.app.AddReview(agtermtest.Review{Session: from})
		client := agterm.New(r.app.Socket())
		_, err := client.MoveReview(t.Context(), review, c.hub.Session)
		require.NoError(t, err)
		want := []string{}
		if hidden {
			require.NoError(t, client.HideOverlay(t.Context(), r.app.Window(), c.hub.Session, agterm.Whole))
			want = append(want, "overlay.show")
		}
		r.app.ForgetRequests()
		c.Show(t.Context())
		assert.Equal(t, want, r.acts())
		c.BringBack(t.Context(), r.node(t, c.hub.Session))
		assert.NotContains(t, r.pages(c), pageURL)
		r.app.EndReview(review, false)
		c.BringBack(t.Context(), r.node(t, c.hub.Session))
		assert.Equal(t, []string{pageURL}, r.pages(c))
	}
}

func TestCenter_ShowTellsWhyItCouldNot(t *testing.T) {
	for cmd, want := range map[string]string{
		"session.overlay.open": "open the page: busy", "session.overlay.show": "show the page again: busy",
		"session.scratch": "hide the scratch pane: busy", "session.focus": "go to the left pane: busy",
	} {
		r := newRig(t)
		c := r.center(func(s *agtermtest.Session) {
			s.Scratch, s.ScratchShown, s.Right = &agtermtest.Pane{}, true, &agtermtest.Pane{}
			if cmd == "session.overlay.show" {
				s.Overlays = []agtermtest.Overlay{{Kind: "url", Source: pageURL, Pane: "left", Hidden: true}}
			}
		})
		r.app.Fail(agtermtest.Fault{Cmd: cmd, Refuse: "busy"})
		c.Show(t.Context())
		assert.Equal(t, []string{want}, r.notices())
	}
}

func TestCenter_ShowInAClosedSessionOnlyTries(t *testing.T) {
	r := newRig(t)
	c := r.center(nil)
	r.app.Fail(agtermtest.Fault{Cmd: "tree", Refuse: "busy"})
	c.Show(t.Context())
	assert.Equal(t, []string{"read what is open in agterm: busy"}, r.notices())
	assert.Empty(t, r.pages(c))
}

func TestCenter_RestoredPageOpensOnlyWhereNothingIsOpen(t *testing.T) {
	tests := []struct {
		name   string
		change func(*agtermtest.Session)
		opens  bool
	}{
		{"closed", nil, true},
		{"at a shell", func(s *agtermtest.Session) { s.Left = agtermtest.Pane{} }, true},
		{"under the scratch terminal", func(s *agtermtest.Session) { s.Scratch, s.ScratchShown = &agtermtest.Pane{}, true }, true},
		{"a split", func(s *agtermtest.Session) { s.Right, s.SplitFocused = &agtermtest.Pane{}, true }, true},
		{"beside a page of the other pane", func(s *agtermtest.Session) {
			s.Right, s.Overlays = &agtermtest.Pane{}, []agtermtest.Overlay{overlay("file:///x.html", "right")}
		}, true},
		{"open", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{overlay(pageURL, "left")} }, false},
		{"another page", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{overlay("file:///x.html", "")} }, false},
		{"a program over the session", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{}} }, false},
		{"one over the pane", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{Pane: "left"}} }, false},
		{"one that is hidden", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{Hidden: true}} }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			c := r.center(tt.change)
			before, _ := r.app.Session(c.hub.Session)
			c.Restore(t.Context())
			want := []string{}
			if tt.opens {
				want = append(want, "overlay.open left")
			}
			assert.Equal(t, want, r.acts())
			assert.Empty(t, c.stale)
			after, _ := r.app.Session(c.hub.Session)
			after.Overlays, before.Overlays = nil, nil
			assert.Equal(t, before, after)
		})
	}
}

func TestCenter_RestoredPageTakesThePlaceOfTheOneOfTheLastServer(t *testing.T) {
	r := newRig(t)
	c := r.center(func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{overlay(staleURL, "left")} })
	c.Restore(t.Context())
	assert.Equal(t, []string{"overlay.close left", "overlay.open left"}, r.acts())
	assert.Equal(t, []string{pageURL}, r.pages(c))
}

func TestCenter_PageOfTheNextServerComesOnceTheReviewOverItIsGone(t *testing.T) {
	r := newRig(t)
	c := r.center(func(s *agtermtest.Session) {
		s.Overlays = []agtermtest.Overlay{overlay(staleURL, "left"), overlay("file:///x.html", "")}
	})
	c.Restore(t.Context())
	assert.Equal(t, []string{"file:///x.html"}, r.pages(c))
	c.BringBack(t.Context(), r.node(t, c.hub.Session))
	assert.Equal(t, []string{"file:///x.html"}, r.pages(c))
	r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Overlays = nil })
	c.BringBack(t.Context(), r.node(t, c.hub.Session))
	assert.Equal(t, []string{pageURL}, r.pages(c))
}

func TestCenter_PageOfTheNextServerComesToTheMacThatHadASessionOverIt(t *testing.T) {
	r := newRig(t)
	c := r.center(func(s *agtermtest.Session) {
		s.Left.Lead, s.Mirrors = "follower", 1
		s.Overlays = []agtermtest.Overlay{overlay(staleURL, "left"), {Kind: "session", Source: "S1", Remote: true}}
	})
	c.Restore(t.Context())
	c.BringBack(t.Context(), r.node(t, c.hub.Session))
	assert.Equal(t, []string{"overlay.close left"}, r.acts())
	r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Overlays = nil })
	c.BringBack(t.Context(), r.node(t, c.hub.Session))
	assert.Equal(t, []string{pageURL}, r.pages(c))
	r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Overlays = nil })
	c.BringBack(t.Context(), r.node(t, c.hub.Session))
	assert.Empty(t, r.pages(c), "one closed there stays closed")
}

func TestCenter_PageThatAgtermDidNotOpenComesWithALaterRound(t *testing.T) {
	r := newRig(t)
	c := r.center(func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{overlay(staleURL, "left")} })
	r.app.Fail(agtermtest.Fault{Cmd: "session.overlay.open", Refuse: "busy"})
	c.Restore(t.Context())
	assert.Empty(t, r.pages(c))
	c.BringBack(t.Context(), r.node(t, c.hub.Session))
	assert.Equal(t, []string{pageURL}, r.pages(c))
}

func TestCenter_PageThatEndedOnAnotherDeviceComesBack(t *testing.T) {
	remote := func(remote bool) []agtermtest.Overlay {
		o := overlay(pageURL, "left")
		o.Remote = remote
		return []agtermtest.Overlay{o}
	}
	led := func(s *agtermtest.Session) { s.Left.Lead, s.Mirrors = "follower", 1 }
	tests := []struct {
		name  string
		was   []agtermtest.Overlay
		then  func(*agtermtest.Session)
		opens bool
	}{
		{"it ended there", remote(true), nil, true},
		{"closed here", remote(false), nil, false},
		{"a device still leads the pane", remote(true), led, false},
		{"the device that led is gone", remote(true), func(s *agtermtest.Session) { s.Left.Lead = "follower" }, true},
		{"something else is open here", remote(true), func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{Pane: "left"}} }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			c := r.center(func(s *agtermtest.Session) { s.Overlays = tt.was })
			c.BringBack(t.Context(), r.node(t, c.hub.Session))
			r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) {
				s.Overlays = nil
				if tt.then != nil {
					tt.then(s)
				}
			})
			for range 2 {
				c.BringBack(t.Context(), r.node(t, c.hub.Session))
			}
			assert.Equal(t, tt.opens, len(r.app.Requests("session.overlay.open")) == 1)
			if tt.was[0].Remote && !tt.opens {
				r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Overlays, s.Left.Lead, s.Mirrors = nil, "leader", 0 })
				c.BringBack(t.Context(), r.node(t, c.hub.Session))
				assert.Equal(t, []string{pageURL}, r.pages(c))
			}
		})
	}
}

func TestCenter_PageThatDidNotComeBackIsTriedAgain(t *testing.T) {
	r := newRig(t)
	c := r.center(nil)
	c.opened(true)
	seen := r.node(t, c.hub.Session)
	r.app.Fail(agtermtest.Fault{Cmd: "session.overlay.open", Refuse: "busy"})
	c.BringBack(t.Context(), seen)
	assert.Empty(t, r.pages(c))
	r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Left.Lead, s.Mirrors = "follower", 1 })
	c.BringBack(t.Context(), seen)
	assert.Empty(t, r.pages(c), "a device leads the pane since the round began")
	r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Left.Lead, s.Mirrors = "leader", 0 })
	c.showing.Store(true)
	c.BringBack(t.Context(), seen)
	assert.Empty(t, r.pages(c), "show does it")
	c.showing.Store(false)
	c.BringBack(t.Context(), seen)
	assert.Equal(t, []string{pageURL}, r.pages(c))
}

func TestCenter_RoundDoesNotWaitForTheOneWhoPlacesThePage(t *testing.T) {
	// regression: it waited with the lock of its window, for minutes while Claude asked whether to trust its folder
	r := newRig(t)
	c := r.center(nil)
	c.opened(true)
	seen := r.node(t, c.hub.Session)
	require.NoError(t, c.placing.enter(t.Context()))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	c.BringBack(ctx, seen)
	require.NoError(t, ctx.Err())
	assert.Empty(t, r.pages(c))
	c.placing.leave()
	c.BringBack(t.Context(), seen)
	assert.Equal(t, []string{pageURL}, r.pages(c))
	assert.Empty(t, c.placing)
}

func TestCenter_PageStaysClosedOverATerminalThatDidNotStart(t *testing.T) {
	// regression: the page covered a pane in which nothing ran
	synctest.Test(t, func(t *testing.T) {
		m, _ := still(agterm.Session{ID: "S"})
		m.NotifyFunc = func(context.Context, agterm.Notice) error { return nil }
		s := New(Params{Agterm: func(string) Agterm { return m }, Settings: func() config.Settings { return config.Settings{} }})
		c := s.Center(store.Hub{Window: "W", Session: "S"}, pageURL, "")
		began := time.Now()
		c.Show(t.Context())
		assert.Equal(t, paneWait, time.Since(began))
		require.Len(t, m.NotifyCalls(), 1)
		assert.Equal(t, "the terminal of the hub did not start within 10 seconds. Open the hub again", m.NotifyCalls()[0].N.Body)
		assert.Empty(t, m.OpenOverlayCalls())
	})
}

func TestCenter_WithoutASetupThePageAloneOpens(t *testing.T) {
	r := newRig(t)
	r.bare = true
	c := r.center(nil)
	r.app.ChangeSession(c.hub.Session, func(s *agtermtest.Session) { s.Left.Foreground, s.Left.Shell = nil, "-zsh" })
	c.Show(t.Context())
	assert.Equal(t, []string{pageURL}, r.pages(c))
	c.Show(t.Context())
	c.Restore(t.Context())
	assert.Empty(t, r.app.Requests("session.restart"))

	r.bare = false
	c.Show(t.Context())
	assert.Len(t, r.app.Requests("session.restart"), 1)
	assert.Equal(t, []string{pageURL}, r.pages(c))
}

func TestCenter_RestoreThatFailsTellsNobody(t *testing.T) {
	r := newRig(t)
	c := r.center(nil)
	r.app.Fail(agtermtest.Fault{Cmd: "tree", Refuse: "busy"})
	c.Restore(t.Context())
	r.app.Close(c.hub.Session)
	c.Restore(t.Context())
	assert.Empty(t, r.acts())
	assert.Empty(t, c.placing)
}

func TestCenter_KeyAndALaunchAtOnceOpenOnePage(t *testing.T) {
	for _, first := range []string{"show", "restore"} {
		r := newRig(t)
		c := r.center(func(s *agtermtest.Session) { s.Scratch, s.ScratchShown = &agtermtest.Pane{}, true })
		run := map[string]func(context.Context){"show": c.Show, "restore": c.Restore}
		require.NoError(t, c.placing.enter(t.Context()))
		var wg sync.WaitGroup
		wg.Go(func() { run[first](t.Context()) })
		for name, second := range run {
			if name != first {
				wg.Go(func() { second(t.Context()) })
			}
		}
		assert.Empty(t, r.app.Requests())
		c.placing.leave()
		wg.Wait()
		assert.ElementsMatch(t, []string{"overlay.open left", "scratch off"}, r.acts())
	}
}

func TestCenter_SecondShowLeavesItToTheFirst(t *testing.T) {
	r := newRig(t)
	c := r.center(nil)
	c.showing.Store(true)
	c.Show(t.Context())
	assert.True(t, c.Showing())
	assert.Empty(t, r.app.Requests())
}
