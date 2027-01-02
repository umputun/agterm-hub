package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

//go:generate moq -out mocks/runner.go -pkg mocks -skip-ensure -fmt goimports . Runner

const runLimit = 30 * time.Second

// Command is one start of a program.
type Command struct {
	Program string   `json:"program"`
	Args    []string `json:"args"`
	Env     []string `json:"env,omitempty"` // NAME=value in place of what this process has, with no value for none at all
}

// String is the command as one would type it.
func (c Command) String() string {
	words := make([]string, 0, len(c.Env)+len(c.Args)+1)
	for _, v := range c.Env {
		if name, value, _ := strings.Cut(v, "="); value != "" {
			words = append(words, name+"="+Quote(value))
		}
	}
	words = append(words, Quote(c.Program))
	for _, arg := range c.Args {
		words = append(words, Quote(arg))
	}
	return strings.Join(words, " ")
}

// Runner runs a program to its end and gives what it wrote to stdout, also beside an error. One that ends with another
// code than 0 is an error. Env is as in Command.
type Runner interface {
	Run(ctx context.Context, env []string, program string, args []string) ([]byte, error)
}

// Programs runs the programs of this Mac.
type Programs struct{}

// Run starts the program without input and waits for its end, 30 seconds at most.
func (Programs) Run(ctx context.Context, env []string, program string, args []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, runLimit)
	defer cancel()
	run := exec.CommandContext(ctx, program, args...) //nolint:gosec // found by its fixed name or a setting of the user
	run.WaitDelay = time.Second
	run.Env = os.Environ()
	for _, own := range env {
		name, value, _ := strings.Cut(own, "=")
		run.Env = slices.DeleteFunc(run.Env, func(v string) bool { return strings.HasPrefix(v, name+"=") })
		if value != "" {
			run.Env = append(run.Env, own)
		}
	}
	var out, errs bytes.Buffer
	run.Stdout, run.Stderr = &out, &errs
	err := run.Run()
	if ctx.Err() != nil {
		return out.Bytes(), fmt.Errorf("run %s: %w", filepath.Base(program), ctx.Err())
	}
	if err != nil {
		if said := lastLine(errs.String()); said != "" {
			err = errors.New(said)
		}
		return out.Bytes(), fmt.Errorf("run %s: %w", filepath.Base(program), err)
	}
	return out.Bytes(), nil
}

// Program is the path of the running program that stays right over an upgrade: Homebrew runs it from a folder with the
// version in its name, which the next upgrade deletes, and keeps a link beside it.
func Program(executable string) string {
	for _, store := range []string{"/Cellar/", "/Caskroom/"} {
		prefix, _, ok := strings.Cut(executable, store)
		if !ok {
			continue
		}
		link := filepath.Join(prefix, "bin", filepath.Base(executable))
		here, err := filepath.EvalSymlinks(executable)
		if err != nil {
			continue
		}
		if there, err := filepath.EvalSymlinks(link); err == nil && there == here {
			return link
		}
	}
	return executable
}

// plain is a word no shell reads anything into, such as /home/user/app or a=b. Any other one is quoted.
var plain = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

// Quote makes one word of a shell command of any text.
func Quote(s string) string {
	if plain.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return strings.TrimSpace(s[strings.LastIndex(s, "\n")+1:])
}
