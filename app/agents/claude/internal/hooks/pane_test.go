package hooks

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/store"
)

func (e *env) busy() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.panes["P1"]; p != nil {
		return p.Busy
	}
	return 0
}

func TestBroker_ATurnIsMarkedFromItsPromptToItsEnd(t *testing.T) {
	now := store.Now()
	tests := []struct {
		name string
		ev   Event
		busy bool
	}{
		{"stop", event(Stop, now, nil), false},
		{"a waiter of the stop alone", event(Wait, now, fields{"hook_event_name": "Stop"}), false},
		{"startup", event(SessionStart, now, fields{"source": "startup"}), false},
		{"clear", event(SessionStart, now, fields{"source": "clear", "session_id": "C2"}), false},
		{"resume", event(SessionStart, now, fields{"source": "resume"}), false},
		{"compaction in the middle of a turn", event(SessionStart, now, fields{"source": "compact"}), true},
		{"a waiter of a compaction", event(Wait, now, fields{"hook_event_name": "SessionStart", "source": "compact"}), true},
		{"a tool call", event(ToolDone, now, nil), true},
		{"an interrupt", event(Interrupt, now, nil), true},
		{"the end of a subagent", event(Stop, now, fields{"agent_id": "a1"}), true},
		{"a stop from before the prompt", event(Stop, now-20, nil), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.tell(event(Prompt, now-10, nil))
			require.InDelta(t, now-10, e.busy(), 0.001)
			l := e.open(tt.ev)
			defer l.Close()
			if tt.ev.Hook == Wait {
				e.listens(true)
			} else {
				l.reply()
			}
			assert.Equal(t, tt.busy, e.busy() != 0)
		})
	}
}

func TestBroker_AToolCallMarksATurnWhosePromptWasMissed(t *testing.T) {
	e := newEnv(t)
	e.tell(event(ToolDone, 0, nil))
	assert.NotZero(t, e.busy())
}

func TestBroker_AClockSetBackDoesNotHoldATurnForGood(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.tell(event(Prompt, now+3600, nil))
	e.tell(event(Stop, now, nil))
	assert.Zero(t, e.busy())
}

func TestBroker_AClearedConversationIsLeftAtOnce(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.tell(event(Prompt, now-10, nil))
	e.tell(event(SessionStart, now, fields{"source": "clear", "session_id": "C2"}))
	assert.Equal(t, "/logs/C2.jsonl", e.Log(e.Conversation("P1")))
	e.tell(event(Stop, now-5, nil))
	assert.Equal(t, "/logs/C2.jsonl", e.Log(e.Conversation("P1")), "that event is older")
	e.tell(event(ToolDone, now+1, fields{"agent_id": "a1"}))
	assert.Equal(t, "/logs/C2.jsonl", e.Log(e.Conversation("P1")), "a subagent outlives its conversation")
	e.tell(event(Prompt, now+2, fields{"session_id": "C2", "transcript_path": "/logs/worktree/C2.jsonl"}))
	assert.Equal(t, "/logs/worktree/C2.jsonl", e.Log(e.Conversation("P1")))
	assert.Empty(t, e.Log(e.Conversation("P9")))
}

func TestBroker_Takes(t *testing.T) {
	now := store.Now()
	ended := func(at float64) agents.Turn { return agents.Turn{State: agents.Ended, Ended: at} }
	tests := []struct {
		name    string
		listens bool
		prompt  float64
		turn    agents.Turn
		want    bool
	}{
		{"a turn that runs, without a waiter", false, 0, agents.Turn{State: agents.Running}, true},
		{"an idle session that listens", true, 0, ended(now - 60), true},
		{"an idle session that does not listen", false, 0, ended(now - 60), false},
		{"a turn that is not in the log yet", false, now - 3, ended(now - 60), true},
		{"the same one beside a waiter", true, now - 3, ended(now - 60), true},
		{"a mark of the turn that was cut off", true, now - 20, agents.Turn{State: agents.Stopped, Ended: now - 5}, false},
		{"a turn that never came into the log", true, now - 40, ended(now - 60), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.tell(event(Stop, now-60, nil))
			if tt.prompt != 0 {
				e.tell(event(Prompt, tt.prompt, nil))
			}
			if tt.listens {
				defer e.waits(now - 60).Close()
			}
			assert.Equal(t, tt.want, e.Takes("P1", tt.turn))
		})
	}
	e := newEnv(t)
	assert.False(t, e.Takes("P1", ended(1)))
	assert.True(t, e.Takes("P1", agents.Turn{State: agents.Running}))
}

