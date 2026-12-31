package store

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (e *env) takeBack(entry int64) Draft {
	e.t.Helper()
	res, err := e.TakeBack(e.ctx(), "W1", entry, false)
	require.NoError(e.t, err)
	return res
}

func (e *env) send(o Offered) error {
	o.Window = "W1"
	_, err := e.SendOffered(e.ctx(), o)
	return err
}

// goesOn has a finished task whose session is gone go on with a text.
func (e *env) goesOn(task int64, text string) {
	e.t.Helper()
	e.do(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: e.typed(text), Task: task, Brief: "go on"}))
}

// begun is a text begun in the box of a task as it is now.
func (e *env) begun(task int64, text string) Draft {
	e.t.Helper()
	d := textFor(task, 0, text)
	d.Conversation = e.task(task).BoundTo(e.lines(Filter{Tasks: []int64{task}}))
	return d
}

func TestStore_AReplyAnswersTheQuestionItWasBegunFor(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	need := e.report(KindNeed, "commit?", "").Need
	answer := textFor(task.ID, need, "yes")
	others := []Draft{{Window: "W1", View: ViewTasks, Text: "a new one"}, textFor(e.assigned("S2").ID, 0, "and this")}
	for _, d := range append([]Draft{answer}, others...) {
		e.save(d)
	}
	mid := e.reply(answer)
	assert.ElementsMatch(t, others, e.drafts())
	assert.Equal(t, need, e.task(task.ID).Need)
	e.mustDeliver(mid)
	assert.Zero(t, e.task(task.ID).Need)
}

func TestStore_AYesNeverAnswersALaterQuestion(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	answer := textFor(task.ID, e.report(KindNeed, "commit?", "").Need, "yes")
	mid := e.reply(answer)
	e.report(KindNeed, "push to master?", "")
	newer := answer
	newer.Text = "something newer"
	e.save(newer)
	_, got := e.deliver(mid, address)
	assert.False(t, got)
	failed := e.failed()
	assert.Equal(t, [][2]string{{"yes", ReasonStale}}, reasons(failed))
	assert.Equal(t, "something newer", e.draft(Box{View: ViewTasks, Task: task.ID}).Text)
	assert.Empty(t, e.mail())

	e.refused(e.refusedReply(answer), "new question")
	elsewhere := answer
	elsewhere.Conversation = "C2"
	e.refused(e.refusedReply(elsewhere), "ended")
	_, err := e.TakeBack(e.ctx(), "W1", failed[0].ID, false)
	e.refused(err, "The box holds another text")
	newer.Text = ""
	e.save(newer)
	assert.Equal(t, answer, e.takeBack(failed[0].ID))
	assert.Equal(t, answer, e.draft(Box{View: ViewTasks, Task: task.ID}))
	assert.Empty(t, e.failed())
}

func TestStore_ATextSentBeforeAQuestionNeverAnswersIt(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	mid := e.reply(textFor(task.ID, 0, "go ahead"))
	e.report(KindNeed, "push to master?", "")
	_, got := e.deliver(mid, address)
	assert.False(t, got)
	assert.Equal(t, [][2]string{{"go ahead", ReasonStale}}, reasons(e.failed()))
}

func TestStore_AnOldYesDoesNotPassOnceTheNextQuestionIsAnswered(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	old := textFor(task.ID, e.report(KindNeed, "commit?", "").Need, "yes")
	late := e.reply(old)
	e.mustDeliver(e.reply(textFor(task.ID, e.report(KindNeed, "push?", "").Need, "no")))
	assert.Zero(t, e.task(task.ID).Need)
	_, got := e.deliver(late, address)
	assert.False(t, got)
	e.refused(e.refusedReply(old), "new question")
}

func TestStore_ASecondTextToTheSameQuestionGoesToo(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	need := e.report(KindNeed, "commit?", "").Need
	first, second := e.reply(textFor(task.ID, need, "yes")), e.reply(textFor(task.ID, need, "and the docs"))
	e.mustDeliver(first)
	e.mustDeliver(second)
}

