package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/hub"
)

const (
	logMax    = 10 << 20 // bytes, from which the log is begun anew
	shellTime = 5 * time.Second
	execTries = 20
	execPause = 500 * time.Millisecond
	pathMark  = "AGTERM-HUB-PATH"
	// settled says that the PATH is that of the user already: a shell can take longer than a report waits for a server
	settled = "AGTERM_HUB_PATH_SETTLED"
	usual   = "/opt/homebrew/bin:/usr/local/bin" // for a shell that does not say its own
)

func (p place) serve(ctx context.Context) error {
	log.Setup(log.Msec, log.LevelBraces, log.Out(os.Stderr), log.Err(os.Stderr))
	params, err := p.params()
	if err != nil {
		return err
	}
	// before the PATH, which can take seconds: a report waits only for a server that has it
	lock, err := hub.Take(ctx, p.state)
	if err != nil {
		return err //nolint:wrapcheck // for the user
	}
	defer lock.Release()
	if os.Getenv(settled) == "" {
		_ = os.Setenv("PATH", joined(loginPath(ctx, os.Getenv("SHELL")), os.Getenv("PATH"), usual, filepath.Join(p.home, ".local", "bin")))
	}
	_ = os.Unsetenv(settled)
	if err = hub.Run(ctx, params); !errors.Is(err, hub.ErrNewer) {
		return err //nolint:wrapcheck // for the user
	}
	log.Printf("[INFO] the server goes on as the new version: %v", err)
	// in this very process, so that there are never two servers. The program is gone for a moment when it is replaced again
	for range execTries {
		if ctx.Err() != nil {
			return nil
		}
		err = lock.HandOver(p.program, []string{"server"}, append(os.Environ(), settled+"=1"))
		time.Sleep(execPause)
	}
	return err //nolint:wrapcheck // it says what it did
}

// open puts the page into the window that this runs in.
func (p place) open(ctx context.Context) error {
	if p.caller.Window == "" || p.caller.Session == "" {
		return errors.New("run it in agterm, or press its key there")
	}
	if err := p.reach(ctx); err != nil {
		return err
	}
	_, err := p.ask(ctx, hub.Open)
	return err
}

// restore brings the pages back after a start of agterm. Nobody who has no hub gets a server by it.
func (p place) restore(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(p.state, hub.Record)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := p.reach(ctx); err != nil {
		return err
	}
	_, err := p.ask(ctx, hub.Restore)
	return err
}

func (p place) restart(ctx context.Context) error {
	if err := hub.Stop(ctx, p.state); err != nil {
		return err //nolint:wrapcheck // for the user
	}
	return p.reach(ctx)
}

func (p place) reach(ctx context.Context) error {
	if err := hub.Reach(ctx, p.state, revision, p.start); err != nil {
		return fmt.Errorf("%w. Its log is %s", err, p.log())
	}
	return nil
}

func (p place) log() string { return filepath.Join(p.state, "server.log") }

// start leaves a server behind that outlives this process.
func (p place) start() error {
	if err := os.MkdirAll(p.state, 0o700); err != nil {
		return fmt.Errorf("make the state folder: %w", err)
	}
	if info, err := os.Stat(p.log()); err == nil && info.Size() > logMax {
		_ = os.Rename(p.log(), p.log()+".old")
	}
	out, err := os.OpenFile(p.log(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open the log: %w", err)
	}
	defer out.Close()
	server := exec.Command(p.program, "server") //nolint:gosec,noctx // this program, which goes on after this process
	server.Stdout, server.Stderr, server.Dir = out, out, p.state
	server.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	server.Env = ofNoSession(os.Environ())
	if err = server.Start(); err != nil {
		return fmt.Errorf("start the server: %w", err)
	}
	return nil
}

// ofNoSession leaves out what says in which session this process runs, or all that the server starts would count as
// part of that session.
func ofNoSession(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(one string) bool {
		name, _, _ := strings.Cut(one, "=")
		return strings.HasPrefix(name, "AGT_") || strings.HasPrefix(name, "AGTERM_") && !strings.HasPrefix(name, "AGTERM_HUB_") ||
			slices.Contains([]string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "CODEX_THREAD_ID"}, name)
	})
}

// loginPath is the PATH of the user's own shell, "" when that does not say it. An app started from the Dock has a short
// one, without the folders that claude, gh and agtermctl mostly are in.
func loginPath(ctx context.Context, shell string) string {
	if shell == "" {
		shell = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(ctx, shellTime)
	defer cancel()
	// fish joins its list with colons only for a program such as printenv
	run := exec.CommandContext(ctx, shell, "-l", "-i", "-c", "echo; echo "+pathMark+"; /usr/bin/printenv PATH") //nolint:gosec // the shell of the user
	run.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	run.Cancel = func() error { return syscall.Kill(-run.Process.Pid, syscall.SIGKILL) }
	run.WaitDelay = time.Second
	out, err := run.Output()
	if err != nil {
		log.Printf("[WARN] ask %s for its PATH: %v", shell, err)
	}
	_, path, _ := strings.Cut("\n"+string(out), "\n"+pathMark+"\n")
	path, _, _ = strings.Cut(path, "\n")
	return strings.TrimSpace(path)
}

// joined is a PATH with all folders of the given ones, each once.
func joined(paths ...string) string {
	var res []string
	for _, path := range paths {
		for _, folder := range filepath.SplitList(path) {
			if folder != "" && !slices.Contains(res, folder) {
				res = append(res, folder)
			}
		}
	}
	return strings.Join(res, string(filepath.ListSeparator))
}
