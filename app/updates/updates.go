// Package updates looks for a newer release of the hub and installs it.
//
// Updates asks GitHub once a day for the newest release, and sooner again after no answer. It does not when the user
// turned that off or the program is no release itself. The page shows it, and Install has Homebrew do the work, which
// downloads and checks the program. For one that Homebrew did not install, the page shows the command to run. Serve
// runs all of this in the server.
//
// Release reads the version out of what a program says of itself, and Newer compares two of these. app/hub also uses
// them to decide whether a server hands over to another one.
//
// The change to the new program is made by app/hub and the program itself, and what the new one has to renew in the
// agents by setup.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/store"
)

//go:generate moq -out mocks/doer.go -pkg mocks -skip-ensure -fmt goimports . Doer
//go:generate moq -out mocks/runner.go -pkg mocks -skip-ensure -fmt goimports . Runner

const (
	latest     = "https://api.github.com/repos/umputun/agterm-hub/releases/latest"
	downloads  = "https://github.com/umputun/agterm-hub/releases/download/"
	cask       = "umputun/apps/agterm-hub"
	lookEvery  = 24 * time.Hour
	againAfter = time.Hour // when a look got no answer
	stepEvery  = time.Minute
	lookLimit  = 30 * time.Second
	brewLimit  = 15 * time.Minute
	saysLimit  = 10 * time.Second
	answerMax  = 1 << 20
	notesMax   = 20_000

	// a pipe to this program would break with its end, and brew with it
	intoFile = `"$@" >"$0" 2>&1 || { code=$?; /usr/bin/tail -n 5 "$0" >&2; exit $code; }`
)

var errNoAnswer = errors.New("GitHub was not reached")

// Doer sends a request.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Runner runs brew.
type Runner interface {
	Run(ctx context.Context, cmd proc.Command) ([]byte, error)
}

// Params are what Updates work with.
type Params struct {
	Version string // of this program, as its build says it
	Program string // where the program is, as the user starts it
	Path    string // of the file that keeps what the last look found
	Client  Doer
	Run     Runner
	On      func() bool // whether the user wants the looks
	Now     func() time.Time
}

// State is what the page shows of a newer release.
type State struct {
	Version string `json:"version"` // the newer one, "" while there is none
	Now     string `json:"now"`
	Notes   string `json:"notes"`   // plain text, written by whoever made the release
	Command string `json:"command"` // for the user to run, "" when a press installs it
	Step    string `json:"step"`    // "installing", "installed" or ""
	Failed  string `json:"failed"`
}

// The steps of an update. An installed one is not in force until the new program has taken over.
const (
	installing = "installing"
	installed  = "installed"
)

// found is what the last look brought.
type found struct {
	Looked  float64 `json:"looked"`
	Version string  `json:"version"`
	Notes   string  `json:"notes"`
}

// Updates know the newest release.
type Updates struct {
	Params
	presses chan struct{}

	mu     sync.Mutex
	last   found
	tried  time.Time // the last look that got no answer
	step   string
	failed string
}

// New reads what the last look found.
func New(p Params) *Updates {
	u := &Updates{Params: p, presses: make(chan struct{}, 1)}
	data, err := os.ReadFile(p.Path)
	if err == nil {
		err = json.Unmarshal(data, &u.last)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("[WARN] read what the last look for a release found: %v", err)
	}
	return u
}