func TestStore_AReplyToAFinishedTaskPutsItBackToWork(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("S1")
	result := e.report(KindResult, "done", "").Result
	require.True(t, e.file(task.ID))
	mid := e.reply(textFor(task.ID, 0, "also check 1024"))
	now := e.task(task.ID)
	assert.Zero(t, now.Archived)
	assert.Equal(t, result, now.Result)
	e.mustDeliver(mid)
	assert.Zero(t, e.task(task.ID).Result)
	assert.Equal(t, KindRenewed, e.line(Filter{Kinds: []string{KindRenewed}}).Kind)
}

func TestStore_AReplyToAFinishedTaskNeverReachesTheSessionsNextOne(t *testing.T) {
	e := newEnv(t)
	first := e.assigned("S1")
	e.report(KindResult, "done", "")
	e.assigned("S1")
	e.refused(e.refusedReply(textFor(first.ID, 0, "one more thing")), "another task")
	assert.NotZero(t, e.task(first.ID).Result)
}

func TestStore_NoTextGoesToAClaudeThatNeverStarted(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("")
	e.bindTo(task.ID, "S2", NeverStarted)
	e.refused(e.refusedReply(e.begun(task.ID, "and the footer")), ReasonUnstarted)
	assert.Equal(t, []string{"fix it"}, e.mailTexts())
	e.refused(e.refusedReply(textFor(99, 0, "x")), "That conversation ended")
}

func TestStore_ATextBegunDuringAStartGoesToNoConversationAfterTheOneThatCame(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("")
	begun := e.begun(task.ID, "and the footer")
	e.bindTo(task.ID, "S1", "")
	e.restart(task.ID)
	e.bindTo(task.ID, "S2", NeverStarted)
	e.restart(task.ID)
	e.bindTo(task.ID, "S3", "C3")
	e.do(e.FailMessage(e.ctx(), e.reply(begun), "no"))
	e.restart(task.ID)
	unbound := begun
	unbound.Conversation = ""
	for _, conversation := range []string{"", "C5"} {
		e.bindTo(task.ID, "S5", conversation)
		e.refused(e.refusedReply(begun), "conversation ended")
		e.refused(e.refusedReply(unbound), "conversation ended")
	}
	e.restart(task.ID)
	assert.Equal(t, "C3", e.takeBack(e.failed()[0].ID).Conversation)
}

func TestStore_ATextFromBeforeARestartIsNotForTheNewConversation(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.do(e.FailMessage(e.ctx(), e.reply(textFor(task.ID, 0, "yes, push it")), "no"))
	failed := e.failed()[0].ID
	e.restart(task.ID)
	e.bindTo(task.ID, "S2", "C2")
	back := e.takeBack(failed)
	assert.Equal(t, "C1", back.Conversation)
	e.refused(e.refusedReply(back), "conversation ended")
}

func TestStore_ATextThatWasNotSentKeepsItsConversationWhenTheTaskWentOnThere(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.do(e.FailMessage(e.ctx(), e.reply(textFor(task.ID, 0, "and the footer")), "no"))
	e.report(KindResult, "fixed", "")
	e.mustDeliver(e.reply(textFor(task.ID, 0, "now the docs")))
	assert.Equal(t, "C1", e.takeBack(e.failed()[0].ID).Conversation)
}

