// Package agterm is the client of agterm's control socket.
package agterm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"time"
)

const (
	callLimit = 10 * time.Second
	// a restart waits for the old shell and for the new one, and a review first saves what is being typed on it
	slowLimit = 30 * time.Second

	maxRequest = 1 << 20
	maxReply   = 64 << 20

	connectTries = 10
	connectPause = 100 * time.Millisecond
)

// Client sends commands to one running agterm. It is safe for concurrent use and keeps no connection open.
type Client struct {
	socket string
	trees  *treeReads
}

// New makes a client of the agterm that listens on this socket.
func New(socket string) *Client {
	return &Client{socket: socket, trees: newTreeReads()}
}

// Version is the version of the running agterm.
func (c *Client) Version(ctx context.Context) (string, error) {
	res, err := ask[struct {
		App App `json:"app"`
	}](ctx, c, request{Cmd: "version"})
	return res.App.Version, err
}

// Restoring is what agterm does with its sessions over a restart.
type Restoring struct {
	Active     string `json:"active"`     // the mode it runs in
	Configured string `json:"configured"` // the one of the settings, which counts from the next start
	Reason     string `json:"unavailableReason"`
}

// Live is the mode in which the programs of the sessions outlive agterm. Only there it can start one again.
const Live = "live"

// Restoring reads the restore mode of the running agterm.
func (c *Client) Restoring(ctx context.Context) (Restoring, error) {
	res, err := ask[struct {
		Restore Restoring `json:"restore"`
	}](ctx, c, request{Cmd: "restore.mode"})
	return res.Restore, err
}

type request struct {
	Cmd    string `json:"cmd"`
	Target string `json:"target,omitempty"`
	Args   args   `json:"args"`
}

// args has the arguments of all commands, since agterm drops a name it does not know without a word.
type args struct {
	Window   string `json:"window,omitempty"`
	Pane     string `json:"pane,omitempty"`
	PaneID   string `json:"paneID,omitempty"`
	Name     string `json:"name,omitempty"`
	Text     string `json:"text,omitempty"`
	All      bool   `json:"all,omitempty"`
	Lines    int    `json:"lines,omitempty"`
	Mode     string `json:"mode,omitempty"`
	To       string `json:"to,omitempty"`
	Command  string `json:"command,omitempty"`
	Undoable bool   `json:"undoable,omitempty"`
	// an empty list says that there are none, and agterm refuses the command without it
	ExpectCompanions []string `json:"expectCompanions,omitzero"`

	Workspace       string   `json:"workspace,omitempty"`
	WorkspaceName   string   `json:"workspaceName,omitempty"`
	CreateWorkspace bool     `json:"createWorkspace,omitempty"`
	Cwd             string   `json:"cwd,omitempty"`
	NoSelect        bool     `json:"noSelect,omitempty"`
	Tint            string   `json:"tint,omitempty"`
	TintOn          []string `json:"tintOn,omitempty"`

	Status  string  `json:"status,omitempty"`
	Blink   bool    `json:"blink,omitempty"`
	Until   float64 `json:"until,omitempty"`
	Wake    string  `json:"wake,omitempty"`
	Title   string  `json:"title,omitempty"`
	Body    string  `json:"body,omitempty"`
	Message string  `json:"message,omitempty"`
	Detail  string  `json:"detail,omitempty"`
	Spinner string  `json:"spinner,omitempty"`

	URL          string `json:"url,omitempty"`
	MarkdownFile string `json:"markdownFile,omitempty"`
	PDF          string `json:"pdf,omitempty"`
	Image        string `json:"image,omitempty"`
	TextFile     string `json:"textFile,omitempty"`
	Folder       string `json:"folder,omitempty"`
	FollowFile   bool   `json:"followFile,omitempty"`
	Chromeless   bool   `json:"chromeless,omitempty"`
	JavaScript   bool   `json:"javascript,omitempty"`
	CtrlTab      bool   `json:"ctrlTab,omitempty"`
	Navigation   bool   `json:"navigation,omitempty"`
	Browse       bool   `json:"browse,omitempty"`
	Persistent   bool   `json:"persistent,omitempty"`
	SizePercent  int    `json:"sizePercent,omitempty"`
	Session      string `json:"session,omitempty"`
	TitleBar     bool   `json:"titleBar,omitempty"`

	Recipients []string `json:"recipients,omitempty"`
	Identity   string   `json:"identity,omitempty"`
	IDs        []string `json:"ids,omitempty"`

	Run   string   `json:"run,omitempty"`
	After string   `json:"after,omitempty"`
	Kinds []string `json:"kinds,omitempty"`
	Limit int      `json:"limit,omitempty"`

	Review *reviewArgs `json:"review,omitempty"`
}

