package hooks

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

const thread = "00000000-1234-7000-8000-123456789abc"

func TestCodexHook_RecognizesItsOption(t *testing.T) {
	opt := CodexHook("'/opt/tools/hub program'")
	assert.True(t, HasCodexHook([]string{"codex", "-c", opt}))
	assert.False(t, HasCodexHook([]string{"codex", opt}))
	assert.False(t, HasCodexHook([]string{"codex", "-c", "model=other"}))
}

func TestBroker_CodexTakesWorkOnlyOnItsOwnPrompt(t *testing.T) {
	e := newEnv(t)
	signals := make(chan string, 3)
	e.Signal = func(by store.Caller) error { signals <- by.Conversation; return nil }
	data := fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "/logs/rollout-date-" + thread + ".jsonl", "prompt": transcript.CodexSignal}
	ev := event(codexPrompt, 0, data)
	l := e.open(ev)
	defer l.Close()
	e.listens(true)
	e.postTo(thread, "first task")
	reply := l.reply()
	assert.Contains(t, reply.Stdout, "first task")
	assert.Contains(t, reply.Stdout, transcript.CodexMail)
	assert.Contains(t, reply.Stdout, "UserPromptSubmit")
	assert.Empty(t, reply.Stderr)
	assert.Empty(t, e.after)
	l.got()
	assert.Equal(t, "first task", (<-e.after).Text)
	e.listens(false)
	e.postTo(thread, "follow up")
	e.Deliver("P1", false)
	select {
	case id := <-signals:
		assert.Equal(t, thread, id)
	case <-time.After(5 * time.Second):
		t.Fatal("no signal")
	}
	assert.Empty(t, e.after)
	assert.Empty(t, signals)
	assert.Contains(t, e.tell(ev).Stdout, "follow up")
	assert.Equal(t, "follow up", (<-e.after).Text)
}

func TestBroker_AnUnrelatedTurnCannotTakeOverACodexTask(t *testing.T) {
	e := newEnv(t)
	for _, changed := range []fields{{"agent_id": "child"}, {"transcript_path": nil}, {"session_id": "other"}, {"hook_event_name": "Stop"}} {
		in := fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "/logs/rollout-date-" + thread + ".jsonl", "prompt": transcript.CodexSignal}
		maps.Copy(in, changed)
		assert.Empty(t, e.tell(event(codexPrompt, 0, in)))
		assert.Empty(t, e.Log("P1"))
	}
}

func TestBroker_CodexRetriesOnlyAnIdleThreadAndStops(t *testing.T) {
	e := newEnv(t)
	signals := make(chan string, 3)
	e.Signal = func(by store.Caller) error { signals <- by.Conversation; return nil }
	now := store.Now()
	e.Now = func() float64 { return now }
	ev := event(codexPrompt, now, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "/logs/rollout-date-" + thread + ".jsonl", "prompt": transcript.CodexSignal})
	l := e.open(ev)
	defer l.Close()
	e.listens(true)
	e.postTo(thread, "first")
	l.reply()
	l.got()
	e.listens(false)
	e.postTo(thread, "next")
	assertSignal(t, signals)
	steer := event(codexPrompt, now, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "/logs/rollout-date-" + thread + ".jsonl", "prompt": "continue"})
	assert.Empty(t, e.tell(steer))
	e.Deliver("P1", false)
	e.mu.Lock()
	assert.NotZero(t, e.panes["P1"].Queued)
	e.mu.Unlock()
	now += 3600
	assert.True(t, e.Takes("P1", transcript.Turn{State: transcript.Running}))
	e.Deliver("P1", false)
	assert.Empty(t, signals)
	idle := transcript.Turn{State: transcript.Ended, Ended: now}
	assert.True(t, e.Takes("P1", idle))
	e.Deliver("P1", false)
	assert.Empty(t, signals)
	now += 31
	e.mu.Lock()
	id := e.panes["P1"].WakeID
	e.mu.Unlock()
	assert.True(t, e.Takes("P1", idle))
	e.RetryCodex("P1", id, idle)
	e.Deliver("P1", false)
	assertSignal(t, signals)
	now += 31
	assert.False(t, e.Takes("P1", idle))
	e.ForgetWake("P1", "another id")
	assert.False(t, e.Takes("P1", idle))
	require.NoError(t, e.record.DropMessage(t.Context(), id))
	e.ForgetWake("P1", id)
	assert.True(t, e.Takes("P1", idle))
	e.postTo(thread, "another")
	assertSignal(t, signals)
	queued := now
	now += 5
	e.restart()
	e.Now = func() float64 { return now }
	e.Signal = func(by store.Caller) error { signals <- by.Conversation; return nil }
	assert.False(t, e.CodexSeen("P1", thread))
	e.Deliver("P1", false)
	assert.True(t, e.Takes("P1", transcript.Turn{Started: now + 1, State: transcript.Running}))
	e.mu.Lock()
	assert.InDelta(t, queued, e.panes["P1"].Queued, 0.00001)
	assert.Equal(t, 1, e.panes["P1"].Attempts)
	e.mu.Unlock()
	assert.Empty(t, signals)
}

