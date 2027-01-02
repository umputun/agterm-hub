package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"

	"github.com/jessevdk/go-flags"

	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// The commands of a request beside those of the sessions, which board.Commands lists.
const (
	Open    = "open"    // makes or shows the hub of the window
	Restore = "restore" // puts the pages back after a start of agterm
	Add     = "add"     // puts a session on the page
	Asks    = "asks"    // the question that is open in the calling session
	// Usual is the agent of a command that names none
	Usual   = words.Usual
	version = "version" // that of the server
	stop    = "stop"    // ends the server
	retire  = "retire"  // ends the server unless something is on its way there, and tells whether it does
)

const errNoHub = store.RefusedError("This window has no agterm-hub")

// Adding is the command line of add.
type Adding struct {
	Source  string `long:"from" value-name:"PROGRAM" description:"the program that opened the session. Its task stays out of sight until it needs the user"`
	Session string `long:"session" value-name:"ID" description:"the session in agterm, the calling one by default"`
	Handoff bool   `long:"handoff" description:"the session is a companion made for this work just now, and closes after its result"`
	Args    struct {
		Title string `positional-arg-name:"TITLE" description:"a short name of the work"`
	} `positional-args:"yes" required:"yes"`
}

// Serve answers a hook of a session.
func (s *Server) Serve(ctx context.Context, conn net.Conn, event json.RawMessage) {
	s.claude.Serve(ctx, conn, event)
}

// Command runs what a terminal asks for.
func (s *Server) Command(ctx context.Context, r ctl.Request) (string, error) {
	// a session that was told its commands before they had the name of its agent
	r.Agent = cmp.Or(r.Agent, Usual)
	switch r.Name {
	case version:
		return s.Version, nil
	case stop:
		s.stop()
		return "", nil
	case retire:
		ends := s.shuts()
		if ends {
			s.stop()
		}
		return strconv.FormatBool(ends), nil
	}
	if !s.gate.enter() {
		return "", ctl.ErrNoServer
	}
	defer s.gate.leave()
	// a report right after a start would be refused, since its window is not there yet
	select {
	case <-s.taken:
	case <-ctx.Done():
		return "", ctl.ErrNoServer
	}
	switch r.Name {
	case Open:
		return "", s.show(ctx, r.Caller.Window, r.Socket, r.Caller.Session)
	case Restore:
		return "", s.restore(ctx, r.Socket)
	case Add:
		return s.add(ctx, r)
	case Control:
		return s.control(ctx, r)
	case Asks:
		w := s.at(r.Caller.Window)
		if w == nil {
			return "", nil
		}
		return w.Asks(ctx, r.Agent, r.Caller) //nolint:wrapcheck // it says what it did
	}
	w := s.at(r.Caller.Window)
	if w == nil && s.serves(r.Caller.Window) {
		return "", errAway
	}
	if w == nil {
		return "", errNoHub
	}
	call := tasks.Call{
		Name:       r.Name,
		Args:       r.Args,
		Caller:     r.Caller,
		Agent:      r.Agent,
		Entrypoint: r.Entrypoint,
	}
	return w.Command(ctx, call) //nolint:wrapcheck // for the caller
}

// ParseAdding reads the command line of add. A call for help is a flags.Error with the usage in it.
func ParseAdding(args []string) (Adding, error) {
	var opts Adding
	parser := flags.NewNamedParser("agterm-hub", flags.HelpFlag|flags.PassDoubleDash)
	command, err := parser.AddCommand(Add, "Put a session on the page as a task", "", &opts)
	if err != nil {
		return opts, err //nolint:wrapcheck // the tags are fixed
	}
	command.ArgsRequired = true
	rest, err := parser.ParseArgs(append([]string{Add}, args...))
	if err == nil && len(rest) > 0 {
		err = errors.New("the title is one word for a shell, so put it in quotes")
	}
	return opts, err
}

// add finds the window that has a session. With none that has a hub it says nothing, so that the programs which call it
// work without the hub too.
func (s *Server) add(ctx context.Context, r ctl.Request) (string, error) {
	opts, err := ParseAdding(r.Args)
	if err != nil {
		return "", store.RefusedError(err.Error())
	}
	a := tasks.Adding{Title: opts.Args.Title, Source: opts.Source, Session: opts.Session, Handoff: opts.Handoff, Caller: r.Caller, Agent: r.Agent}
	if err = a.Check(); err != nil {
		return "", err
	}
	var unread error
	for _, w := range s.all() {
		said, here, err := w.Add(ctx, a)
		switch {
		case here:
			return said, err //nolint:wrapcheck // for the caller
		case err != nil:
			unread = errors.Join(unread, err)
		}
	}
	return "", unread
}
