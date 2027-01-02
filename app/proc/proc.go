// Package proc runs a program of this Mac to its end.
//
// The hub asks many programs: git, gh, brew, an agent without a terminal. Each can hang, leave processes behind, print
// without an end, or fail with its reason somewhere in a long output. Exec.Run takes care of that once for all: it has a
// limit for the time and can have one for the output, and over these it stops the program with the processes it started.
// One that ends with another code than 0 gives an ExitError with its output.
//
// A Command with a Model runs a command line of the settings in a shell, with the arguments after it. That is how an
// agent is asked one question.
//
// It knows no program by name. What one takes and prints, and which account it is on, is for the caller to know.
// Packages that run a program name an interface Runner of their own, so that a test can do without the program.
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Command is one start of a program or of a headless model.
type Command struct {
	Args  []string // the program first; for a model only what follows its command
	Model Model    // none for any other program
	Dir   string   // a model without one gets a new, empty folder: it lists all files of the folder it starts in
	Input []byte
	Limit time.Duration
	// Most is how many bytes each of its two outputs can have, 0 for no limit. A program that prints more is ended
	Most int
}

// output keeps what a program prints, up to a limit.
type output struct {
	kept bytes.Buffer
	most int
	over func(error)
}

func (o *output) Write(p []byte) (int, error) {
	if o.most > 0 && o.kept.Len()+len(p) > o.most {
		err := fmt.Errorf("it printed more than %d bytes", o.most)
		o.over(err)
		return 0, err
	}
	return o.kept.Write(p) //nolint:wrapcheck // it never fails
}

// Model is the command of the settings that starts a headless model.
type Model struct {
	Line string   // for a shell, with quotes and variables
	Env  []string // its whole environment, nil for that of this program
}

// ExitError is a program that ended with another code than 0.
type ExitError struct {
	Code   int
	Output []byte // what it printed all the same
	Errors string
}

func (e *ExitError) Error() string { return fmt.Sprintf("ended with %d", e.Code) }

// Exec runs the programs of this Mac.
type Exec struct{}

// Run starts the program and waits for its end, for its limit at most.
func (e Exec) Run(ctx context.Context, cmd Command) ([]byte, error) {
	if cmd.Model.Line == "" {
		return e.run(ctx, cmd)
	}
	if cmd.Dir == "" {
		dir, err := os.MkdirTemp("", "agterm-hub-model-")
		if err != nil {
			return nil, fmt.Errorf("make a folder for a model: %w", err)
		}
		defer func() { _ = os.RemoveAll(dir) }()
		cmd.Dir = dir
	}
	// what follows the line is never taken for shell code
	cmd.Args = append([]string{"/bin/sh", "-c", cmd.Model.Line + ` "$@"`, "sh"}, cmd.Args...)
	return e.run(ctx, cmd)
}

func (Exec) run(ctx context.Context, cmd Command) ([]byte, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	ctx, cancel := context.WithTimeout(ctx, cmd.Limit)
	defer cancel()
	run := exec.CommandContext(ctx, cmd.Args[0], cmd.Args[1:]...) //nolint:gosec // the programs are fixed or a setting of the user
	run.Dir, run.Stdin, run.Env = cmd.Dir, bytes.NewReader(cmd.Input), cmd.Model.Env
	// a script can have started others, which end with it only as one group
	run.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	run.Cancel = func() error { return syscall.Kill(-run.Process.Pid, syscall.SIGKILL) }
	// one that left a child behind would hold its output open for ever
	run.WaitDelay = time.Second
	out, errs := output{most: cmd.Most, over: stop}, output{most: cmd.Most, over: stop}
	run.Stdout, run.Stderr = &out, &errs
	err := run.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("run %s: %w", cmd.Args[0], context.Cause(ctx))
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return nil, &ExitError{Code: exit.ExitCode(), Output: out.kept.Bytes(), Errors: errs.kept.String()}
	}
	if err != nil {
		return nil, fmt.Errorf("run %s: %w", cmd.Args[0], err)
	}
	return out.kept.Bytes(), nil
}

// Tail is the end of what a program said about a failure, for the log.
func Tail(err error) string {
	exit, ok := errors.AsType[*ExitError](err)
	if !ok {
		return err.Error()
	}
	said := []rune(strings.TrimSpace(exit.Errors))
	return fmt.Sprintf("%v: %s", exit, string(said[max(0, len(said)-300):]))
}
