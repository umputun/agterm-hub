package board

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/board/questions"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
)

const errOnePick = store.RefusedError("Each question needs one answer")

const errNotAsked = store.RefusedError("That question was already answered or withdrawn")

const decidesItself = "the session decides itself"

// cHeld has the Claude of a task open a question dialog that its hook holds and whose screen cannot be read. An answer
// has the session go on.
func cHeld(b *bench, t store.Task, asked ...agents.Question) *agents.Pending {
	b.t.Helper()
	cDialog(b, t, asked...)
	b.prompts[t.Pane] = screen.Prompt{Error: "something lies over it"}
	h := &agents.Pending{ID: "ask1", Call: "ask1", Questions: asked, At: b.live.Now()}
	b.coder.PendingFunc = func(conversation string) (agents.Pending, bool) {
		return *h, conversation == t.Conversation && h.ID != ""
	}
	b.coder.DropFunc = func(id string) {
		assert.Equal(b.t, h.ID, id)
		h.ID = ""
	}
	b.coder.AnswerFunc = func(id string, _ []agents.Answer) error {
		if h.ID != id {
			return agents.ErrNotHeld
		}
		h.ID = ""
		b.works(t)
		return nil
	}
	b.round()
	return h
}

func cShown(b *bench, id int64) *screen.Ask {
	b.t.Helper()
	d, err := b.Details(b.ctx(), id)
	require.NoError(b.t, err)
	return d.(details).Prompt.Ask
}

func cSeveral(q agents.Question) agents.Question { q.Multi = true; return q }

func TestWindow_HeldQuestionIsAnsweredThroughItsHook(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cHeld(b, task, cQuestion("Which?", "a", "b"), cSeveral(cQuestion("What else?", "docs", "tests", "nothing")), cQuestion("And?"))
		ask := cShown(b, task.ID)
		require.NotNil(t, ask)
		assert.Equal(t, []string{"docs", "tests", "nothing"}, ask.Questions[1].Options)
		assert.Equal(t, []string{}, ask.Questions[2].Options)
		assert.Equal(t, ask.Key, cShown(b, task.ID).Key)

		picks := []questions.Pick{{Choices: []int{1}}, {Choices: []int{1, 0}, Text: "a changelog"}, {Text: "the first line\nand the second one"}}
		res, err := b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: ask.Key, Picks: picks})
		require.NoError(t, err)
		assert.Equal(t, string(screen.Resolved), res)
		require.Len(t, b.coder.AnswerCalls(), 1)
		assert.Equal(t, "ask1", b.coder.AnswerCalls()[0].ID)
		assert.Equal(t, []agents.Answer{{Choices: []int{1}}, {Choices: []int{0, 1}, Text: "a changelog"}, {Text: "the first line\nand the second one"}},
			b.coder.AnswerCalls()[0].Answers)
		assert.Empty(t, b.dialogs.AnswerCalls())
		assert.Equal(t, rows.Working, b.rowAt(task.ID).State)
	})
}

func TestWindow_AnswerGoesOnlyToTheHeldQuestionThatWasSeen(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		picks []questions.Pick
		other bool
		want  error
	}{
		{"another question", []questions.Pick{{Choices: []int{0}}}, true, errNotAsked},
		{"no answer", []questions.Pick{{Text: "  "}}, false, errOnePick},
		{"two answers", []questions.Pick{{Choices: []int{0, 1}}}, false, errOnePick},
		{"too few answers", nil, false, errOnePick},
		{"an unknown option", []questions.Pick{{Choices: []int{2}}}, false, store.RefusedError("An answer names an option the question does not have")},
		{"one before the first", []questions.Pick{{Choices: []int{-1}}}, false, store.RefusedError("An answer names an option the question does not have")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				h := cHeld(b, task, cQuestion("Which?", "a", "b"))
				seen := cShown(b, task.ID).Key
				if tt.other {
					h.ID = "ask2"
					b.turns[b.claudes[task.Pane]].Ask.ID = "ask2"
				}
				_, err := b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: seen, Picks: tt.picks})
				require.ErrorIs(t, err, tt.want)
				assert.Empty(t, b.coder.AnswerCalls())
				assert.Empty(t, b.dialogs.AnswerCalls())
				assert.False(t, b.IsAnswered(task.ID))
			})
		})
	}
}