func TestStore_APickComesBackAsAPickWhileItsQuestionWaits(t *testing.T) {
	tests := []struct {
		name                  string
		picked, waits, paused bool
		want                  bool
	}{
		{"picked", true, true, false, true},
		{"answered meanwhile", true, false, false, false},
		{"typed", false, true, false, false},
		{"paused", true, true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			task := e.working()
			need := e.report(KindNeed, "push?", "").Need
			answer := textFor(task.ID, need, "no")
			answer.Picked = tt.picked
			mid := e.reply(answer)
			if tt.paused {
				e.do(e.Pause(e.ctx(), e.task(task.ID), Reopen{Conversation: "C1"}))
			} else {
				e.do(e.FailMessage(e.ctx(), mid, "no"))
			}
			if !tt.waits {
				e.do(e.AnsweredHere(e.ctx(), caller, need))
			}
			back := e.takeBack(e.failed()[0].ID)
			assert.Equal(t, tt.want, back.Picked)
			assert.Equal(t, need, back.Need)
			kept := "no"
			if tt.want {
				kept = ""
			}
			assert.Equal(t, kept, e.draft(Box{View: ViewTasks, Task: task.ID}).Text)
		})
	}
}

func TestStore_AFailedAnswerComesBackByItselfOnlyForItsOwnQuestion(t *testing.T) {
	tests := []struct {
		name   string
		change func(e *env, task Task)
		back   bool
	}{
		{"nothing changed", func(*env, Task) {}, true},
		{"a text was only offered", func(e *env, task Task) { e.do(e.Offer(e.ctx(), "W1", e.typed("search is slow"), task.ID)) }, true},
		{"more was sent", func(e *env, task Task) { e.reply(textFor(task.ID, task.Need, "no")) }, false},
		{"a new question", func(e *env, _ Task) { e.report(KindNeed, "Push it?", "") }, false},
		{"answered there", func(e *env, task Task) { e.do(e.Answered(e.ctx(), task.ID, task.Need)) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.working()
			task := e.report(KindNeed, "Commit it?", "")
			want := textFor(task.ID, task.Need, "yes")
			e.do(e.FailMessage(e.ctx(), e.reply(want), "It was not delivered"))
			failed := e.failed()[0].ID
			tt.change(e, task)
			got, err := e.TakeBack(e.ctx(), "W1", failed, true)
			if tt.back {
				require.NoError(t, err)
				assert.Equal(t, want, got)
				return
			}
			e.refused(err, "not waiting")
			assert.Equal(t, want, e.takeBack(failed))
		})
	}
}

func TestStore_ATextOfferedToATaskWaitsThereUntilTheUserSendsIt(t *testing.T) {
	e := newEnv(t)
	task, entry := e.assigned("S1"), e.typed("and push it")
	e.do(e.Offer(e.ctx(), "W1", entry, task.ID))
	e.refused(e.Offer(e.ctx(), "W1", entry, task.ID), "is not open")
	e.refused(e.Offer(e.ctx(), "W1", e.typed("x"), 99), "There is no task 99")
	assert.Equal(t, []string{"fix it"}, e.mailTexts())
	offered := e.failed()[0]
	_, err := e.TakeBack(e.ctx(), "W1", offered.ID, false)
	e.refused(err, "not waiting")
	e.do(e.send(Offered{Entry: offered.ID, Conversation: "C1"}))
	e.refused(e.send(Offered{Entry: offered.ID, Conversation: "C1"}), "not waiting")
	assert.Equal(t, []string{"fix it", "and push it"}, e.mailTexts())
}

func TestStore_AnOfferedYesGoesOnlyToTheQuestionShownBesideIt(t *testing.T) {
	for _, askedBefore := range []bool{true, false} {
		e := newEnv(t)
		task := e.working()
		first := e.report(KindNeed, "Commit it?", "").Need
		entry := e.typed("yes")
		if askedBefore {
			e.report(KindNeed, "Delete it?", "")
		}
		e.do(e.Offer(e.ctx(), "W1", entry, task.ID))
		if !askedBefore {
			e.report(KindNeed, "Delete it?", "")
		}
		offered, now := e.failed()[0], e.task(task.ID).Asked
		assert.NotEqual(t, now, offered.ReplyTo)
		e.refused(e.send(Offered{Entry: offered.ID, Conversation: "C1", Need: first}), "new question")
		assert.Equal(t, []Entry{offered}, e.failed())
		e.do(e.send(Offered{Entry: offered.ID, Conversation: "C1", Need: now}))
		assert.Equal(t, now, e.mail()[0].Need)
	}
}

