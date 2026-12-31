package agterm

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// TextRequest names a pane whose text is read: what is on its screen, or with Lines its last lines with text, or with
// All everything it keeps. It is read under whatever lies over the pane.
type TextRequest struct {
	Window  string
	Session string
	Pane    string // Left, Right, Scratch or the id of a pane
	Lines   int
	All     bool
}

// Input is text for the program in a pane.
type Input struct {
	Window  string
	Session string
	Pane    string // Left, Right, Scratch or the id of a pane
	Text    string
}

// NewSession is a session to open, last in its workspace.
type NewSession struct {
	Window    string
	Workspace string // name of the workspace, made when it is missing; "" puts it outside of all
	Cwd       string
	Name      string
	Select    bool // shows it and gives it the keyboard
}

// NewCompanion is a session to open under another one.
type NewCompanion struct {
	Window string
	Parent string
	Cwd    string
	Name   string
	Tint   string   // name of a color, "" for none
	TintOn []string // what gets it: icon, name
	Select bool
}

// Restart is a command line that takes the place of what runs in a pane.
type Restart struct {
	Window  string
	Session string
	Pane    string // Left, Right or the id of a pane
	Command string
}

// Restarted says what a restart changed. The pane keeps its id and loses its mail.
type Restarted struct {
	PaneID string `json:"paneID"`
	OldPID int    `json:"oldPid"`
	NewPID int    `json:"newPid"`
}

// Status is what a session shows in the sidebar. It takes the place of the whole status before it.
type Status struct {
	Window  string
	Session string
	Pane    string // "" for the left one
	Status  string
	Blink   bool
}

// Notice is a message to the user, as a banner and on the session's row.
type Notice struct {
	Window  string
	Session string
	Title   string
	Body    string
}

// HUD is a message over a session, which covers nothing for its panes.
type HUD struct {
	Window  string
	Session string
	Message string
	Detail  string
}

type created struct {
	ID string `json:"id"`
}

// Text reads a pane.
func (c *Client) Text(ctx context.Context, r TextRequest) (string, error) {
	const cmd = "session.text"
	raw, err := c.on(ctx, cmd, r.Window, r.Session, args{Lines: r.Lines, All: r.All}.at(r.Pane))
	res, err := decode[struct {
		Text string `json:"text"`
	}](cmd, raw, err)
	return res.Text, err
}

// Cursor is the column of a pane's cursor, from 0.
func (c *Client) Cursor(ctx context.Context, window, session, pane string) (int, error) {
	const cmd = "surface.cursor"
	target, a := session, args{}.at(pane)
	if a.PaneID == "" && session != "" {
		// a place goes into the target here, and only an id into the arguments
		target, a = "surface:"+session+":"+pane, args{}
	}
	raw, err := c.on(ctx, cmd, window, target, a)
	res, err := decode[struct {
		Cursor *struct {
			Column int `json:"column"`
		} `json:"cursor"`
	}](cmd, raw, err)
	if err != nil {
		return 0, err
	}
	if res.Cursor == nil {
		return 0, &UnknownError{Cmd: cmd, Err: errBroken}
	}
	return res.Cursor.Column, nil
}

// Type sends text as key presses, where a line break is Return and Escape is a key. That it worked says nothing about
// whether the program read them.
func (c *Client) Type(ctx context.Context, in Input) error { return c.write(ctx, "session.type", in) }

// Paste sends text as one paste, so that a program which knows pastes takes line breaks as text.
func (c *Client) Paste(ctx context.Context, in Input) error {
	return c.write(ctx, "session.paste.text", in)
}

func (c *Client) write(ctx context.Context, cmd string, in Input) error {
	// JSON would put a replacement character there without a word
	if !utf8.ValidString(in.Text) {
		return &RefusedError{Cmd: cmd, Text: "the text is not valid UTF-8"}
	}
	if strings.ContainsRune(in.Text, 0) {
		return &RefusedError{Cmd: cmd, Text: "text must not contain a NUL byte"}
	}
	_, err := c.on(ctx, cmd, in.Window, in.Session, args{Text: in.Text}.at(in.Pane))
	return err
}

// NewSession opens a session with a shell and gives its id. Its pane can still be without an id then.
func (c *Client) NewSession(ctx context.Context, s NewSession) (string, error) {
	const cmd = "session.new"
	if s.Window == "" {
		return "", &RefusedError{Cmd: cmd, Text: "no window was named"}
	}
	a := args{Window: s.Window, Cwd: s.Cwd, Name: s.Name, NoSelect: !s.Select}
	if s.Workspace == "" {
		a.Workspace = "root"
	} else {
		a.WorkspaceName, a.CreateWorkspace = s.Workspace, true
	}
	res, err := ask[created](ctx, c, request{Cmd: cmd, Args: a})
	return idOf(cmd, res, err)
}

// NewCompanion opens a session under another one and gives its id. Under a companion it becomes one of the same parent.
func (c *Client) NewCompanion(ctx context.Context, s NewCompanion) (string, error) {
	const cmd = "session.companion.new"
	raw, err := c.on(ctx, cmd, s.Window, s.Parent,
		args{Cwd: s.Cwd, Name: s.Name, Tint: s.Tint, TintOn: s.TintOn, NoSelect: !s.Select})
	res, err := decode[created](cmd, raw, err)
	return idOf(cmd, res, err)
}

func idOf(cmd string, res created, err error) (string, error) {
	if err == nil && res.ID == "" {
		return "", &UnknownError{Cmd: cmd, Err: errBroken}
	}
	return res.ID, err
}