// at names a pane: left, right and scratch are places, anything else is the id of a pane.
func (a args) at(pane string) args {
	switch pane {
	case "", Left, Right, Scratch:
		a.Pane = pane
	default:
		a.PaneID = pane
	}
	return a
}

type reply struct {
	OK         bool            `json:"ok"`
	Result     json.RawMessage `json:"result"`
	Error      string          `json:"error"`
	Unanswered bool            `json:"unanswered"`
}

// on sends a command to one session. agterm takes the one the user looks at when none is named, so that is refused here.
func (c *Client) on(ctx context.Context, cmd, window, session string, a args) (json.RawMessage, error) {
	if window == "" || session == "" {
		return nil, &RefusedError{Cmd: cmd, Text: "no session was named"}
	}
	a.Window = window
	return c.call(ctx, request{Cmd: cmd, Target: session, Args: a})
}

// call sends one command and gives its result, which a refused one can have too. Nothing is ever sent twice.
func (c *Client) call(ctx context.Context, req request) (json.RawMessage, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", req.Cmd, err)
	}
	if len(body) > maxRequest {
		return nil, &RefusedError{Cmd: req.Cmd, Text: "the command is over 1 MB"}
	}
	ctx, cancel := context.WithTimeout(ctx, limitOf(req.Cmd))
	defer cancel()

	conn, err := c.connect(ctx)
	if err != nil {
		return nil, &NotSentError{Cmd: req.Cmd, Err: err}
	}
	defer conn.Close()
	// reads and writes know nothing of a context
	defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })()

	// agterm runs a command that came whole, also without its newline
	if n, werr := conn.Write(append(body, '\n')); werr != nil && n < len(body) {
		return nil, &NotSentError{Cmd: req.Cmd, Err: causeOf(ctx, werr)}
	}
	line, err := bufio.NewReader(io.LimitReader(conn, maxReply)).ReadBytes('\n')
	if len(bytes.TrimSpace(line)) == 0 {
		if err == nil || errors.Is(err, io.EOF) {
			return nil, &UnknownError{Cmd: req.Cmd, Err: errNoAnswer}
		}
		return nil, &UnknownError{Cmd: req.Cmd, Err: fmt.Errorf("%w: %w", errNoAnswer, causeOf(ctx, err))}
	}
	return result(req.Cmd, line)
}

// connect tries again for a second, since a running agterm whose queue is full looks like one that is gone.
func (c *Client) connect(ctx context.Context) (net.Conn, error) {
	var dialer net.Dialer
	for try := 1; ; try++ {
		conn, err := dialer.DialContext(ctx, "unix", c.socket)
		if err == nil {
			return conn, nil
		}
		if try == connectTries || !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, fmt.Errorf("connect: %w", causeOf(ctx, err))
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("connect: %w", ctx.Err())
		case <-time.After(connectPause):
		}
	}
}

// result takes a line of agterm apart.
func result(cmd string, line []byte) (json.RawMessage, error) {
	var res reply
	if err := json.Unmarshal(line, &res); err != nil {
		return nil, &UnknownError{Cmd: cmd, Err: errBroken}
	}
	if res.OK {
		return res.Result, nil
	}
	if res.Unanswered {
		return nil, &UnknownError{Cmd: cmd, Err: fmt.Errorf("%w: %s", errNoAnswer, res.Error)}
	}
	if res.Error == "" {
		return nil, &UnknownError{Cmd: cmd, Err: errNoAnswer}
	}
	return res.Result, refused(cmd, res.Error)
}

// ask is the result of a command that has one.
func ask[T any](ctx context.Context, c *Client, req request) (T, error) {
	raw, err := c.call(ctx, req)
	return decode[T](req.Cmd, raw, err)
}

func decode[T any](cmd string, raw json.RawMessage, err error) (T, error) {
	var res T
	if err != nil {
		return res, err
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return res, &UnknownError{Cmd: cmd, Err: errBroken}
	}
	return res, nil
}

func limitOf(cmd string) time.Duration {
	switch cmd {
	case "session.restart", "review.submit", "review.move":
		return slowLimit
	}
	return callLimit
}

// causeOf is the end of the context where that is why the connection failed.
func causeOf(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%w", ctx.Err())
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return err
}
