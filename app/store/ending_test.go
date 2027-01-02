package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var reopen = Reopen{Conversation: "C1", Launcher: "claude", Cwd: "/p/app"}

func TestStore_AStoppedTaskStaysWithTheUnreadTexts(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.reply(textFor(task.ID, e.report(KindNeed, "Push it?", "").Need, "yes"))
	e.forward(task.ID, "and the footer")
	e.save(textFor(task.ID, 0, "one more"))
	e.do(e.CanEnd(e.ctx(), task, false))
	e.do(e.Halt(e.ctx(), task, false))
	now := e.task(task.ID)
	assert.Equal(t, [2]string{StageHalted, "You stopped it"}, [2]string{now.Stage, now.Line})
	assert.Zero(t, now.Need)
	assert.Zero(t, now.Archived)
	assert.Empty(t, e.mail())
	assert.Equal(t, [][2]string{{"yes", ReasonHalted}, {"and the footer", ReasonHalted}}, reasons(e.failed()))
	assert.Equal(t, "one more", e.draft(Box{View: ViewTasks, Task: task.ID}).Text)
}

func TestStore_OnlyTheUnfinishedTaskTheUserSawIsEnded(t *testing.T) {
	tests := map[string]func(e *env, task Task){
		"finished":       func(e *env, _ Task) { e.report(KindResult, "done", "") },
		"restarted":      func(e *env, task Task) { e.restart(task.ID) },
		"stopped before": func(e *env, task Task) { e.do(e.Halt(e.ctx(), task, false)) },
		"removed before": func(e *env, task Task) { e.do(e.Halt(e.ctx(), task, true)) },
		"paused before":  func(e *env, task Task) { e.do(e.Pause(e.ctx(), task, reopen)) },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			seen := e.working()
			change(e, seen)
			before, rev := e.task(seen.ID), e.Rev()
			for _, end := range []error{e.CanEnd(e.ctx(), seen, false), e.Halt(e.ctx(), seen, false), e.Halt(e.ctx(), seen, true), e.Pause(e.ctx(), seen, reopen)} {
				e.refused(end, "moved on meanwhile")
			}
			assert.Equal(t, before, e.task(seen.ID))
			assert.Equal(t, rev, e.Rev())
		})
	}
}

func TestStore_NoTextOfTheUserGoesAwayWithItsTask(t *testing.T) {
	tests := []struct {
		name, why string
		write     func(e *env, task Task)
	}{
		{"offered", "the text under it", func(e *env, task Task) { e.offered(task.ID, "and push it") }},
		{"failed", "was not sent", func(e *env, task Task) { e.do(e.FailMessage(e.ctx(), e.reply(textFor(task.ID, 0, "go")), "no")) }},
		{"on its way", "on its way", func(e *env, task Task) { e.forward(task.ID, "the footer") }},
		{"in the box", "in the box", func(e *env, task Task) { e.save(textFor(task.ID, 7, "half")) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			task := e.working()
			tt.write(e, task)
			for _, err := range []error{e.CanEnd(e.ctx(), task, true), e.Halt(e.ctx(), task, true), e.DropTask(e.ctx(), "W1", task.ID, 0)} {
				e.refused(err, tt.why)
			}
			assert.Zero(t, e.task(task.ID).Archived)
			assert.Empty(t, e.task(task.ID).Stage)
		})
	}
}

func TestStore_ATextForAnotherTaskHoldsNoneBack(t *testing.T) {
	e := newEnv(t)
	task, other := e.working(), e.assigned("S2")
	chat, _ := e.newChat("what runs?")
	require.Equal(t, task.ID, chat)
	e.save(textFor(other.ID, 0, "half"))
	e.save(Draft{Window: "W1", View: ViewChat, Text: "too wide", Chat: chat})
	e.do(e.Halt(e.ctx(), task, true))
	assert.Positive(t, e.task(task.ID).Archived)
}