func TestStore_AnOfferedYesWaitsWhileTheTaskSaidSomethingUnseen(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	offered := e.offered(task.ID, "yes")
	turn := e.endTurn(task.ID, "Delete the branch?")
	e.refused(e.send(Offered{Entry: offered.ID, Conversation: "C1"}), "not on the page yet")
	assert.Empty(t, e.mail())
	e.do(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindStage, Text: "waits for the checks"}))
	e.do(e.send(Offered{Entry: offered.ID, Conversation: "C1"}))
}

func TestStore_AReplyWaitsWhileTheTaskAskedMoreThanItsQuestion(t *testing.T) {
	e := newEnv(t)
	e.working()
	task := e.report(KindNeed, "Commit it?", "")
	e.endTurn(task.ID, "And push it?")
	e.refused(e.refusedReply(textFor(task.ID, task.Need, "yes")), "not on the page yet")
}

func TestStore_OnlyAFinishedTaskThatIsAsTheUserSawItIsContinued(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	offered := e.offered(task.ID, "now the docs")
	send := func(conversation string) error {
		return e.send(Offered{Entry: offered.ID, Conversation: conversation, Brief: "go on"})
	}
	e.refused(send("C1"), "went on meanwhile")
	e.report(KindResult, "with S2", StageMoved)
	e.refused(send("C1"), "took this work over")
	e.report(KindResult, "fixed", "")
	e.refused(send("C0"), "conversation ended")
	assert.Equal(t, "S1", e.task(task.ID).Session)
	assert.Empty(t, e.mail())
	e.do(send("C1"))
	assert.Empty(t, e.task(task.ID).Session)
	assert.Equal(t, "go on", e.mail()[0].Brief)
}

func TestStore_AnOfferedTextBecomesNewWorkOnceAndIsNotOfferedAgain(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("S1")
	entry := e.add(Entry{View: ViewTasks, Author: AuthorUser, Kind: KindText, Text: "search is slow\n/i/a.png", State: StateOpen, Pilot: 1})
	e.save(Draft{Window: "W1", View: ViewTasks, Text: "half a text"})
	e.do(e.Offer(e.ctx(), "W1", entry, task.ID))
	offered := e.failed()[0].ID
	e.refused(e.Separate(e.ctx(), "W2", offered), "not waiting")
	e.do(e.Separate(e.ctx(), "W1", offered))
	e.refused(e.Separate(e.ctx(), "W1", offered), "not waiting")
	assert.Empty(t, e.failed())

	fresh := e.line(Filter{States: []string{StateOpen}, Context: ContextSeparate})
	assert.Equal(t, "search is slow\n/i/a.png", fresh.Text)
	assert.Equal(t, [2]int64{0, 1}, [2]int64{fresh.Task, int64(fresh.Pilot)})
	require.ErrorIs(t, e.Offer(e.ctx(), "W1", fresh.ID, task.ID), ErrSeparate)
	require.ErrorIs(t, e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: fresh.ID, Task: task.ID}), ErrSeparate)
	assert.Equal(t, []string{"fix it"}, e.mailTexts())
	assert.Equal(t, "half a text", e.draft(Box{View: ViewTasks}).Text)
}

func TestStore_OnlyAnOfferedTextBecomesNewWork(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.do(e.FailMessage(e.ctx(), e.reply(textFor(task.ID, 0, "yes")), "It was not delivered"))
	e.refused(e.Separate(e.ctx(), "W1", e.failed()[0].ID), "not waiting")
}