func TestBroker_ATextTypedAfterATurnWasCutOffWakesTheSession(t *testing.T) {
	now := store.Now()
	cut := agents.Turn{State: agents.Stopped, Ended: now - 5}
	e := newEnv(t)
	e.tell(event(Prompt, now-20, nil))
	assert.False(t, e.CutOff("P1", cut, now), "nothing listens")
	l := e.waits(now - 21)
	defer l.Close()

	assert.False(t, e.CutOff("P1", cut, now-6), "it was typed before")
	assert.False(t, e.CutOff("P1", agents.Turn{State: agents.Ended, Ended: now - 5}, now))
	assert.False(t, e.CutOff("P1", agents.Turn{State: agents.Stopped, Ended: now - 30}, now), "the mark is that of a newer turn")
	assert.False(t, e.CutOff("P9", cut, now))
	e.Notify("P1", true)
	e.Notify("P9", true)
	assert.NotZero(t, e.busy(), "nothing was found to be cut off")

	require.True(t, e.CutOff("P1", cut, now))
	e.post("by itself")
	assert.NotZero(t, e.busy(), "other mail starts nothing")
	e.Notify("P1", true)
	assert.Contains(t, l.reply().Stderr, "by itself")
	l.got()
	assert.Greater(t, e.busy(), now-1, "the turn it wakes is marked")
}

func TestBroker_AWakeEndsWhatTheTurnThatWasCutOffAsked(t *testing.T) {
	// regression: a question and a command of a turn that was cut off stayed open in the one a text started
	now := store.Now()
	e := newEnv(t)
	e.tell(event(Prompt, now-20, nil))
	e.tell(bash(Permission, now-10, "make", nil))
	e.tell(bash(Permission, now-10, "ls", fields{"agent_id": "a1"}))
	e.tell(ask(Tool, now-10, oneQuestion, nil))
	asks := e.open(ask(Permission, now-10, oneQuestion, nil))
	defer asks.Close()
	e.held()
	defer e.waits(now - 21).Close()
	require.True(t, e.CutOff("P1", agents.Turn{State: agents.Stopped, Ended: now - 5}, now))
	e.Notify("P1", true)
	assert.Equal(t, Reply{}, asks.reply())
	assert.Nil(t, e.Asked("C1"))
	assert.Equal(t, []string{"ls"}, e.commands())
	assert.Equal(t, Reply{}, e.tell(ask(Permission, now-9, oneQuestion, nil)), "its hook was late")
}

func TestBroker_AWakeLeavesATurnThatBeganMeanwhile(t *testing.T) {
	now := store.Now()
	e := newEnv(t)
	e.tell(event(Prompt, now-20, nil))
	defer e.waits(now - 21).Close()
	require.True(t, e.CutOff("P1", agents.Turn{State: agents.Stopped, Ended: now - 5}, now))
	e.tell(event(Prompt, now, nil))
	e.Notify("P1", true)
	assert.NotZero(t, e.busy())
}