func TestBroker_AnOrdinaryPromptMovesThePaneWithoutTakingMail(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{thread, "00000000-1234-7000-8000-abcdef123456"} {
		path := "/logs/rollout-date-" + id + ".jsonl"
		in := fields{"hook_event_name": "UserPromptSubmit", "session_id": id, "transcript_path": path, "prompt": "a private question"}
		assert.Empty(t, e.tell(event(codexPrompt, 0, in)))
		assert.Equal(t, path, e.Log("P1"))
	}
	assert.Less(t, bindTime+reconnectTime+handTime, time.Duration(hookSeconds)*time.Second)
}

func assertSignal(t *testing.T, signals <-chan string) {
	t.Helper()
	select {
	case got := <-signals:
		assert.Equal(t, thread, got)
	case <-time.After(5 * time.Second):
		t.Fatal("no signal")
	}
}

func TestBroker_CodexCollectsANoteOnlyOnce(t *testing.T) {
	e := newEnv(t)
	e.Signal = func(store.Caller) error { return nil }
	ev := event(codexPrompt, 0, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "/logs/rollout-date-" + thread + ".jsonl", "prompt": transcript.CodexSignal})
	l := e.open(ev)
	defer l.Close()
	e.listens(true)
	_, err := e.record.Post(t.Context(), store.Message{Kind: store.MailTell, Text: "the note", Session: "S1", Pane: "P1", Conversation: thread, Out: true})
	require.NoError(t, err)
	e.Deliver("P1", false)
	assert.Contains(t, l.reply().Stdout, transcript.CodexNotice)
	e.Deliver("P1", false)
	l.got()
	e.Deliver("P1", false)
	e.mu.Lock()
	assert.Zero(t, e.panes["P1"].Queued)
	e.mu.Unlock()
}

func TestBroker_AnEmptyTurnDoesNotAcknowledgeAMessage(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.Now = func() float64 { return now }
	signals := make(chan string, 3)
	e.Signal = func(by store.Caller) error { signals <- by.Conversation; return nil }
	e.tell(event(codexPrompt, now, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "rollout-date-" + thread + ".jsonl", "prompt": "hello"}))
	assert.False(t, e.Listens("P1"))
	e.postTo(thread, "waiting")
	for attempt := 1; attempt <= 2; attempt++ {
		assertSignal(t, signals)
		now += 32
		turn := transcript.Turn{State: transcript.Ended, Started: now - 31, Ended: now - 29}
		assert.Equal(t, attempt == 1, e.Takes("P1", turn))
		if attempt == 1 {
			e.mu.Lock()
			id := e.panes["P1"].WakeID
			e.mu.Unlock()
			e.RetryCodex("P1", id, turn)
			e.Deliver("P1", false)
		}
	}
}

func TestBroker_CodexLaunchAndListenerAreSeparate(t *testing.T) {
	e := newEnv(t)
	ev := func(id, text string) Event {
		return event(codexPrompt, 0, fields{"hook_event_name": "UserPromptSubmit", "session_id": id, "transcript_path": "rollout-date-" + id + ".jsonl", "prompt": text})
	}
	l := e.open(ev(thread, transcript.CodexSignal))
	defer l.Close()
	e.listens(true)
	require.True(t, e.CodexStarted("P1", thread))
	const other = "00000000-1234-7000-8000-000000000002"
	e.tell(ev(other, "ordinary question"))
	assert.Equal(t, other, transcript.CodexThread(e.Log("P1")))
	assert.False(t, e.Listens("P1"))
	assert.False(t, e.CodexStarted("P1", thread))
	assert.False(t, e.CodexStarted("P1", other))
}