// SelectSession shows a session in its window, which it does not bring to the front. It ends the snooze of the session
// and of its parent.
func (c *Client) SelectSession(ctx context.Context, window, session string) error {
	_, err := c.on(ctx, "session.select", window, session, args{})
	return err
}

// MoveSession moves a session among its neighbors: up, down, top or bottom.
func (c *Client) MoveSession(ctx context.Context, window, session, to string) error {
	_, err := c.on(ctx, "session.move", window, session, args{To: to})
	return err
}

// FocusPane puts the keyboard of a session with a split into its left or right pane, and brings that into view.
func (c *Client) FocusPane(ctx context.Context, window, session, pane string) error {
	const cmd = "session.focus"
	if pane != Left && pane != Right {
		// agterm reads the place alone, and goes to the other pane without one
		return &RefusedError{Cmd: cmd, Text: "no such pane: " + pane}
	}
	_, err := c.on(ctx, cmd, window, session, args{Pane: pane})
	return err
}

// HideScratch takes the scratch terminal off a session. It is no error when there was none.
func (c *Client) HideScratch(ctx context.Context, window, session string) error {
	_, err := c.on(ctx, "session.scratch", window, session, args{Mode: "off"})
	return err
}

// Split gives a session its right pane and the keyboard to it. Its shell comes up later.
func (c *Client) Split(ctx context.Context, window, session string) error {
	_, err := c.on(ctx, "session.split", window, session, args{Mode: "on"})
	return err
}

// RenameSession gives a session another name.
func (c *Client) RenameSession(ctx context.Context, window, session, name string) error {
	_, err := c.on(ctx, "session.rename", window, session, args{Name: name})
	return err
}

// CloseSession closes a session and its companions and ends what runs there at once.
func (c *Client) CloseSession(ctx context.Context, window, session string) error {
	_, err := c.on(ctx, "session.close", window, session, args{})
	return err
}

// CloseUndoable closes a session and its companions, which the user can take back for some seconds. What runs there
// goes on as long.
func (c *Client) CloseUndoable(ctx context.Context, window, session string) error {
	_, err := c.on(ctx, "session.close", window, session, args{Undoable: true})
	return err
}

// CloseChecked closes a session at once, only while its companions are exactly these. Both ids have to be full ones.
func (c *Client) CloseChecked(ctx context.Context, window, session string, companions ...string) error {
	_, err := c.on(ctx, "session.close.checked", window, session,
		args{ExpectCompanions: append([]string{}, companions...)})
	return err
}

// Restart starts a command in a pane in place of what runs there. It can take 20 seconds.
//
// A refused one left the old program as it was. When agterm had ended it already and cannot tell about the new one,
// the error is an unknown outcome.
func (c *Client) Restart(ctx context.Context, r Restart) (Restarted, error) {
	const cmd = "session.restart"
	if strings.TrimSpace(r.Command) == "" {
		// without one agterm starts again what runs there
		return Restarted{}, &RefusedError{Cmd: cmd, Text: "no command was named"}
	}
	raw, err := c.on(ctx, cmd, r.Window, r.Session, args{Command: r.Command}.at(r.Pane))
	// these two come after the old program was ended
	if refusal := (*RefusedError)(nil); errors.As(err, &refusal) && (strings.HasPrefix(refusal.Text, "the old shell ended") ||
		strings.Contains(refusal.Text, "nothing was started and the pane was closed")) {
		return Restarted{}, &UnknownError{Cmd: cmd, Err: err}
	}
	res, err := decode[struct {
		Restart Restarted `json:"restart"`
	}](cmd, raw, err)
	return res.Restart, err
}

// SetStatus sets what a session shows in the sidebar.
func (c *Client) SetStatus(ctx context.Context, s Status) error {
	_, err := c.on(ctx, "session.status", s.Window, s.Session, args{Status: s.Status, Blink: s.Blink}.at(s.Pane))
	return err
}

// Snooze takes a session out of the sidebar until a time, whatever happens in it.
func (c *Client) Snooze(ctx context.Context, window, session string, until time.Time) error {
	_, err := c.on(ctx, "session.snooze", window, session,
		args{Until: float64(until.UnixMilli()) / 1000, Wake: "never"})
	return err
}

// Unsnooze brings a session back, and its parent with it. It is no error when none was away.
func (c *Client) Unsnooze(ctx context.Context, window, session string) error {
	_, err := c.on(ctx, "session.unsnooze", window, session, args{})
	return err
}

// FlagSession marks a session for the flagged ones of the sidebar, or takes the mark off.
func (c *Client) FlagSession(ctx context.Context, window, session string, on bool) error {
	mode := "off"
	if on {
		mode = "on"
	}
	_, err := c.on(ctx, "session.flag", window, session, args{Mode: mode})
	return err
}

// Notify tells the user something.
func (c *Client) Notify(ctx context.Context, n Notice) error {
	_, err := c.on(ctx, "notify", n.Window, n.Session, args{Title: n.Title, Body: n.Body})
	return err
}

// OpenHUD shows a message over a session until it is closed.
func (c *Client) OpenHUD(ctx context.Context, h HUD) error {
	_, err := c.on(ctx, "session.hud.open", h.Window, h.Session,
		args{Message: h.Message, Detail: h.Detail, Spinner: "none"})
	return err
}

// CloseHUD takes the message off a session.
func (c *Client) CloseHUD(ctx context.Context, window, session string) error {
	_, err := c.on(ctx, "session.hud.close", window, session, args{})
	return err
}

// RunKey starts a command of the user's keymap for a session. How that ends is not told.
func (c *Client) RunKey(ctx context.Context, window, session, name string) error {
	_, err := c.on(ctx, "keymap.run", window, session, args{Name: name})
	return err
}
