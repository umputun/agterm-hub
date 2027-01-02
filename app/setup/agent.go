package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Not in mocks: these need the types of this package, whose own tests import that one.
//go:generate moq -out agent_mock_test.go -fmt goimports . Agent Maintenance

// Agent is what one coding agent needs of setup. It makes changes and carries out none.
type Agent interface {
	// Ready tells whether it can start with what the hub needs in it, by what setup noted and without asking a program.
	Ready() bool
	// Check looks at all of it and changes nothing. The checks stand also beside an error, which leaves no plan.
	Check(ctx context.Context) ([]Check, error)
}

// Maintenance is what an Agent has besides when setup installs files or commands for it, which have to be renewed and
// taken out again.
type Maintenance interface {
	// Renewal is what brings the parts that setup installed up to date. It adds none that is not there.
	Renewal(ctx context.Context) ([]Change, error)
	// Outdated tells whether such a part is not the one of this program. An error stands for what could not be asked.
	Outdated(ctx context.Context) (bool, error)
	// Edited are its files that stay as the user made them, each with the text of this program.
	Edited() []Change
	// Removal is what takes all of it out again.
	Removal(ctx context.Context) Removal
}

// Removal is how to take out what setup put into an agent.
type Removal struct {
	Changes []Change
	Last    []Change // once nothing of any agent is left to take out
	Cut     bool     // a part of it cannot be taken out now, and a later removal needs what setup noted
}

// Kit is what an agent gets from setup for one look: this Mac, and what setup noted.
type Kit struct {
	Params
	setup *Setup
	known receipt  // as it was before the look
	r     *receipt // with what the changes of this look will write
}

// Find looks for a program, also where an app that no shell started does not. It is "" for one that is not there.
func (k *Kit) Find(program string) string { return k.setup.find(program) }

// Run runs a program to its end.
func (k *Kit) Run(ctx context.Context, cmd Command) ([]byte, error) { return k.setup.run(ctx, cmd) }

// Read runs a program that answers in JSON.
func (k *Kit) Read(ctx context.Context, cmd Command, into any) error {
	return k.setup.read(ctx, cmd, into)
}

// Skill is the text of the skill of the hub, for the agent of that name.
func (k *Kit) Skill(agent string) (string, error) { return k.setup.skill(agent) }

// Configs are the config folders that setup noted before this look.
func (k *Kit) Configs() []string { return slices.Clone(k.known.Configs) }

// Config notes a config folder that the changes write to. The record has one list of them, which is that of Claude Code.
func (k *Kit) Config(dir string) { k.r.config(dir) }

// Wrote notes the text a file of the hub is about to get, by which one the user changes is told later.
func (k *Kit) Wrote(path, text string) { k.r.wrote(path, text) }

// Changed tells whether the user has changed a file of the hub. Text is the one it would get.
func (k *Kit) Changed(path, text string) bool { return k.r.edited(path, text) }

// Kept is a check with a file that stays as the user made it, and a check of its own for one that there is a newer text
// for.
func (k *Kit) Kept(c Check, path, text string) []Check { return k.setup.kept(c, path, text) }

func (s *Setup) read(ctx context.Context, cmd Command, into any) error {
	out, err := s.run(ctx, cmd)
	if err != nil {
		return fmt.Errorf("ask %s: %w", filepath.Base(cmd.Program), err)
	}
	if err = json.Unmarshal(out, into); err != nil {
		return fmt.Errorf("read the answer of %s: %w", cmd, err)
	}
	return nil
}

// find looks for a program, also in more places.
func (s *Setup) find(program string, more ...string) string {
	if rest, ok := strings.CutPrefix(program, "~/"); ok {
		program = filepath.Join(s.Home, rest)
	}
	if path, err := s.Look(program); err == nil {
		return path
	}
	for _, path := range append(more, filepath.Join(s.Home, ".local", "bin", program)) {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path
		}
	}
	return ""
}