func TestBroker_Status(t *testing.T) {
	now := store.Now() - 9
	bash := func(hook string, more fields) Event { return bash(hook, now, "make", more) }
	subagent := fields{"agent_id": "a1"}
	tests := []struct {
		name   string
		events []Event
		want   string
	}{
		{"unknown", nil, ""},
		{"started", []Event{event(SessionStart, now, fields{"source": "startup"})}, statusIdle},
		{"at work", []Event{event(Prompt, now, nil)}, statusActive},
		{"done", []Event{event(Prompt, now, nil), event(Stop, now, nil)}, statusCompleted},
		{"done while a subagent works", []Event{event(Stop, now, fields{"background_tasks": []fields{{"type": "monitor", "status": "running"}, {"type": "subagent", "status": "running"}}})}, statusActive},
		{"done while a workflow runs", []Event{event(Stop, now, fields{"background_tasks": []fields{{"type": "workflow", "status": "running"}}})}, statusActive},
		{"done while a command runs", []Event{event(Stop, now, fields{"background_tasks": []fields{{"type": "shell", "status": "running"}}})}, statusActive},
		{"done beside a monitor", []Event{event(Stop, now, fields{"background_tasks": []fields{{"type": "monitor", "status": "running"}}})}, statusCompleted},
		{"done with a subagent that is over", []Event{event(Stop, now, fields{"background_tasks": []fields{{"type": "subagent", "status": "completed"}}})}, statusCompleted},
		{"compacted", []Event{event(Prompt, now, nil), event(SessionStart, now, fields{"source": "compact"})}, statusActive},
		{"interrupted", []Event{event(Prompt, now, nil), event(Interrupt, now, nil)}, statusIdle},
		{"asks", []Event{event(Prompt, now, nil), bash(Permission, nil)}, statusBlocked},
		{"allowed", []Event{bash(Permission, nil), bash(ToolDone, nil)}, statusActive},
		{"refused", []Event{bash(Permission, nil), bash(ToolFailed, nil)}, statusActive},
		{"a subagent works beside its question", []Event{bash(Permission, nil), bash(ToolDone, subagent)}, statusBlocked},
		{"a subagent asks", []Event{event(Stop, now, nil), bash(Permission, subagent)}, statusBlocked},
		{"a subagent was allowed", []Event{event(Stop, now, nil), bash(Permission, subagent), bash(ToolDone, subagent)}, statusActive},
		{"a subagent that asked is over with the turn", []Event{bash(Permission, subagent), event(Stop, now+1, nil)}, statusCompleted},
		{"a subagent that asked is interrupted", []Event{bash(Permission, subagent), event(Interrupt, now+1, nil)}, statusIdle},
		{"a subagent wakes an idle one", []Event{event(SessionStart, now, nil), bash(ToolDone, subagent)}, statusActive},
		{"a subagent of a finished turn", []Event{event(Stop, now, nil), bash(ToolDone, subagent)}, statusCompleted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			for _, ev := range tt.events {
				e.tell(ev)
			}
			right := event(Prompt, now, fields{"session_id": "C9"})
			right.PaneID, right.Slot = "P9", "right"
			e.tell(right)
			assert.Equal(t, tt.want, e.Status("S1"))
			assert.Empty(t, e.Status("S9"))
		})
	}
}

func TestBroker_PromptedIsKeptAfterThePromptIsOver(t *testing.T) {
	now := store.Now() - 9
	e := newEnv(t)
	assert.Zero(t, e.Prompted("C1"))
	e.tell(event(Prompt, now, nil))
	e.tell(bash(Permission, now+1, "make", nil))
	e.tell(bash(ToolFailed, now+2, "pwd", nil))
	assert.InDelta(t, now+1, e.Prompted("C1"), 0.001)
	assert.Zero(t, e.Prompted("C9"))

	subagent := fields{"agent_id": "a1"}
	e.tell(bash(Permission, now+3, "ls", subagent))
	e.tell(bash(ToolFailed, now+4, "cat x", subagent))
	assert.Zero(t, e.Prompted("C1"), "the call that failed is not the one that asked")
	e.tell(event(Stop, now+5, nil))
	e.tell(event(Prompt, now+6, nil))
	e.tell(bash(Permission, now+7, "make", nil))
	assert.InDelta(t, now+7, e.Prompted("C1"), 0.001)

	e.stop()
	e.start()
	assert.Zero(t, e.Prompted("C1"), "the next server can have missed one")
}

func TestBroker_AnotherConversationStartsFromNothing(t *testing.T) {
	// regression: the last turn of the conversation before hid the first events of the new one
	e := newEnv(t)
	now := store.Now()
	e.tell(event(Prompt, now-9, nil))
	e.tell(bash(Permission, now-5, "make", nil))
	e.tell(event(ToolDone, now-4, fields{"session_id": "C2"}))
	e.tell(event(Stop, now-6, fields{"session_id": "C2"}))
	assert.InDelta(t, now-4, e.busy(), 0.001)
	assert.Equal(t, statusActive, e.Status("S1"))
	assert.InDelta(t, now-6, e.panes["P1"].Turned, 0.001)
}

