package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/transcript"
)

func TestRun_DoesNothingButForTheClaudeOfASession(t *testing.T) {
	e := newEnv(t)
	e.post("one")
	whole := Env{Hook: ToolDone, Entrypoint: "cli", Window: "W1", Session: "S1", PaneID: "P1", Slot: "left", Parent: os.Getppid}
	tests := []struct {
		name   string
		change func(env *Env)
	}{
		{"a headless Claude", func(env *Env) { env.Entrypoint = "sdk-cli" }},
		{"no entrypoint", func(env *Env) { env.Entrypoint = "" }},
		{"no window", func(env *Env) { env.Window = "" }},
		{"no session", func(env *Env) { env.Session = "" }},
		{"no pane", func(env *Env) { env.PaneID = "" }},
	}
	run := func(env Env) (int, string) {
		var out, err bytes.Buffer
		code := Run(t.Context(), e.socket, bytes.NewReader(event(ToolDone, 0, nil).Payload), env, &out, &err)
		return code, out.String() + err.String()
	}
	for _, tt := range tests {
		env := whole
		tt.change(&env)
		code, text := run(env)
		assert.Zero(t, code, tt.name)
		assert.Empty(t, text, tt.name)
	}
	assert.Empty(t, e.Log("P1"))
	code, text := run(whole)
	assert.Zero(t, code)
	assert.Contains(t, text, "agterm-hub: one")
	assert.Empty(t, e.left())
}

func TestClient_AWaiterWakesClaude(t *testing.T) {
	e := newEnv(t)
	p := e.process(event(Wait, 0, fields{"hook_event_name": "Stop", "last_assistant_message": "done"})).begin(t.Context())
	e.listens(true)
	e.post("fix the build")
	assert.Equal(t, 2, p.ends(t))
	assert.Equal(t, "agterm-hub: fix the build\n", p.err.String())
	assert.Empty(t, p.out.String())
	assert.Empty(t, e.left(), "the record has it before the turn begins")
}

func TestClient_AWaiterGoesOnWithTheNextServer(t *testing.T) {
	// regression: a waiter that ended with its server left Claude deaf until its next hook
	e := newEnv(t)
	p := e.process(event(Wait, 0, fields{"hook_event_name": "Stop"})).begin(t.Context())
	e.listens(true)
	e.stop()
	assert.Empty(t, p.code)
	e.start()
	e.listens(true)
	e.post("one")
	assert.Equal(t, 2, p.ends(t))
	assert.Contains(t, p.err.String(), "one")
}

func TestClient_AWaiterThatAsksAgainDoesNotEndATurn(t *testing.T) {
	e := newEnv(t)
	p := e.process(event(Wait, 0, fields{"hook_event_name": "Stop"})).begin(t.Context())
	e.listens(true)
	e.tell(event(Prompt, 0, nil))
	e.tell(event(ToolDone, 0, nil))
	e.restart()
	e.listens(true)
	assert.NotZero(t, e.busy())
	p.ppid.Store(1)
	assert.Zero(t, p.ends(t))
}

func TestClient_ItEndsWithItsClaude(t *testing.T) {
	e := newEnv(t)
	tests := []struct {
		name string
		ev   Event
	}{
		{"a waiter", event(Wait, 0, fields{"hook_event_name": "Stop"})},
		{"a held question", ask(Permission, 0, oneQuestion, nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := e.process(tt.ev).begin(t.Context())
			e.eventually(func() bool { _, ok := e.Held("C1"); return ok || e.Listens("P1") })
			p.ppid.Store(1)
			assert.Zero(t, p.ends(t))
			e.eventually(func() bool { _, ok := e.Held("C1"); return !ok && !e.Listens("P1") })
			assert.Empty(t, p.out.String()+p.err.String())
		})
	}
	t.Run("a waiter without a server", func(t *testing.T) {
		e.stop()
		p := e.process(tests[0].ev).begin(t.Context())
		p.ppid.Store(1)
		assert.Zero(t, p.ends(t))
	})
	t.Run("with its context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		p := e.process(tests[0].ev).begin(ctx)
		cancel()
		assert.Zero(t, p.ends(t))
	})
}

func TestClient_AClosedStderrEndsAWaiter(t *testing.T) {
	// regression: a restart of the pane keeps the process of Claude and closes only the pipe
	e := newEnv(t)
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer w.Close()
	p := e.process(event(Wait, 0, fields{"hook_event_name": "Stop"}))
	p.stderr = w
	p.begin(t.Context())
	e.listens(true)
	require.NoError(t, r.Close())
	assert.Zero(t, p.ends(t))
	e.listens(false)
	e.post("one")
	assert.Equal(t, []string{"one"}, e.left())
}

