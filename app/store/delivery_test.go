package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (e *env) claim(to Address) *Delivery {
	e.t.Helper()
	e.letOut()
	res, err := e.Claim(e.ctx(), to)
	require.NoError(e.t, err)
	return res
}

func letterTexts(d *Delivery) []string {
	res := make([]string, 0, len(d.Letters))
	for _, l := range d.Letters {
		res = append(res, l.Text)
	}
	return res
}

func TestStore_AMessageGoesOnceAndOnlyToItsPaneAndConversation(t *testing.T) {
	e := newEnv(t)
	mid := e.post(Message{Kind: MailUser, Text: "fix the build"})
	for _, other := range []Address{{"S1", "P2", "C1"}, {"S1", "P1", "C2"}, {"S2", "P1", "C1"}} {
		assert.Empty(t, e.claim(other).Letters)
	}
	e.mustDeliver(mid)
	assert.Empty(t, e.claim(address).Letters)
}

func TestStore_AMessageGoesOnceItWasLetOutAndStaysSoOverARestart(t *testing.T) {
	e := newEnv(t)
	claimed := func() []string {
		d, err := e.Claim(e.ctx(), address)
		require.NoError(t, err)
		defer d.Release()
		return letterTexts(d)
	}
	first := e.post(Message{Kind: MailJob, Text: "one"})
	e.post(Message{Kind: MailJob, Text: "two"})
	assert.Empty(t, claimed())
	e.do(e.LetOut(e.ctx(), first))
	assert.Equal(t, []string{"one"}, claimed())
	e.post(Message{Kind: MailJob, Text: "three", Out: true})
	require.NoError(t, e.LetOut(e.ctx(), "gone"))

	var path string
	require.NoError(t, e.read.Get(&path, "SELECT file FROM pragma_database_list WHERE name = 'main'"))
	again, err := Open(e.ctx(), path, "mac")
	require.NoError(t, err)
	defer again.Close()
	d, err := again.Claim(e.ctx(), address)
	require.NoError(t, err)
	assert.Equal(t, []string{"one", "three"}, letterTexts(d))
}

func TestDelivery_WhatWasNotShownComesAgainAndNothingComesTwice(t *testing.T) {
	e := newEnv(t)
	e.post(Message{Kind: MailJob, Text: "one"})
	e.post(Message{Kind: MailJob, Text: "two"})
	d := e.claim(address)
	assert.Equal(t, []string{"one", "two"}, letterTexts(d))
	assert.Empty(t, e.claim(address).Letters, "another hook has them")
	d.Release()
	d.Release()

	d = e.claim(address)
	require.Len(t, d.Letters, 2)
	e.do(d.Commit(e.ctx(), d.Letters[0].ID))
	d.Release()
	assert.Equal(t, []string{"two"}, letterTexts(e.claim(address)))
}

func TestDelivery_ACommitThatFailsGivesTheMessagesBack(t *testing.T) {
	e := newEnv(t)
	id := e.post(Message{Kind: MailJob, Text: "one"})
	ctx, cancel := context.WithCancel(e.ctx())
	d := e.claim(address)
	cancel()
	require.ErrorIs(t, d.Commit(ctx, id), context.Canceled)
	assert.Len(t, e.claim(address).Letters, 1)

	_, err := e.Claim(ctx, address)
	require.ErrorIs(t, err, context.Canceled)
}

func TestDelivery_AStaleTextDoesNotEndTheBatch(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.post(Message{Kind: MailJob, Text: "good"})
	e.reply(textFor(task.ID, 0, "go"))
	e.report(KindNeed, "push?", "")
	d := e.claim(address)
	assert.Equal(t, []string{"good"}, letterTexts(d))
	e.do(d.Commit(e.ctx(), d.Letters[0].ID))
	assert.Equal(t, [][2]string{{"go", ReasonStale}}, reasons(e.failed()))
}

func TestDelivery_AMessageBeingShownDoesNotFail(t *testing.T) {
	e := newEnv(t)
	e.assigned("S1")
	mid := e.waiting()
	d := e.claim(address)
	e.do(e.FailMessage(e.ctx(), mid, "late"))
	e.do(e.DropMessage(e.ctx(), mid))
	e.do(d.Commit(e.ctx(), mid))
	assert.Empty(t, e.failed())
	assert.Empty(t, e.mail())
}

