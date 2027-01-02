package screen_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agents/screen/internal/screens"
)

func (f *fake) step(from, keys, to string) { f.moves[[2]string{from, keys}] = to }

func (f *fake) screensAre(byName map[string]string) {
	for name, text := range byName {
		f.add(name, text, 2)
	}
}

func (f *fake) answer(t *testing.T, picks ...screen.Pick) (screen.Result, error) {
	t.Helper()
	got, err := f.Read(t.Context(), claudeLook())
	require.NoError(t, err)
	require.NotNil(t, got.Ask, got.Error)
	res, err := f.Answer(t.Context(), claudeLook(), got.Key(), picks)
	return res, err //nolint:wrapcheck // the test looks at the error as it is
}

func TestDriver_AnswerTwoQuestions(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.screensAre(map[string]string{"size": screens.Get("size"), "t0": screens.Toppings{}.Screen(), "t1": screens.Toppings{Cheese: true}.Screen(),
			"t2": screens.Toppings{Cheese: true, Basil: true}.Screen(), "review": screens.Review("Large", "Cheese, Basil")})
		f.step("size", "3", "t0")
		f.step("t0", "1", "t1")
		f.step("t1", "3", "t2")
		f.step("t2", right, "review")
		f.step("review", "1", done)
		f.at = "size"
		got, err := f.answer(t, screen.Pick{Choices: []int{2}}, screen.Pick{Choices: []int{2, 0}})
		require.NoError(t, err)
		assert.Equal(t, screen.Resolved, got)
		assert.Equal(t, []string{"3", "1", "3", right, "1"}, f.sent)
	})
}

func TestDriver_AnswerGoesOnWhenThePageIsClosed(t *testing.T) {
	inBubble(t, "a question", func(t *testing.T, f *fake) {
		ctx, cancel := context.WithCancel(t.Context())
		f.asks("q", size, toppings)
		f.screensAre(map[string]string{"size": screens.Get("size"), "t0": screens.Toppings{}.Screen(), "t1": screens.Toppings{Cheese: true}.Screen(),
			"review": screens.Review("Large", "Cheese")})
		f.step("size", "3", "t0")
		f.step("t0", "1", "t1")
		f.step("t1", right, "review")
		f.step("review", "1", done)
		f.at = "size"
		f.typed = func(string) { cancel() }
		form, err := f.Read(ctx, claudeLook())
		require.NoError(t, err)
		_, err = f.Answer(ctx, claudeLook(), form.Key(), []screen.Pick{{Choices: []int{2}}, {Choices: []int{0}}})
		require.NoError(t, err)
		assert.Equal(t, done, f.at)
	})
	inBubble(t, "a permission", func(t *testing.T, f *fake) {
		ctx, cancel := context.WithCancel(t.Context())
		f.turn.Calls = []screen.Call{{ID: "b", Command: touch}}
		f.shows(screens.Get("permission"), 1)
		f.typed = func(string) {
			f.at = "runs"
			cancel()
		}
		f.add("runs", "Running", 2)
		form, err := f.Read(ctx, claudeLook())
		require.NoError(t, err)
		_, err = f.Permit(ctx, claudeLook(), form.Key(), 0)
		require.NoError(t, err)
		assert.True(t, f.LeftOver(t.Context(), f.status()))
	})
}

func TestDriver_AnswerBoxesReadsTheTicksThereAre(t *testing.T) {
	setUp := func(f *fake) {
		f.asks("q", toppings)
		f.screensAre(map[string]string{"co": screens.Toppings{Single: true, Cheese: true, Olives: true}.Screen(), "c": screens.Toppings{Single: true, Cheese: true}.Screen(),
			"cb": screens.Toppings{Single: true, Cheese: true, Basil: true}.Screen(), "submit": screens.Toppings{Single: true, Cheese: true, Basil: true, Submit: true}.Screen()})
		f.step("co", "2", "c")
		f.step("c", "3", "cb")
		f.step("cb", right, "submit")
		f.step("submit", enter, done)
		f.at = "co"
	}
	pick := screen.Pick{Choices: []int{0, 2}}
	inBubble(t, "", func(t *testing.T, f *fake) {
		setUp(f)
		got, err := f.answer(t, pick)
		require.NoError(t, err)
		assert.Equal(t, screen.Resolved, got)
		assert.Equal(t, []string{"2", "3", right, enter}, f.sent)
	})
	for name, change := range map[string]func(f *fake){
		"a box changed on the last row": func(f *fake) { f.add("submit", screens.Toppings{Single: true, Cheese: true, Submit: true}.Screen(), 2) },
		"the cursor did not go there":   func(f *fake) { delete(f.moves, [2]string{"cb", right}) },
	} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			setUp(f)
			change(f)
			_, err := f.answer(t, pick)
			refused(t, err, "did not go to the last row of its question", true)
			assert.Equal(t, []string{"2", "3", right}, f.sent)
		})
	}
	inBubble(t, "a box that does not follow", func(t *testing.T, f *fake) {
		setUp(f)
		delete(f.moves, [2]string{"co", "2"})
		_, err := f.answer(t, pick)
		refused(t, err, "the session's checkboxes do not match your choices", true)
	})
	inBubble(t, "another question between two ticks", func(t *testing.T, f *fake) {
		setUp(f)
		f.add("c", screens.Get("size"), 2)
		_, err := f.answer(t, pick)
		refused(t, err, `the session is not showing "Pick toppings" right now`, true)
		assert.Equal(t, []string{"2"}, f.sent)
	})
}

