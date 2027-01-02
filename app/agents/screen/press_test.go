package screen_test

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agents/screen/internal/screens"
)

const (
	noKeySent    = "The session shows something else now, so no key was sent"
	notPicked    = "The session's menu did not follow the keys, so nothing was picked"
	nothingClose = "The session shows something else now, so nothing was closed"
)

// marks makes the arrows and Enter work on a menu, and gives its screens by the row that is marked.
func (f *fake) marks(text string, caret int) []string {
	lines := strings.Split(text, "\n")
	first := 0
	for i, ln := range lines {
		if strings.HasPrefix(ln, strings.Repeat(" ", caret)+"❯ ") {
			first = i
		}
	}
	end := first
	for lines[end] != "" {
		end++
	}
	var res []string
	for n := first; n < end; n++ {
		rows := append([]string{}, lines...)
		rows[first] = strings.Replace(rows[first], "❯", " ", 1)
		rows[n] = rows[n][:caret] + "❯" + rows[n][caret+1:]
		res = append(res, strings.Join(rows, "\n"))
	}
	for n, state := range res {
		took := "took " + strconv.Itoa(n)
		f.add(state, state, caret)
		f.add(took, "Running", 2)
		f.moves[[2]string{state, down}] = res[(n+1)%len(res)]
		f.moves[[2]string{state, up}] = res[(n+len(res)-1)%len(res)]
		f.moves[[2]string{state, enter}] = took
	}
	return res
}

func TestDriver_Press(t *testing.T) {
	inBubble(t, "takes the key of an option", func(t *testing.T, f *fake) {
		f.shows(screens.Get("edit"), 1)
		f.moves[[2]string{f.at, "2"}] = done
		got, err := f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, 1)
		require.NoError(t, err)
		assert.Equal(t, screen.Resolved, got)
		assert.Equal(t, []string{"2"}, f.sent)
	})
	inBubble(t, "goes to the other pane", func(t *testing.T, f *fake) {
		f.shows(screens.Get("codex"), 1)
		look := otherLook(screen.Codex)
		_, err := f.Press(t.Context(), look, f.keys(t, look).Key, 2)
		require.NoError(t, err)
		assert.Equal(t, []string{"3"}, f.sent)
		assert.Equal(t, rightPane, f.term.TypeCalls()[0].P)
	})
	inBubble(t, "sends a second press nowhere", func(t *testing.T, f *fake) {
		f.shows(screens.Get("edit"), 1)
		key := f.keys(t, claudeLook()).Key
		got, err := f.Press(t.Context(), claudeLook(), key, 0)
		require.NoError(t, err)
		assert.Equal(t, screen.Sent, got)
		_, err = f.Press(t.Context(), claudeLook(), key, 0)
		refused(t, err, noKeySent, false)
		for _, choice := range []int{-1, 4} {
			_, err = f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, choice)
			refused(t, err, noKeySent, false)
		}
		assert.Equal(t, []string{"1"}, f.sent)
	})
	inBubble(t, "takes seconds that go on for no answer", func(t *testing.T, f *fake) {
		for _, tt := range [][3]string{{"\n⏺ Running 4 commands · 2m 57s…\n" + screens.Get("wrapped"), "2m 57s", "2m 58s"}, {screens.Get("cut"), "1:46", "1:45"}} {
			f.shows(tt[0], 1)
			f.add("later", swap(t, tt[0], tt[1], tt[2]), 1)
			f.moves[[2]string{f.at, "1"}] = "later"
			got, err := f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, 0)
			require.NoError(t, err)
			assert.Equal(t, screen.Sent, got)
		}
	})
	inBubble(t, "goes on when the page is closed", func(t *testing.T, f *fake) {
		ctx, cancel := context.WithCancel(t.Context())
		f.shows(f.marks(screens.Get("turn_on"), 2)[0], 2)
		f.typed = func(string) { cancel() }
		_, err := f.Press(ctx, claudeLook(), f.keys(t, claudeLook()).Key, 2)
		require.NoError(t, err)
		assert.Equal(t, "took 2", f.at)
	})
}

func TestDriver_PressSendsNothingToAScreenTheUserDidNotSee(t *testing.T) {
	for name, change := range map[string]func(f *fake, look *screen.Look){
		"another prompt":       func(f *fake, _ *screen.Look) { f.shows(screens.Get("plan"), 3) },
		"its field was opened": func(f *fake, _ *screen.Look) { f.carets[f.at] = 11 },
		"the input box":        func(f *fake, _ *screen.Look) { f.shows(screens.Get("composer"), 2) },
		"covered":              func(_ *fake, look *screen.Look) { look.Covered = true },
		"a shell":              func(_ *fake, look *screen.Look) { look.Agent = "" },
		"another conversation": func(f *fake, _ *screen.Look) { f.turn.Conversation = "/home/user/b.jsonl" },
		"it goes on":           func(f *fake, _ *screen.Look) { f.shows("Running", 2) },
		"closed":               func(f *fake, _ *screen.Look) { f.textErr = errAway },
	} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			f.shows(screens.Get("edit"), 1)
			look := claudeLook()
			key := f.keys(t, look).Key
			change(f, &look)
			_, err := f.Press(t.Context(), look, key, 0)
			refused(t, err, noKeySent, false)
			assert.Empty(t, f.sent)
		})
	}
}

