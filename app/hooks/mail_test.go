package hooks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

func TestBroker_AnIdleClaudeWakesWithTheStoredText(t *testing.T) {
	e := newEnv(t)
	l := e.waits(0)
	defer l.Close()
	// regression: a waiter that looked between the two took the first alone
	e.mu.Lock()
	p := e.panes["P1"]
	e.mu.Unlock()
	p.hands <- struct{}{}
	e.post("fix the build")
	e.post("and the docs")
	e.free(p)
	assert.Equal(t, Reply{Code: 2, Stderr: "agterm-hub: fix the build\n\nagterm-hub: and the docs\n"}, l.reply())
	assert.Zero(t, e.busy(), "nobody has it yet")
	l.got()
	assert.NotZero(t, e.busy())
	assert.Equal(t, statusActive, e.Status("S1"))
	assert.Empty(t, e.left())
	assert.False(t, e.Listens("P1"))
	assert.Equal(t, []string{"fix the build", "and the docs"}, []string{(<-e.after).Text, (<-e.after).Text})
}

func TestBroker_MailThatWaitsGoesToTheWaiterAsItComes(t *testing.T) {
	e := newEnv(t)
	e.post("fix the build")
	assert.Contains(t, e.tell(event(Wait, 0, fields{"hook_event_name": "Stop"})).Stderr, "fix the build")
}

func TestBroker_ARunningTurnHoldsMailUntilItEnds(t *testing.T) {
	// regression: mail that came into a running turn made Claude drop the older request
	e := newEnv(t)
	now := store.Now()
	e.tell(event(Prompt, now-10, nil))
	l := e.open(event(Wait, now-10, fields{"hook_event_name": "UserPromptSubmit"}))
	defer l.Close()
	e.listens(true)
	e.post("later")
	assert.Equal(t, []string{"later"}, e.left())
	assert.True(t, e.Listens("P1"))
	e.tell(event(Stop, now, nil))
	assert.Contains(t, l.reply().Stderr, "later")
}

func TestBroker_ARunningTurnTakesTheTextAfterAToolCall(t *testing.T) {
	e := newEnv(t)
	e.tell(event(Prompt, 0, nil))
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)))
	e.post("use blue")
	e.post("and <b>")
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, fields{"agent_id": "a1"})), "the text is for the turn of its parent")
	assert.Equal(t, Reply{}, e.tell(event(ToolFailed, 0, nil)))
	r := e.tell(event(ToolDone, 0, nil))
	assert.Equal(t, "agterm-hub: use blue\n\nagterm-hub: and <b>", added(t, r))
	assert.Zero(t, r.Code)
	assert.Empty(t, e.left())
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)))
}

func TestBroker_ATurnWokenByAMessageTakesTheNextOne(t *testing.T) {
	e := newEnv(t)
	e.post("one")
	e.tell(event(Wait, 0, fields{"hook_event_name": "Stop"}))
	e.post("two")
	assert.Contains(t, added(t, e.tell(event(ToolDone, 0, nil))), "two")
}

func TestBroker_ALateStopDoesNotEndTheTurnItsWaiterWoke(t *testing.T) {
	e := newEnv(t)
	at := store.Now()
	e.post("one")
	e.tell(event(Wait, at, fields{"hook_event_name": "Stop"}))
	e.tell(event(Stop, at, nil))
	assert.NotZero(t, e.busy())
}

func TestBroker_TheOtherHookOfAnEndDoesNotEndTheTurnThatMailStarted(t *testing.T) {
	// regression: the processes for one event begin some milliseconds apart, and the second one ended the new turn
	now := store.Now()
	stopped, started := fields{"hook_event_name": "Stop"}, fields{"hook_event_name": "SessionStart", "source": "startup"}
	tests := []struct {
		name         string
		before       Event // the waiter that wakes
		first, after Event
	}{
		{"a stop after its waiter", event(Wait, now-1, stopped), Event{}, event(Stop, now+0.5, nil)},
		{"a start after its waiter", event(Wait, now-1, started), Event{}, event(SessionStart, now+0.5, fields{"source": "startup"})},
		{"a waiter after its stop", event(Wait, now-9, fields{"hook_event_name": "UserPromptSubmit"}), event(Stop, now-1, nil), event(Wait, now+0.5, stopped)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.post("one")
			l := e.open(tt.before)
			defer l.Close()
			if tt.first.Hook != "" {
				e.listens(true)
				e.tell(tt.first)
			}
			assert.Contains(t, l.reply().Stderr, "one")
			l.got()
			late := e.open(tt.after)
			defer late.Close()
			if tt.after.Hook == Wait {
				e.listens(true)
			} else {
				late.reply()
			}
			assert.NotZero(t, e.busy())
			assert.Equal(t, statusActive, e.Status("S1"))

			e.tell(event(Stop, now+10, nil))
			assert.Zero(t, e.busy(), "the end of the new turn")
			assert.Equal(t, statusCompleted, e.Status("S1"))
		})
	}
}