func TestDriver_AnswerBoxesInOwnWords(t *testing.T) {
	const own = "neither one, 2 plain"
	toField := down + down + down
	setUp := func(f *fake, olives bool) {
		f.asks("q", toppings)
		f.screensAre(map[string]string{"t": screens.Toppings{Single: true}.Screen(), "o": screens.Toppings{Single: true, Olives: true}.Screen(),
			"below": screens.Toppings{Single: true, Submit: true}.Screen(), "field": screens.Toppings{Single: true, Olives: olives, Field: true}.Screen(),
			"own":    screens.Toppings{Single: true, Olives: olives, Field: true, Own: own}.Screen(),
			"submit": screens.Toppings{Single: true, Olives: olives, Submit: true, Own: own}.Screen()})
		f.step("t", "2", "o")
		f.step("t", toField, "field")
		f.step("o", toField, "field")
		f.step("below", up, "field")
		f.step("field", own, "own")
		f.step("own", enter, "submit")
		f.step("submit", enter, done)
		f.at = "t"
	}
	for name, tt := range map[string]struct {
		at    string
		picks []int
		want  []string
	}{"none of them": {"t", nil, []string{toField, own, enter, enter}}, "with an option": {"t", []int{1}, []string{"2", toField, own, enter, enter}},
		"with the cursor on the last row": {"below", nil, []string{up, own, enter, enter}}} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			setUp(f, tt.picks != nil)
			f.at = tt.at
			got, err := f.answer(t, screen.Pick{Choices: tt.picks, Text: own})
			require.NoError(t, err)
			assert.Equal(t, screen.Resolved, got)
			assert.Equal(t, tt.want, f.sent)
		})
	}
	inBubble(t, "the box of the words was cleared meanwhile", func(t *testing.T, f *fake) {
		setUp(f, true)
		f.add("submit", screens.Toppings{Single: true, Olives: true, Submit: true}.Screen(), 2)
		_, err := f.answer(t, screen.Pick{Choices: []int{1}, Text: own})
		refused(t, err, "last row", true)
		assert.Equal(t, []string{"2", toField, own, enter}, f.sent)
	})
	inBubble(t, "beside another question", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.screensAre(map[string]string{"size": screens.Get("size"), "t": screens.Toppings{}.Screen(), "field": screens.Toppings{Field: true}.Screen(),
			"own": screens.Toppings{Own: own, Field: true}.Screen(), "next": screens.Toppings{Own: own, Submit: true}.Screen(), "review": screens.Review("Large", `"`+own+`"`)})
		f.step("size", "3", "t")
		f.step("t", toField, "field")
		f.step("field", own, "own")
		f.step("own", enter, "next")
		f.step("next", enter, "review")
		f.step("review", "1", done)
		f.at = "size"
		_, err := f.answer(t, screen.Pick{Choices: []int{2}}, screen.Pick{Text: own})
		require.NoError(t, err)
		assert.Equal(t, []string{"3", toField, own, enter, enter, "1"}, f.sent)
	})
}

