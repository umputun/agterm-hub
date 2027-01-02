package screen_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/screen/internal/screens"
)

func (f *fake) status() screen.Status { return screen.Status{Look: claudeLook(), Turn: f.turn} }

func TestDriver_Unsaid(t *testing.T) {
	composer := screens.Get("composer")
	list := func(foot string) string {
		return screens.Rule(60) + "\n Background tasks\n\n ❯ make test (running)\n   sleep 100 (running)\n\n " + foot + "\n"
	}
	for _, tt := range []struct {
		name   string
		screen string
		caret  int
		change func(f *fake, st *screen.Status)
		want   bool
	}{
		{"computer use", screens.Get("turn_on"), 2, nil, true},
		{"a command", screens.Get("wrapped"), 1, nil, true},
		{"a cut command", screens.Get("cut"), 1, nil, true},
		{"an agent after the turn", screens.Get("wrapped"), 1, func(_ *fake, st *screen.Status) { st.Turn.State, st.Works = screen.Ended, true }, true},
		{"nothing works", screens.Get("wrapped"), 1, func(_ *fake, st *screen.Status) { st.Turn.State = screen.Ended }, false},
		{"stopped", screens.Get("wrapped"), 1, func(_ *fake, st *screen.Status) { st.Turn.State, st.Works = screen.Stopped, true }, false},
		{"the status says it", screens.Get("wrapped"), 1, func(_ *fake, st *screen.Status) { st.Blocked = true }, false},
		{"covered", screens.Get("wrapped"), 1, func(_ *fake, st *screen.Status) { st.Covered = true }, false},
		{"at work", composer + "\n  esc to interrupt\n", 2, nil, false},
		{"own words", composer, 2, nil, false},
		{"a list to close", list("enter to view · esc to close"), 1, nil, false},
		{"a list whose foot wraps", list("enter to view · esc to\n   close"), 1, nil, false},
		{"a list to exit", list("enter to confirm · esc to exit"), 1, nil, false},
		{"not readable, waited before", "", 0, func(f *fake, st *screen.Status) { f.textErr, st.Waited = errAway, true }, true},
		{"not readable", "", 0, func(f *fake, _ *screen.Status) { f.textErr = errAway }, false},
	} {
		inBubble(t, tt.name, func(t *testing.T, f *fake) {
			f.shows(tt.screen, tt.caret)
			st := f.status()
			if tt.change != nil {
				tt.change(f, &st)
			}
			assert.Equal(t, tt.want, f.Unsaid(t.Context(), st))
		})
	}
}

func TestDriver_Asks(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		f.shows(screens.Get("composer"), 2)
		assert.False(t, f.Asks(t.Context(), rightPane))
		f.shows(screens.Get("size"), 2)
		assert.True(t, f.Asks(t.Context(), rightPane), "a question counts as much as a permission")
		f.shows(screens.Rule(60)+"\n Background tasks\n\n ❯ make test (running)\n\n enter to view · esc to close\n", 1)
		assert.False(t, f.Asks(t.Context(), rightPane), "the user opened this list")
		f.textErr = errAway
		assert.True(t, f.Asks(t.Context(), rightPane))
	})
}

func TestDriver_LeftOverAfterAReport(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		f.shows("Running", 2)
		st := f.status()
		st.Reported = true
		assert.False(t, f.LeftOver(t.Context(), st))
		st.Turn.State = screen.Ended
		assert.True(t, f.LeftOver(t.Context(), st))
		f.shows(screens.Get("described"), 1)
		assert.False(t, f.LeftOver(t.Context(), st), "an agent asks after the turn")
		f.textErr = errAway
		assert.False(t, f.LeftOver(t.Context(), st))
	})
}