func TestBroker_AClockSetBackDoesNotHoldAStatusForGood(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	subagent := fields{"agent_id": "a1"}
	e.tell(event(Prompt, now+3600, nil))
	e.tell(bash(Permission, now+3600, "make", subagent))
	e.tell(bash(ToolDone, now+3600, "make", subagent))
	e.tell(bash(Permission, now+3600, "make", nil))
	e.tell(event(Interrupt, now-2, nil))
	assert.Equal(t, statusIdle, e.Status("S1"))
	e.tell(event(Stop, now-1, nil))
	assert.Equal(t, statusCompleted, e.Status("S1"))
}

func TestBroker_TheStatusIsThatOfThePaneSeenLast(t *testing.T) {
	// regression: after the clock was set back, or with two seen at once, the order of a map decided
	now := store.Now()
	tests := []struct {
		name      string
		old, live float64
	}{
		{"later", now - 9, now - 5},
		{"from before the clock was set back", now + 3600, now - 5},
		{"both from before it", now + 3600, now + 3700},
		{"at once", now - 5, now - 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.tell(event(Stop, tt.old, nil))
			live := event(Prompt, tt.live, fields{"session_id": "C2"})
			live.PaneID = "P2"
			e.tell(live)
			for range 50 {
				require.Equal(t, statusActive, e.Status("S1"))
			}
		})
	}
}

func TestBroker_ALateEventDoesNotBringAnOldLogBack(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.tell(event(Prompt, now-5, fields{"transcript_path": "/logs/worktree/C1.jsonl"}))
	e.tell(event(Stop, now-9, nil))
	assert.Equal(t, "/logs/worktree/C1.jsonl", e.Log(e.Conversation("P1")))
}

// told is all that a pane says of itself.
type told struct {
	Status   string
	Busy     bool
	Asked    string
	Held     string
	Commands string
}

func (e *env) told() told {
	res := told{Status: e.Status("S1"), Busy: e.busy() != 0, Commands: fmt.Sprint(e.commands())}
	if a := e.Asked("C1"); a != nil {
		res.Asked = a.ID
	}
	if h, ok := e.Pending("C1"); ok {
		res.Held = h.Call
	}
	return res
}

