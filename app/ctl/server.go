package ctl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/store"
)

//go:generate moq -out mocks/handler.go -pkg mocks -skip-ensure -fmt goimports . Handler

const (
	requestTime = 5 * time.Second // for a client to send its request, and to take the reply
	requestMax  = 64 << 20        // bytes
	acceptPause = 100 * time.Millisecond
)

// Handler does what the clients ask for.
type Handler interface {
	// Serve answers a hook and closes its connection.
	Serve(ctx context.Context, conn net.Conn, event json.RawMessage)
	// Command runs a command and gives what it prints. ErrNoServer has the client ask the next server.
	Command(ctx context.Context, r Request) (string, error)
}

// Listen opens the socket. The caller has to be the only server, since a socket that is there is taken as a left one.
func Listen(ctx context.Context, path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("remove the old socket: %w", err)
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("open the socket: %w", err)
	}
	// its folder already keeps everybody else out while this is not done yet
	if err := os.Chmod(path, 0o600); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("protect the socket: %w", err)
	}
	return listener, nil
}

// Serve answers clients until the context ends, and waits for the requests it has by then.
func Serve(ctx context.Context, listener net.Listener, h Handler) error {
	defer context.AfterFunc(ctx, func() { _ = listener.Close() })()
	var open sync.WaitGroup
	defer open.Wait()
	for {
		conn, err := listener.Accept()
		switch {
		case ctx.Err() != nil:
			if err == nil {
				open.Go(func() { serve(ctx, conn, h) })
			}
			return nil
		case err != nil:
			// out of files is over again once some connections are
			if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ECONNABORTED) {
				time.Sleep(acceptPause)
				continue
			}
			return fmt.Errorf("take a connection: %w", err)
		}
		open.Go(func() { serve(ctx, conn, h) })
	}
}

func serve(ctx context.Context, conn net.Conn, h Handler) {
	_ = conn.SetDeadline(time.Now().Add(requestTime))
	var m message
	line, err := bufio.NewReader(io.LimitReader(conn, requestMax)).ReadBytes('\n')
	if err == nil {
		err = json.Unmarshal(line, &m)
	}
	if err != nil {
		// setup and the opener only look whether a server is there, and send nothing
		if len(line) > 0 {
			log.Printf("[WARN] a request on the socket cannot be read: %v", err)
		}
		_ = conn.Close()
		return
	}
	defer conn.Close()
	if len(m.Hook) > 0 && string(m.Hook) != "null" {
		_, _ = safely("a hook", func() (string, error) { h.Serve(ctx, conn, m.Hook); return "", nil })
		return
	}
	if m.Command == nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	// a client that goes away leaves nothing half done
	text, err := safely(m.Command.Name, func() (string, error) {
		if ctx.Err() != nil {
			// the client can ask the next server
			return "", ErrNoServer
		}
		return h.Command(ctx, *m.Command)
	})
	res := reply{Text: text}
	if err != nil {
		_, refused := errors.AsType[store.RefusedError](err)
		res = reply{
			Error:    err.Error(),
			Refused:  refused,
			Away:     errors.Is(err, ErrNoServer),
			Starting: errors.Is(err, ErrStarting),
		}
		if !refused && !res.Away && !res.Starting {
			log.Printf("[WARN] %s: %v", m.Command.Name, err)
		}
	}
	data, err := encode(res)
	if err != nil {
		log.Printf("[WARN] encode the reply to %s: %v", m.Command.Name, err)
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(requestTime))
	_, _ = conn.Write(data)
}

// safely keeps the server and all its windows going when a request panics.
func safely(name string, do func() (string, error)) (text string, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("[ERROR] %s panicked: %v\n%s", name, p, debug.Stack())
			err = fmt.Errorf("%s failed: %v", name, p)
		}
	}()
	return do()
}