func TestStore_AnOfferedTextThatIsDroppedStaysAsALineAndGoesNowhere(t *testing.T) {
	e := newEnv(t)
	offered := e.offered(e.assigned("S1").ID, "do it now")
	e.refused(e.DropOffered(e.ctx(), "W2", offered.ID), "not waiting")
	e.do(e.DropOffered(e.ctx(), "W1", offered.ID))
	assert.Equal(t, offered.ID, e.line(Filter{States: []string{StateDropped}}).ID)
	e.refused(e.DropOffered(e.ctx(), "W1", offered.ID), "not waiting")
	e.refused(e.send(Offered{Entry: offered.ID, Conversation: "C1"}), "not waiting")
	assert.Equal(t, []string{"fix it"}, e.mailTexts())
}

func TestStore_AForwardedRemarkLeavesTheQuestionWaiting(t *testing.T) {
	for _, answered := range []bool{false, true} {
		e := newEnv(t)
		e.working()
		task := e.report(KindNeed, "Merge it?", `["Yes"]`)
		entry := e.typed("looks good")
		e.do(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: entry, Task: task.ID}))
		e.refused(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: entry, Task: task.ID}), "not open")
		remark := e.waiting()
		told := e.line(Filter{Authors: []string{AuthorClaude}})
		assert.Equal(t, fmt.Sprintf("Sent to task %d, “fix”.", task.ID), told.Text)
		assert.Equal(t, entry, told.ReplyTo)
		if answered {
			mid := e.reply(textFor(task.ID, task.Need, "yes"))
			e.mustDeliver(remark)
			e.mustDeliver(mid)
		} else {
			assert.Equal(t, MailForward, e.mustDeliver(remark).Kind)
		}
		now := e.report(KindStage, "Changing the copy", StageImplementing)
		assert.Equal(t, StageImplementing, now.Stage)
		if answered {
			assert.Zero(t, now.Need)
			assert.Equal(t, "Changing the copy", now.Line)
		} else {
			assert.Equal(t, task.Need, now.Need)
			assert.Equal(t, "Merge it?", now.Line)
		}
		assert.Empty(t, e.lines(Filter{Authors: []string{AuthorUser}, States: []string{StateOpen, StateFailed}}))
	}
}

func TestStore_AForwardOfAPartLeavesTheRestOpenAndGoesOnce(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	entry := e.typed("the footer, and look at search")
	f := Forwarding{Window: "W1", Entry: entry, Task: task.ID, Words: "the footer"}
	e.do(e.CanForward(e.ctx(), "W1", entry, task.ID))
	e.do(e.Forward(e.ctx(), f))
	assert.Equal(t, []string{"the footer"}, e.mailTexts())
	assert.Equal(t, entry, e.line(Filter{NoTask: true, States: []string{StateOpen}}).ID)
	e.refused(e.CanForward(e.ctx(), "W1", entry, task.ID), "went to that task before")
	e.refused(e.Forward(e.ctx(), f), "went to that task before")
}

func TestStore_ARemarkBringsAFiledTaskBack(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	result := e.report(KindResult, "done", "").Result
	require.True(t, e.file(task.ID))
	e.forward(task.ID, "and the footer")
	now := e.task(task.ID)
	assert.Zero(t, now.Archived)
	assert.Equal(t, result, now.Result)
	assert.False(t, e.file(task.ID))
	e.mustDeliver(e.waiting())
	assert.Zero(t, e.task(task.ID).Result)
	e.do(e.DropTask(e.ctx(), "W1", task.ID, 0))
	e.refused(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: e.typed("and the header"), Task: task.ID}), "There is no task 1")
}

func TestStore_ARemarkGoesOnlyToASessionStillOnItsTask(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.report(KindResult, "done", "")
	e.forward(task.ID, "and the footer")
	first := e.waiting()
	e.forward(task.ID, "and the menu")
	e.mustDeliver(first)
	e.report(KindResult, "It is with S2.", StageMoved)
	assert.Equal(t, [][2]string{{"and the menu", ReasonTakenOver}}, reasons(e.failed()))
	entry := e.typed("and the header")
	e.refused(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: entry, Task: task.ID}), "on other work")
	assert.Equal(t, entry, e.line(Filter{NoTask: true, States: []string{StateOpen}}).ID)
}

