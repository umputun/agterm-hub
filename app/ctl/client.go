package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/umputun/agterm-hub/app/store"
)

const dialTime = time.Second

// ErrNoServer is a socket nobody answers at.
var ErrNoServer = errors.New("agterm-hub does not run")

// ErrNoAnswer is a server that may run but gave no answer. It can have done the command all the same.
var ErrNoAnswer = errors.New("agterm-hub gave no answer")

// ErrStarting is a server that cannot answer before its windows are there.
var ErrStarting = errors.New("agterm-hub is still starting. Try again in a moment")

// noAnswerError is an ErrNoAnswer that says what went wrong.
type noAnswerError struct{ error }

func (e noAnswerError) Unwrap() error { return e.error }

func (noAnswerError) Is(target error) bool { return target == ErrNoAnswer }

// Run has the server at a socket run a command, and gives what it prints. It waits as long as the context lets it. The
// error is a store.RefusedError when the server says why it did not.
func Run(ctx context.Context, socket string, r Request) (string, error) {
	conn, err := (&net.Dialer{Timeout: dialTime}).DialContext(ctx, "unix", socket)
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ECONNREFUSED):
		return "", fmt.Errorf("%w: %w", ErrNoServer, err)
	case err != nil:
		// such as a sandbox that lets nothing out
		return "", noAnswerError{fmt.Errorf("cannot reach agterm-hub: %w", err)}
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	data, err := encode(message{Command: &r})
	if err != nil {
		return "", fmt.Errorf("encode the command: %w", err)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(requestTime))
	if _, err = conn.Write(data); err != nil {
		return "", noAnswerError{fmt.Errorf("send the command: %w", err)}
	}
	var res reply
	if err = json.NewDecoder(conn).Decode(&res); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		// it can have been done all the same
		return "", noAnswerError{fmt.Errorf("agterm-hub gave no answer to %s: %w", r.Name, err)}
	}
	switch {
	case res.Away:
		return "", ErrNoServer
	case res.Starting:
		return "", ErrStarting
	case res.Refused:
		return "", store.RefusedError(res.Error)
	case res.Error != "":
		return "", errors.New(res.Error)
	}
	return res.Text, nil
}
