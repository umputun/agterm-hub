package store

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_EntriesByFilter(t *testing.T) {
	e := newEnv(t)
	for i, l := range []Entry{
		{View: ViewTasks, Author: AuthorUser, Kind: KindText, Text: "a", State: StateOpen},
		{View: ViewTasks, Author: AuthorServer, Kind: KindText, Text: "b", Task: 1},
		{View: ViewTasks, Author: AuthorSession, Kind: KindStage, Text: "c", Task: 1, Context: "x"},
		{View: ViewAsked, Author: AuthorSupervisor, Kind: KindText, Text: "d", ReplyTo: 1, Chat: 9},
		{View: ViewTasks, Author: AuthorSession, Kind: KindResult, Text: "e", Task: 2, Reason: ReasonGood},
	} {
		e.at(float64(100+i), func() { e.add(l) })
	}
	tests := []struct {
		name  string
		anyOf []Filter
		want  string
	}{
		{"all", nil, "abcde"},
		{"of tasks", []Filter{{Tasks: []int64{1, 2}}}, "bce"},
		{"of any task", []Filter{{AnyTask: true, NotKinds: []string{KindStage}}}, "be"},
		{"of none", []Filter{{NoTask: true}}, "ad"},
		{"of a chat", []Filter{{Chats: []int64{9}}}, "d"},
		{"about a line", []Filter{{ReplyTo: 1}}, "d"},
		{"between", []Filter{{After: 1, Before: 4}}, "bc"},
		{"by view and author", []Filter{{Views: []string{ViewTasks}, Authors: []string{AuthorSession}}}, "ce"},
		{"by kind and context", []Filter{{Kinds: []string{KindStage}, Context: "x"}}, "c"},
		{"by state", []Filter{{States: []string{StateOpen}}}, "a"},
		{"by reason", []Filter{{Reason: ReasonGood}}, "e"},
		{"without", []Filter{{NotReasons: []string{ReasonGood}, NotTexts: []string{"a", "b"}}}, "cd"},
		{"by time", []Filter{{Later: 101, Until: 103}}, "cd"},
		{"any of two", []Filter{{States: []string{StateOpen}}, {Kinds: []string{KindResult}}}, "ae"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got strings.Builder
			for _, l := range e.lines(tt.anyOf...) {
				got.WriteString(l.Text)
			}
			assert.Equal(t, tt.want, got.String())
		})
	}

	newest, err := e.Newest(e.ctx(), "W1", 2, Filter{Views: []string{ViewTasks}})
	require.NoError(t, err)
	assert.Equal(t, [][2]string{{"c", ""}, {"e", ReasonGood}}, reasons(newest))
	of, err := e.Lines(e.ctx(), "W1", 2)
	require.NoError(t, err)
	assert.Len(t, of, 1)
	texts, err := e.Texts(e.ctx(), "W1")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"", "a", "b", "c", "d", "e"}, texts)
	_, err = e.Entry(e.ctx(), "W2", 1)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestStore_WhatASessionSaidIsKeptOnceAndNeverUnderALaterLine(t *testing.T) {
	tests := []struct {
		kind, author, state string
		kept                bool
	}{
		{KindSaid, AuthorSession, StateSettled, false},
		{KindStage, AuthorSession, StateSettled, false},
		{KindText, AuthorUser, StateOpen, false},
		{KindText, AuthorUser, StateFailed, true},
		{KindText, AuthorUser, StateDropped, true},
		{KindText, AuthorProgram, StateOpen, false},
		{KindText, AuthorProgram, StateFailed, true},
		{KindPilot, AuthorServer, StateFailed, true},
		{KindTurn, AuthorServer, StateOpen, true},
		{KindDone, AuthorServer, StateSettled, true},
		{KindRenewed, AuthorServer, StateSettled, true},
		{KindLooked, AuthorServer, StateSettled, true},
	}
	for _, tt := range tests {
		for _, later := range []float64{0, 1} {
			t.Run(tt.kind+" "+tt.state, func(t *testing.T) {
				e := newEnv(t)
				e.at(100+later, func() {
					e.add(Entry{View: ViewTasks, Author: tt.author, Kind: tt.kind, Text: "a line", Task: 1, State: tt.state})
				})
				for range 2 {
					e.do(e.KeepSaid(e.ctx(), Task{ID: 1, Window: "W1"}, "Found it.", 100))
				}
				said := []Entry{}
				for _, l := range e.lines(Filter{Kinds: []string{KindSaid}}) {
					if l.Text == "Found it." {
						said = append(said, l)
					}
				}
				if !tt.kept {
					assert.Empty(t, said)
					return
				}
				require.Len(t, said, 1)
				assert.InDelta(t, 100, said[0].Created, 0)
				assert.Equal(t, AuthorSession, said[0].Author)
			})
		}
	}
}

