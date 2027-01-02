package agents

import (
	"context"
	"errors"
	"fmt"
)

// ErrUnknown is an agent that this version of the hub does not have.
var ErrUnknown = errors.New("no such agent")

// Registry has the agents by their names. It never changes, and a nil one has none.
type Registry struct{ all []Agent }

// NewRegistry makes a Registry. Where two could mean the same program, the first one counts.
func NewRegistry(all ...Agent) *Registry { return &Registry{all: all} }

// All are the agents in the order they were given.
func (r *Registry) All() []Agent {
	if r == nil {
		return nil
	}
	return r.all
}

// Get is the agent of a name, or ErrUnknown.
func (r *Registry) Get(name string) (Agent, error) {
	for _, a := range r.All() {
		if a.Name() == name {
			return a, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknown, name)
}

// Of is the agent of a name for what only looks. In place of one that is not there it gives an agent that never runs and
// whose conversations cannot be read, so that one odd record holds up nothing else.
func (r *Registry) Of(name string) Agent {
	if a, err := r.Get(name); err == nil {
		return a
	}
	return missing{name}
}

// Running is the agent that runs with these arguments, nil for none.
func (r *Registry) Running(args []string) Agent {
	if len(args) == 0 {
		return nil
	}
	for _, a := range r.All() {
		if a.Runs(args) {
			return a
		}
	}
	return nil
}

// In is the agent that is known to have a conversation in a pane, with that, nil and "" for none.
func (r *Registry) In(pane string) (Agent, string) {
	for _, a := range r.All() {
		if conversation := a.Conversation(pane); conversation != "" {
			return a, conversation
		}
	}
	return nil, ""
}

// missing stands for an agent that is not there.
type missing struct{ name string }

func (m missing) err() error { return fmt.Errorf("%w: %q", ErrUnknown, m.name) }

func (m missing) Name() string          { return m.name }
func (missing) Runs([]string) bool      { return false }
func (missing) Interactive(string) bool { return false }

func (missing) AddPrompt(Role) string          { return "" }
func (missing) SkillUse(string) (string, bool) { return "", false }

func (missing) Command(Launch) string { return "" }
func (m missing) Launcher(context.Context, []string, func(context.Context) (Limits, error)) (string, error) {
	return "", m.err()
}
func (missing) Again(string, []string) string    { return "" }
func (missing) Instead(Limits) map[string]string { return nil }
func (m missing) Supervisor(string, Brief) (Supervisor, error) {
	return Supervisor{}, m.err()
}
func (m missing) Readiness(context.Context, Terminal) (Readiness, error) { return Starting, m.err() }
func (missing) AsksTrust(string) bool                                    { return false }

func (m missing) Turn(string, bool) (Turn, error)   { return Turn{}, m.err() }
func (missing) SubagentSeen(string, string) float64 { return 0 }
func (missing) Skills(...string) ([]Skill, error)   { return []Skill{}, nil }
func (m missing) Facts(context.Context, []string, []Span) (Facts, bool, error) {
	return Facts{}, false, m.err()
}
func (missing) Record(string) string            { return "" }
func (missing) Launchers(string) []string       { return nil }
func (m missing) Folder(string) (string, error) { return "", m.err() }

func (missing) Conversation(string) string        { return "" }
func (missing) Listens(string) bool               { return false }
func (missing) Takes(string, Turn) bool           { return false }
func (missing) CutOff(string, Turn, float64) bool { return false }
func (missing) Notify(string, bool)               {}
func (missing) Pending(string) (Pending, bool)    { return Pending{}, false }
func (missing) Answer(string, []Answer) error     { return ErrNotHeld }
func (missing) Drop(string)                       {}
func (missing) Permissions(string) []Permission   { return nil }
func (missing) Prompted(string) float64           { return 0 }
func (missing) Status(string) string              { return "" }