func TestWindow_AChangedOptionTakesTheOldFormAway(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(o *agents.Option){
		"its label":          func(o *agents.Option) { o.Label = "c" },
		"what is said of it": func(o *agents.Option) { o.About = "deletes all" },
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				h := cHeld(b, task, cQuestion("Which?", "a", "b"))
				seen := cShown(b, task.ID).Key
				change(&h.Questions[0].Options[1])
				_, err := b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: seen, Picks: []questions.Pick{{Choices: []int{1}}}})
				require.ErrorIs(t, err, errNotAsked)
				assert.Empty(t, b.coder.AnswerCalls())
			})
		})
	}
}

func TestWindow_HeldQuestionIsAnsweredOnce(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		h := cHeld(b, task, cQuestion("Which?", "a", "b"))
		req := questions.Answer{Task: task.ID, Key: cShown(b, task.ID).Key, Picks: []questions.Pick{{Choices: []int{0}}}}
		b.coder.AnswerFunc = func(string, []agents.Answer) error { h.ID = ""; return nil }
		res, err := b.Answer(b.ctx(), req)
		require.NoError(t, err)
		assert.Equal(t, string(screen.Sent), res, "its log still has the question")
		b.prompts[task.Pane] = screen.Prompt{Ask: &screen.Ask{Key: "dialog1"}}
		for _, key := range []string{req.Key, "dialog1"} {
			req.Key = key
			_, err = b.Answer(b.ctx(), req)
			require.ErrorIs(t, err, store.RefusedError("An answer was already given there. Check the session"))
		}
		assert.Len(t, b.coder.AnswerCalls(), 1)
		assert.Empty(t, b.dialogs.AnswerCalls())

		b.turns[b.claudes[task.Pane]].Ask.ID = "ask2"
		_, err = b.Answer(b.ctx(), req)
		require.NoError(t, err, "the next one is answered with keys")
		assert.Len(t, b.dialogs.AnswerCalls(), 1)
	})
}

// no hook tells of an answer that was given in the terminal.
func TestWindow_HeldQuestionThatWasAnsweredInItsSessionIsLetGo(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		h := cHeld(b, task, cQuestion("Which?", "a", "b"))
		seen := cShown(b, task.ID).Key
		turn := agents.Turn{State: agents.Running, Started: h.At - 3600, Results: map[string]bool{h.Call: true}}
		b.turns[b.claudes[task.Pane]] = &turn
		b.dialogs.AnswerFunc = func(context.Context, screen.Look, string, []screen.Pick) (screen.Result, error) {
			return "", errNotAsked
		}
		_, err := b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: seen, Picks: []questions.Pick{{Choices: []int{0}}}})
		require.ErrorIs(t, err, errNotAsked)
		assert.Len(t, b.coder.DropCalls(), 1)
		assert.Empty(t, b.coder.AnswerCalls())
	})
}

func TestWindow_QuestionItsHookNamesOtherwiseIsKnownByItsWords(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		h := cHeld(b, task, cQuestion("Which?", "a", "b"))
		h.ID, h.Call = "random", ""
		require.NotNil(t, cShown(b, task.ID))
		b.turns[b.claudes[task.Pane]].Ask.Questions = []agents.Question{cQuestion("Another?", "a", "b")}
		assert.Nil(t, cShown(b, task.ID))
		assert.Empty(t, b.coder.DropCalls())
	})
}

func TestWindow_AnswerTheSessionDidNotGetIsRefused(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		cHeld(b, task, cQuestion("Which?", "a (Recommended)", "b"))
		b.coder.AnswerFunc = func(string, []agents.Answer) error { return agents.ErrNotHeld }
		_, err := b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: cShown(b, task.ID).Key, Picks: []questions.Pick{{Choices: []int{0}}}})
		require.ErrorIs(t, err, errNotAsked)
		b.round()
		cOver(b, task.ID)
		assert.Equal(t, "failed", cClock(b, task.ID))
		assert.Empty(t, cAnswers(b, task.ID), "nothing went out")
		assert.Len(t, b.coder.AnswerCalls(), 2)
		assert.Empty(t, b.dialogs.AnswerCalls())
	})
}