func TestBroker_AClockSetBackDoesNotKeepAWaiterInItsPlace(t *testing.T) {
	e := newEnv(t)
	old := e.waits(store.Now() + 3600)
	defer old.Close()
	fresh := e.open(event(Wait, 0, fields{"hook_event_name": "Stop"}))
	defer fresh.Close()
	assert.Equal(t, Reply{}, old.reply())
}

func TestBroker_MailReachesOnlyItsPaneAndConversation(t *testing.T) {
	e := newEnv(t)
	for _, to := range []store.Address{{Session: "S1", Pane: "P9", Conversation: "C1"}, {Session: "S9", Pane: "P1", Conversation: "C1"}, {Session: "S1", Pane: "P1", Conversation: "C0"}} {
		_, err := e.record.Post(t.Context(), store.Message{Kind: store.MailJob, Text: "no", Session: to.Session, Pane: to.Pane, Conversation: to.Conversation, Out: true})
		require.NoError(t, err)
	}
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)))
	l := e.waits(0)
	defer l.Close()
	e.post("yes")
	assert.Equal(t, "agterm-hub: yes\n", l.reply().Stderr)
}

func TestBroker_AWaiterFollowsTheConversationOfItsPane(t *testing.T) {
	// regression: the undelivered text of a cleared conversation went to the new one
	e := newEnv(t)
	l := e.waits(0)
	defer l.Close()
	e.tell(event(SessionStart, 0, fields{"source": "clear", "session_id": "C2"}))
	e.post("old")
	e.postTo("C2", "new")
	assert.Equal(t, "agterm-hub: new\n", l.reply().Stderr)
	l.got()
	assert.Equal(t, []string{"old"}, e.left())
}

func TestBroker_AConnectionThatBreaksGivesTheMailBack(t *testing.T) {
	e := newEnv(t)
	for name, hook := range map[string]Event{"idle": event(Wait, 0, fields{"hook_event_name": "Stop"}), "mid turn": event(ToolDone, 0, nil)} {
		t.Run(name, func(t *testing.T) {
			e.post("one " + name)
			l := e.open(hook)
			assert.NotEqual(t, Reply{}, l.reply())
			assert.Empty(t, e.left(), "nobody else gets it meanwhile")
			require.NoError(t, l.Close())
			e.eventually(func() bool { return len(e.left()) == 1 })
			e.eventually(func() bool { return e.tell(event(ToolDone, 0, nil)) != Reply{} })
			e.tell(event(Stop, 0, nil))
		})
	}
}

func TestBroker_TheTwoHooksNeverDeliverAtTheSameTime(t *testing.T) {
	e := newEnv(t)
	e.post("one")
	tool := e.open(event(ToolDone, 0, nil))
	assert.Contains(t, tool.reply().Stdout, "one")
	e.post("two")
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)), "it does not wait")
	waiter := e.waits(0)
	defer waiter.Close()
	require.NoError(t, waiter.SetReadDeadline(time.Now().Add(30*time.Millisecond)))
	_, err := waiter.Read(make([]byte, 1))
	require.ErrorContains(t, err, "timeout")
	tool.got()
	assert.Equal(t, "agterm-hub: two\n", waiter.reply().Stderr)
}

func TestBroker_TheNewestWaiterHasThePlace(t *testing.T) {
	// regression: after a restart of the pane the new waiter found the place of the old one taken, and Claude went deaf
	e := newEnv(t)
	now := store.Now()
	old := e.waits(now - 10)
	defer old.Close()
	fresh := e.open(event(Wait, now, fields{"hook_event_name": "SessionStart", "source": "startup"}))
	defer fresh.Close()
	assert.Equal(t, Reply{}, old.reply())
	assert.Equal(t, Reply{}, e.tell(event(Wait, now-10, fields{"hook_event_name": "Stop"})), "it asks again after a restart of the server")
	assert.True(t, e.Listens("P1"))
	e.post("one")
	assert.Contains(t, fresh.reply().Stderr, "one")
}

func TestBroker_AWaiterThatIsGoneListensNoMore(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.waits(0).Close())
	e.listens(false)
}

func TestBroker_WhatClaudeCodeWouldCutOffComesWithTheNextHook(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("\U0001F600", 2400) // two units each in JavaScript
	for i := range 3 {
		e.post(fmt.Sprint(i, long))
	}
	first := added(t, e.tell(event(ToolDone, 0, nil)))
	assert.Equal(t, 2, strings.Count(first, "agterm-hub: "))
	assert.LessOrEqual(t, units(first), shownMax)
	assert.Contains(t, added(t, e.tell(event(ToolDone, 0, nil))), "2"+long)

	e.post(strings.Repeat("x", 2*shownMax))
	assert.Greater(t, units(added(t, e.tell(event(ToolDone, 0, nil)))), shownMax, "one that is too long goes alone")
}

