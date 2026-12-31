package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLines_OfNoTask(t *testing.T) {
	assert.Empty(t, Handed(nil))
	assert.Empty(t, Worked(nil))
	_, again := ReopenOf(nil)
	assert.False(t, again)
	assert.Empty(t, Task{}.BoundTo(nil))
	assert.False(t, Task{}.Fits("", nil))
}

func TestWorked_IsNotTheStageOfAnEarlierRound(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	of := Filter{Tasks: []int64{task.ID}}
	e.report(KindStage, "Merging it", StageFinalizing)
	e.report(KindStage, "For the checks", StageWaiting)
	assert.Equal(t, StageFinalizing, Worked(e.lines(of)))
	e.report(KindResult, "done", "")
	e.mustDeliver(e.reply(textFor(task.ID, 0, "and the footer")))
	assert.Empty(t, Worked(e.lines(of)))
}

func TestEntry_Had(t *testing.T) {
	tests := []struct {
		name                  string
		line                  Entry
		session, conversation string
	}{
		{"went on in a new one", Entry{Author: AuthorServer, Kind: KindRenewed, Context: "S1 C1"}, "S1", "C1"},
		{"started again", Entry{Author: AuthorServer, Kind: KindText, Text: TextRestarted, Context: "S1 "}, "S1", ""},
		{"went on in its session", Entry{Author: AuthorServer, Kind: KindRenewed}, "", ""},
		{"the same words of the user", Entry{Author: AuthorUser, Kind: KindText, Text: TextRestarted, Context: "S1 C1"}, "", ""},
		{"any other", Entry{Author: AuthorServer, Kind: KindTurn, Context: "S1 C1"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			session, conversation := tt.line.Had()
			assert.Equal(t, [2]string{tt.session, tt.conversation}, [2]string{session, conversation})
		})
	}
}

func TestTask_TheConversationATextIsFor(t *testing.T) {
	first := Entry{ID: 1, Author: AuthorUser, Kind: KindText, Text: "fix it"}
	paused := Entry{ID: 2, Author: AuthorServer, Kind: KindPaused, Context: `{"conversation":"C1"}`}
	continued := Entry{ID: 3, Author: AuthorServer, Kind: KindContinued, Context: `{"conversation":"C1"}`}
	restarted := Entry{ID: 4, Author: AuthorServer, Kind: KindText, Text: TextRestarted, Context: "S1 C1"}
	unstarted := Entry{ID: 5, Author: AuthorServer, Kind: KindText, Text: TextRestarted, Context: "S2 " + NeverStarted}
	tests := []struct {
		name         string
		conversation string
		lines        []Entry
		had, bound   string
		reopens      bool
	}{
		{"it has one", "C1", []Entry{first}, "C1", "C1", false},
		{"it starts", "", []Entry{first}, "", "starting 1", false},
		{"it goes on after a pause", "", []Entry{first, paused, continued}, "C1", "C1", true},
		{"it starts anew after a pause", "", []Entry{first, paused, continued, restarted}, "", "starting 4", false},
		{"its Claude did not start", NeverStarted, []Entry{first}, NeverStarted, "starting 1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task := Task{Conversation: tt.conversation}
			assert.Equal(t, tt.had, task.HadLast(tt.lines))
			assert.Equal(t, tt.bound, task.BoundTo(tt.lines))
			_, again := ReopenOf(tt.lines)
			assert.Equal(t, tt.reopens, again)
		})
	}

	now := Task{Conversation: "C2"}
	assert.True(t, now.Fits("C2", nil))
	assert.False(t, now.Fits("C1", nil))
	assert.True(t, now.Fits("starting 1", []Entry{first, unstarted}), "that start brought it")
	assert.False(t, now.Fits("starting 1", []Entry{first, restarted}), "it left a conversation since")
	assert.False(t, now.Fits("starting x", []Entry{first}))
}