func TestStore_WhatTheSupervisorWasToldOfAStoppedTaskChangesNothing(t *testing.T) {
	for _, remove := range []bool{false, true} {
		for _, read := range []bool{false, true} {
			e := newEnv(t)
			task := e.working()
			turn := e.endTurn(task.ID, "Shall I push?")
			mid := e.post(Message{Kind: MailJob, Text: "turn", Log: turn.ID})
			if read {
				e.mustDeliver(mid)
			}
			e.do(e.Halt(e.ctx(), task, remove))
			assert.Empty(t, e.mail())
			before := e.task(task.ID)
			e.refused(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindNeed, Text: "Push it?"}), "is settled")
			e.do(e.Surface(e.ctx(), turn, "Push it?"))
			assert.Equal(t, before, e.task(task.ID))
		}
	}
}

func TestStore_WhatALetGoSessionStillSaysLandsOnNoTask(t *testing.T) {
	for _, remove := range []bool{false, true} {
		e := newEnv(t)
		done := e.working()
		e.report(KindResult, "done", "")
		task := e.working()
		e.do(e.Halt(e.ctx(), task, remove))
		before := []Task{e.task(done.ID), e.task(task.ID)}
		_, planned := e.Plan(e.ctx(), caller, Steps{Items: []string{"read"}}, 0)
		_, listed := e.AtWork(e.ctx(), caller)
		for _, err := range []error{e.refusedReport(KindStage, "on it", StageImplementing), e.refusedReport(KindNeed, "Push it?", ""),
			e.refusedReport(KindResult, "done", ""), planned, listed, e.AnsweredHere(e.ctx(), caller, 1)} {
			require.ErrorIs(t, err, ErrLetGo)
		}
		after := []Task{e.task(done.ID), e.task(task.ID)}
		assert.Equal(t, before, after)

		_, _, err := e.Assign(e.ctx(), e.assignment(e.typed("more"), 1, "S1"))
		e.refused(err, "took off the page")
		e.refused(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: e.typed("the footer"), Task: done.ID}), "other work")
		e.refused(e.refusedReply(textFor(done.ID, 0, "the footer")), ReasonBusy)
	}
}

func TestStore_NoTextReachesATaskTheUserStopped(t *testing.T) {
	for _, remove := range []bool{false, true} {
		e := newEnv(t)
		task := e.working()
		e.do(e.Halt(e.ctx(), task, remove))
		why := "The user stopped task 1, so ask with say what they want"
		if remove {
			why = "There is no task 1"
		}
		e.refused(e.Offer(e.ctx(), "W1", e.typed("the footer"), task.ID), why)
		e.refused(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: e.typed("the footer"), Task: task.ID}), "There is no task 1")
		e.refused(e.refusedReply(textFor(task.ID, 0, "the footer")), TextHalted)
		assert.Empty(t, e.mail())
	}
}

func TestStore_AStoppedTaskStartsAgainWithItsFirstWords(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.do(e.Halt(e.ctx(), task, false))
	e.restart(task.ID)
	e.bindTo(task.ID, "S5", "C5")
	got, ok := e.deliver(e.waiting(), Address{"S5", "P", "C5"})
	require.True(t, ok)
	assert.Equal(t, "fix it", got.Text)
	assert.Empty(t, e.task(task.ID).Stage)
}

func TestStore_ARestartedTaskWaitsForANewSessionWithItsFirstWords(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	asked := e.report(KindNeed, "push it?", "").Need
	e.mustDeliver(e.reply(textFor(task.ID, asked, "yes, push it")))
	e.reply(textFor(task.ID, asked, "no, wait"))
	e.endTurn(task.ID, "pushing")
	e.do(e.Restart(e.ctx(), Again{Task: task.ID, Words: func(later Later, brief string) string {
		assert.Equal(t, []string{"yes, push it"}, later.User)
		return "gone, " + brief
	}}))
	assert.Equal(t, [][2]string{{"no, wait", ReasonLost}}, reasons(e.failed()))
	assert.Equal(t, StateSettled, e.turn(task.ID).State)
	now := e.task(task.ID)
	assert.Equal(t, [3]string{}, [3]string{now.Session, now.Conversation, now.Stage})
	e.bindTo(task.ID, "S6", "C6")
	got, ok := e.deliver(e.waiting(), Address{"S6", "P", "C6"})
	require.True(t, ok)
	assert.Equal(t, [2]string{"fix it", "gone, the hook"}, [2]string{got.Text, got.Brief})

	e.refused(e.DropTask(e.ctx(), "W1", task.ID, 0), "was not sent")
	back := e.takeBack(e.failed()[0].ID)
	back.Text = ""
	e.save(back)
	e.do(e.DropTask(e.ctx(), "W1", task.ID, 0))
	assert.Positive(t, e.task(task.ID).Archived)
	e.do(e.DropTask(e.ctx(), "W1", 99, 0))
}