func TestBroker_ATextOfTheUserComesWithTheFirstOneItsSessionNeverGot(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	typed := func(text string) int64 {
		id, err := e.record.Add(ctx, store.Entry{Window: "W1", View: store.ViewTasks, Author: store.AuthorUser, Kind: store.KindText, Text: text, State: store.StateOpen}, nil)
		require.NoError(t, err)
		return id
	}
	task, _, err := e.record.Assign(ctx, store.Assignment{Entry: typed("go"), Part: 1, Words: "/fix it\nsoon", Brief: "the brief",
		Task: store.Task{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1", Project: "/p/app", Title: "fix"}})
	require.NoError(t, err)
	mail, err := e.record.Undelivered(ctx, "W1")
	require.NoError(t, err)
	require.NoError(t, e.record.FailMessage(ctx, mail[0].ID, "no"))
	_, err = e.record.Reply(ctx, store.Draft{Window: "W1", View: store.ViewTasks, Text: "and the docs", Task: task.ID, Conversation: "C1"}, "")
	require.NoError(t, err)
	mail, err = e.record.Undelivered(ctx, "W1")
	require.NoError(t, err)
	require.NoError(t, e.record.LetOut(ctx, mail[0].ID))

	got := added(t, e.tell(event(ToolDone, 0, nil)))
	head, brief, found := strings.Cut(got, "\n\n")
	require.True(t, found)
	assert.Equal(t, "From the user, typed in agterm-hub: and the docs", head)
	order := []string{"> " + words.Missed, "> > /fix it", "> > soon", e.words.SkillUse("/fix it"), "> the brief"}
	for _, part := range order {
		_, rest, ok := strings.Cut(brief, part)
		require.True(t, ok, part)
		brief = rest
	}
	assert.Equal(t, store.MailUser, (<-e.after).Kind)
}

func TestBroker_AMissedTextSaysWhatAnEarlierSessionGot(t *testing.T) {
	e := newEnv(t)
	got := e.shown(store.Letter{Kind: store.MailUser, Text: "go on", Brief: "its own",
		Missed: &store.Missed{Text: "fix it", Again: true, Later: store.Later{User: []string{"yes", "push it"}}}})
	assert.Contains(t, got, strings.Join([]string{"> " + words.Missed, "> ", "> > fix it", "> ", "> " + words.Again, "> ", "> " + words.Later, "> - yes", "> - push it"}, "\n"))
	assert.NotContains(t, got, "its own")
}

func TestBroker_AMissedTextOfAProgramRunsNoSkill(t *testing.T) {
	e := newEnv(t)
	got := e.shown(store.Letter{Kind: store.MailUser, Text: "go on", Missed: &store.Missed{Text: "/release it", Program: true, Again: true,
		Later: store.Later{User: []string{"yes"}, Program: []string{"push it"}}}})
	assert.Contains(t, got, strings.Join([]string{"> " + words.MissedProgram, "> ", "> > /release it", "> ", "> " + words.Again, "> ", "> " + words.Later, "> - yes",
		"> ", "> " + words.LaterProgram, "> - push it"}, "\n"))
	assert.NotContains(t, got, e.words.SkillUse("/release"))
	assert.NotContains(t, got, words.Missed)
}

func TestBroker_ARemarkKeepsWhatItIsAboutBesideAMissedText(t *testing.T) {
	for _, kind := range []string{store.MailForward, store.MailUser} {
		e := newEnv(t)
		got := e.shown(store.Letter{Kind: kind, Text: "fix this", About: "“this” is the header",
			Missed: &store.Missed{Text: "fix it", Brief: "the brief"}})
		_, added, _ := strings.Cut(got, words.LabelAdded+"\n")
		assert.Equal(t, strings.Join([]string{"> “this” is the header", "> ", "> " + words.Missed, "> ", "> > fix it", "> ", "> the brief"}, "\n"), added)
	}
}

type brokenStore struct{ tries atomic.Int64 }

func (s *brokenStore) Claim(context.Context, store.Address) (*store.Delivery, error) {
	s.tries.Add(1)
	return nil, errors.New("disk")
}

func (s *brokenStore) Waiting(context.Context, store.Caller) (store.Task, error) {
	return store.Task{}, errors.New("disk")
}

func (s *brokenStore) PilotTurned(context.Context, store.Address, int64) (store.PilotTurn, error) {
	return store.PilotSame, errors.New("disk")
}

func (s *brokenStore) TellPilot(context.Context, string, store.PilotTurn) error {
	return errors.New("disk")
}

func (e *env) pilot(on bool) {
	e.t.Helper()
	require.NoError(e.t, e.record.SetAutopilot(e.t.Context(), "W1", on))
}

func (e *env) says(name, text string) {
	e.t.Helper()
	require.NoError(e.t, e.config.SetText("texts/"+name+".md", &text))
}

const (
	saysOn  = "agterm-hub: The user turned autopilot on for this task. This is what they tell you with it, in their own words:\n> Go on alone."
	saysOff = "agterm-hub: The user turned autopilot off for this task. This is what they tell you with it, in their own words:\n> Ask again."
)

func TestBroker_ASessionAtWorkIsToldOfAutopilotOnce(t *testing.T) {
	e := newEnv(t)
	e.works()
	e.pilot(true)
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)), "there is no text for it")
	e.says("autopilot-on", "Go on alone.")
	e.says("autopilot-off", "Ask again.")
	assert.Equal(t, saysOn, added(t, e.tell(event(ToolDone, 0, nil))))
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)))
	e.pilot(false)
	e.pilot(true)
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)), "nothing changed for the session")
	e.pilot(false)
	assert.Equal(t, saysOff, added(t, e.tell(event(ToolDone, 0, nil))))
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)))
}

