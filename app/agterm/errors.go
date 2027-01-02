package agterm

import (
	"errors"
	"strings"
)

var (
	errNoAnswer = errors.New("agterm gave no answer")
	errBroken   = errors.New("agterm gave a broken answer")
)

// RefusedError is a command that agterm, or this client before it, turned down. Nothing was done.
type RefusedError struct {
	Cmd  string
	Text string // in agterm's words, without the name of the command in front
}

func (r *RefusedError) Error() string { return r.Text }

// NotSentError is a command that agterm never got, so nothing was done.
type NotSentError struct {
	Cmd string
	Err error
}

func (n *NotSentError) Error() string { return "cannot reach agterm: " + n.Err.Error() }

func (n *NotSentError) Unwrap() error { return n.Err }

// UnknownError is a command of which nobody can tell whether it was done. Look at the state, never send it again.
type UnknownError struct {
	Cmd string
	Err error
}

func (u *UnknownError) Error() string { return u.Err.Error() }

func (u *UnknownError) Unwrap() error { return u.Err }

func refused(cmd, text string) *RefusedError {
	return &RefusedError{Cmd: cmd, Text: strings.TrimPrefix(text, cmd+": ")}
}
