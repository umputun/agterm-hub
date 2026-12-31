package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os/signal"
	"runtime/debug"
	"slices"
	"syscall"
	"time"

	"github.com/umputun/agterm-hub/app/transcript"
)

const (
	dialTime  = time.Second
	replyTime = 3 * time.Second  // for a hook that its session waits for
	pauseMax  = 5 * time.Second  // between two tries of a waiter
	nextTime  = 90 * time.Second // for a question: one that hands over can take a minute to end
	payloads  = 64 << 20         // of what Claude Code gives a hook, in bytes

	addCommand = "add"
)

// Env is what the process of a hook knows of its session, from its arguments and the environment that Claude Code and
// agterm gave it.
type Env struct {
	Hook       string // its name, such as Wait
	Entrypoint string // CLAUDE_CODE_ENTRYPOINT
	Window     string // AGTERM_WINDOW_ID
	Session    string // AGTERM_SESSION_ID
	PaneID     string // AGTERM_PANE_ID
	Slot       string // AGTERM_PANE, left or right
	// Program is the hub as the sessions are told to call it, letter for letter as words.New got it
	Program string
	// Commands are the first arguments of the calls of Program that need no permission
	Commands []string
	// Parent is os.Getppid
	Parent func() int
}

// client is the process of one hook.
type client struct {
	Env
	socket         string
	stdout, stderr io.Writer
	parent         int
	pause, look    time.Duration // the first pause between two tries, and between two looks at Claude
	next           time.Duration // for another server to come
}

// Run is a hook process from start to end and returns its exit code. Any error is 0 with no output: nothing that goes
// wrong here may stop or change a turn. It does nothing for a headless Claude, which has the environment of the session
// it was started from.
func Run(ctx context.Context, socket string, stdin io.Reader, env Env, stdout, stderr io.Writer) int {
	if env.Hook != codexPrompt && env.Entrypoint != "cli" || env.Window == "" || env.Session == "" || env.PaneID == "" {
		return 0
	}
	at := float64(time.Now().UnixMicro()) / 1e6
	// a closed pipe has to be an error of the write, or the server could not be told
	signal.Ignore(syscall.SIGPIPE)
	c := &client{Env: env, socket: socket, stdout: stdout, stderr: stderr, parent: env.Parent(), pause: 250 * time.Millisecond, look: time.Second, next: nextTime}
	return c.run(ctx, stdin, at)
}

func (c *client) run(ctx context.Context, stdin io.Reader, at float64) int {
	data, err := io.ReadAll(io.LimitReader(stdin, payloads))
	if err != nil {
		return 0
	}
	in, ok := read(data)
	if !ok || in.Conversation == "" {
		return 0
	}
	if c.Hook == codexPrompt && !in.codexPrompt() {
		return 0
	}
	if c.Hook == Tool && in.Tool != toolAsk {
		c.approve(in)
		// a subagent has the ids of its session and asks nothing on the page
		if in.Agent != "" || !opensReview(in.command()) {
			return 0
		}
	}
	request, err := json.Marshal(map[string]Event{"hook": {Hook: c.Hook, Window: c.Window, Session: c.Session, PaneID: c.PaneID, Slot: c.Slot, At: at,
		Payload: c.needed(data, in)}})
	if err != nil {
		return 0
	}
	if c.Hook == Permission && in.Tool == toolAsk {
		return c.question(ctx, request)
	}
	if c.Hook == codexPrompt && in.Prompt == transcript.CodexSignal {
		return c.prompt(ctx, request)
	}
	if c.Hook != Wait {
		code, _ := c.ask(ctx, request, false)
		return code
	}
	// one waits for days beside each idle session
	debug.SetGCPercent(10)
	debug.FreeOSMemory()
	pause := c.pause
	for {
		began := time.Now()
		if code, err := c.ask(ctx, request, true); err == nil {
			return code
		}
		if time.Since(began) > pauseMax {
			pause = c.pause
		}
		if !c.rest(ctx, pause) {
			return 0
		}
		pause = min(2*pause, pauseMax)
	}
}