func TestBroker_WithoutATextForOffTheOneForOnComesAgain(t *testing.T) {
	e := newEnv(t)
	e.works()
	e.says("autopilot-on", "Go on alone.")
	for range 2 {
		e.pilot(true)
		assert.Equal(t, saysOn, added(t, e.tell(event(ToolDone, 0, nil))))
		e.pilot(false)
		assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)))
	}
}

func TestBroker_WordsForAutopilotAWaiterDidNotPassOnComeAgain(t *testing.T) {
	e := newEnv(t)
	e.works()
	e.says("autopilot-on", "Go on alone.")
	e.pilot(true)
	l := e.open(event(ToolDone, 0, nil))
	assert.Contains(t, l.reply().Stdout, "Go on alone.")
	require.NoError(t, l.Close())
	e.eventually(func() bool { return e.tell(event(ToolDone, 0, nil)) != (Reply{}) })
}

func TestBroker_AnIdleSessionIsToldOfAutopilotOnlyWithATextThatHasItGoOn(t *testing.T) {
	for _, tt := range []struct {
		kind string
		told bool
	}{{store.MailUser, true}, {store.MailForward, true}, {store.MailPilot, true}, {store.MailAsk, false}, {store.MailNotice, false}, {store.MailTell, false}} {
		t.Run(tt.kind, func(t *testing.T) {
			e := newEnv(t)
			e.works()
			e.says("autopilot-on", "Go on alone.")
			e.pilot(true)
			need := e.need("Merge it?")
			assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)), "the call that asked")
			e.tell(event(Stop, 0, nil))
			l := e.waits(0)
			defer l.Close()
			m := store.Message{Kind: tt.kind, Text: "hello", Session: "S1", Pane: "P1", Conversation: "C1", Need: need, Out: true}
			if tt.told {
				task, err := e.record.Waiting(t.Context(), caller)
				require.NoError(t, err)
				m.Task = &task.ID
			}
			_, err := e.record.Post(t.Context(), m)
			require.NoError(t, err)
			e.Deliver("P1", false)
			got := l.reply().Stderr
			l.got()
			assert.Contains(t, got, "hello")
			assert.Equal(t, tt.told, strings.HasSuffix(got, "\n\n"+saysOn+"\n"), got)
			assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)))
		})
	}
}

func TestBroker_WordsForAutopilotThatDoNotFitComeWithTheNextHook(t *testing.T) {
	e := newEnv(t)
	e.works()
	e.says("autopilot-on", "Go on alone.")
	e.pilot(true)
	e.post(strings.Repeat("x", shownMax-50))
	assert.NotContains(t, added(t, e.tell(event(ToolDone, 0, nil))), "Go on alone.")
	assert.Equal(t, saysOn, added(t, e.tell(event(ToolDone, 0, nil))))
}

func TestBroker_ARecordItCannotReadHoldsTheMailAndIsReadAgain(t *testing.T) {
	e := newEnv(t)
	broken := &brokenStore{}
	e.stop()
	e.start()
	e.post("one")
	e.Store = broken
	assert.Equal(t, Reply{}, e.tell(event(ToolDone, 0, nil)))
	e.tell(event(Stop, 0, nil))
	l := e.waits(0)
	defer l.Close()
	e.eventually(func() bool { return broken.tries.Load() >= 3 })
	assert.True(t, e.Listens("P1"))
}
