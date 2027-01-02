//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/store"
)

// claude is the Claude in the left pane of a session: what its hooks tell the server, its transcript and its reports.
type claude struct {
	h                           *hub
	session, pane, conversation string
	log                         string // its transcript

	mu        sync.Mutex
	prompts   int      // how many dialogs it had
	mail      []string // every text it got, newest last
	listening context.CancelFunc
	blocks    time.Time // when its prompt blocks itself, by the first screen that counts down
}

const (
	hookSessionStart = "session-start"
	hookWait         = "wait"
	hookTool         = "tool"
	hookToolDone     = "tool-done"
	hookPermission   = "permission"
	hookInterrupt    = "interrupt"
	hookStop         = "stop"
)

// hookEvent and hookReply are what an installed hook and the server say to each other over the control socket. They stand
// here in full, so that a change of the protocol breaks these tests and not the hooks of open sessions.
type hookEvent struct {
	Hook    string          `json:"hook"`
	Window  string          `json:"window"`
	Session string          `json:"session"`
	PaneID  string          `json:"pane"`
	Slot    string          `json:"slot"`
	At      float64         `json:"at"`
	Payload json.RawMessage `json:"payload"`
}

type hookReply struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Code   int    `json:"code"`
}

// row is a line of a transcript.
type row map[string]any

// claude is that of a session, which starts with the first call.
func (h *hub) claude(session string) *claude {
	h.t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	session = idOf(session)
	if c := h.claudes[session]; c != nil {
		c.h = h
		return c
	}
	return h.newClaude(session, "")
}

// starts has a new Claude take the place of the one in a session, in the conversation it is to resume or one of its own.
func (h *hub) starts(session, command string) *claude {
	h.mu.Lock()
	defer h.mu.Unlock()
	conversation := ""
	if old := h.claudes[session]; old != nil {
		old.leaves()
		conversation = old.conversation + "+"
	}
	if _, resumed, ok := strings.Cut(command, " --resume "); ok {
		conversation = strings.Trim(strings.Fields(resumed)[0], "'")
	}
	return h.newClaude(session, conversation)
}

func (h *hub) newClaude(session, conversation string) *claude {
	s, _ := h.app.Session(session)
	if conversation == "" {
		conversation = "C-" + s.Left.ID
	}
	c := &claude{h: h, session: session, pane: s.Left.ID, conversation: conversation, log: filepath.Join(h.params.Home, ".claude", "projects", "app", conversation+".jsonl")}
	h.claudes[session] = c
	c.hook(hookSessionStart, row{"source": "startup"})
	return c
}

// ago is when something was, as a transcript has it but with the microseconds of the record: cut down to a millisecond it
// could be from before a task that just began.
func ago(seconds float64) string {
	return time.Now().Add(-time.Duration(seconds * float64(time.Second))).UTC().Format("2006-01-02T15:04:05.000000Z")
}

func timed(kind string, seconds float64, more row) row {
	res := row{"type": kind, "timestamp": ago(seconds)}
	maps.Copy(res, more)
	return res
}

// prompt starts a turn, 100 seconds ago or that many.
func prompt(text string, seconds ...float64) row {
	return timed("user", first(seconds, 100), row{"message": row{"content": text}})
}

func first(of []float64, usual float64) float64 {
	if len(of) > 0 {
		return of[0]
	}
	return usual
}

// said is what Claude says in a turn, 90 seconds ago or that many.
func said(text string, seconds ...float64) row {
	return timed("assistant", first(seconds, 90), row{"message": row{"content": []row{{"type": "text", "text": text}}}})
}

// calls is a tool call that is open until returned has its id.
func calls(id, tool string, input row) row {
	return timed("assistant", 85, row{"message": row{"content": []row{{"type": "tool_use", "id": id, "name": tool, "input": input}}}})
}

func returned(id string, more ...row) row {
	block := row{"type": "tool_result", "tool_use_id": id, "content": "ok"}
	for _, one := range more {
		maps.Copy(block, one)
	}
	return timed("user", 84, row{"message": row{"content": []row{block}}})
}

// ended ends a turn, 80 seconds ago or that many. Only one that ended after its task began is about the task.
func ended(seconds ...float64) row {
	return timed("system", first(seconds, 80), row{"subtype": "turn_duration", "durationMs": 1000})
}

// talk puts these rows into the transcript in place of all others.
func (c *claude) talk(rows ...row) { c.h.t.Helper(); require.NoError(c.h.t, c.write(os.O_TRUNC, rows)) }

