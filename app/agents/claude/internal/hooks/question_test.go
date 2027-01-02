package hooks

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/store"
)

var (
	oneQuestion  = json.RawMessage(`{"questions":[{"question":"Which color?","header":"Color","multiSelect":false,"options":[{"label":"Red","description":"warm"}]}]}`)
	twoQuestions = json.RawMessage(`{"big":12345678901234567890,"questions":[{"question":"Which color?","options":[]},{"question":"Which <toppings>?","multiSelect":true,"options":[{"label":"Cheese, aged"},{"label":"Basil"}]}]}`)
)

func ask(hook string, at float64, input json.RawMessage, more fields) Event {
	all := fields{"tool_name": toolAsk, "tool_input": input}
	if hook != Permission {
		all["tool_use_id"] = "t1"
	}
	maps.Copy(all, more)
	return event(hook, at, all)
}

func (e *env) held() agents.Pending {
	e.t.Helper()
	var res agents.Pending
	e.eventually(func() bool {
		var ok bool
		res, ok = e.Pending("C1")
		return ok
	})
	return res
}

func TestBroker_AQuestionIsKnownBeforeItsDialog(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	assert.Nil(t, e.Asked("C1"))
	e.tell(ask(Tool, now, oneQuestion, nil))
	got := e.Asked("C1")
	require.NotNil(t, got)
	assert.Equal(t, "t1", got.ID)
	assert.InDelta(t, now, got.At, 0.001)
	assert.JSONEq(t, string(oneQuestion), string(got.Input))
	assert.Nil(t, e.Asked("C2"))
	assert.Nil(t, e.Asked(""))

	e.tell(event(ToolDone, now+1, fields{"tool_name": toolBash}))
	assert.NotNil(t, e.Asked("C1"), "a call beside it ended")
	e.tell(ask(ToolDone, now+1, oneQuestion, nil))
	assert.Nil(t, e.Asked("C1"))

	e.tell(ask(Tool, now+2, oneQuestion, fields{"agent_id": "a1"}))
	assert.Nil(t, e.Asked("C1"))
	e.tell(ask(Tool, now+2, json.RawMessage(`{"questions":[],"x":"`+strings.Repeat("x", textMax)+`"}`), nil))
	assert.Nil(t, e.Asked("C1"))
}

func TestBroker_AHeldQuestionIsAnsweredFromThePage(t *testing.T) {
	e := newEnv(t)
	e.tell(ask(Tool, 0, twoQuestions, nil))
	l := e.open(ask(Permission, 0, twoQuestions, nil))
	defer l.Close()
	h := e.held()
	assert.Equal(t, "t1", h.ID)
	assert.Equal(t, "t1", h.Call)
	assert.Equal(t, []agents.Question{{Text: "Which color?", Options: []agents.Option{}},
		{Text: "Which <toppings>?", Multi: true, Options: []agents.Option{{Label: "Cheese, aged"}, {Label: "Basil"}}}}, h.Questions)
	assert.Equal(t, statusBlocked, e.Status("S1"))

	require.ErrorContains(t, e.Answer("t1", []agents.Answer{{Text: "Red"}}), "1 answers to 2 questions")
	require.ErrorContains(t, e.Answer("t1", []agents.Answer{{Text: "Red"}, {}}), `no answer to "Which <toppings>?"`)
	require.ErrorContains(t, e.Answer("t1", []agents.Answer{{Text: "Red"}, {Choices: []int{2}}}), `has no option 2`)
	require.ErrorIs(t, e.Answer("t2", nil), agents.ErrNotHeld)

	answered := make(chan error, 1)
	go func() {
		answered <- e.Answer("t1", []agents.Answer{{Text: "a \"dark\" one\nplease"}, {Choices: []int{0, 1}, Text: "olives"}})
	}()
	r := l.reply()
	assert.Zero(t, r.Code)
	assert.Empty(t, r.Stderr)
	assert.JSONEq(t, `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow","updatedInput":{"big":12345678901234567890,
		"questions":[{"question":"Which color?","options":[]},{"question":"Which <toppings>?","multiSelect":true,"options":[{"label":"Cheese, aged"},{"label":"Basil"}]}],
		"answers":{"Which color?":"a \"dark\" one\nplease","Which <toppings>?":"Cheese, aged, Basil, olives"}}}}}`, r.Stdout)
	assert.Contains(t, r.Stdout, "12345678901234567890")
	assert.Empty(t, answered, "the session does not have it yet")
	l.got()
	require.NoError(t, <-answered)
	require.ErrorIs(t, e.Answer("t1", []agents.Answer{{Text: "Red"}, {Text: "x"}}), agents.ErrNotHeld)
}

func TestBroker_AHeldQuestionKeepsItsIDWhenItsCallBecomesKnown(t *testing.T) {
	// regression: the hook before the dialog came last and gave the question another id, so its answer was refused
	e := newEnv(t)
	now := store.Now()
	l := e.open(ask(Permission, now, oneQuestion, nil))
	defer l.Close()
	h := e.held()
	assert.NotEmpty(t, h.ID)
	assert.Empty(t, h.Call)
	e.tell(ask(Tool, now-1, oneQuestion, nil))
	assert.Equal(t, h.ID, e.held().ID)
	assert.Equal(t, "t1", e.held().Call)

	answered := make(chan error, 1)
	go func() { answered <- e.Answer(h.ID, []agents.Answer{{Choices: []int{0}}}) }()
	assert.Contains(t, l.reply().Stdout, "Red")
	l.got()
	require.NoError(t, <-answered)
}

