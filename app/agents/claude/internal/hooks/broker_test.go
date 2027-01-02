package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents/mocks"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const program = "/opt/hub/bin/agterm-hub"

// env is a server with a hub in the window W1, where the session S1 has a Claude in its left pane P1.
type env struct {
	*Broker
	t      *testing.T
	record *store.Store
	words  *words.Words
	config *config.Config
	socket string
	folder string
	after  chan store.Message
	stop   func()
}

func newEnv(t *testing.T) *env {
	t.Helper()
	// a socket has room for a path of 104 bytes
	short, err := os.MkdirTemp("", "h")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(short)) })
	folder := t.TempDir()
	record, err := store.Open(t.Context(), filepath.Join(folder, "hub.db"), "mac")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, record.Close()) })
	cfg, err := config.Load(filepath.Join(folder, "config"))
	require.NoError(t, err)
	reader := &mocks.AgentMock{NameFunc: func() string { return words.Usual },
		SkillUseFunc: func(text string) (string, bool) { return "as a skill", strings.HasPrefix(text, "/") }}
	e := &env{t: t, record: record, words: words.New(cfg, program).For(reader), config: cfg, socket: filepath.Join(short, "s"), folder: folder, after: make(chan store.Message, 100)}
	e.start()
	t.Cleanup(func() { e.stop() })
	return e
}

func (e *env) start() {
	e.t.Helper()
	b := New(Params{Store: e.record, Words: e.words, Path: filepath.Join(e.folder, "panes.json"), Now: store.Now,
		Serves: func(window string) bool { return window == "W1" }, After: func(m store.Message) { e.after <- m }})
	listener, err := (&net.ListenConfig{}).Listen(e.t.Context(), "unix", e.socket)
	require.NoError(e.t, err)
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			running.Go(func() {
				var request struct {
					Hook Event `json:"hook"`
				}
				if json.NewDecoder(conn).Decode(&request) != nil {
					_ = conn.Close()
					return
				}
				b.Serve(ctx, conn, request.Hook)
			})
		}
	})
	e.Broker = b
	e.stop = sync.OnceFunc(func() {
		cancel()
		_ = listener.Close()
		running.Wait()
	})
}

func (e *env) restart() {
	e.t.Helper()
	e.stop()
	e.start()
}

type fields map[string]any

// event is what Claude Code gives the hook of the conversation C1 in P1.
func event(hook string, at float64, more fields) Event {
	name := map[string]string{SessionStart: "SessionStart", Prompt: "UserPromptSubmit", Stop: "Stop", ToolDone: "PostToolUse", Permission: "PermissionRequest"}[hook]
	in := fields{"hook_event_name": name, "session_id": "C1"}
	maps.Copy(in, more)
	if _, ok := in["transcript_path"]; !ok {
		in["transcript_path"] = fmt.Sprintf("/logs/%s.jsonl", in["session_id"])
	}
	data, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	return Event{Hook: hook, Window: "W1", Session: "S1", PaneID: "P1", Slot: "left", At: at, Payload: data}
}

// open sends an event as a hook process does and leaves the connection open.
func (e *env) open(ev Event) *line {
	e.t.Helper()
	conn, err := (&net.Dialer{}).DialContext(e.t.Context(), "unix", e.socket)
	require.NoError(e.t, err)
	l := &line{t: e.t, Conn: conn, dec: json.NewDecoder(conn)}
	require.NoError(e.t, json.NewEncoder(conn).Encode(map[string]Event{"hook": ev}))
	return l
}

// tell is a whole call of a hook, whose process passes on what it gets.
func (e *env) tell(ev Event) Reply {
	e.t.Helper()
	l := e.open(ev)
	defer l.Close()
	r := l.reply()
	if r != (Reply{}) {
		l.got()
	}
	return r
}

// line is the hook process at its end of a connection.
type line struct {
	net.Conn
	t   *testing.T
	dec *json.Decoder
}

func (l *line) reply() Reply {
	l.t.Helper()
	require.NoError(l.t, l.SetDeadline(time.Now().Add(5*time.Second)))
	var r Reply
	require.NoError(l.t, l.dec.Decode(&r))
	return r
}

func (l *line) got() {
	l.t.Helper()
	require.NoError(l.t, json.NewEncoder(l.Conn).Encode(ack{Got: true}))
	_, err := l.Read(make([]byte, 1))
	require.ErrorContains(l.t, err, "EOF")
}

