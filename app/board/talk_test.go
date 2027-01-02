package board

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

// bNotes has the supervisor say something about work to a text typed in Tasks.
func (b *bench) bNotes(about int64, text string, stays bool) {
	b.t.Helper()
	kind := ""
	if stays {
		kind = store.StateOpen
	}
	b.bSaid(kind, text, about)
	require.NoError(b.t, ignoreRefused(b.Store.FinishEntry(b.ctx(), b.id, about)))
}

func ignoreRefused(err error) error {
	if store.IsRefused(err) {
		return nil
	}
	return err
}

func bSaidTexts(said []saidText) []string {
	res := make([]string, len(said))
	for i, s := range said {
		res[i] = s.Text
	}
	return res
}

func TestWindow_TasksShowsWhatWasSaidToTheLastTextAlone(t *testing.T) {
	inWindow(t, func(b *bench) {
		first := b.bTyped("fix the page")
		b.bNotes(first, "It started.", false)
		b.bNotes(first, "Which project?", true)
		shown := b.shows(StateQuery{})
		assert.Equal(t, []string{"It started.", "Which project?"}, bSaidTexts(shown.Said))
		assert.Equal(t, []bool{false, true}, []bool{shown.Said[0].Stays, shown.Said[1].Stays})
		assert.Empty(t, shown.Given)

		require.NoError(t, b.HideSaid(b.ctx(), shown.Said[0].ID))
		assert.Equal(t, []string{"Which project?"}, bSaidTexts(b.shows(StateQuery{}).Said))

		second := b.bTyped("the app")
		shown = b.shows(StateQuery{})
		assert.Empty(t, shown.Said)
		require.Len(t, shown.Given, 1)
		assert.Equal(t, givenText{ID: second, Text: "the app", State: store.StateOpen, At: shown.Given[0].At}, shown.Given[0])
	})
}

func TestWindow_QuestionTypedInTasksIsAChatWithItsAnswer(t *testing.T) {
	inWindow(t, func(b *bench) {
		first := b.bTyped("what is open?")
		require.NoError(t, b.Store.AnswerQuestion(b.ctx(), b.id, first, "Three things."))
		b.round()
		shown := b.shows(StateQuery{Chat: 1})
		require.Len(t, shown.Said, 1)
		assert.Equal(t, int64(1), shown.Said[0].Chat)
		assert.Empty(t, shown.Given)
		require.Len(t, shown.Chats, 1)
		assert.Equal(t, "what is open?", shown.Chats[0].Title)
		assert.Equal(t, "Three things.", shown.Chats[0].Answer.Text)
		assert.Len(t, shown.Talk.Lines, 2)

		time.Sleep(time.Second)
		second := b.bTyped("and how old?")
		require.NoError(t, b.Store.AnswerQuestion(b.ctx(), b.id, second, "A week."))
		require.NoError(t, b.Store.FinishEntry(b.ctx(), b.id, second))
		assert.Equal(t, []string{"A week."}, bSaidTexts(b.shows(StateQuery{}).Said))
		require.NoError(t, b.ClearChat(b.ctx(), 2))
		shown = b.shows(StateQuery{Chat: 2})
		assert.Empty(t, shown.Said, "the older answer comes up again")
		assert.Empty(t, shown.Talk.Lines)
		require.Len(t, shown.Chats, 1)
		assert.Equal(t, int64(1), shown.Chats[0].ID)
	})
}

func TestWindow_ChatOfTheNewestQuestionComesFirst(t *testing.T) {
	inWindow(t, func(b *bench) {
		order := func() []int64 {
			chats := b.shows(StateQuery{}).Chats
			res := make([]int64, len(chats))
			for i, c := range chats {
				res[i] = c.ID
			}
			return res
		}
		first, one := b.bAsks("one", 0)
		_, two := b.bAsks("two", 0)
		assert.Equal(t, []int64{two, one}, order())
		b.bSaid(store.KindAnswer, "well", first)
		assert.Equal(t, []int64{two, one}, order(), "an answer moves nothing")
		b.bAsks("one more", one)
		assert.Equal(t, []int64{one, two}, order())
		require.Error(t, b.ClearChat(b.ctx(), two), "its question is still open")
	})
}
