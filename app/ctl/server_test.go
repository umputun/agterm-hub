package ctl_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/ctl/mocks"
	"github.com/umputun/agterm-hub/app/store"
)

// serve answers with a handler until the test ends, and gives the path of the socket.
func serve(t *testing.T, h ctl.Handler) (socket string, stop func()) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ctl")
	require.NoError(t, err)
	socket = filepath.Join(dir, "s")
	listener, err := ctl.Listen(t.Context(), socket)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- ctl.Serve(ctx, listener, h) }()
	ended := false
	stop = func() {
		if !ended {
			ended = true
			cancel()
			require.NoError(t, <-done)
		}
	}
	t.Cleanup(func() { stop(); _ = os.RemoveAll(dir) })
	return socket, stop
}

func TestRun_ACommandAndItsAnswer(t *testing.T) {
	h := &mocks.HandlerMock{CommandFunc: func(_ context.Context, r ctl.Request) (string, error) {
		switch r.Name {
		case "refuse":
			return "", store.RefusedError("not now")
		case "away":
			return "", ctl.ErrNoServer
		case "starting":
			return "", ctl.ErrStarting
		case "fail":
			return "", errors.New("broken")
		case "panic":
			panic("oh")
		}
		return "ok " + r.Args[0], nil
	}}
	socket, stop := serve(t, h)
	sent := ctl.Request{Name: "stage", Args: []string{"it’s\ndone"}, Caller: store.Caller{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1"}, Entrypoint: "cli", Socket: "/s"}
	got, err := ctl.Run(t.Context(), socket, sent)
	require.NoError(t, err)
	assert.Equal(t, "ok it’s\ndone", got)
	assert.Equal(t, sent, h.CommandCalls()[0].R)

	_, err = ctl.Run(t.Context(), socket, ctl.Request{Name: "refuse"})
	assert.Equal(t, store.RefusedError("not now"), err)
	_, err = ctl.Run(t.Context(), socket, ctl.Request{Name: "fail"})
	require.EqualError(t, err, "broken")
	_, err = ctl.Run(t.Context(), socket, ctl.Request{Name: "away"})
	require.ErrorIs(t, err, ctl.ErrNoServer)
	_, err = ctl.Run(t.Context(), socket, ctl.Request{Name: "starting"})
	require.ErrorIs(t, err, ctl.ErrStarting)
	_, err = ctl.Run(t.Context(), socket, ctl.Request{Name: "panic"})
	require.EqualError(t, err, "panic failed: oh")

	info, err := os.Stat(socket)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	stop()
	_, err = ctl.Run(t.Context(), socket, sent)
	require.ErrorIs(t, err, ctl.ErrNoServer)
}

func TestRun_ASocketOutOfReachIsNoMissingServer(t *testing.T) {
	// add from a sandbox said nothing, as where nobody uses the hub
	folder := filepath.Join(t.TempDir(), "shut")
	require.NoError(t, os.Mkdir(folder, 0))
	t.Cleanup(func() { _ = os.Chmod(folder, 0o700) }) //nolint:gosec // the folder has to be removed
	_, err := ctl.Run(t.Context(), filepath.Join(folder, "s"), ctl.Request{Name: "add"})
	require.ErrorContains(t, err, "cannot reach agterm-hub")
	require.ErrorIs(t, err, ctl.ErrNoAnswer)
	assert.NotErrorIs(t, err, ctl.ErrNoServer)
}

func TestServe_AHookGetsItsConnection(t *testing.T) {
	h := &mocks.HandlerMock{ServeFunc: func(_ context.Context, conn net.Conn, event json.RawMessage) {
		defer conn.Close()
		_, _ = conn.Write([]byte("held"))
	}}
	socket, _ := serve(t, h)
	conn, err := net.Dial("unix", socket)
	require.NoError(t, err)
	defer conn.Close()
	_, err = conn.Write([]byte(`{"hook":{"hook":"wait","window":"W1"}}` + "\n"))
	require.NoError(t, err)
	data := make([]byte, 10)
	n, err := conn.Read(data)
	require.NoError(t, err)
	assert.Equal(t, "held", string(data[:n]))
	assert.JSONEq(t, `{"hook":"wait","window":"W1"}`, string(h.ServeCalls()[0].Event), "as it came: only the agent knows what is in it")
}

func TestServe_WhatCannotBeReadHoldsUpNothing(t *testing.T) {
	h := &mocks.HandlerMock{CommandFunc: func(context.Context, ctl.Request) (string, error) { return "ok", nil }}
	socket, _ := serve(t, h)
	for _, text := range []string{"", "nonsense\n", "{}\n"} {
		conn, err := net.Dial("unix", socket)
		require.NoError(t, err)
		_, err = conn.Write([]byte(text))
		require.NoError(t, err)
		// a line that is whole or too long can have its answer already, which ends the connection
		if err = conn.(*net.UnixConn).CloseWrite(); !errors.Is(err, syscall.ENOTCONN) {
			require.NoError(t, err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := conn.Read(make([]byte, 10))
		require.Error(t, err)
		assert.Zero(t, n)
		require.NotErrorIs(t, err, os.ErrDeadlineExceeded)
		_ = conn.Close()
	}
	got, err := ctl.Run(t.Context(), socket, ctl.Request{Name: "stage"})
	require.NoError(t, err)
	assert.Equal(t, "ok", got)
}

func TestServe_ACommandIsDoneToItsEndAlthoughItsClientLeft(t *testing.T) {
	begun, goOn, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	h := &mocks.HandlerMock{CommandFunc: func(ctx context.Context, _ ctl.Request) (string, error) {
		close(begun)
		<-goOn
		done <- ctx.Err()
		return "", nil
	}}
	socket, _ := serve(t, h)
	ctx, cancel := context.WithCancel(t.Context())
	left := make(chan error, 1)
	go func() {
		_, err := ctl.Run(ctx, socket, ctl.Request{Name: "stage"})
		left <- err
	}()
	<-begun
	cancel()
	require.ErrorIs(t, <-left, context.Canceled)
	close(goOn)
	require.NoError(t, <-done)
}

// late takes a connection just before the server ends.
type late struct {
	net.Listener
	end func()
}

func (l late) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	l.end()
	return conn, err //nolint:wrapcheck // the server looks at the error itself
}

// a report got no answer then, and was lost although the next server would have taken it
func TestServe_ACommandThatComesAtTheEndIsForTheNextServer(t *testing.T) {
	dir, err := os.MkdirTemp("", "ctl")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "s")
	listener, err := ctl.Listen(t.Context(), socket)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- ctl.Serve(ctx, late{listener, cancel}, &mocks.HandlerMock{}) }()
	_, err = ctl.Run(t.Context(), socket, ctl.Request{Name: "finish"})
	require.ErrorIs(t, err, ctl.ErrNoServer)
	require.NoError(t, <-done)
}

type tired struct {
	net.Listener
	fails []error
}

func (l *tired) Accept() (net.Conn, error) {
	if len(l.fails) > 0 {
		err := l.fails[0]
		l.fails = l.fails[1:]
		return nil, &net.OpError{Op: "accept", Err: os.NewSyscallError("accept", err)}
	}
	return l.Listener.Accept() //nolint:wrapcheck // the server looks at the error itself
}

func TestServe_GoesOnAfterItRanOutOfFiles(t *testing.T) {
	dir, err := os.MkdirTemp("", "ctl")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "s")
	listener, err := ctl.Listen(t.Context(), socket)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	h := &mocks.HandlerMock{CommandFunc: func(context.Context, ctl.Request) (string, error) { return "ok", nil }}
	go func() {
		done <- ctl.Serve(ctx, &tired{listener, []error{syscall.EMFILE, syscall.ENFILE, syscall.ECONNABORTED}}, h)
	}()
	got, err := ctl.Run(t.Context(), socket, ctl.Request{Name: "look"})
	require.NoError(t, err)
	assert.Equal(t, "ok", got)
	cancel()
	require.NoError(t, <-done)
}

func TestListen_TakesThePlaceOfASocketThatWasLeft(t *testing.T) {
	h := &mocks.HandlerMock{CommandFunc: func(context.Context, ctl.Request) (string, error) { return "ok", nil }}
	dir, err := os.MkdirTemp("", "ctl")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	left := filepath.Join(dir, "s")
	require.NoError(t, os.WriteFile(left, nil, 0o600))
	listener, err := ctl.Listen(t.Context(), left)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.NoError(t, ctl.Serve(ctx, listener, h))
}
