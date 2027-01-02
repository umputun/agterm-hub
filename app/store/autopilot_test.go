package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var autoAnswer = AutoAnswer{Asked: "Which one?", Choice: "A", Text: "take A"}

// asked is a task at work with an open question.
func (e *env) asked() Task {
	e.t.Helper()
	e.working()
	return e.report(KindNeed, "Which one?", "")
}

func (e *env) pilotLine() Entry {
	e.t.Helper()
	return e.line(Filter{Kinds: []string{KindPilot}})
}

func (e *env) takeAnswer(task Task) string {
	e.t.Helper()
	id, err := e.TakeAnswer(e.ctx(), task, autoAnswer)
	require.NoError(e.t, err)
	return id
}

func (e *env) answersItself(task Task) bool {
	e.t.Helper()
	res, err := e.AnswersItself(e.ctx(), task)
	require.NoError(e.t, err)
	return res
}

func TestStore_TheSwitchIsKeptByWindow(t *testing.T) {
	e := newEnv(t)
	for _, on := range []bool{true, true, false, false} {
		e.do(e.SetAutopilot(e.ctx(), "W1", on))
		for window, want := range map[string]bool{"W1": on, "W2": false} {
			got, err := e.Autopilot(e.ctx(), window)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		}
	}
}

func TestStore_AConversationIsToldWhenTheAutopilotOfItsTaskTurned(t *testing.T) {
	yes, no := 1, -1
	sql := func(query string, args ...any) func(*env, Task) {
		return func(e *env, _ Task) {
			_, err := e.write.Exec(query, args...)
			e.do(err)
		}
	}
	own := func(pilot *int) func(*env, Task) {
		return func(e *env, t Task) { e.do(e.ChangeTask(e.ctx(), t.ID, Change{Pilot: pilot})) }
	}
	for _, tt := range []struct {
		name     string
		on, told bool
		text     bool
		change   func(*env, Task)
		want     PilotTurn
	}{
		{name: "off"},
		{name: "on", on: true, want: PilotOn},
		{name: "on and told", on: true, told: true},
		{name: "off again", told: true, want: PilotOff},
		{name: "on by itself", change: own(&yes), want: PilotOn},
		{name: "taken over", on: true, told: true, change: own(&no), want: PilotOff},
		{name: "never told of it", on: true, change: own(&no)},
		{name: "paused", on: true, change: sql("UPDATE tasks SET stage = ?", StagePaused)},
		{name: "stopped by the user", on: true, change: sql("UPDATE tasks SET stage = ?", StageHalted)},
		{name: "finished", on: true, change: sql("UPDATE tasks SET result = 1")},
		{name: "finished and goes on", on: true, text: true, change: sql("UPDATE tasks SET result = 1"), want: PilotOn},
		{name: "with a question", on: true, change: sql("UPDATE tasks SET need = 1")},
		{name: "with an answer to it", on: true, text: true, change: sql("UPDATE tasks SET need = 1"), want: PilotOn},
		{name: "waiting", told: true, change: sql("UPDATE tasks SET stage = ?", StageWaiting)},
		{name: "it never got its first text", on: true, change: sql("UPDATE log SET state = ?", StateFailed)},
		{name: "that comes with another text", on: true, text: true, change: sql("UPDATE log SET state = ?", StateFailed), want: PilotOn},
		{name: "in a new conversation", on: true, told: true, change: sql("UPDATE piloted SET conversation = 'C0'"), want: PilotOn},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			task := e.working()
			e.do(e.SetAutopilot(e.ctx(), "W1", tt.on))
			if tt.told {
				e.do(e.TellPilot(e.ctx(), task.Conversation, PilotOn))
			}
			if tt.change != nil {
				tt.change(e, task)
			}
			to := Address{Session: task.Session, Pane: task.Pane, Conversation: task.Conversation}
			id := int64(0)
			if tt.text {
				id = task.ID
			}
			got, err := e.PilotTurned(e.ctx(), to, id)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			e.do(e.TellPilot(e.ctx(), task.Conversation, got))
			got, err = e.PilotTurned(e.ctx(), to, id)
			require.NoError(t, err)
			assert.Equal(t, PilotSame, got)
		})
	}
}