func TestDelivery_AStopWaitsForATextBeingShown(t *testing.T) {
	for _, shown := range []bool{true, false} {
		e := newEnv(t)
		task := e.working()
		e.forward(task.ID, "the footer")
		mid := e.waiting()
		d := e.claim(address)
		stopped := make(chan error, 1)
		go func() { stopped <- e.Halt(t.Context(), task, false) }()
		require.Never(t, func() bool { return len(stopped) > 0 }, 50*time.Millisecond, 10*time.Millisecond)
		if shown {
			e.do(d.Commit(e.ctx(), mid))
		} else {
			d.Release()
		}
		require.NoError(t, <-stopped)
		assert.Equal(t, StageHalted, e.task(task.ID).Stage)
		want := [][2]string{}
		if !shown {
			want = append(want, [2]string{"the footer", ReasonHalted})
		}
		assert.Equal(t, want, reasons(e.failed()))
	}
}

func TestDelivery_AStopGivesUpWithItsContext(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.forward(task.ID, "the footer")
	d := e.claim(address)
	defer d.Release()
	ctx, cancel := context.WithTimeout(e.ctx(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, e.Halt(ctx, task, false), context.DeadlineExceeded)
	assert.Empty(t, e.task(task.ID).Stage)
}

func TestDelivery_OneBatchOpensOnlyOneFinishedTaskAgain(t *testing.T) {
	e := newEnv(t)
	tasks := make([]Task, 0, 2)
	for range 2 {
		tasks = append(tasks, e.working())
		e.report(KindResult, "done", "")
	}
	e.forward(tasks[0].ID, "the footer")
	e.forward(tasks[1].ID, "the header")
	e.forward(tasks[0].ID, "the menu")
	d := e.claim(address)
	assert.Equal(t, []string{"the footer", "the menu"}, letterTexts(d))
	e.do(d.Commit(e.ctx(), d.ids()...))
	assert.Equal(t, [][2]string{{"the header", ReasonBusy}}, reasons(e.failed()))
	assert.Zero(t, e.task(tasks[0].ID).Result)
	assert.NotZero(t, e.task(tasks[1].ID).Result)
	assert.Equal(t, tasks[0].ID, e.report(KindStage, "on it", StageImplementing).ID)
}

func TestDelivery_ATextForAFinishedTaskNeverReachesTheNextOneInItsSession(t *testing.T) {
	for _, kind := range []string{MailUser, MailForward} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t)
			task := e.working()
			if kind == MailForward {
				e.forward(task.ID, "shorten the title")
			} else {
				e.reply(textFor(task.ID, 0, "shorten the title"))
			}
			mid := e.waiting()
			e.report(KindResult, "done", "")
			_, _, err := e.Join(e.ctx(), Joining{Task: Task{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1", Title: "the next one"}})
			require.NoError(t, err)
			_, got := e.deliver(mid, address)
			assert.False(t, got)
			assert.Equal(t, [][2]string{{"shorten the title", ReasonBusy}}, reasons(e.failed()))
			assert.NotZero(t, e.task(task.ID).Result)
		})
	}
}

func TestDelivery_TheFirstTextASessionNeverGotComesOnceWithWhatItReadsNext(t *testing.T) {
	for _, together := range []bool{true, false} {
		for _, queuedBefore := range []bool{true, false} {
			e := newEnv(t)
			task := e.assigned("")
			e.bindTo(task.ID, "S1", "C1")
			to := Address{"S1", "P", "C1"}
			first, ids := e.waiting(), []string{}
			queue := func() {
				ids = append(ids, e.reply(textFor(task.ID, 0, "and the docs")), e.reply(textFor(task.ID, 0, "and the tests")))
			}
			if queuedBefore {
				queue()
			}
			e.do(e.FailMessage(e.ctx(), first, "no"))
			if !queuedBefore {
				queue()
			}
			missed := []*Missed{}
			if together {
				d := e.claim(to)
				for _, l := range d.Letters {
					missed = append(missed, l.Missed)
				}
				e.do(d.Commit(e.ctx(), ids...))
			} else {
				for _, id := range ids {
					letter, ok := e.deliver(id, to)
					require.True(t, ok)
					missed = append(missed, letter.Missed)
				}
			}
			require.Len(t, missed, 2)
			assert.Equal(t, &Missed{Text: "fix it", Later: Later{User: []string{}, Program: []string{}}, Brief: "the hook", line: 2}, missed[0])
			assert.Nil(t, missed[1])
			assert.Empty(t, e.failed())
		}
	}
}

func TestDelivery_AMissedTextSaysWhenAnotherSessionWorkedOnItBefore(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.mustDeliver(e.reply(textFor(task.ID, 0, "yes\nand push it")))
	e.do(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: e.typed("this too"), Task: task.ID, About: "“this” is owner/app#7\n\nsee chat 3"}))
	e.mustDeliver(e.waiting())
	e.restart(task.ID)
	e.bindTo(task.ID, "S2", "C2")
	e.do(e.FailMessage(e.ctx(), e.waiting(), "no"))
	d := textFor(task.ID, 0, "and the docs")
	d.Conversation = "C2"
	letter, ok := e.deliver(e.reply(d), Address{"S2", "P", "C2"})
	require.True(t, ok)
	letter.Missed.line = 0
	later := []string{"yes", "and push it", "this too", "(added by agterm-hub, not by the user: “this” is owner/app#7 see chat 3)"}
	assert.Equal(t, &Missed{Text: "fix it", Again: true, Later: Later{User: later, Program: []string{}}, Brief: "the hook"}, letter.Missed)
}