func TestDriver_PressMovesTheMarkOfAMenu(t *testing.T) {
	for _, tt := range []struct {
		name  string
		caret int
		rows  int
	}{{"access", 3, 2}, {"turn_on", 2, 3}} {
		for pick := range tt.rows {
			for start := range tt.rows {
				inBubble(t, tt.name+" "+strconv.Itoa(start)+" to "+strconv.Itoa(pick), func(t *testing.T, f *fake) {
					f.shows(f.marks(screens.Get(tt.name), tt.caret)[start], tt.caret)
					got, err := f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, pick)
					require.NoError(t, err)
					assert.Equal(t, screen.Resolved, got)
					assert.Equal(t, "took "+strconv.Itoa(pick), f.at)
					arrow := map[bool]string{true: down, false: up}[pick > start]
					assert.Equal(t, strings.Repeat(arrow, max(pick-start, start-pick))+enter, strings.Join(f.sent, ""))
				})
			}
		}
	}
	inBubble(t, "Esc needs no mark", func(t *testing.T, f *fake) {
		f.shows(screens.Get("turn_on"), 2)
		_, err := f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, 3)
		require.NoError(t, err)
		assert.Equal(t, []string{esc}, f.sent)
	})
}

func TestDriver_PressTakesNoMenuThatDoesNotFollow(t *testing.T) {
	access := screens.Get("access")
	inWords := regexp.MustCompile(`(?m)^ *│ .*\n(?: *│ .*\n)*`).ReplaceAllString(access, "   > Check the sidebar\n")
	unmarked := func(text string) string { return strings.Replace(text, "❯ Deny", "  Deny", 1) }
	second := strings.Replace(unmarked(access), "  Allow", "❯ Allow", 1)
	for name, tt := range map[string]struct{ from, to string }{
		"another app": {access, strings.ReplaceAll(second, "Notes", "Terminal")}, "closed": {access, screens.Get("composer")}, "stuck": {access, access},
		"no mark": {access, unmarked(access)}, "a mark in its words": {inWords, unmarked(inWords)},
	} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			f.shows(tt.from, 3)
			f.add(tt.to, tt.to, 3)
			f.moves[[2]string{tt.from, down}] = tt.to
			_, err := f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, 1)
			refused(t, err, notPicked, false)
			assert.Equal(t, []string{down}, f.sent)
		})
	}
	inBubble(t, "drawn in two steps", func(t *testing.T, f *fake) {
		f.shows(access, 3)
		f.add("half", unmarked(access), 3)
		f.add("moved", second, 3)
		f.moves[[2]string{access, down}], f.moves[[2]string{"half", down}], f.moves[[2]string{"moved", enter}] = "half", access, done
		f.typed = func(keys string) {
			if keys == down {
				f.after(700*time.Millisecond, func() { f.at = "moved" })
			}
		}
		_, err := f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, 1)
		require.NoError(t, err)
		assert.Equal(t, []string{down, enter}, f.sent)
	})
}

func TestDriver_PressThatCannotBeSeenLeavesThePromptWaiting(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		f.shows(screens.Get("trust"), 1)
		f.typed = func(string) { f.textErr = errAway }
		_, err := f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, 1)
		require.ErrorIs(t, err, errAway)
		at, ok := f.Midway(t.Context(), []screen.Pane{leftPane})
		assert.True(t, ok)
		assert.Equal(t, leftPane, at)
	})
}

func TestDriver_Close(t *testing.T) {
	inBubble(t, "ends the turn", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.shows(screens.Get("size"), 2)
		got, err := f.Read(t.Context(), claudeLook())
		require.NoError(t, err)
		require.NotNil(t, got.Ask)
		f.moves[[2]string{f.at, esc}] = done
		f.typed = func(string) {
			f.after(2*time.Second, func() {
				f.turn = screen.Turn{Conversation: logFile, State: screen.Stopped, Ended: float64(time.Now().Unix())}
			})
		}
		stopped, err := f.Close(t.Context(), claudeLook(), got.Key())
		require.NoError(t, err)
		assert.True(t, stopped)
		assert.Equal(t, []string{esc}, f.sent)
	})
	inBubble(t, "goes on to the next prompt", func(t *testing.T, f *fake) {
		f.shows(screens.Get("edit"), 1)
		f.add("next", screens.Get("wrapped"), 1)
		f.moves[[2]string{f.at, esc}] = "next"
		stopped, err := f.Close(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key)
		require.NoError(t, err)
		assert.False(t, stopped)
	})
	inBubble(t, "an earlier stop says nothing", func(t *testing.T, f *fake) {
		f.shows(screens.Get("edit"), 1)
		f.moves[[2]string{f.at, esc}] = done
		f.turn.State, f.turn.Ended = screen.Stopped, 1
		stopped, err := f.Close(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key)
		require.NoError(t, err)
		assert.False(t, stopped)
	})
	inBubble(t, "stays open", func(t *testing.T, f *fake) {
		f.shows(screens.Get("edit"), 1)
		_, err := f.Close(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key)
		refused(t, err, "The session did not close it. Open the session to close it there", false)
	})
	inBubble(t, "only what the user saw", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.shows(screens.Get("size"), 2)
		got, err := f.Read(t.Context(), claudeLook())
		require.NoError(t, err)
		for _, text := range []string{screens.Toppings{}.Screen(), "Running"} {
			f.shows(text, 2)
			_, err = f.Close(t.Context(), claudeLook(), got.Key())
			refused(t, err, nothingClose, false)
		}
		assert.Empty(t, f.sent)
	})
	inBubble(t, "never the other agent", func(t *testing.T, f *fake) {
		f.shows(screens.Get("codex"), 1)
		look := otherLook(screen.Codex)
		_, err := f.Close(t.Context(), look, f.keys(t, look).Key)
		refused(t, err, nothingClose, false)
		assert.Empty(t, f.sent)
	})
}