func TestStore_AnAutomaticAnswerClosesItsQuestionOnceItWasRead(t *testing.T) {
	e := newEnv(t)
	task := e.asked()
	mid := e.takeAnswer(task)
	line := e.pilotLine()
	assert.Equal(t, [3]string{AuthorServer, StateOpen, "A"}, [3]string{line.Author, line.State, line.Text})
	assert.Equal(t, task.Need, line.ReplyTo)
	assert.Equal(t, About{ID: idOf(task.Need), Asked: "Which one?"}, line.About())
	assert.Equal(t, task.Need, e.task(task.ID).Need)
	assert.Equal(t, 1, e.task(task.ID).Flew)
	assert.True(t, e.answersItself(task))
	picked := textFor(task.ID, task.Need, "B")
	picked.Picked = true
	e.refused(e.refusedReply(picked), "Autopilot answered it already")

	got := e.mustDeliver(mid)
	assert.Equal(t, [2]string{MailPilot, "take A"}, [2]string{got.Kind, got.Text})
	assert.Zero(t, e.task(task.ID).Need)
	assert.Equal(t, StateSettled, e.pilotLine().State)
	assert.False(t, e.answersItself(e.task(task.ID)))
	e.refused(e.refusedReply(picked), "The question went away")
}

func TestStore_AnAutomaticAnswerIsForTheVeryQuestion(t *testing.T) {
	tests := map[string]func(e *env, task Task){
		"a newer question":        func(e *env, _ Task) { e.report(KindNeed, "Another?", "") },
		"another conversation":    func(e *env, task Task) { e.restart(task.ID) },
		"one the user answered":   func(e *env, task Task) { e.do(e.Answered(e.ctx(), task.ID, task.Need)) },
		"a turn nobody read yet":  func(e *env, task Task) { e.endTurn(task.ID, "Merge it?") },
		"a task that is no more":  func(e *env, _ Task) { _, _ = e.write.Exec("DELETE FROM tasks") },
		"one finished in between": func(e *env, _ Task) { e.report(KindResult, "S2 has it", StageMoved) },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			task := e.asked()
			change(e, task)
			_, err := e.TakeAnswer(e.ctx(), task, autoAnswer)
			e.refused(err, ReasonStale)
			assert.Empty(t, e.lines(Filter{Kinds: []string{KindPilot}}))
		})
	}
}

func TestStore_AnAutomaticAnswerNeverReachesAnotherQuestionNorFollowsTheUsersOwn(t *testing.T) {
	tests := map[string]func(e *env, task Task){
		"a newer question":         func(e *env, _ Task) { e.report(KindNeed, "Another?", "") },
		"answered on a page there": func(e *env, task Task) { e.do(e.AnsweredHere(e.ctx(), caller, task.Need)) },
		"typed there":              func(e *env, task Task) { e.do(e.Answered(e.ctx(), task.ID, task.Need)) },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			task := e.asked()
			mid := e.takeAnswer(task)
			change(e, task)
			_, got := e.deliver(mid, address)
			assert.False(t, got)
			assert.Equal(t, [2]string{StateFailed, ReasonStale}, [2]string{e.pilotLine().State, e.pilotLine().Reason})
			assert.NotEqual(t, task.Need, e.task(task.ID).Need)
			assert.Empty(t, e.draft(Box{View: ViewTasks, Task: task.ID}).Text)
		})
	}
}