// takes has a server take in an event, whose hook can stay there.
func (e *env) takes(ev Event) {
	e.t.Helper()
	over := make(chan struct{})
	go func() {
		defer close(over)
		_, _ = e.handle(e.t.Context(), ev)
	}()
	e.eventually(func() bool {
		select {
		case <-over:
			return true
		default:
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		p := e.panes["P1"]
		return p != nil && (p.held != nil && p.held.At == ev.At || p.waiter != nil && p.waiter.at == ev.At)
	})
}

func TestBroker_TheEventsOfATurnSayTheSameInAnyOrder(t *testing.T) {
	// regression: an event that came after a later one brought back a prompt or a turn that was over
	start := store.Now() - 100
	type step struct {
		ev   Event
		want told
	}
	a1, a2 := fields{"agent_id": "a1"}, fields{"agent_id": "a2"}
	active := told{Status: statusActive, Busy: true, Commands: "[]"}
	asks := func(commands string) told { return told{Status: statusBlocked, Busy: true, Commands: commands} }
	begin := []step{
		{event(Prompt, start+1, nil), active},
		{event(Wait, start+1.1, fields{"hook_event_name": "UserPromptSubmit"}), active},
	}
	work := slices.Concat(begin, []step{
		{ask(Tool, start+2, oneQuestion, nil), told{Status: statusActive, Busy: true, Asked: "t1", Commands: "[]"}},
		{ask(Permission, start+3, oneQuestion, nil), told{Status: statusBlocked, Busy: true, Asked: "t1", Held: "t1", Commands: "[]"}},
		{ask(ToolDone, start+4, oneQuestion, nil), active},
		{bash(Permission, start+5, "make", nil), asks("[make]")},
		{bash(ToolDone, start+6, "make", nil), active},
		{bash(Permission, start+7, "ls", a1), asks("[ls]")},
		{bash(ToolDone, start+8, "ls", a1), active},
	})
	tests := map[string][]step{
		"a turn that ends": slices.Concat(work, []step{
			{event(Stop, start+9, nil), told{Status: statusCompleted, Commands: "[]"}},
			{event(Wait, start+9.1, fields{"hook_event_name": "Stop"}), told{Status: statusCompleted, Commands: "[]"}},
			{event(Prompt, start+9.2, nil), active},
		}),
		"a turn the user ends": slices.Concat(work, []step{
			{event(Interrupt, start+9, nil), told{Status: statusIdle, Busy: true, Commands: "[]"}},
			{bash(ToolFailed, start+9.1, "rm x", fields{"is_interrupt": true}), told{Status: statusIdle, Busy: true, Commands: "[]"}},
		}),
		"a question the user ends": slices.Concat(work[:4], []step{
			{event(Interrupt, start+9, nil), told{Status: statusIdle, Busy: true, Commands: "[]"}},
		}),
		"a question open at the end": slices.Concat(work[:4], []step{
			{event(Stop, start+9, nil), told{Status: statusCompleted, Commands: "[]"}},
		}),
		"a subagent asks beside its session": slices.Concat(begin, []step{
			{bash(Permission, start+2, "make", nil), asks("[make]")},
			{bash(Permission, start+3, "ls", a1), asks("[ls make]")},
			{bash(ToolDone, start+4, "ls", a1), asks("[make]")},
			{bash(ToolDone, start+5, "make", nil), active},
		}),
		"a session goes on beside the prompt of its subagent": slices.Concat(begin, []step{
			{bash(Permission, start+2, "make", nil), asks("[make]")},
			{bash(Permission, start+3, "ls", a1), asks("[ls make]")},
			{bash(ToolDone, start+4, "make", nil), asks("[ls]")},
			{bash(ToolDone, start+5, "ls", a1), active},
			{bash(ToolDone, start+6, "pwd", nil), active},
		}),
		"a turn ends beside the prompt of a subagent in the background": slices.Concat(begin, []step{
			{bash(Permission, start+2, "ls", a1), asks("[ls]")},
			{event(Stop, start+3, fields{"background_tasks": []fields{{"type": "subagent", "status": "running"}}}), told{Status: statusBlocked, Commands: "[ls]"}},
			{bash(ToolDone, start+4, "ls", a1), told{Status: statusActive, Commands: "[]"}},
		}),
		"two subagents ask": slices.Concat(begin, []step{
			{bash(Permission, start+2, "ls", a1), asks("[ls]")},
			{bash(Permission, start+3, "ls", a2), asks("[ls ls]")},
			{bash(ToolFailed, start+4, "ls", a2), asks("[ls]")},
			{bash(ToolDone, start+5, "ls", a1), active},
		}),
		"a subagent asks after the turn": {
			{event(Stop, start+1, nil), told{Status: statusCompleted, Commands: "[]"}},
			{bash(Permission, start+2, "ls", a1), told{Status: statusBlocked, Commands: "[ls]"}},
			{bash(ToolDone, start+3, "ls", a1), told{Status: statusActive, Commands: "[]"}},
		},
	}
	e := newEnv(t)
	params := e.Params
	for name, steps := range tests {
		for last := range steps {
			// late is the one that comes after all others, the last one for the usual order
			for late := range last + 1 {
				t.Run(fmt.Sprintf("%s/%d after %d", name, late+1, last+1), func(t *testing.T) {
					params.Path = filepath.Join(t.TempDir(), "panes.json")
					e.t, e.Broker = t, New(params)
					e.takes(event(SessionStart, start, fields{"source": "startup"}))
					for i, s := range steps[:last+1] {
						if i != late {
							e.takes(s.ev)
						}
					}
					e.takes(steps[late].ev)
					assert.Equal(t, steps[last].want, e.told())
				})
			}
		}
	}
}