type brokenPipe struct{}

func (brokenPipe) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestClient_ATextThatClaudeDidNotGetIsNotDelivered(t *testing.T) {
	e := newEnv(t)
	for _, ev := range []Event{event(Wait, 0, fields{"hook_event_name": "Stop"}), event(ToolDone, 0, nil)} {
		e.post(ev.Hook)
		p := e.process(ev)
		p.stdout, p.stderr = brokenPipe{}, brokenPipe{}
		assert.Zero(t, p.begin(t.Context()).ends(t))
		e.eventually(func() bool { return len(e.left()) > 0 })
	}
}

func TestClient_AHookThatClaudeWaitsForGivesUp(t *testing.T) {
	e := newEnv(t)
	e.stop()
	for _, hook := range []string{SessionStart, Prompt, ToolDone, ToolFailed, Permission, Stop, SessionEnd, Interrupt} {
		p := e.process(event(hook, 0, nil)).begin(t.Context())
		assert.Zero(t, p.ends(t), hook)
		assert.Empty(t, p.out.String()+p.err.String(), hook)
	}
}

func TestClient_ApprovesTheCommandsOfTheHubAlone(t *testing.T) {
	e := newEnv(t)
	e.stop() // it needs no server
	tests := []struct {
		name, command string
		want          bool
	}{
		{"a report", program + " stage reviewing 'done; all'", true},
		{"one that is not for sessions", program + " setup", false},
		{"without a command", program, false},
		{"a session puts itself on the page", program + " add 'x'", true},
		{"a session puts another one there", program + " add 'x' --handoff --session=S2", false},
		{"with another one", program + " stage reviewing 'x' && date", false},
	}
	for _, tt := range tests {
		for _, agent := range []string{"", "a1"} {
			p := e.process(bash(Tool, 0, tt.command, fields{"agent_id": agent})).begin(t.Context())
			assert.Zero(t, p.ends(t))
			if !tt.want {
				assert.Empty(t, p.out.String(), tt.name)
				continue
			}
			assert.JSONEq(t, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","permissionDecisionReason":"a report to agterm-hub"}}`,
				p.out.String(), tt.name)
		}
	}
	p := e.process(event(Tool, 0, fields{"tool_name": "Edit", "tool_input": fields{"command": program + " stage x"}})).begin(t.Context())
	assert.Zero(t, p.ends(t))
	assert.Empty(t, p.out.String())
	p = e.process(event(Tool, 0, fields{"tool_name": "Bash", "tool_input": fields{"command": "date", "Command": program + " stage x y"}})).begin(t.Context())
	assert.Zero(t, p.ends(t))
	assert.Empty(t, p.out.String(), "what runs is date")
}

func TestClient_AnAnswerFromThePageGoesToClaude(t *testing.T) {
	e := newEnv(t)
	q := e.process(ask(Tool, 0, oneQuestion, nil)).begin(t.Context())
	assert.Zero(t, q.ends(t))
	p := e.process(ask(Permission, 0, oneQuestion, nil)).begin(t.Context())
	require.Equal(t, "t1", e.held().ID)
	require.NoError(t, e.Answer("t1", map[string]string{"Which color?": "Red"}))
	assert.Zero(t, p.ends(t))
	assert.Contains(t, p.out.String(), `"answers":{"Which color?":"Red"}`)

	p = e.process(ask(Permission, 0, oneQuestion, nil)).begin(t.Context())
	e.held()
	e.tell(event(Stop, 0, nil))
	assert.Zero(t, p.ends(t))
	assert.Empty(t, p.out.String())
}

func TestClient_AQuestionGoesOnWithTheNextServer(t *testing.T) {
	e := newEnv(t)
	p := e.process(ask(Permission, 0, oneQuestion, nil)).begin(t.Context())
	id := e.held().ID
	e.restart()
	require.NoError(t, e.Answer(e.held().ID, map[string]string{"Which color?": "Red"}))
	assert.Zero(t, p.ends(t))
	assert.Contains(t, p.out.String(), `"answers":{"Which color?":"Red"}`)
	assert.NotEmpty(t, id)
}

func TestClient_AQuestionIsLeftToItsDialogWithoutAServer(t *testing.T) {
	e := newEnv(t)
	p := e.process(ask(Permission, 0, oneQuestion, nil))
	p.next = 20 * time.Millisecond
	p.begin(t.Context())
	e.held()
	e.stop()
	assert.Zero(t, p.ends(t))
	p = e.process(ask(Permission, 0, oneQuestion, nil)).begin(t.Context())
	assert.Zero(t, p.ends(t), "there was none at all")
	assert.Empty(t, p.out.String())
}