func TestDriver_AnswerInOwnWords(t *testing.T) {
	const own = "a ripe mango"
	setUp := func(f *fake) {
		f.asks("q", fruit)
		f.screensAre(map[string]string{"q": screens.Fruit(), "open": screens.FruitReply(""), "typed": screens.FruitReply(own), "draft": screens.FruitReply("half a draft")})
		f.step("q", "3", "open")
		f.step("open", own, "typed")
		f.step("typed", enter, done)
		f.at = "q"
	}
	inBubble(t, "", func(t *testing.T, f *fake) {
		setUp(f)
		got, err := f.answer(t, screen.Pick{Choices: []int{0}, Text: " " + own + " "})
		require.NoError(t, err)
		assert.Equal(t, screen.Resolved, got)
		assert.Equal(t, []string{"3", own, enter}, f.sent)
	})
	inBubble(t, "never over a draft", func(t *testing.T, f *fake) {
		setUp(f)
		f.step("q", "3", "draft")
		_, err := f.answer(t, screen.Pick{Text: own})
		refused(t, err, "the session's reply box was not empty, so nothing was typed", true)
		assert.Equal(t, []string{"3"}, f.sent)
	})
	inBubble(t, "never sent when the box shows something else", func(t *testing.T, f *fake) {
		setUp(f)
		f.step("open", own, "draft")
		_, err := f.answer(t, screen.Pick{Text: own})
		refused(t, err, "your reply was typed but not sent, because the box shows something else", true)
		assert.Equal(t, []string{"3", own}, f.sent)
	})
	// the next question was read before the session had drawn it, which left the rest unanswered for good
	inBubble(t, "waits for the next question", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.screensAre(map[string]string{"size": screens.Get("size"), "open": screens.SizeReply(""), "typed": screens.SizeReply("size 42"), "t0": screens.Toppings{}.Screen(),
			"t1": screens.Toppings{Cheese: true}.Screen(), "review": screens.Review("size 42", "Cheese")})
		f.step("size", "4", "open")
		f.step("open", "size 42", "typed")
		f.step("t0", "1", "t1")
		f.step("t1", right, "review")
		f.step("review", "1", done)
		f.at = "size"
		f.typed = func(keys string) {
			if keys == enter {
				f.after(300*time.Millisecond, func() { f.at = "t0" })
			}
		}
		_, err := f.answer(t, screen.Pick{Text: "size 42"}, screen.Pick{Choices: []int{0}})
		require.NoError(t, err)
		assert.Equal(t, []string{"4", "size 42", enter, "1", right, "1"}, f.sent)
	})
}

func TestDriver_AnswerIsRefused(t *testing.T) {
	inBubble(t, "on another screen, and can be tried again", func(t *testing.T, f *fake) {
		f.asks("q", size)
		f.shows(screens.Get("size"), 2)
		form, err := f.Read(t.Context(), claudeLook())
		require.NoError(t, err)
		f.shows(screens.Toppings{}.Screen(), 2)
		_, err = f.Answer(t.Context(), claudeLook(), form.Key(), []screen.Pick{{Choices: []int{0}}})
		refused(t, err, "is not showing", false)
		left, err := os.ReadDir(f.claims)
		require.NoError(t, err)
		assert.Empty(t, left)

		f.shows(screens.Get("size"), 2)
		_, err = f.Answer(t.Context(), claudeLook(), "another", []screen.Pick{{Choices: []int{0}}})
		refused(t, err, "that question was already answered or withdrawn", false)
		f.turn.Conversation = "/home/user/b.jsonl"
		_, err = f.Answer(t.Context(), claudeLook(), form.Key(), []screen.Pick{{Choices: []int{0}}})
		refused(t, err, "That conversation ended", false)
		assert.Empty(t, f.sent)
	})
	inBubble(t, "when it does not show the answers at its last step", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.screensAre(map[string]string{"size": screens.Get("size"), "t0": screens.Toppings{}.Screen(), "t1": screens.Toppings{Cheese: true}.Screen(), "review": screens.Review("Large", "Olives")})
		f.step("size", "3", "t0")
		f.step("t0", "1", "t1")
		f.step("t1", right, "review")
		f.at = "size"
		_, err := f.answer(t, screen.Pick{Choices: []int{2}}, screen.Pick{Choices: []int{0}})
		refused(t, err, "the session did not show its review step", true)
		assert.Equal(t, []string{"3", "1", right}, f.sent)
	})
	inBubble(t, "when the question went meanwhile", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.shows(screens.Get("size"), 2)
		f.typed = func(string) { f.turn.AskID = "q2" }
		_, err := f.answer(t, screen.Pick{Choices: []int{2}}, screen.Pick{Choices: []int{0}})
		refused(t, err, "the question was answered or withdrawn meanwhile; open the session", true)
	})
	inBubble(t, "the second time, also after a restart", func(t *testing.T, f *fake) {
		f.asks("q", size)
		f.shows(screens.Get("size"), 2)
		got, err := f.answer(t, screen.Pick{Choices: []int{0}})
		require.NoError(t, err)
		assert.Equal(t, screen.Sent, got)
		f.Driver = screen.New(f.term, turnsOf(f), f.claims)
		_, err = f.answer(t, screen.Pick{Choices: []int{0}})
		refused(t, err, "an answer was already attempted here; check the session", true)
		assert.Equal(t, []string{"1"}, f.sent)
	})
}