// waits is a waiter that is connected.
func (e *env) waits(at float64) *line {
	e.t.Helper()
	l := e.open(event(Wait, at, fields{"hook_event_name": "Stop"}))
	e.listens(true)
	return l
}

func (e *env) listens(want bool) {
	e.t.Helper()
	require.Eventually(e.t, func() bool { return e.Listens("P1") == want }, 5*time.Second, time.Millisecond)
}

func (e *env) post(text string) { e.postTo("C1", text) }

func (e *env) postTo(conversation, text string) {
	e.t.Helper()
	_, err := e.record.Post(e.t.Context(), store.Message{Kind: store.MailJob, Text: text, Session: "S1", Pane: "P1", Conversation: conversation, Out: true})
	require.NoError(e.t, err)
	e.Notify("P1", false)
}

// left is the mail that still waits for C1.
func (e *env) left() []string {
	e.t.Helper()
	d, err := e.record.Claim(e.t.Context(), store.Address{Session: "S1", Pane: "P1", Conversation: "C1"})
	require.NoError(e.t, err)
	defer d.Release()
	res := make([]string, 0, len(d.Letters))
	for _, l := range d.Letters {
		res = append(res, l.Text)
	}
	return res
}

func (e *env) eventually(what func() bool) {
	e.t.Helper()
	require.Eventually(e.t, what, 5*time.Second, time.Millisecond)
}

// context is what a tool hook adds to a turn.
func added(t *testing.T, r Reply) string {
	t.Helper()
	var out struct {
		Specific struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &out))
	assert.Equal(t, "PostToolUse", out.Specific.Event)
	return out.Specific.Context
}

// process is one hook process.
type process struct {
	client
	in       string
	out, err bytes.Buffer
	ppid     atomic.Int64
	code     chan int
}

func (e *env) process(ev Event) *process {
	p := &process{in: string(ev.Payload), code: make(chan int, 1)}
	p.ppid.Store(7)
	p.client = client{Hook: ev.Hook, Entrypoint: "cli", Window: ev.Window, Session: ev.Session, PaneID: ev.PaneID, Slot: ev.Slot, Program: program,
		Commands: []string{"stage", addCommand}, Parent: func() int { return int(p.ppid.Load()) }, Out: &p.out, Err: &p.err, socket: e.socket, parent: 7,
		pause: time.Millisecond, look: time.Millisecond, next: nextTime}
	return p
}

func (p *process) begin(ctx context.Context) *process {
	at := store.Now()
	p.In = strings.NewReader(p.in)
	go func() { p.code <- p.run(ctx, at) }()
	return p
}

func (p *process) ends(t *testing.T) int {
	t.Helper()
	select {
	case code := <-p.code:
		return code
	case <-time.After(5 * time.Second):
		require.Fail(t, "the hook process goes on")
		return -1
	}
}

func TestBroker_AWindowWithoutAHubGetsAnEmptyAnswerAtOnce(t *testing.T) {
	e := newEnv(t)
	e.post("one")
	for _, hook := range []string{SessionStart, Prompt, Wait, ToolDone, Permission, Stop} {
		ev := event(hook, 0, fields{"tool_name": toolAsk, "tool_input": oneQuestion})
		ev.Window = "W2"
		assert.Equal(t, Reply{}, e.tell(ev), hook)
	}
	assert.False(t, e.Listens("P1"))
	assert.Equal(t, "/logs/C1.jsonl", e.Log(e.Conversation("P1")), "a hub that opens later has to find it")
	assert.Equal(t, []string{"one"}, e.left())
}

func TestBroker_OnlyTheLeftPaneGetsMail(t *testing.T) {
	e := newEnv(t)
	e.post("one")
	for _, hook := range []string{Wait, ToolDone} {
		ev := event(hook, 0, nil)
		ev.Slot = "right"
		assert.Equal(t, Reply{}, e.tell(ev), hook)
	}
}

func TestBroker_AnEventItCannotReadIsNone(t *testing.T) {
	e := newEnv(t)
	for name, ev := range map[string]Event{
		"no object":       {Hook: Wait, Window: "W1", Session: "S1", PaneID: "P1", Slot: "left", Payload: json.RawMessage(`[1]`)},
		"no payload":      {Hook: Wait, Window: "W1", Session: "S1", PaneID: "P1", Slot: "left"},
		"no pane":         {Hook: Wait, Window: "W1", Session: "S1", Slot: "left", Payload: json.RawMessage(`{"session_id":"C1"}`)},
		"no conversation": {Hook: Wait, Window: "W1", Session: "S1", PaneID: "P1", Slot: "left", Payload: json.RawMessage(`{"hook_event_name":"Stop"}`)},
		"unknown hook":    event("later", 0, nil),
	} {
		assert.Equal(t, Reply{}, e.tell(ev), name)
	}
}