// question waits for the answer to a question dialog. The next server holds it again when this one ends, as it does for
// a new version. Without any hub it is left to the dialog.
func (c *client) question(ctx context.Context, request []byte) int {
	code, err := c.ask(ctx, request, true)
	if absent(err) {
		return 0
	}
	for lost := time.Now(); err != nil && time.Since(lost) < c.next && c.rest(ctx, c.pause); {
		began := time.Now()
		if code, err = c.ask(ctx, request, true); time.Since(began) > c.next/10 {
			lost = time.Now()
		}
	}
	return code
}

// absent tells whether an error is that no server was there to take the request.
func absent(err error) bool {
	op, ok := errors.AsType[*net.OpError](err)
	return ok && op.Op == "dial"
}

// approve allows a shell command that is one call of the hub. It says nothing of any other, which then goes its usual way.
func (c *client) approve(in payload) {
	command := in.command()
	if !Allowed(command, c.Program) {
		return
	}
	words, _ := split(command)
	if len(words) < 2 || !slices.Contains(c.Commands, words[1]) {
		return
	}
	// with a flag it puts another session on the page, which is then told to report and closed after its result
	if words[1] == addCommand && len(words) != 3 {
		return
	}
	text, err := output("PreToolUse", map[string]any{"permissionDecision": "allow", "permissionDecisionReason": "a report to agterm-hub"})
	if err == nil {
		_, _ = io.WriteString(c.stdout, text)
	}
}

// needed is the payload without what no server asks for: the result of a call can have megabytes, and a waiter keeps
// what it sends.
func (c *client) needed(data []byte, in payload) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return data
	}
	delete(fields, "tool_response")
	if in.Tool != toolAsk && in.Tool != toolBash {
		delete(fields, "tool_input")
	}
	if c.Hook == Wait || c.Hook == codexPrompt && in.Prompt != transcript.CodexSignal {
		delete(fields, "prompt")
		delete(fields, "last_assistant_message")
	}
	res, err := json.Marshal(fields)
	if err != nil {
		return data
	}
	return res
}

// ask sends the request, waits for the reply and passes it on. With lasts that can take days, and ends with Claude. An
// error is a server that is away or went away.
func (c *client) ask(ctx context.Context, request []byte, lasts bool) (code int, err error) {
	conn, err := (&net.Dialer{Timeout: dialTime}).DialContext(ctx, "unix", c.socket)
	if err != nil {
		return 0, err //nolint:wrapcheck // nobody reads it
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	_ = conn.SetDeadline(time.Now().Add(replyTime))
	if _, err = conn.Write(append(request, '\n')); err != nil {
		return 0, err //nolint:wrapcheck // nobody reads it
	}
	if lasts {
		_ = conn.SetDeadline(time.Time{})
		go func() {
			for c.rest(ctx, c.look) {
			}
			cancel()
		}()
	}
	var reply Reply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return 0, err //nolint:wrapcheck // nobody reads it
	}
	if reply == (Reply{}) {
		return 0, nil
	}
	return c.pass(conn, reply), nil
}

// pass gives a reply to Claude Code, tells the server that it is there, and waits until the server has that in the
// record: the turn that begins now can report to it at once.
func (c *client) pass(conn net.Conn, reply Reply) int {
	_, errOut := io.WriteString(c.stdout, reply.Stdout)
	_, errText := io.WriteString(c.stderr, reply.Stderr)
	// Claude Code reads the text of a waiter only as that exits
	if errOut != nil || errText != nil || !c.claude() {
		return 0
	}
	_ = conn.SetDeadline(time.Now().Add(replyTime))
	if json.NewEncoder(conn).Encode(ack{Got: true}) != nil {
		return 0
	}
	_, _ = io.Copy(io.Discard, conn)
	// for other hooks this code would block what Claude does
	if c.Hook == Wait && reply.Code == wakesCode {
		return wakesCode
	}
	return 0
}

// rest is a pause, false when Claude or ctx ended in it.
func (c *client) rest(ctx context.Context, pause time.Duration) bool {
	for pause > 0 && c.claude() {
		step := min(pause, c.look)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(step):
		}
		pause -= step
	}
	return c.claude()
}

func (c *client) prompt(ctx context.Context, request []byte) int {
	// retry a missing socket, never a lost reply that may have carried mail.
	until := time.Now().Add(reconnectTime)
	code, err := c.ask(ctx, request, true)
	for absent(err) && time.Now().Before(until) && c.rest(ctx, c.pause) {
		code, err = c.ask(ctx, request, true)
	}
	return code
}
