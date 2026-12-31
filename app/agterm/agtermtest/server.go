package agtermtest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"strings"
	"time"
)

const (
	maxRequest = 1 << 20
	ioLimit    = 10 * time.Second
)

// Request is a command as it came over the socket.
type Request struct {
	Cmd    string
	Target string
	Args   map[string]any
}

// Fault is something that goes wrong with a command. Without one of its marks it only makes the command slow.
type Fault struct {
	Cmd    string // "" for any command
	Times  int    // how many commands it is for, 0 for one, below 0 for all from now on
	Before time.Duration
	After  time.Duration // between the command and its reply

	Refuse string // refuses the command with this text
	// the reply is lost, or cut in the middle, or says that another host did not answer
	Drop       bool
	Half       bool
	Unanswered bool
	Undone     bool // with one of the three: the command was not done either
}

type out map[string]any

// put sets a value that is there, since agterm leaves out all others.
func (o out) put(name string, value any) {
	if v := reflect.ValueOf(value); v.IsValid() && !v.IsZero() && (v.Kind() != reflect.Slice || v.Len() > 0) {
		o[name] = value
	}
}

// refusal is why a command was turned down.
type refusal string

func (r refusal) Error() string { return string(r) }

func refuse(format string, values ...any) error { return refusal(fmt.Sprintf(format, values...)) }

// call is one command on its way. The handlers say in about what it was about.
type call struct {
	target string
	about  Command
}

type handler func(a *App, c *call, raw json.RawMessage) (out, error)

// command makes a handler of a method, whose last argument has the names the command takes.
func command[T any](run func(a *App, c *call, in T) (out, error)) handler {
	return func(a *App, c *call, raw json.RawMessage) (out, error) {
		var in T
		if err := known(raw, reflect.TypeFor[T]()); err != nil {
			return nil, refuse("invalid request: %s: %v", c.about.Cmd, err)
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, refuse("invalid request: %s: %v", c.about.Cmd, err)
		}
		return run(a, c, in)
	}
}

// known refuses a name that the type does not have, in the same case.
func known(raw json.RawMessage, t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[json.RawMessage]() {
		return nil
	}
	if t.Kind() != reflect.Struct && t.Kind() != reflect.Map && t.Kind() != reflect.Slice || string(raw) == "null" {
		return nil
	}
	if t.Kind() == reflect.Slice {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return errors.New("a list was expected")
		}
		for _, item := range items {
			if err := known(item, t.Elem()); err != nil {
				return err
			}
		}
		return nil
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return errors.New("an object was expected")
	}
	types := map[string]reflect.Type{}
	if t.Kind() == reflect.Struct {
		for _, f := range reflect.VisibleFields(t) {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			types[name] = f.Type
		}
	}
	for name, value := range values {
		of, ok := types[name]
		if t.Kind() == reflect.Map {
			of, ok = t.Elem(), true
		}
		if !ok || name == "" {
			return fmt.Errorf("unknown argument %q", name)
		}
		if err := known(value, of); err != nil {
			return err
		}
	}
	return nil
}

// Fail makes something go wrong with a command to come. Of several faults for one command the first goes first.
func (a *App) Fail(f Fault) {
	if f.Times == 0 {
		f.Times = 1
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.faults = append(a.faults, &f)
}

// Recover takes back all faults that did not happen yet.
func (a *App) Recover() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.faults = nil
}

// Listen starts to answer on a socket. After Quit or Crash it is a new start of agterm: what was open is there again,
// the mail and the events are gone.
func (a *App) Listen(socket string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listener != nil {
		return errors.New("it listens already")
	}
	// the socket of a crash is replaced in one step, so nobody finds the path empty meanwhile
	fresh := socket + "~"
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: fresh, Net: "unix"})
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	listener.SetUnlinkOnClose(false)
	if err := os.Rename(fresh, socket); err != nil {
		_ = listener.Close()
		_ = os.Remove(fresh)
		return fmt.Errorf("put the socket in its place: %w", err)
	}
	if a.socket != "" {
		a.run, a.seq, a.events = newID(), 0, nil
		for _, s := range a.sessions {
			for _, p := range s.panes() {
				p.Mail = nil
			}
		}
	}
	a.socket, a.listener, a.quit = socket, listener, make(chan struct{})
	a.conns.Add(1)
	go a.accept(listener)
	return nil
}

// Socket is the path of the socket it listens on, or did last.
func (a *App) Socket() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.socket
}

// Quit ends it as the user does: the socket is gone, and a command that is on its way gets no reply. Listen starts it
// again.
func (a *App) Quit() { a.stop(true) }

// Crash ends it and leaves the socket behind, which then refuses every connection.
func (a *App) Crash() { a.stop(false) }

func (a *App) stop(unlink bool) {
	a.mu.Lock()
	listener := a.listener
	if listener != nil {
		if unlink {
			_ = os.Remove(a.socket)
		}
		_ = listener.Close()
		close(a.quit)
		a.listener = nil
	}
	a.mu.Unlock()
	a.conns.Wait()
}

func (a *App) accept(listener *net.UnixListener) {
	defer a.conns.Done()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		a.conns.Go(func() { a.serve(conn) })
	}
}