func TestDriver_AnswerHasToFitTheQuestions(t *testing.T) {
	good := screen.Pick{Choices: []int{0}}
	for name, tt := range map[string]struct {
		picks []screen.Pick
		want  string
	}{
		"one missing":         {[]screen.Pick{good}, "one answer per question is required"},
		"two choices":         {[]screen.Pick{{Choices: []int{0, 1}}, good}, "pick one option for: Pick a size"},
		"none":                {[]screen.Pick{{}, good}, "pick one option for: Pick a size"},
		"none of several":     {[]screen.Pick{good, {}}, "pick at least one option for: Pick toppings"},
		"no such option":      {[]screen.Pick{{Choices: []int{5}}, good}, "an answer names an option the question does not have"},
		"none beside words":   {[]screen.Pick{good, {Choices: []int{-1}, Text: "x"}}, "an answer names an option the question does not have"},
		"two lines":           {[]screen.Pick{{Text: "a\nb"}, good}, "the reply must be a single line with no control characters"},
		"a key in it":         {[]screen.Pick{{Text: "a\x1bb"}, good}, "the reply must be a single line with no control characters"},
		"too long":            {[]screen.Pick{{Text: strings.Repeat("é", 501)}, good}, "the reply is longer than 500 characters"},
		"nothing but a space": {[]screen.Pick{{Text: " "}, good}, "the reply is empty"},
	} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			f.asks("q", size, toppings)
			f.shows(screens.Get("size"), 2)
			_, err := f.answer(t, tt.picks...)
			refused(t, err, tt.want, false)
			assert.Empty(t, f.sent)
		})
	}
}

func TestDriver_Permit(t *testing.T) {
	setUp := func(t *testing.T, f *fake) string {
		t.Helper()
		f.turn.Calls = []screen.Call{{ID: "b", Command: touch}}
		f.shows(screens.Get("permission"), 1)
		got, err := f.Read(t.Context(), claudeLook())
		require.NoError(t, err)
		require.NotNil(t, got.Permission)
		return got.Key()
	}
	inBubble(t, "", func(t *testing.T, f *fake) {
		key := setUp(t, f)
		f.step(f.at, "4", done)
		got, err := f.Permit(t.Context(), claudeLook(), key, 3)
		require.NoError(t, err)
		assert.Equal(t, screen.Resolved, got)
		assert.Equal(t, []string{"4"}, f.sent)
	})
	for name, tt := range map[string]struct {
		after string
		runs  bool
	}{"it runs": {"Running", true}, "its prompt stayed": {from(t, screens.Get("permission"), "Do you want to proceed?"), false}, "nothing to see": {" ", false}} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			key := setUp(t, f)
			f.add("after", tt.after, 1)
			f.step(f.at, "1", "after")
			got, err := f.Permit(t.Context(), claudeLook(), key, 0)
			require.NoError(t, err)
			assert.Equal(t, screen.Sent, got)
			f.shows("Running", 2)
			assert.Equal(t, tt.runs, f.LeftOver(t.Context(), f.status()))
		})
	}
	for name, tt := range map[string]struct {
		change func(f *fake, key *string, choice *int)
		want   string
	}{
		"another prompt":      {func(_ *fake, key *string, _ *int) { *key = "another" }, "the session no longer shows that prompt"},
		"gone":                {func(f *fake, _ *string, _ *int) { f.shows("Running", 2) }, "the session no longer shows that prompt"},
		"no such option":      {func(_ *fake, _ *string, choice *int) { *choice = 4 }, "that option is not on the prompt"},
		"an edit":             {func(f *fake, _ *string, _ *int) { f.turn.Calls[0].Command = "" }, "the session's prompt changed; check it in the session"},
		"over":                {func(f *fake, _ *string, _ *int) { f.turn.State = screen.Ended }, "the session's prompt changed; check it in the session"},
		"changed while read":  {func(f *fake, _ *string, _ *int) { f.onRead(func() { f.runs("c") }) }, "the session's prompt changed while sending"},
		"finished while read": {func(f *fake, _ *string, _ *int) { f.onRead(func() { f.turn.State = screen.Ended }) }, "the session's prompt changed; check it"},
	} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			key, choice := setUp(t, f), 0
			tt.change(f, &key, &choice)
			_, err := f.Permit(t.Context(), claudeLook(), key, choice)
			refused(t, err, tt.want, false)
			assert.Empty(t, f.sent)
		})
	}
	inBubble(t, "twice", func(t *testing.T, f *fake) {
		key := setUp(t, f)
		_, err := f.Permit(t.Context(), claudeLook(), key, 0)
		require.NoError(t, err)
		_, err = f.Permit(t.Context(), claudeLook(), key, 0)
		refused(t, err, "an answer was already attempted here", true)
		assert.Equal(t, []string{"1"}, f.sent)
	})
	inBubble(t, "with a key that did not go out", func(t *testing.T, f *fake) {
		key := setUp(t, f)
		f.term.TypeFunc = func(context.Context, screen.Pane, string) error { return errAway }
		_, err := f.Permit(t.Context(), claudeLook(), key, 0)
		refused(t, err, "no answer", true)
		require.ErrorIs(t, err, errAway)
	})
}