// adds puts these rows at the end of the transcript.
func (c *claude) adds(rows ...row) {
	c.h.t.Helper()
	require.NoError(c.h.t, c.write(os.O_APPEND, rows))
}

func (c *claude) write(how int, rows []row) error {
	var data bytes.Buffer
	for _, one := range rows {
		if err := json.NewEncoder(&data).Encode(one); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(c.log), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(c.log, os.O_CREATE|os.O_WRONLY|how, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data.Bytes())
	return errors.Join(err, file.Close())
}

// hook tells the server of something in this Claude, with more fields of its payload, and gives the reply.
func (c *claude) hook(name string, more ...row) hookReply {
	res, _ := c.ask(context.Background(), name, more...)
	return res
}

// ask runs a hook as its process does. It says that Claude has the reply unless that is empty.
func (c *claude) ask(ctx context.Context, name string, more ...row) (hookReply, error) {
	conn, err := c.tell(ctx, name, more...)
	if err != nil {
		return hookReply{}, err
	}
	return c.hears(ctx, conn)
}

func (c *claude) tell(ctx context.Context, name string, more ...row) (net.Conn, error) {
	payload := row{"session_id": c.conversation, "transcript_path": c.log, "hook_event_name": name}
	for _, one := range more {
		maps.Copy(payload, one)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.h.socket())
	if err != nil {
		return nil, err
	}
	event := hookEvent{Hook: name, Window: c.h.window, Session: c.session, PaneID: c.pane, Slot: "left", At: store.Now(), Payload: data}
	if err = json.NewEncoder(conn).Encode(map[string]hookEvent{"hook": event}); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return conn, nil
}

func (c *claude) hears(ctx context.Context, conn net.Conn) (reply hookReply, err error) {
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	if err = json.NewDecoder(conn).Decode(&reply); err != nil || reply == (hookReply{}) {
		return reply, err
	}
	c.keep(reply)
	if err = json.NewEncoder(conn).Encode(map[string]bool{"got": true}); err != nil {
		return reply, err
	}
	// the server closes it once the mail counts as delivered
	_, _ = conn.Read(make([]byte, 1))
	return reply, nil
}

// dialog is the id of its next tool call that waits for the user.
func (c *claude) dialog(kind string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prompts++
	return fmt.Sprintf("%s%d", kind, c.prompts)
}

func (c *claude) keep(reply hookReply) {
	text := reply.Stderr
	if text == "" {
		var out struct {
			Specific struct {
				Context string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		_ = json.Unmarshal([]byte(reply.Stdout), &out)
		text = out.Specific.Context
	}
	if text == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mail = append(c.mail, text)
}

// got are the texts it read so far.
func (c *claude) got() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string{}, c.mail...)
}

// listen ends the turn, and has this Claude idle until there is mail, which starts the next one.
func (c *claude) listen() {
	c.deaf()
	c.again()
}

// deaf ends the turn with nobody there to take mail.
func (c *claude) deaf() {
	c.leaves()
	c.hook(hookStop)
}

// again waits for mail at the present server, as a waiting hook does.
func (c *claude) again() {
	c.leaves()
	ctx, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listening = cancel
	go func() { _, _ = c.ask(ctx, hookWait) }()
}

// leaves ends its waiting hook, and tells whether there was one.
func (c *claude) leaves() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listening == nil {
		return false
	}
	c.listening()
	c.listening = nil
	return true
}

// takes has a Claude at work read its mail, as after each tool call, and gives the texts of this time.
func (c *claude) takes() string {
	c.h.t.Helper()
	before := len(c.got())
	c.h.round()
	c.hook(hookToolDone, row{"tool_name": "Bash", "tool_use_id": "T0"})
	return strings.Join(c.got()[before:], "\n")
}

// run is a command of the hub in this session, which has to work.
func (c *claude) run(name string, args ...string) string {
	c.h.t.Helper()
	res, err := c.try(name, args...)
	require.NoError(c.h.t, err)
	return res
}

// try is a command that can be refused.
func (c *claude) try(name string, args ...string) (string, error) {
	return ctl.Run(c.h.t.Context(), c.h.socket(), ctl.Request{Name: name, Args: args, Entrypoint: "cli", Socket: c.h.app.Socket(),
		Caller: store.Caller{Window: c.h.window, Session: c.session, Pane: c.pane, Conversation: c.conversation}})
}