func TestStore_WhatWasSaidBeforeATextWasDeliveredIsKept(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.report(KindResult, "fixed", "")
	mid := e.reply(textFor(task.ID, 0, "now the docs"))
	at := e.now()
	e.mustDeliver(mid)
	e.do(e.KeepSaid(e.ctx(), e.task(task.ID), "One more thing.", at))
	assert.Equal(t, "One more thing.", e.line(Filter{Kinds: []string{KindSaid}}).Text)
}

func TestStore_ACompletedTaskIsToldOnceForEachResult(t *testing.T) {
	tests := []struct {
		name  string
		done  int
		steps []string
		want  string
		by    string
	}{
		{"no plan", 0, nil, "", AuthorSession},
		{"one step", 1, []string{"read"}, "1 step", AuthorSession},
		{"two steps", 2, []string{"read", "write"}, "2 steps", AuthorSession},
		{"an open step", 1, []string{"read", "write"}, "", AuthorSupervisor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			task := e.assigned("S1")
			if tt.steps != nil {
				e.steps(tt.done, 0, tt.steps...)
			}
			if tt.by == AuthorSupervisor {
				turn := e.endTurn(task.ID, "done")
				e.do(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindResult, Text: "done"}))
			} else {
				e.report(KindResult, "done", "")
			}
			first := e.task(task.ID).Result
			for range 2 {
				e.do(e.KeepDone(e.ctx(), task.ID, first))
			}
			second := e.report(KindResult, "done again", "").Result
			for _, result := range []int64{second, second, first} {
				e.do(e.KeepDone(e.ctx(), task.ID, result))
			}
			got := make([][3]string, 0, 4)
			for _, l := range e.lines(Filter{Kinds: []string{KindResult, KindDone}}) {
				got = append(got, [3]string{l.Kind, l.Author, l.Context})
			}
			done := [3]string{KindDone, AuthorServer, tt.want}
			assert.Equal(t, [][3]string{{KindResult, tt.by, ""}, done, {KindResult, AuthorSession, ""}, done}, got)
		})
	}
}

func TestStore_ATaskThatWentOnIsNotToldAsCompleted(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("S1")
	result := e.report(KindResult, "done", "").Result
	e.forward(task.ID, "shorten the title")
	e.do(e.KeepDone(e.ctx(), task.ID, result))
	e.report(KindStage, "one more thing", StageImplementing)
	e.do(e.KeepDone(e.ctx(), task.ID, result))
	moved := e.report(KindResult, "S2 has it", StageMoved)
	e.do(e.KeepDone(e.ctx(), task.ID, moved.Result))
	assert.Empty(t, e.lines(Filter{Kinds: []string{KindDone}}))
}

func TestStore_OnlyWhatTheSupervisorToldLeavesItsPlaceOverTheBox(t *testing.T) {
	e := newEnv(t)
	told := e.add(Entry{View: ViewTasks, Author: AuthorSupervisor, Kind: KindText, Text: "It runs.", Context: KindNote})
	asked := e.add(Entry{View: ViewTasks, Author: AuthorSupervisor, Kind: KindText, Text: "Which one?", Context: KindOpen})
	typed := e.typed("fix it")
	for _, id := range []int64{told, asked, typed} {
		e.do(e.HideSaid(e.ctx(), "W1", id))
	}
	assert.Equal(t, told, e.line(Filter{States: []string{StateHidden}}).ID)
}

func TestStore_AClosedEntryTakesItsMailWithIt(t *testing.T) {
	e := newEnv(t)
	entry := e.typed("fix it")
	e.post(Message{Kind: MailJob, Text: "x", Log: entry})
	closed, err := e.FailEntry(e.ctx(), "W1", entry, "no answer")
	require.NoError(t, err)
	assert.True(t, closed)
	assert.Empty(t, e.mail())
	back, err := e.TakeBack(e.ctx(), "W1", entry, false)
	require.NoError(t, err)
	assert.Equal(t, Draft{Window: "W1", View: ViewTasks, Text: "fix it"}, back)
	_, err = e.TakeBack(e.ctx(), "W1", entry, false)
	e.refused(err, "not waiting")
}

func TestStore_AnEntryIsFinishedOnlyWhenAllOfItIsDealtWith(t *testing.T) {
	e := newEnv(t)
	entry := e.typed("fix it, and what is left there?")
	finish := func() error { return e.FinishEntry(e.ctx(), "W1", entry) }
	e.refused(finish(), "Nothing came")
	_, _, err := e.Assign(e.ctx(), e.assignment(entry, 1, ""))
	require.NoError(t, err)
	ask := e.ask(entry, "what is left?")
	e.mustDeliver(e.waiting())
	e.refused(finish(), "still to come")
	_, err = e.Answer(e.ctx(), caller, ask, "two items")
	require.NoError(t, err)
	e.refused(finish(), "still to come")

	answer := e.line(Filter{Kinds: []string{KindAnswer}})
	e.mustDeliver(e.post(Message{Kind: MailJob, Log: answer.ID}))
	e.do(finish())
	assert.Empty(t, e.lines(Filter{States: []string{StateOpen}}))
	e.refused(finish(), "not open")
}