func TestDriver_LeftOverWhileAnAllowedCallRuns(t *testing.T) {
	press := func(t *testing.T, f *fake) {
		t.Helper()
		f.moves[[2]string{f.at, "1"}] = "runs"
		f.add("runs", "Running", 2)
		_, err := f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, 0)
		require.NoError(t, err)
	}
	inBubble(t, "the only one", func(t *testing.T, f *fake) {
		f.runs("a")
		f.shows(screens.Get("edit"), 1)
		press(t, f)
		assert.True(t, f.LeftOver(t.Context(), f.status()))
		st := f.status()
		st.Covered = true
		assert.False(t, f.LeftOver(t.Context(), st), "it opened something over its pane")
		f.asks("q", size)
		assert.False(t, f.LeftOver(t.Context(), f.status()))
		f.asks("")
		f.shows(swap(t, screens.Get("edit"), "a.txt", "b.txt"), 1)
		assert.False(t, f.LeftOver(t.Context(), f.status()), "a second prompt under the same call")
		f.shows("Running", 2)
		f.runs("a", "b")
		assert.False(t, f.LeftOver(t.Context(), f.status()), "a later one can wait on another device")
	})
	inBubble(t, "one that came after", func(t *testing.T, f *fake) {
		f.runs("a")
		f.shows(screens.Get("wrapped"), 1)
		f.typed = func(string) { f.runs("a", "b") }
		press(t, f)
		assert.True(t, f.LeftOver(t.Context(), f.status()))
	})
	inBubble(t, "one of several", func(t *testing.T, f *fake) {
		f.runs("a", "b")
		f.shows(screens.Get("wrapped"), 1)
		press(t, f)
		assert.False(t, f.LeftOver(t.Context(), f.status()))
	})
	inBubble(t, "its prompt stayed", func(t *testing.T, f *fake) {
		f.runs("a")
		f.shows(screens.Get("edit"), 1)
		f.moves[[2]string{f.at, "1"}] = "cut"
		f.add("cut", screens.Get("cut_tool"), 1)
		_, err := f.Press(t.Context(), claudeLook(), f.keys(t, claudeLook()).Key, 0)
		require.NoError(t, err)
		f.shows("Running", 2)
		assert.False(t, f.LeftOver(t.Context(), f.status()))
	})
}

func TestDriver_LeftOverOnceItsClaudeWentOn(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		f.shows("Running", 2)
		st := f.status()
		st.WentOn = true
		assert.True(t, f.LeftOver(t.Context(), st))
		f.runs("b")
		st.Turn = f.turn
		assert.True(t, f.LeftOver(t.Context(), st))
		st.Covered = true
		assert.False(t, f.LeftOver(t.Context(), st))
		st.Covered = false
		f.shows(screens.Get("permission"), 1)
		assert.False(t, f.LeftOver(t.Context(), st), "an agent asks")
	})
}

func TestDriver_Drawn(t *testing.T) {
	const idle = "esc to interrupt"
	sized := screens.Get("size")
	for _, tt := range []struct {
		name   string
		screen string
		change func(f *fake, st *screen.Status)
		want   bool
	}{
		{"its dialog", sized, nil, true},
		{"a rule above the dialog", swap(t, sized, screens.Rule(60), "⏺ Bash(report)\n  ⎿  Sizes\n     "+screens.Rule(30)+"\n     S M L\n\n"+screens.Rule(60)), nil, true},
		{"a wrapped foot", swap(t, sized, "esc to cancel", "esc to\n  cancel"), nil, true},
		{"its top out of sight", from(t, sized, "    2. Medium"), nil, true},
		{"the prompt of an agent", screens.Get("permission"), nil, false},
		{"the prompt of an agent, its top out of sight", from(t, screens.Get("permission"), "Do you want to proceed?"), nil, false},
		{"not drawn yet", idle, nil, false},
		{"held for another device", idle, func(_ *fake, st *screen.Status) { st.Blocked = true }, true},
		{"not readable, shown before", "", func(f *fake, st *screen.Status) { f.textErr, st.Asked = errAway, "q" }, true},
		{"not readable", "", func(f *fake, st *screen.Status) { f.textErr, st.Asked = errAway, "older" }, false},
		{"no question", sized, func(_ *fake, st *screen.Status) { st.Turn.Questions = nil }, false},
	} {
		inBubble(t, tt.name, func(t *testing.T, f *fake) {
			f.asks("q", size, toppings)
			f.shows(tt.screen, 2)
			st := f.status()
			if tt.change != nil {
				tt.change(f, &st)
			}
			assert.Equal(t, tt.want, f.Drawn(t.Context(), st))
			assert.Equal(t, strings.HasPrefix(tt.name, "the prompt of an agent"), f.Fronted(t.Context(), leftPane))
		})
	}
}

