// Package setup puts the hub into the agents and agterm, takes it out again, and says what is missing. What an agent
// needs is its own to know, see Agent. Setup and removal say each change before they make it, a renewal after an update
// only logs it, and none touches what setup did not write.
package setup

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/umputun/agterm-hub/app/config"
)

// Params are what setup works with. It reads nothing from the environment.
type Params struct {
	Folder   string                 // the state folder of the hub
	Home     string                 // the home folder of the user
	Version  string                 // the release of this program, empty for a build that is none
	Program  string                 // the path that hooks and sessions call, see Program
	Key      string                 // the key the user picked, empty for the one there is or DefaultKey
	Socket   string                 // of agterm, empty for the one agtermctl takes by itself
	Settings func() config.Settings // the ones in force
	Agterm   Agterm                 // the one at Socket
	Runner   Runner                 // Programs when nil
	Agents   map[string]NewAgent    // those that work and supervise, by their names in the settings

	Apps    string                                        // where apps are, /Applications when empty
	Look    func(program string) (string, error)          // finds a program, exec.LookPath when nil
	Now     func() time.Time                              // time.Now when nil
	Serving func(ctx context.Context, socket string) bool // tells whether a server answers there, by a connection when nil
}

// Setup installs, renews, checks and removes. It keeps nothing between two calls.
type Setup struct{ Params }

// NewAgent makes an agent for one look.
type NewAgent func(k *Kit) Agent

// New makes a Setup.
func New(p Params) *Setup {
	if p.Runner == nil {
		p.Runner = Programs{}
	}
	if p.Apps == "" {
		p.Apps = "/Applications"
	}
	if p.Look == nil {
		p.Look = exec.LookPath
	}
	if p.Now == nil {
		p.Now = time.Now
	}
	if p.Serving == nil {
		p.Serving = answers
	}
	return &Setup{p}
}

// roles are the agents that the settings have for the tasks and for the supervisor, each once. What a paused task needs
// beside those is found when that goes on.
func (s *Setup) roles() []string {
	set := s.Settings()
	return slices.Compact([]string{set.SupervisorAgent, set.WorkerAgent})
}

func (s *Setup) agent(name string, r *receipt) (Agent, bool) {
	makes, ok := s.Agents[name]
	if !ok {
		return nil, false
	}
	return makes(&Kit{Params: s.Params, setup: s, known: s.receipt(), r: r}), true
}

// maintained are the agents with something installed to look after, whatever the settings have now, since a paused task
// can still need one of the others.
func (s *Setup) maintained(r *receipt) []Maintenance {
	res := make([]Maintenance, 0, len(s.Agents))
	for _, name := range slices.Sorted(maps.Keys(s.Agents)) {
		a, _ := s.agent(name, r)
		if m, ok := a.(Maintenance); ok {
			res = append(res, m)
		}
	}
	return res
}

// Ready tells whether each agent of the settings can start.
func (s *Setup) Ready() bool {
	r := s.receipt()
	return !slices.ContainsFunc(s.roles(), func(name string) bool {
		a, ok := s.agent(name, &r)
		return !ok || !a.Ready()
	})
}

// Removal is what Remove will do. The record of the tasks and the settings of the user are no part of it.
func (s *Setup) Removal(ctx context.Context) []Change {
	r := s.receipt()
	paths := append(slices.Clone(r.Files), s.confPath(keymapFile), s.confPath(hooksFile))
	for _, a := range s.readers() {
		paths = append(paths, a.skill())
	}
	slices.Sort(paths)

	res, last, cut := []Change{}, []Change(nil), false
	for _, a := range s.maintained(&r) {
		out := a.Removal(ctx)
		res, last, cut = append(res, out.Changes...), append(last, out.Last...), cut || out.Cut
	}
	tool := ""
	if _, err := s.Agterm.Version(ctx); err == nil {
		tool = s.agtermctl()
	}
	folders := slices.Clone(r.Made)
	for _, path := range slices.Compact(paths) {
		if !isThere(path) {
			continue
		}
		if filepath.Base(path) != skillFile {
			res = append(res, s.removeLine(path, tool, &r)...)
			continue
		}
		if foreign(path) == "" {
			res = append(res, Change{Kind: Delete, Path: path, About: "The skill setup wrote."})
			folders = append(folders, filepath.Dir(path))
		}
	}
	res = append(res, emptied(folders, res)...)
	if cut {
		return res
	}
	res = append(res, last...)
	if isThere(s.receiptPath()) {
		res = append(res, Change{Kind: Delete, Path: s.receiptPath(), About: "What setup wrote where."})
	}
	return res
}

// emptied are the folders setup made that have nothing in them after the other changes, the innermost first.
func emptied(folders []string, changes []Change) []Change {
	gone := map[string]bool{}
	for _, c := range changes {
		gone[c.Path] = gone[c.Path] || c.Kind == Delete
	}
	slices.Sort(folders)
	var res []Change
	for _, dir := range slices.Backward(slices.Compact(folders)) {
		entries, err := os.ReadDir(dir)
		if err != nil || slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !gone[filepath.Join(dir, e.Name())] }) {
			continue
		}
		gone[dir] = true
		res = append(res, Change{Kind: Delete, Path: dir, About: "Setup made this folder, and nothing else is in it."})
	}
	return res
}

// Remove takes all out again that setup wrote, also when agterm does not run or the settings have changed since. When
// a part of it fails, a second call goes on from there.
func (s *Setup) Remove(ctx context.Context) error { return s.Apply(ctx, s.Removal(ctx)) }

// Outdated tells whether a skill that setup wrote or its part in an agent is not the one of this program. What was never
// set up is not outdated. An error stands for what could not be asked.
func (s *Setup) Outdated(ctx context.Context) (bool, error) {
	r := s.receipt()
	text, err := s.skill("")
	if err != nil {
		return false, err
	}
	for _, path := range r.Files {
		old, e := os.ReadFile(path) //nolint:gosec // setup wrote it
		if e == nil && filepath.Base(path) == skillFile && foreign(path) == "" && string(old) != text && !r.edited(path, text) {
			return true, nil
		}
	}
	var errs []error
	for _, a := range s.maintained(&r) {
		old, err := a.Outdated(ctx)
		if old {
			return true, nil
		}
		errs = append(errs, err)
	}
	return false, errors.Join(errs...)
}

func (s *Setup) run(ctx context.Context, cmd Command) ([]byte, error) {
	return s.Runner.Run(ctx, cmd.Env, cmd.Program, cmd.Args) //nolint:wrapcheck // callers say what it was for
}