func TestStore_ARemarkForAPausedTaskWaitsUnderIt(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.do(e.Pause(e.ctx(), task, Reopen{Conversation: "C1"}))
	e.forward(task.ID, "and the footer")
	assert.Empty(t, e.mail())
	offered := e.failed()[0]
	assert.Equal(t, [2]string{ReasonOffered, "C1"}, [2]string{offered.Reason, offered.Context})
	assert.Equal(t, fmt.Sprintf("You paused task %d, “fix”, so this waits there until you send it.", task.ID),
		e.line(Filter{Authors: []string{AuthorClaude}}).Text)
	e.do(e.send(Offered{Entry: offered.ID, Conversation: "C1", GoesOn: "go on"}))
	assert.Equal(t, []string{"go on", "and the footer"}, e.mailTexts())
}

func TestStore_WhatARemarkIsAboutGoesWithIt(t *testing.T) {
	const typed, about = "\n“this” is owner/app#7\n \n\nsee chat 3\n", "“this” is owner/app#7\nsee chat 3"
	forward := func(e *env, task Task) {
		e.do(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: e.typed("deal with this too"), Task: task.ID, About: typed}))
	}
	read := func(e *env, at Address) [3]string {
		got, ok := e.deliver(e.waiting(), at)
		require.True(e.t, ok)
		return [3]string{got.Text, got.About, got.Brief}
	}
	pausedWith := func(e *env) (Task, Entry) {
		task := e.working()
		e.do(e.Pause(e.ctx(), task, Reopen{Conversation: "C1"}))
		forward(e, task)
		return task, e.failed()[0]
	}
	t.Run("to a task at work", func(t *testing.T) {
		e := newEnv(t)
		forward(e, e.working())
		assert.Equal(t, [3]string{"deal with this too", about, ""}, read(e, address))
	})
	t.Run("to a paused task", func(t *testing.T) {
		e := newEnv(t)
		task, offered := pausedWith(e)
		conversation, kept := offered.Offered()
		assert.Equal(t, [3]string{"deal with this too", "C1", about}, [3]string{offered.Text, conversation, kept})
		e.do(e.send(Offered{Entry: offered.ID, Conversation: "C1", GoesOn: "go on"}))
		e.bindTo(task.ID, "S2", "C1")
		assert.Equal(t, [3]string{"deal with this too", about, ""}, read(e, Address{"S2", "P", "C1"}))
	})
	t.Run("to a new session of a finished task", func(t *testing.T) {
		e := newEnv(t)
		task, offered := pausedWith(e)
		_, err := e.write.Exec("UPDATE tasks SET stage = '', result = 1 WHERE id = ?", task.ID)
		require.NoError(t, err)
		e.do(e.send(Offered{Entry: offered.ID, Conversation: "C1", Brief: "report"}))
		e.bindTo(task.ID, "S2", "C1")
		assert.Equal(t, [3]string{"deal with this too", "", about + "\n\nreport"}, read(e, Address{"S2", "P", "C1"}))
	})
	t.Run("into the box when it was not read", func(t *testing.T) {
		e := newEnv(t)
		forward(e, e.working())
		e.do(e.FailMessage(e.ctx(), e.waiting(), "it ended"))
		assert.Equal(t, about+"\n\ndeal with this too", e.takeBack(e.failed()[0].ID).Text)
	})
	t.Run("to the next session of work that went on with it", func(t *testing.T) {
		e := newEnv(t)
		task := e.working()
		e.report(KindResult, "fixed", "")
		forward(e, task)
		read(e, address)
		for _, brief := range []string{"how to go on", "not taken"} {
			e.do(e.Restart(e.ctx(), Again{Task: task.ID, Brief: brief, Words: func(_ []string, brief string) string { return brief }}))
			assert.Equal(t, about+"\n\nhow to go on", e.mail()[0].Brief)
			assert.Contains(t, began(e.lines(Filter{Tasks: []int64{task.ID}})).Explained(), "“this” is owner/app#7 see chat 3")
			e.do(e.FailMessage(e.ctx(), e.waiting(), "no"))
		}
		e.bindTo(task.ID, "S2", "C2")
		d := textFor(task.ID, 0, "and the docs")
		d.Conversation = "C2"
		letter, ok := e.deliver(e.reply(d), Address{"S2", "P", "C2"})
		require.True(t, ok)
		assert.Equal(t, about+"\n\nhow to go on", letter.Missed.Brief)
	})
}