func TestPilot_HeldQuestionIsAnsweredThroughItsHookOnce(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		cHeld(b, task, cQuestion("Which?", "a", "b (Recommended)"), cQuestion("How?", "x", "y"))
		cOver(b, task.ID)
		cPass(b, 15)
		require.Len(t, b.coder.AnswerCalls(), 1)
		assert.Equal(t, []agents.Answer{{Choices: []int{1}}, {Text: b.wordsFor("claude").Decide()}}, b.coder.AnswerCalls()[0].Answers)
		assert.Empty(t, b.dialogs.AnswerCalls())
		assert.Equal(t, []string{"settled b · " + decidesItself}, cAnswers(b, task.ID))
	})
}

func TestPilot_QuestionTheUserBeganInItsSessionWaitsAlsoWhenHeld(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		b.dialogs.BegunFunc = func(context.Context, screen.Status) (bool, error) { return true, nil }
		cHeld(b, task, cQuestion("Which?", "a", "b (Recommended)"))
		cPass(b, 15)
		assert.Empty(t, cClock(b, task.ID))
		assert.Empty(t, b.coder.AnswerCalls())
	})
}

func TestWindow_HeldQuestionIsClosedOnItsScreen(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cHeld(b, task, cQuestion("Which?", "a", "b"))
		ask := *cShown(b, task.ID)
		require.ErrorIs(t, b.CloseCard(b.ctx(), questions.Close{Task: task.ID, Key: ask.Key}), errNotClosed)
		assert.Empty(t, b.dialogs.CloseCalls())

		shown := ask
		shown.Key = "dialog1"
		b.prompts[task.Pane] = screen.Prompt{Ask: &shown}
		b.dialogs.CloseFunc = func(context.Context, screen.Look, string) (bool, error) {
			turn := b.turns[b.claudes[task.Pane]]
			turn.State, turn.Ended, turn.Unanswered, turn.Ask = agents.Stopped, b.live.Now(), turn.Ask.Questions, nil
			return true, nil
		}
		require.NoError(t, b.CloseCard(b.ctx(), questions.Close{Task: task.ID, Key: ask.Key}))
		require.Len(t, b.dialogs.CloseCalls(), 1)
		assert.Equal(t, "dialog1", b.dialogs.CloseCalls()[0].Key)
		assert.NotZero(t, cTask(b, task.ID).Need)
	})
}

func TestWindow_HeldQuestionIsClosedAlsoWhenItsPaneIsTooSmallForIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cHeld(b, task, cQuestion("Which?", "a", "b"))
		key := cShown(b, task.ID).Key
		b.prompts[task.Pane] = screen.Prompt{Keys: &screen.Keys{Key: "rows"}}
		require.ErrorIs(t, b.CloseCard(b.ctx(), questions.Close{Task: task.ID, Key: "another"}), errNotClosed)
		require.NoError(t, b.CloseCard(b.ctx(), questions.Close{Task: task.ID, Key: key}))
		require.Len(t, b.dialogs.CloseCalls(), 1)
		assert.Equal(t, "rows", b.dialogs.CloseCalls()[0].Key)
	})
}

func TestWindow_ThePromptOfAnAgentComesBeforeAHeldQuestion(t *testing.T) {
	// only the question was on the page, and its session stood still
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cHeld(b, task, cQuestion("Which?", "a", "b"))
		b.dialogs.FrontedFunc = func(_ context.Context, p screen.Pane) bool { return p.ID == task.Pane }
		b.drawn = false
		b.prompts[task.Pane] = screen.Prompt{Keys: &screen.Keys{Key: "agent"}}
		b.round()
		d, err := b.Details(b.ctx(), task.ID)
		require.NoError(t, err)
		assert.Nil(t, d.(details).Prompt.Ask)
		require.NotNil(t, d.(details).Prompt.Keys)
		assert.Equal(t, "agent", d.(details).Prompt.Keys.Key)
		_, err = b.Press(b.ctx(), task.ID, "agent", 1)
		require.NoError(t, err)
		assert.Len(t, b.dialogs.PressCalls(), 1)

		b.dialogs.FrontedFunc, b.drawn = func(context.Context, screen.Pane) bool { return false }, true
		b.round()
		assert.NotNil(t, cShown(b, task.ID))
	})
}