func TestStore_HowAnAnswerTypedIntoASessionEnded(t *testing.T) {
	tests := []struct {
		name string
		end  func(e *env, line int64) error
		want [][2]string
	}{
		{"arrived", func(e *env, line int64) error { return e.EndAnswer(e.ctx(), line, "") }, [][2]string{{StateSettled, ""}}},
		{"failed", func(e *env, line int64) error { return e.EndAnswer(e.ctx(), line, "no key") }, [][2]string{{StateFailed, "no key"}}},
		{"nothing went out", func(e *env, line int64) error { return e.DropAnswer(e.ctx(), line) }, [][2]string{}},
		{"the server ended", func(e *env, _ int64) error { return e.LoseAnswers(e.ctx(), "W1") }, [][2]string{{StateFailed, ReasonCutOff}}},
		{"that of another window", func(e *env, _ int64) error { return e.LoseAnswers(e.ctx(), "W2") }, [][2]string{{StateOpen, ""}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			line, err := e.BeginAnswer(e.ctx(), e.assigned("S1").ID, AutoAnswer{ID: "toolu_1", Asked: "Which one?", Choice: "A"})
			require.NoError(t, err)
			assert.Equal(t, About{ID: "toolu_1", Asked: "Which one?"}, e.pilotLine().About())
			require.NoError(t, tt.end(e, line))
			lines := e.lines(Filter{Kinds: []string{KindPilot}})
			got := make([][2]string, 0, len(lines))
			for _, l := range lines {
				got = append(got, [2]string{l.State, l.Reason})
			}
			assert.Equal(t, tt.want, got)
		})
	}
	e := newEnv(t)
	_, err := e.BeginAnswer(e.ctx(), 99, autoAnswer)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestStore_ARestartOfTheServerLeavesAnAnswerThatIsInTheMail(t *testing.T) {
	e := newEnv(t)
	mid := e.takeAnswer(e.asked())
	e.do(e.LoseAnswers(e.ctx(), "W1"))
	assert.Equal(t, StateOpen, e.pilotLine().State)
	e.mustDeliver(mid)
}

func TestStore_AProgramAnswersTheQuestionThatWaitsAndOnlyOnce(t *testing.T) {
	e := newEnv(t)
	task := e.asked()
	old := task
	old.Need--
	e.refused(e.AnswerProgram(e.ctx(), old, "yes"), "moved on")
	e.do(e.AnswerProgram(e.ctx(), task, "yes"))
	e.refused(e.AnswerProgram(e.ctx(), task, "no"), "on its way already")
	got := e.mustDeliver(e.waiting())
	assert.Equal(t, [2]string{MailProgram, "yes"}, [2]string{got.Kind, got.Text})
	assert.Zero(t, e.task(task.ID).Need)
	line := e.line(Filter{Authors: []string{AuthorProgram}})
	assert.Equal(t, []any{StateSettled, task.Need}, []any{line.State, line.ReplyTo})

	e = newEnv(t)
	task = e.asked()
	e.takeAnswer(task)
	e.refused(e.AnswerProgram(e.ctx(), task, "yes"), "on its way already")

	e = newEnv(t)
	task = e.asked()
	e.reply(textFor(task.ID, task.Need, "no"))
	e.refused(e.AnswerProgram(e.ctx(), task, "yes"), "on its way already")

	e = newEnv(t)
	task = e.asked()
	e.do(e.AnswerProgram(e.ctx(), task, "yes"))
	picked := textFor(task.ID, task.Need, "B")
	picked.Picked = true
	e.refused(e.refusedReply(picked), "on its way already")

	e = newEnv(t)
	task = e.asked()
	e.endTurn(task.ID, "which docs?")
	e.refused(e.AnswerProgram(e.ctx(), task, "yes"), "moved on")
}

func TestStore_TheAnswerOfAProgramToAnOldQuestionIsNotRead(t *testing.T) {
	e := newEnv(t)
	task := e.asked()
	e.do(e.AnswerProgram(e.ctx(), task, "yes"))
	mid := e.waiting()
	e.do(e.Answered(e.ctx(), task.ID, task.Need))
	_, ok := e.deliver(mid, address)
	assert.False(t, ok)
	assert.Equal(t, [][2]string{{"yes", ReasonStale}}, reasons(e.failed()))
}

func TestStore_ATaskOfAProgramThatOnceAskedStartsAgain(t *testing.T) {
	e := newEnv(t)
	task := e.opened()
	e.mustDeliver(e.waiting())
	e.report(KindNeed, "push it?", "")
	e.restart(task.ID)
	e.bindTo(task.ID, "S2", "C2")
	got, ok := e.deliver(e.waiting(), Address{"S2", "P", "C2"})
	require.True(t, ok)
	assert.Equal(t, "fix it", got.Text)
}