func TestDriver_Midway(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		panes, look := []screen.Pane{leftPane, rightPane}, otherLook(screen.Codex)
		_, ok := f.Midway(t.Context(), panes)
		assert.False(t, ok)
		_, ok = f.Midway(t.Context(), nil)
		assert.False(t, ok)

		described := screens.Get("described")
		f.shows(described, 1)
		f.add("moved", swap(t, described, "❯ No", "  No", "  Yes", "❯ Yes"), 1)
		f.moves[[2]string{described, down}], f.moves[[2]string{"moved", enter}] = "moved", done
		_, err := f.Press(t.Context(), look, f.keys(t, look).Key, 0)
		require.NoError(t, err)
		at, ok := f.Midway(t.Context(), panes)
		assert.True(t, ok)
		assert.Equal(t, rightPane, at)

		_, err = f.Press(t.Context(), look, f.keys(t, look).Key, 2)
		require.NoError(t, err)
		assert.Equal(t, []string{down, enter}, f.sent)
		_, ok = f.Midway(t.Context(), panes)
		assert.False(t, ok)
		f.shows(described, 1)
		_, ok = f.Midway(t.Context(), panes)
		assert.False(t, ok, "it is forgotten once it was gone")
	})
	inBubble(t, "its pane was closed", func(t *testing.T, f *fake) {
		look := otherLook(screen.Codex)
		f.shows(screens.Get("described"), 1)
		_, err := f.Press(t.Context(), look, f.keys(t, look).Key, 0)
		require.NoError(t, err)
		_, ok := f.Midway(t.Context(), []screen.Pane{leftPane})
		assert.False(t, ok)
	})
}

func TestDriver_Begun(t *testing.T) {
	for _, tt := range []struct {
		name   string
		screen string
		qs     []screen.Question
		want   bool
	}{
		{"as it opened", screens.Get("size"), []screen.Question{size, toppings}, false},
		{"as it opened, with boxes", screens.Toppings{Single: true}.Screen(), []screen.Question{toppings}, false},
		{"alone in its dialog", screens.Fruit(), []screen.Question{fruit}, false},
		{"own words", screens.SizeReply("mine"), []screen.Question{size, toppings}, true},
		{"the field is open and empty", screens.FruitReply(""), []screen.Question{fruit}, true},
		{"a box is ticked", screens.Toppings{Single: true, Olives: true}.Screen(), []screen.Question{toppings}, true},
		{"back at the first one with a later one answered", swap(t, screens.Get("size"), "Toppings ", "Toppings ✔ "), []screen.Question{size, toppings}, true},
		{"the next question is open", screens.Toppings{}.Screen(), []screen.Question{size, toppings}, true},
		{"not on the screen", "Running", []screen.Question{size}, true},
		{"no question", screens.Get("size"), nil, true},
	} {
		inBubble(t, tt.name, func(t *testing.T, f *fake) {
			f.asks("q", tt.qs...)
			f.shows(tt.screen, 2)
			got, err := f.Begun(t.Context(), f.status())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Empty(t, f.sent)
		})
	}
	inBubble(t, "not readable", func(t *testing.T, f *fake) {
		f.asks("q", size)
		f.textErr = errAway
		_, err := f.Begun(t.Context(), f.status())
		require.ErrorIs(t, err, errAway)
	})
}