func TestDelivery_OfSeveralNotesInOneBatchTheFirstOneShownIsWhole(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{"done", "second", "third"} {
		e.handed(name)
	}
	e.handed("new")
	e.reportBy(Caller{"W1", "S-done", "P1", "C-done"}, Report{Kind: KindResult, Text: "done"})
	d := e.claim(Address{"S-new", "P1", "C-new"})
	assert.Equal(t, []string{"how to report", "all of it for new, at work: second", "at work: third"}, letterTexts(d))
	for _, l := range d.Letters {
		assert.Empty(t, l.Brief)
	}
}

func TestDelivery_ANoteLeavesAQuestionAndIsNoText(t *testing.T) {
	e := newEnv(t)
	first := e.handed("first")
	by := Caller{"W1", "S-first", "P1", "C-first"}
	e.reportBy(by, Report{Kind: KindNeed, Text: "Merge it?"})
	e.handed("second")
	for range 2 {
		d := e.claim(by.address())
		if len(d.Letters) > 0 {
			e.do(d.Commit(e.ctx(), d.ids()...))
		}
	}
	assert.NotZero(t, e.task(first.ID).Need)
	at, err := e.LastDelivered(e.ctx(), first.ID, MailUser, MailForward)
	require.NoError(t, err)
	assert.Zero(t, at)
}

func TestDelivery_ANoteIsNotShownOnceEitherSideIsDone(t *testing.T) {
	by := Caller{"W1", "S-second", "P1", "C-second"}
	tests := map[string]func(e *env, task Task){
		"finished": func(e *env, _ Task) { e.reportBy(by, Report{Kind: KindResult, Text: "done"}) },
		"moved":    func(e *env, _ Task) { e.reportBy(by, Report{Kind: KindResult, Text: "S9", Context: StageMoved}) },
		"stopped":  func(e *env, task Task) { e.do(e.Halt(e.ctx(), task, false)) },
		"removed":  func(e *env, task Task) { e.do(e.Halt(e.ctx(), task, true)) },
		"paused":   func(e *env, task Task) { e.do(e.Pause(e.ctx(), task, Reopen{Conversation: "C1"})) },
	}
	for name, leave := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.handed("first")
			leave(e, e.handed("second"))
			assert.Contains(t, e.mailTexts(), "all of it for first, new: second")
			for _, name := range []string{"first", "second"} {
				for _, l := range e.claim(Address{"S-" + name, "P1", "C-" + name}).Letters {
					assert.NotEqual(t, MailNotice, l.Kind)
				}
			}
		})
	}
}

func TestDelivery_AMissedTextOfAProgramIsNotTheUsers(t *testing.T) {
	e := newEnv(t)
	task := e.opened()
	e.do(e.FailMessage(e.ctx(), e.waiting(), "no"))
	letter := e.mustDeliver(e.reply(textFor(task.ID, 0, "and the docs")))
	require.NotNil(t, letter.Missed)
	assert.Equal(t, []any{"fix it", true}, []any{letter.Missed.Text, letter.Missed.Program})

	task = e.opened()
	e.do(e.FailMessage(e.ctx(), e.waiting(), "no"))
	e.program(task.ID, "and the docs")
	letter = e.mustDeliver(e.waiting())
	require.NotNil(t, letter.Missed, "a later text of a program brings it too")
	assert.True(t, letter.Missed.Program)
}

func TestDelivery_OnlyTheLastNewsWaitsAndItsVersionIsKnownOnceItWasRead(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	news := Message{Task: &task.ID, Session: "S1", Pane: "P1", Conversation: "C1", Text: "there is news"}
	for _, version := range []string{"v2", "v3"} {
		news.Version = version
		e.do(e.PostNews(e.ctx(), news))
	}
	assert.Empty(t, e.task(task.ID).ItemVersion)
	d := e.claim(address)
	require.Equal(t, []string{"there is news"}, letterTexts(d))
	e.do(d.Commit(e.ctx(), d.ids()...))
	assert.Equal(t, "v3", e.task(task.ID).ItemVersion)

	news.Version = "v4"
	e.do(e.PostNews(e.ctx(), news))
	e.report(KindResult, "done", "")
	assert.Empty(t, e.claim(address).Letters)
	assert.Positive(t, e.task(task.ID).Result, "news opens no finished task again")
}