// Serve looks when it is time and installs when it is asked to, until the context ends.
func (u *Updates) Serve(ctx context.Context) {
	if Release(u.Version) == "" {
		return
	}
	ticker := time.NewTicker(stepEvery)
	defer ticker.Stop()
	for {
		if u.due() {
			u.look(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-u.presses:
			// brew goes on when the server ends, or it could leave no program behind
			err := u.install(context.WithoutCancel(ctx))
			if err != nil {
				log.Printf("[WARN] install the new version: %v", err)
			}
			u.mu.Lock()
			if u.step = installed; err != nil {
				u.step, u.failed = "", err.Error()
			}
			u.mu.Unlock()
		}
	}
}

// State is what the page shows now.
func (u *Updates) State() State {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := Release(u.Version)
	if now == "" || !u.On() || u.last.Version == "" || !after(u.last.Version, now) {
		return State{Now: now}
	}
	res := State{Version: u.last.Version, Now: now, Notes: u.last.Notes, Step: u.step, Failed: u.failed}
	// Homebrew takes its link away for a moment
	if u.step == "" && u.brew() == "" {
		res.Command = u.command(u.last.Version)
	}
	return res
}

// Install has a new version installed, which goes on after the call.
func (u *Updates) Install() error {
	if state := u.State(); state.Version == "" || state.Command != "" {
		return store.RefusedError("There is nothing to install here")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.step != "" {
		return nil
	}
	u.step, u.failed = installing, ""
	u.presses <- struct{}{}
	return nil
}

// Installing says that brew is at work, so the program on disk can be half of one.
func (u *Updates) Installing() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.step == installing
}

func (u *Updates) due() bool {
	if !u.On() {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.Now()
	looked := time.UnixMilli(int64(u.last.Looked * 1000))
	// a time to come is that of a clock that was wrong
	return (now.Sub(looked) >= lookEvery || looked.After(now)) && now.Sub(u.tried) >= againAfter
}

func (u *Updates) look(ctx context.Context) {
	got, err := u.ask(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		log.Printf("[WARN] look for a new release: %v", err)
		if errors.Is(err, errNoAnswer) {
			u.mu.Lock()
			u.tried = u.Now()
			u.mu.Unlock()
			return
		}
		got = u.last
	}
	got.Looked = float64(u.Now().UnixMilli()) / 1000
	u.mu.Lock()
	if got.Version != u.last.Version {
		u.failed = ""
	}
	u.last = got
	u.mu.Unlock()
	data, err := json.Marshal(got)
	if err == nil {
		err = os.WriteFile(u.Path, data, 0o600)
	}
	if err != nil {
		log.Printf("[WARN] keep what the look for a release found: %v", err)
	}
}

// ask reads the latest release, whose version is "" when there is none. The request says nothing of the user or this Mac.
func (u *Updates) ask(ctx context.Context) (found, error) {
	ctx, cancel := context.WithTimeout(ctx, lookLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latest, http.NoBody)
	if err != nil {
		return found{}, fmt.Errorf("make the request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "agterm-hub")
	resp, err := u.Client.Do(req)
	if err != nil {
		return found{}, fmt.Errorf("%w: %w", errNoAnswer, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return found{}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return found{}, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, answerMax))
	if err != nil {
		return found{}, fmt.Errorf("%w: %w", errNoAnswer, err)
	}
	var release struct {
		Tag  string `json:"tag_name"`
		Body string `json:"body"`
	}
	if err = json.Unmarshal(data, &release); err != nil {
		return found{}, fmt.Errorf("read the answer: %w", err)
	}
	m := tagged.FindStringSubmatch(release.Tag)
	if m == nil {
		return found{}, fmt.Errorf("the tag %.40q is no version", release.Tag)
	}
	notes := []rune(strings.TrimSpace(strings.ReplaceAll(release.Body, "\r\n", "\n")))
	return found{Version: m[1], Notes: string(notes[:min(len(notes), notesMax)])}, nil
}

// brew is the Homebrew that installed this program, "" when none did.
func (u *Updates) brew() string {
	if prefix, _, ok := strings.Cut(u.target(), "/Caskroom/"); ok {
		return filepath.Join(prefix, "bin", "brew")
	}
	return ""
}

// target is the file behind the link that Homebrew keeps.
func (u *Updates) target() string {
	path, err := filepath.EvalSymlinks(u.Program)
	if err != nil {
		return ""
	}
	return path
}

// Says asks a program at a path for its version, as its build gave it.
func Says(ctx context.Context, run Runner, path string) (string, error) {
	out, err := run.Run(ctx, proc.Command{Args: []string{path, "--version"}, Limit: saysLimit})
	if err != nil {
		return "", fmt.Errorf("the program at %s does not say its version: %s", path, proc.Tail(err))
	}
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "agterm-hub "), nil
}

func (u *Updates) install(ctx context.Context) error {
	brew := u.brew()
	if brew == "" {
		return store.RefusedError("Homebrew did not install this program")
	}
	// the list of casks can be a day old, and then the new version is not in it
	for _, args := range [][]string{{"update"}, {"upgrade", "--cask", cask}} {
		run := append([]string{"/bin/sh", "-c", intoFile, filepath.Join(filepath.Dir(u.Path), "brew.log"), brew}, args...)
		if _, err := u.Run.Run(ctx, proc.Command{Args: run, Limit: brewLimit}); err != nil {
			return fmt.Errorf("brew %s %s", args[0], proc.Tail(err))
		}
	}
	// one that macOS does not run, or that is gone, would never take over
	version, err := Says(ctx, u.Run, u.Program)
	if err != nil {
		return err
	}
	if !Newer(version, u.Version) {
		return store.RefusedError("Homebrew does not have this version yet, so try it again later")
	}
	return nil
}

// command puts the program of a release in the place of this one.
func (u *Updates) command(version string) string {
	file := fmt.Sprintf("v%s/agterm-hub_%s_darwin_%s.tar.gz", version, version, runtime.GOARCH)
	folder := "'" + strings.ReplaceAll(filepath.Dir(u.Program), "'", `'\''`) + "'"
	return "curl -fsSL " + downloads + file + " | tar -xz -C " + folder + " agterm-hub"
}