func TestStore_WorkContinuedInItsOwnSessionStartsAgainFromThatText(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.mustDeliver(e.reply(textFor(task.ID, 0, "first look at the log")))
	e.report(KindResult, "fixed", "")
	e.mustDeliver(e.reply(textFor(task.ID, 0, "now the docs")))
	e.mustDeliver(e.reply(textFor(task.ID, 0, "in English")))
	e.do(e.Restart(e.ctx(), Again{Task: task.ID, Brief: "how to go on", Words: func(later Later, brief string) string {
		assert.Equal(t, []string{"in English"}, later.User)
		return brief
	}}))
	mail := e.mail()[0]
	assert.Equal(t, [2]string{"now the docs", "how to go on"}, [2]string{mail.Text, mail.Brief})
	assert.Equal(t, "how to go on", e.line(Filter{Kinds: []string{KindText}, Authors: []string{AuthorUser}, Context: "how to go on"}).Context)
}

func TestStore_OnlyATaskOfThePageStartsAgain(t *testing.T) {
	e := newEnv(t)
	joined := e.handed("first")
	e.refused(e.Restart(e.ctx(), again(joined.ID)), "nothing to start it with")
	e.refused(e.Restart(e.ctx(), again(99)), "nothing to start it with")
}

func TestStore_WhatWasPressedForALostStartIsRefusedOnceALaterTextBroughtIt(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("S1")
	e.do(e.FailMessage(e.ctx(), e.waiting(), "it ended"))
	lost := e.failed()[0].ID
	_, err := e.TakeBack(e.ctx(), "W1", lost, false)
	e.refused(err, "not waiting")
	e.mustDeliver(e.reply(textFor(task.ID, 0, "and the docs")))
	press := again(task.ID)
	press.Lost = lost
	e.refused(e.Restart(e.ctx(), press), "got the text meanwhile")
	e.refused(e.DropTask(e.ctx(), "W1", task.ID, lost), "got the text meanwhile")

	other := e.assigned("S2")
	e.do(e.FailMessage(e.ctx(), e.waiting(), "it does not listen"))
	lost = e.failed()[0].ID
	press = again(other.ID)
	press.Lost = lost
	e.do(e.Restart(e.ctx(), press))
	assert.Equal(t, []string{"fix it"}, e.mailTexts())
	e.do(e.DropTask(e.ctx(), "W1", other.ID, 0))
	assert.Positive(t, e.task(other.ID).Archived)
}

func TestStore_OnlyTheTextATaskBeganWithCountsAsSettledWhenNoSessionOpened(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.report(KindResult, "fixed", "")
	e.goesOn(task.ID, "now the docs")
	e.reply(e.begun(task.ID, "and the footer"))
	e.do(e.Unopened(e.ctx(), task.ID, "No session was opened"))
	states := map[string]string{}
	for _, l := range e.lines(Filter{Tasks: []int64{task.ID}, Authors: []string{AuthorUser}}) {
		states[l.Text] = l.State
	}
	assert.Equal(t, map[string]string{"fix it": StateSettled, "now the docs": StateSettled, "and the footer": StateOpen}, states)
	e.refused(e.DropTask(e.ctx(), "W1", task.ID, 0), "still on its way")
	e.restart(task.ID)
	assert.Equal(t, [][2]string{{"and the footer", ReasonLost}}, reasons(e.failed()))
	assert.Equal(t, []string{"now the docs"}, e.mailTexts())
	require.ErrorIs(t, e.Unopened(e.ctx(), 99, "x"), ErrNotFound)
}