// server answers one connection with fixed bytes and gives what it was asked.
func server(t *testing.T, socket string, replies ...string) <-chan string {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	asked := make(chan string, len(replies))
	go func() {
		for _, reply := range replies {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var request json.RawMessage
			_ = json.NewDecoder(conn).Decode(&request)
			asked <- string(request)
			_, _ = io.WriteString(conn, reply)
			_ = conn.Close()
		}
	}()
	return asked
}

func TestClient_SendsOnlyWhatAServerNeeds(t *testing.T) {
	e := newEnv(t)
	e.stop()
	asked := server(t, e.socket, "{}", "{}", "{}")
	big := strings.Repeat("x", 1000)
	for _, tt := range []struct {
		ev   Event
		gone []string
	}{
		{event(ToolDone, 0, fields{"tool_name": "Read", "tool_input": big, "tool_response": big, "later": "kept"}), []string{"tool_response", "tool_input"}},
		{bash(ToolDone, 0, "make", fields{"tool_response": big, "later": "kept"}), []string{"tool_response"}},
		{event(Wait, 0, fields{"prompt": big, "last_assistant_message": big, "later": "kept"}), []string{"prompt", "last_assistant_message"}},
	} {
		assert.Zero(t, e.process(tt.ev).begin(t.Context()).ends(t))
		request := <-asked
		assert.Contains(t, request, `"later":"kept"`)
		assert.Contains(t, request, `"session_id":"C1"`)
		assert.NotContains(t, request, big)
		for _, field := range tt.gone {
			assert.NotContains(t, request, field)
		}
		if tt.ev.Hook == ToolDone && len(tt.gone) == 1 {
			assert.Contains(t, request, "make")
		}
	}
}

func TestClient_AReplyItCannotReadIsNone(t *testing.T) {
	e := newEnv(t)
	e.stop()
	server(t, e.socket, "", "no json", `{"error":"later"}`, `{"stderr":"x","code":2}`, `{"stdout":"x","code":2}`)
	wait := event(Wait, 0, nil)
	p := e.process(wait).begin(t.Context())
	assert.Zero(t, p.ends(t), "it asks again until a reply is empty")
	assert.Empty(t, p.err.String())
	p = e.process(event(Stop, 0, nil)).begin(t.Context())
	assert.Zero(t, p.ends(t))
	p = e.process(event(Stop, 0, nil)).begin(t.Context())
	assert.Zero(t, p.ends(t), "code 2 of another hook would block what Claude does")
	for _, in := range []string{"", "no json", "[1]"} {
		p = e.process(wait)
		p.in = in
		assert.Zero(t, p.begin(t.Context()).ends(t))
	}
}

func TestClient_APauseGrowsAndEndsWithClaude(t *testing.T) {
	c := &client{Parent: func() int { return 7 }, parent: 7, look: 2 * time.Millisecond}
	assert.True(t, c.rest(t.Context(), 5*time.Millisecond))
	c.parent = 8
	assert.False(t, c.rest(t.Context(), time.Hour))
}

func TestClient_CodexReportsOnlyTheThreadWithoutWaitingForARestart(t *testing.T) {
	e := newEnv(t)
	e.stop()
	ev := event(codexPrompt, 0, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "/logs/rollout-date-" + thread + ".jsonl", "prompt": "a private question"})
	p := e.process(ev)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	require.Zero(t, p.begin(ctx).ends(t))
	require.NoError(t, ctx.Err())
	asked := server(t, e.socket, "{}")
	require.Zero(t, e.process(ev).begin(t.Context()).ends(t))
	select {
	case req := <-asked:
		assert.Contains(t, req, thread)
		assert.NotContains(t, req, "a private question")
	case <-time.After(5 * time.Second):
		t.Fatal("no prompt hook")
	}
}

func TestClient_CodexRetriesTheSignalAfterARestart(t *testing.T) {
	e := newEnv(t)
	e.stop()
	p := e.process(event(codexPrompt, 0, fields{"hook_event_name": "UserPromptSubmit", "session_id": thread, "transcript_path": "/logs/rollout-date-" + thread + ".jsonl", "prompt": transcript.CodexSignal}))
	missing := make(chan struct{}, 1)
	p.Parent = func() int {
		select {
		case missing <- struct{}{}:
		default:
		}
		return 7
	}
	p.begin(t.Context())
	select {
	case <-missing:
	case <-time.After(5 * time.Second):
		t.Fatal("the hook did not retry")
	}
	asked := server(t, e.socket, "{}")
	require.Zero(t, p.ends(t))
	select {
	case req := <-asked:
		assert.Contains(t, req, thread)
		assert.Contains(t, req, transcript.CodexSignal)
	case <-time.After(5 * time.Second):
		t.Fatal("no prompt hook")
	}
}
