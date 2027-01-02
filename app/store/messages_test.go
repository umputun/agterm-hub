package store

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ask puts a question of the supervisor to the session of env.
func (e *env) ask(entry int64, text string) int64 {
	e.t.Helper()
	ask, err := e.Ask(e.ctx(), Question{Entry: entry, To: caller, Text: text, Mail: func(ask int64) string { return fmt.Sprintf("%s run reply %d", text, ask) }})
	require.NoError(e.t, err)
	return ask
}

func TestStore_OnlyTheAskedSessionAnswersAndOnce(t *testing.T) {
	e := newEnv(t)
	entry := e.typedIn(ViewChat, "what is left there?")
	ask := e.ask(entry, "what is left?")
	assert.Equal(t, address, e.line(Filter{Kinds: []string{KindAsk}}).Asked())
	delivered := e.mustDeliver(e.waiting())
	assert.Equal(t, fmt.Sprintf("what is left? run reply %d", ask), delivered.Text)
	at, err := e.AsksDelivered(e.ctx(), address)
	require.NoError(t, err)
	assert.Len(t, at, 1)

	_, err = e.Answer(e.ctx(), Caller{Window: "W1", Session: "S2", Pane: "P1", Conversation: "C1"}, ask, "x")
	e.refused(err, "not an open question")
	got, err := e.Answer(e.ctx(), caller, ask, "two items")
	require.NoError(t, err)
	assert.Equal(t, entry, got.ReplyTo)
	_, err = e.Answer(e.ctx(), caller, ask, "again")
	e.refused(err, "not an open question")
	answer := e.line(Filter{Kinds: []string{KindAnswer}, States: []string{StateOpen}})
	assert.Equal(t, ask, answer.ReplyTo)
	assert.Equal(t, address, answer.Asked())
	assert.Empty(t, Entry{Kind: KindNeed, Context: "{}"}.Asked())

	_, err = e.Ask(e.ctx(), Question{Entry: 99, To: caller})
	e.refused(err, "Entry 99 is not open")
}

func TestStore_MailOfALine(t *testing.T) {
	e := newEnv(t)
	entry := e.typed("fix it")
	first, second := e.post(Message{Kind: MailJob, Log: entry}), e.post(Message{Kind: MailJob, Log: entry})
	e.mustDeliver(first)
	mail, err := e.Mail(e.ctx(), entry)
	require.NoError(t, err)
	require.Len(t, mail, 2)
	assert.Equal(t, []string{first, second}, []string{mail[0].ID, mail[1].ID})
	assert.NotNil(t, mail[0].Delivered)
	assert.Equal(t, address, mail[1].Address())

	e.do(e.DropMessage(e.ctx(), second))
	assert.Empty(t, e.mail())
	assert.Equal(t, StateOpen, e.line(Filter{NoTask: true}).State)
}

func TestStore_WhenATextWasTypedAndRead(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	started, err := e.LastDelivered(e.ctx(), task.ID)
	require.NoError(t, err)
	assert.Positive(t, started)

	var entry int64
	e.at(700, func() { entry = e.typed("the footer") })
	e.at(800, func() { e.do(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: entry, Task: task.ID})) })
	forwarded := e.mail()[0]
	at, err := e.TypedAt(e.ctx(), forwarded)
	require.NoError(t, err)
	assert.InDelta(t, 700, at, 0)
	e.at(900, func() { e.mustDeliver(forwarded.ID) })
	for want, kinds := range map[float64][]string{900: nil, started: {MailUser}, 0: {MailAsk}} {
		at, err = e.LastDelivered(e.ctx(), task.ID, kinds...)
		require.NoError(t, err)
		assert.InDelta(t, want, at, 0)
	}

	forwarded.Log = 99
	at, err = e.TypedAt(e.ctx(), forwarded)
	require.NoError(t, err)
	assert.Zero(t, at)
	at, err = e.TypedAt(e.ctx(), Message{Kind: MailUser, Created: 5})
	require.NoError(t, err)
	assert.InDelta(t, 5, at, 0)
}

func TestStore_ATextOfAProgramAnswersNoQuestion(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	asked := e.report(KindNeed, "push it?", "").Need
	e.program(task.ID, "yes, push it")
	got := e.mustDeliver(e.waiting())
	assert.Equal(t, [2]string{MailProgram, "yes, push it"}, [2]string{got.Kind, got.Text})
	assert.Equal(t, asked, e.task(task.ID).Need)
	line := e.line(Filter{Authors: []string{AuthorProgram}})
	assert.Equal(t, StateSettled, line.State)
	assert.Zero(t, line.ReplyTo)
}

func TestStore_ATextOfAProgramOpensNoFinishedTaskAgain(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.program(task.ID, "and the docs")
	mid := e.waiting()
	e.report(KindResult, "fixed", "")
	_, ok := e.deliver(mid, address)
	assert.False(t, ok)
	assert.Equal(t, [][2]string{{"and the docs", ReasonFinished}}, reasons(e.failed()))
	assert.Positive(t, e.task(task.ID).Result)
	assert.Empty(t, e.mail())
	e.refused(e.PostProgram(e.ctx(), ProgramText{Window: "W1", Task: task.ID, Text: "once more"}), "moved on")
	e.refused(e.PostProgram(e.ctx(), ProgramText{Window: "W2", Task: task.ID, Text: "once more"}), "moved on")
}