func TestStore_APausedTaskGoesOnInItsConversation(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.report(KindStage, "it waits", StageReviewing)
	asked := e.report(KindNeed, "Push it?", "").Need
	e.forward(task.ID, "and the footer")
	e.do(e.CanEnd(e.ctx(), task, false))
	e.do(e.Pause(e.ctx(), task, reopen))
	now := e.task(task.ID)
	assert.Equal(t, [4]string{StagePaused, "C1", "", ""}, [4]string{now.Stage, now.Conversation, now.Session, now.Pane})
	assert.Equal(t, asked, now.Need)
	assert.Equal(t, [][2]string{{"and the footer", ReasonPaused}}, reasons(e.failed()))
	assert.Empty(t, e.mail())
	assert.Len(t, e.pauses(task.ID)[task.ID], 1)
	assert.Equal(t, "Paused", e.line(Filter{Kinds: []string{KindPaused}}).Text)
	e.refused(e.refusedReport(KindStage, "still here", StageReviewing), "no task")

	begun := e.begun(task.ID, "yes")
	assert.Equal(t, "C1", begun.Conversation)
	begun.Need = asked
	e.reply(begun)
	now = e.task(task.ID)
	assert.Equal(t, []string{"go on", "yes"}, e.mailTexts())
	assert.Empty(t, now.Stage)
	assert.Zero(t, now.IdleSince)
	assert.Equal(t, "C1", e.begun(task.ID, "and more").Conversation)
	how, ok := ReopenOf(e.lines(Filter{Tasks: []int64{task.ID}}))
	assert.True(t, ok)
	assert.Equal(t, reopen, how)
	e.refused(e.Resume(e.ctx(), task.ID, "go on"), "not paused")

	e.do(e.BindSession(e.ctx(), task.ID, Opened{Session: "S5", Pane: "P1"}))
	assert.Equal(t, StageReviewing, e.task(task.ID).Stage)
	e.do(e.BindConversation(e.ctx(), task.ID, Bound{Conversation: "C1"}))
	assert.Equal(t, []string{"go on", "yes"}, letterTexts(e.claim(Address{"S5", "P1", "C1"})))
}

func TestStore_ATaskThatCannotGoOnIsPausedAgain(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.do(e.Pause(e.ctx(), task, reopen))
	e.reply(e.begun(task.ID, "and the docs"))
	e.do(e.Unopened(e.ctx(), task.ID, "No window"))
	now := e.task(task.ID)
	assert.Equal(t, [2]string{StagePaused, "C1"}, [2]string{now.Stage, now.Conversation})
	assert.Equal(t, [][2]string{{"and the docs", "No window"}}, reasons(e.failed()))
	lines := e.lines(Filter{Kinds: []string{KindPaused}})
	assert.Equal(t, [][2]string{{"Paused", ""}, {"Not continued", "No window"}}, reasons(lines))
	assert.Equal(t, lines[0].Context, lines[1].Context)
	assert.Empty(t, e.mail())
}

func TestStore_ATaskThatStartsAgainAfterAPauseOpensNoOldConversation(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.do(e.Pause(e.ctx(), task, reopen))
	e.do(e.Resume(e.ctx(), task.ID, "go on"))
	e.bindTo(task.ID, "S5", "C1")
	e.do(e.Halt(e.ctx(), e.task(task.ID), false))
	e.restart(task.ID)
	_, again := ReopenOf(e.lines(Filter{Tasks: []int64{task.ID}}))
	assert.False(t, again)
}