func TestStore_NoTextGoesToASessionWhoseWorkMovedOn(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.report(KindResult, "The page session has it.", StageMoved)
	e.refused(e.refusedReply(textFor(task.ID, 0, "yes")), "took this work over")
	assert.Empty(t, e.report(KindResult, "Done here after all.", "").Stage)
	e.reply(textFor(task.ID, 0, "and push it"))
}

func TestStore_AContinuedTaskStartsFromTheTextThatContinuedIt(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	of := Filter{Tasks: []int64{task.ID}, Authors: []string{AuthorServer}}
	e.report(KindResult, "fixed", "")
	e.do(e.ChangeTask(e.ctx(), task.ID, Change{PRs: new("https://example.com/owner/app/pull/5"), Reply: new("fixed"), Pilot: new(1), Flew: new(1)}))
	e.reply(textFor(task.ID, 0, "too late"))
	e.goesOn(task.ID, "now the docs")
	now := e.task(task.ID)
	assert.Equal(t, [4]string{"", "", "", "https://example.com/owner/app/pull/5"}, [4]string{now.Session, now.Conversation, now.Reply, now.PRs})
	assert.Equal(t, [2]int{1, 1}, [2]int{now.Pilot, now.Flew})
	assert.Zero(t, now.Result)
	assert.Equal(t, []string{"now the docs"}, e.mailTexts())
	assert.Equal(t, [][2]string{{"too late", ReasonLost}}, reasons(e.failed()))
	line := e.line(Filter{Kinds: []string{KindRenewed}})
	session, conversation := line.Had()
	assert.Equal(t, [2]string{"S1", "C1"}, [2]string{session, conversation})

	e.bindTo(task.ID, "S6", "C6")
	e.do(e.FailMessage(e.ctx(), e.waiting(), "it ended"))
	_, err := e.TakeBack(e.ctx(), "W1", line.ReplyTo, false)
	e.refused(err, "not waiting")
	assert.Equal(t, "C1", e.takeBack(e.failed()[0].ID).Conversation)
	e.restart(task.ID)
	mail := e.mail()
	require.Len(t, mail, 1)
	assert.Equal(t, [2]string{"now the docs", "go on"}, [2]string{mail[0].Text, mail[0].Brief})
	assert.Equal(t, TextRestarted, e.lines(of)[1].Text)
	session, conversation = e.lines(of)[1].Had()
	assert.Equal(t, [2]string{"S6", "C6"}, [2]string{session, conversation})
}

func TestStore_WorkContinuedTwiceStartsFromTheLastText(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.report(KindResult, "fixed", "")
	e.goesOn(task.ID, "now the docs")
	e.bindTo(task.ID, "S6", "C6")
	_, ok := e.deliver(e.waiting(), Address{"S6", "P", "C6"})
	require.True(t, ok)
	e.reportBy(Caller{"W1", "S6", "P", "C6"}, Report{Kind: KindResult, Text: "written"})
	e.goesOn(task.ID, "now the changelog")
	e.bindTo(task.ID, "S7", "C7")
	e.restart(task.ID)
	assert.Equal(t, []string{"now the changelog"}, e.mailTexts())
}