func TestBroker_CodexCanBindAfterRestartButHasNoLiveWaiter(t *testing.T) {
	e := newEnv(t)
	ev := event(codexPrompt, 0, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "rollout-date-" + thread + ".jsonl", "prompt": transcript.CodexSignal})
	l := e.open(ev)
	e.listens(true)
	require.NoError(t, l.Close())
	e.listens(false)
	e.restart()
	assert.True(t, e.CodexStarted("P1", thread))
	assert.False(t, e.Listens("P1"))
}

func TestBroker_RestartAfterCommitReleasesTheNextWake(t *testing.T) {
	e := newEnv(t)
	signals := make(chan string, 2)
	send := func(by store.Caller) error { signals <- by.Conversation; return nil }
	e.Signal = send
	e.tell(event(codexPrompt, 0, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "rollout-date-" + thread + ".jsonl", "prompt": "hello"}))
	e.postTo(thread, "first")
	assertSignal(t, signals)
	mail, err := e.record.Claim(t.Context(), store.Address{Session: "S1", Pane: "P1", Conversation: thread})
	require.NoError(t, err)
	require.Len(t, mail.Letters, 1)
	require.NoError(t, mail.Commit(t.Context(), mail.Letters[0].ID))
	e.restart()
	e.Signal = send
	e.postTo(thread, "next")
	assertSignal(t, signals)
}

func TestBroker_StaleMailDoesNotBlockTheNextCodexWake(t *testing.T) {
	for _, wait := range []bool{false, true} {
		e := newEnv(t)
		signals := make(chan string, 2)
		e.Signal = func(by store.Caller) error { signals <- by.Conversation; return nil }
		e.tell(event(codexPrompt, 0, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "rollout-date-" + thread + ".jsonl", "prompt": "hello"}))
		ctx := t.Context()
		by := store.Caller{Window: "W1", Session: "S1", Pane: "P1", Conversation: thread}
		_, _, err := e.record.Join(ctx, store.Joining{About: "the parser", Task: store.Task{Window: "W1", Session: "S1", Pane: "P1", Conversation: thread, Project: "/p/app", Title: "the parser"}})
		require.NoError(t, err)
		task, err := e.record.Report(ctx, by, store.Report{Kind: store.KindNeed, Text: "Which file?", Context: "[]"})
		require.NoError(t, err)
		id, err := e.record.Post(ctx, store.Message{Task: &task.ID, Kind: store.MailPilot, Need: task.Need, Session: "S1", Pane: "P1", Conversation: thread, Text: "first", Out: true})
		require.NoError(t, err)
		e.Deliver("P1", false)
		assertSignal(t, signals)
		e.mu.Lock()
		p := e.panes["P1"]
		assert.Equal(t, id, p.WakeID)
		e.mu.Unlock()
		require.NoError(t, e.record.Answered(ctx, task.ID, task.Need))
		d, err := e.record.Claim(ctx, store.Address{Session: "S1", Pane: "P1", Conversation: thread})
		require.NoError(t, err)
		assert.Empty(t, d.Letters)
		d.Release()
		if wait {
			w, pane := e.enter(event(codexPrompt, store.Now(), fields{"session_id": thread, "prompt": transcript.CodexSignal}))
			require.NotNil(t, w)
			e.leave(pane, w, false)
		} else {
			e.CheckWakes(t.Context(), "W1", nil)
		}
		e.mu.Lock()
		assert.Empty(t, p.WakeID)
		assert.Zero(t, p.Queued)
		assert.Zero(t, p.Attempts)
		e.mu.Unlock()
		e.postTo(thread, "new")
		assertSignal(t, signals)
	}
}

func TestBroker_CodexReportConfirmsOnlyItsOwnThread(t *testing.T) {
	e := newEnv(t)
	e.tell(event(codexPrompt, 0, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "rollout-date-" + thread + ".jsonl", "prompt": "continue", "turn_id": "first"}))
	e.restart()
	assert.True(t, e.BindingPrompt("P1", thread, transcript.Text{TurnID: "first", At: store.Now() + 1}))
	assert.False(t, e.BindingPrompt("P1", thread, transcript.Text{TurnID: "second"}))
	by := store.Caller{Window: "W1", Session: "S1", Pane: "P1", Conversation: "old"}
	e.CodexReported(by)
	assert.False(t, e.CodexSeen("P1", thread))
	by.Conversation = thread
	e.CodexReported(by)
	assert.True(t, e.CodexSeen("P1", thread))
}