func TestStore_ATaskIsFiledOnceItsResultWasRead(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	result := e.report(KindResult, "done", "").Result
	file := func(result int64, unread bool) bool {
		filed, err := e.Archive(e.ctx(), Filing{Window: "W1", Task: task.ID, Result: result, Unread: unread})
		require.NoError(t, err)
		return filed
	}
	assert.False(t, file(result, false))
	assert.False(t, file(result-1, true))
	assert.False(t, file(0, true), "it got a result meanwhile")
	e.do(e.See(e.ctx(), "W1", task.ID, result))
	e.do(e.See(e.ctx(), "W1", task.ID, 1))
	assert.False(t, file(result-1, false))
	offered := e.offered(task.ID, "and push it")
	assert.False(t, file(result, false))
	e.do(e.separate("W1", offered.ID))
	assert.True(t, file(result, false))
	assert.False(t, file(result, false))
}

func TestStore_ATaskTakenOffTheListLeavesNoEndedTurnOpen(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.endTurn(task.ID, "Merge it?")
	assert.True(t, e.file(task.ID))
	assert.Equal(t, StateSettled, e.turn(task.ID).State)
}

func TestStore_ATextInTheBoxOfATaskKeepsItUntilAListShowsItForGood(t *testing.T) {
	tests := []struct {
		name     string
		finish   func(e *env)
		finished bool
	}{
		{"unfinished", func(*env) {}, false},
		{"finished", func(e *env) { e.report(KindResult, "done", "") }, true},
		{"moved", func(e *env) { e.report(KindResult, "done", StageMoved) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			task := e.working()
			tt.finish(e)
			half := textFor(task.ID, 0, "half")
			e.save(half)
			assert.Equal(t, tt.finished, e.file(task.ID))
			assert.Equal(t, half, e.draft(Box{View: ViewTasks, Task: task.ID}))
			if !tt.finished {
				half.Text = ""
				e.save(half)
				assert.True(t, e.file(task.ID))
			}
		})
	}
}

func TestStore_ATaskOfAProgramStartsAgainAsOne(t *testing.T) {
	e := newEnv(t)
	task := e.opened()
	e.mustDeliver(e.waiting())
	e.program(task.ID, "and the docs")
	e.mustDeliver(e.waiting())
	e.mustDeliver(e.reply(textFor(task.ID, 0, "in English")))
	e.program(task.ID, "too late")
	e.do(e.Restart(e.ctx(), Again{Task: task.ID, Words: func(later Later, brief string) string {
		assert.Equal(t, Later{User: []string{"in English"}, Program: []string{"and the docs"}}, later)
		return brief
	}}))
	assert.Equal(t, [][2]string{{"too late", ReasonLost}}, reasons(e.failed()))
	mail := e.mail()
	require.Len(t, mail, 1)
	assert.Equal(t, [3]string{MailProgram, "fix it", "the hook"}, [3]string{mail[0].Kind, mail[0].Text, mail[0].Brief})
}

func TestStore_ATaskTakenOffTheListLeavesNoTextOfAProgramWaiting(t *testing.T) {
	e := newEnv(t)
	task := e.opened()
	e.program(task.ID, "and the docs")
	e.do(e.DropTask(e.ctx(), "W1", task.ID, 0))
	assert.Equal(t, [][2]string{{"fix it", ReasonLost}, {"and the docs", ReasonLost}}, reasons(e.failed()))
	assert.Empty(t, e.mail())
	assert.Empty(t, e.lines(Filter{States: []string{StateOpen}}))
}

func TestStore_ATaskIsTakenOffTheListOnceNoHookShowsATextOfAProgram(t *testing.T) {
	e := newEnv(t)
	task := e.opened()
	e.mustDeliver(e.waiting())
	e.program(task.ID, "and the docs")
	mid := e.waiting()
	d := e.claim(address)
	dropped := make(chan error, 1)
	go func() { dropped <- e.DropTask(t.Context(), "W1", task.ID, 0) }()
	require.Never(t, func() bool { return len(dropped) > 0 }, 50*time.Millisecond, 10*time.Millisecond)
	e.do(d.Commit(e.ctx(), mid))
	require.NoError(t, <-dropped)
	assert.Empty(t, e.failed())
}