func TestBroker_AnAnswerWhoseHookEndedIsNone(t *testing.T) {
	e := newEnv(t)
	l := e.open(ask(Permission, 0, oneQuestion, nil))
	answered := make(chan error, 1)
	id := e.held().ID
	go func() { answered <- e.Answer(id, []agents.Answer{{Choices: []int{0}}}) }()
	l.reply()
	require.NoError(t, l.Close())
	require.ErrorIs(t, <-answered, agents.ErrNotHeld)

	l = e.open(ask(Permission, 0, oneQuestion, nil))
	e.held()
	require.NoError(t, l.Close())
	e.eventually(func() bool { _, ok := e.Pending("C1"); return !ok })
}

func TestBroker_AQuestionAnsweredInTheTerminalLetsItsHookGo(t *testing.T) {
	now := store.Now()
	tests := []struct {
		name string
		ev   Event
		over bool
	}{
		{"answered", ask(ToolDone, now, oneQuestion, nil), true},
		{"refused", ask(ToolFailed, now, oneQuestion, nil), true},
		{"the end of the turn", event(Stop, now, nil), true},
		{"a new prompt", event(Prompt, now, nil), true},
		{"an interrupt", event(Interrupt, now, nil), true},
		{"another conversation", event(SessionStart, now, fields{"source": "clear", "session_id": "C2"}), true},
		{"the end of the session", event(SessionEnd, now, nil), true},
		{"a cleared conversation", event(SessionEnd, now, fields{"reason": "clear"}), true},
		{"a resume of another one", event(SessionEnd, now, fields{"reason": "resume"}), true},
		{"the end of an earlier one", event(SessionEnd, now, fields{"reason": "clear", "session_id": "C0"}), false},
		{"a call that ran beside it", event(ToolDone, now, fields{"tool_name": toolBash, "tool_use_id": "t2"}), false},
		{"a subagent", event(ToolDone, now, fields{"agent_id": "a1"}), false},
		{"a compaction", event(SessionStart, now, fields{"source": "compact"}), false},
		{"a hook from before it", event(Prompt, now-30, nil), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.tell(ask(Tool, now-10, oneQuestion, nil))
			l := e.open(ask(Permission, now-10, oneQuestion, nil))
			defer l.Close()
			e.held()
			e.tell(tt.ev)
			_, ok := e.Pending("C1")
			assert.Equal(t, !tt.over, ok)
			assert.Equal(t, !tt.over, e.Asked("C1") != nil)
			if tt.over {
				assert.Equal(t, Reply{}, l.reply())
			}
		})
	}
}

func TestBroker_OneQuestionIsHeldForEachPane(t *testing.T) {
	e := newEnv(t)
	first := e.open(ask(Permission, 0, oneQuestion, nil))
	defer first.Close()
	old := e.held().ID
	second := e.open(ask(Permission, 0, twoQuestions, nil))
	defer second.Close()
	assert.Equal(t, Reply{}, first.reply())
	e.eventually(func() bool { h, ok := e.Pending("C1"); return ok && h.ID != old })

	e.Drop("other")
	e.Drop(e.held().ID)
	assert.Equal(t, Reply{}, second.reply())
}

func TestBroker_WhatIsNoQuestionOfTheSessionIsNotHeld(t *testing.T) {
	e := newEnv(t)
	for name, ev := range map[string]Event{
		"a subagent":   ask(Permission, 0, oneQuestion, fields{"agent_id": "a1"}),
		"another tool": event(Permission, 0, fields{"tool_name": "Edit"}),
		"no question":  ask(Permission, 0, json.RawMessage(`{"questions":[]}`), nil),
		"two alike":    ask(Permission, 0, json.RawMessage(`{"questions":[{"question":"Which?"},{"question":"Which?"}]}`), nil),
		"no input":     ask(Permission, 0, json.RawMessage(`5`), nil),
	} {
		assert.Equal(t, Reply{}, e.tell(ev), name)
	}
}

func TestBroker_AQuestionThatEndedBeforeItWasHeldIsNotHeld(t *testing.T) {
	// regression: the end of a question between the two locks left a hook that held it for days
	now := store.Now()
	for _, over := range []Event{ask(ToolDone, now-1, oneQuestion, nil), event(Stop, now-1, nil), event(SessionEnd, now-1, nil)} {
		t.Run(over.Hook, func(t *testing.T) {
			e := newEnv(t)
			ev := ask(Permission, now-2, oneQuestion, nil)
			in, ok := read(ev.Payload)
			require.True(t, ok)
			require.True(t, e.learn(ev, in))
			e.tell(over)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			reply, _ := e.hold(ctx, ev, in)
			assert.Equal(t, Reply{}, reply)
			assert.NoError(t, ctx.Err())
		})
	}
}

func TestBroker_AnOlderQuestionDoesNotReplaceTheHeldOne(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	l := e.open(ask(Permission, now-1, twoQuestions, nil))
	defer l.Close()
	id := e.held().ID
	assert.Equal(t, Reply{}, e.tell(ask(Permission, now-2, oneQuestion, nil)))
	assert.Equal(t, id, e.held().ID)
}

func TestBroker_AClockSetBackDoesNotKeepAQuestionForGood(t *testing.T) {
	// regression: a held question from before the clock was set back never ended
	e := newEnv(t)
	now := store.Now()
	e.tell(ask(Tool, now+3600, oneQuestion, nil))
	l := e.open(ask(Permission, now+3600, oneQuestion, nil))
	defer l.Close()
	e.held()
	e.tell(ask(ToolDone, now, oneQuestion, nil))
	assert.Equal(t, Reply{}, l.reply())
	assert.Nil(t, e.Asked("C1"))
	e.tell(ask(Tool, now, oneQuestion, nil))
	assert.NotNil(t, e.Asked("C1"))
}