func TestBroker_AFieldOfAnotherTypeIsAsAMissingOne(t *testing.T) {
	e := newEnv(t)
	e.tell(event(Stop, 0, fields{"background_tasks": "none", "source": 5, "new": fields{"x": 1}}))
	assert.Equal(t, "/logs/C1.jsonl", e.Log(e.Conversation("P1")))
	assert.Equal(t, statusCompleted, e.Status("S1"))
}

func TestBroker_KeepsSoManyPanesAndForgetsTheOneQuietLongest(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	for i := range panesMax + 2 {
		ev := event(Prompt, now+float64(i)/1000, fields{"session_id": fmt.Sprint("C", i)})
		ev.PaneID = fmt.Sprint("P", i)
		_, _ = e.handle(t.Context(), ev)
	}
	assert.Len(t, e.panes, panesMax)
	assert.Empty(t, e.Log(e.Conversation("P1")))
	assert.NotEmpty(t, e.Log(e.Conversation("P2")))
}

func TestBroker_TheEndOfASessionEndsItsWaiter(t *testing.T) {
	e := newEnv(t)
	l := e.waits(0)
	defer l.Close()
	e.tell(event(SessionEnd, 0, fields{"reason": "clear"}))
	assert.True(t, e.Listens("P1"), "the next conversation comes at once")
	e.tell(event(SessionEnd, 0, fields{"reason": "other", "session_id": "C0"}))
	assert.True(t, e.Listens("P1"), "that conversation was left before")
	e.tell(event(SessionEnd, 0, fields{"reason": "prompt_input_exit"}))
	assert.Equal(t, Reply{}, l.reply())
	assert.Empty(t, e.Log(e.Conversation("P1")))
	assert.Empty(t, e.Status("S1"))
}

func TestBroker_ALateEndOfASessionLeavesTheOneThatWentOn(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.tell(event(Stop, now-9, nil))
	e.tell(event(SessionStart, now-5, fields{"source": "resume"}))
	e.tell(event(SessionEnd, now-6, fields{"reason": "prompt_input_exit"}))
	assert.Equal(t, "/logs/C1.jsonl", e.Log(e.Conversation("P1")))
}

func inP2(ev Event) Event {
	ev.PaneID = "P2"
	return ev
}

func TestBroker_AConversationIsInThePaneWhereItWentOn(t *testing.T) {
	// regression: a pane that closed without a word hid the question of the one that went on, now and then
	e := newEnv(t)
	now := store.Now()
	e.tell(event(Prompt, now-9, nil))
	old := e.waits(now - 9)
	defer old.Close()
	resumed := inP2(event(SessionStart, now-5, fields{"source": "resume"}))
	resumed.Session = "S2"
	e.tell(resumed)
	assert.Equal(t, Reply{}, old.reply())
	e.tell(inP2(ask(Tool, now-4, oneQuestion, nil)))
	e.tell(inP2(bash(Permission, now-3, "make", nil)))
	e.tell(event(ToolDone, now-6, nil))
	assert.Empty(t, e.Log(e.Conversation("P1")), "that one was late")
	assert.NotNil(t, e.Asked("C1"))
	assert.Equal(t, []string{"make"}, e.commands())

	e.tell(event(Prompt, now-2, nil))
	assert.Equal(t, "/logs/C1.jsonl", e.Log(e.Conversation("P1")), "it went back")
	assert.Empty(t, e.Log(e.Conversation("P2")))
	assert.Nil(t, e.Asked("C1"))
}

func TestBroker_TheStatusIsThatOfTheNewestLeftPane(t *testing.T) {
	// regression: a left pane that closed without a word gave the status of its session, now and then
	now := store.Now()
	for range 20 {
		e := newEnv(t)
		e.tell(event(Prompt, now-9, nil))
		e.tell(inP2(event(Stop, now-5, fields{"session_id": "C2"})))
		e.tell(event(ToolDone, now-6, nil))
		require.Equal(t, statusCompleted, e.Status("S1"))
		e.restart()
		require.Equal(t, statusCompleted, e.Status("S1"))
	}
}