func (a *App) serve(conn *net.UnixConn) {
	defer conn.Close()
	a.mu.Lock()
	quit := a.quit
	a.mu.Unlock()
	served := make(chan struct{})
	defer close(served)
	go func() {
		// a client that never sends its command must not hold up the end
		select {
		case <-quit:
			_ = conn.SetDeadline(time.Unix(1, 0))
		case <-served:
		}
	}()
	_ = conn.SetReadDeadline(time.Now().Add(ioLimit))
	line, err := bufio.NewReader(io.LimitReader(conn, maxRequest+1)).ReadBytes('\n')
	body := bytes.TrimSuffix(line, []byte("\n"))
	res := encode(nil, refusal("request too large or read failed"))
	if len(bytes.TrimSpace(body)) > 0 && len(body) <= maxRequest && (err == nil || errors.Is(err, io.EOF)) {
		res = a.answer(body, quit)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(ioLimit))
	_, _ = conn.Write(res)
}

// answer does a command and gives the bytes of its reply, none for one that is lost.
func (a *App) answer(body []byte, quit <-chan struct{}) []byte {
	var req struct {
		Cmd    string          `json:"cmd"`
		Target string          `json:"target"`
		Args   json.RawMessage `json:"args"`
	}
	if err := known(body, reflect.TypeOf(req)); err != nil {
		return encode(nil, refuse("invalid request: %v", err))
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return encode(nil, refuse("invalid request: %v", err))
	}
	if len(req.Args) == 0 || string(req.Args) == "null" {
		req.Args = json.RawMessage("{}")
	}
	asked := Request{Cmd: req.Cmd, Target: req.Target}
	_ = json.Unmarshal(req.Args, &asked.Args)

	fault := a.receive(asked)
	if !pause(fault.Before, quit) {
		return nil
	}
	var res out
	var err error
	switch {
	case fault.Refuse != "":
		err = refusal(fault.Refuse)
	case !fault.Undone:
		res, err = a.do(asked, req.Args)
	}
	if !pause(fault.After, quit) || fault.Drop {
		return nil
	}
	if fault.Unanswered {
		return []byte(`{"ok":false,"unanswered":true,"error":"the other host did not answer in time"}` + "\n")
	}
	line := encode(res, err)
	if fault.Half {
		return line[:len(line)/2]
	}
	return line
}

// receive keeps a command and finds the fault it meets.
func (a *App) receive(req Request) Fault {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, req)
	for i, f := range a.faults {
		if f.Cmd != "" && f.Cmd != req.Cmd {
			continue
		}
		f.Times--
		if f.Times == 0 {
			a.faults = append(a.faults[:i:i], a.faults[i+1:]...)
		}
		return *f
	}
	return Fault{}
}

func (a *App) do(req Request, raw json.RawMessage) (out, error) {
	run, ok := commands[req.Cmd]
	if !ok {
		return nil, refuse("invalid request: unknown command %s", req.Cmd)
	}
	c := &call{target: req.Target, about: Command{Request: req}}
	a.mu.Lock()
	res, err := run(a, c, raw)
	a.mu.Unlock()
	if err == nil && a.OnCommand != nil {
		a.OnCommand(c.about)
	}
	return res, err
}

func encode(res out, err error) []byte {
	reply := out{"ok": err == nil}
	if err != nil {
		reply["error"] = err.Error()
	}
	reply.put("result", res)
	line, jerr := json.Marshal(reply)
	if jerr != nil {
		return []byte(`{"ok":false,"error":"the reply cannot be written"}` + "\n")
	}
	return append(line, '\n')
}

// pause waits, and is false when the end came first.
func pause(d time.Duration, quit <-chan struct{}) bool {
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-quit:
		return false
	}
}

// commands are all it knows, which is what the hub uses and what a session needs to play its part.
var commands = map[string]handler{
	"version":      command((*App).version),
	"restore.mode": command((*App).restoreMode),
	"window.list":  command((*App).windowList),
	"tree":         command((*App).tree),

	"window.select":         command((*App).windowSelect),
	"session.new":           command((*App).sessionNew),
	"session.companion.new": command((*App).companionNew),
	"session.select":        command((*App).sessionSelect),
	"session.move":          command((*App).sessionMove),
	"session.rename":        command((*App).sessionRename),
	"session.close":         command((*App).sessionClose),
	"session.close.checked": command((*App).sessionCloseChecked),
	"session.focus":         command((*App).sessionFocus),
	"session.scratch":       command((*App).sessionScratch),
	"session.split":         command((*App).sessionSplit),
	"session.status":        command((*App).sessionStatus),
	"session.snooze":        command((*App).sessionSnooze),
	"session.unsnooze":      command((*App).sessionUnsnooze),
	"session.flag":          command((*App).sessionFlag),
	"session.hud.open":      command((*App).hudOpen),
	"session.hud.close":     command((*App).hudClose),
	"notify":                command((*App).notify),
	"keymap.run":            command((*App).keymapRun),

	"session.text":       command((*App).sessionText),
	"surface.cursor":     command((*App).surfaceCursor),
	"session.type":       command((*App).sessionType),
	"session.paste.text": command((*App).sessionPaste),
	"session.restart":    command((*App).sessionRestart),

	"session.overlay.open":  command((*App).overlayOpen),
	"session.overlay.close": command((*App).overlayClose),
	"session.overlay.hide":  command((*App).overlayHide),
	"session.overlay.show":  command((*App).overlayShow),

	"review.open":   command((*App).reviewOpen),
	"review.note":   command((*App).reviewNote),
	"review.show":   command((*App).reviewShow),
	"review.result": command((*App).reviewShow),
	"review.answer": command((*App).reviewAnswer),
	"review.submit": command((*App).reviewSubmit),
	"review.cancel": command((*App).reviewCancel),
	"review.move":   command((*App).reviewMove),
	"review.later":  command((*App).reviewLater),

	"events.read": command((*App).eventsRead),
}
