package tasks

import (
	"context"
	"fmt"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	errWrongCaller = store.RefusedError("This conversation is with another agent than --caller names. Run the command as your instructions have it")
	errReplaced    = store.RefusedError("The hub knows another conversation in this pane. If this one has taken its place, run the command once more")
)

// CallersParams is what Callers needs.
type CallersParams struct {
	Hub    store.Hub
	Store  CallersStore
	Live   *live.Reader
	Agents *agents.Registry
}

// CallersStore is the part of the record that Callers needs.
type CallersStore interface {
	WithAnother(ctx context.Context, by store.Caller, agent string) (bool, error)
}

// Callers tells who runs a command.
type Callers struct{ p CallersParams }

// NewCallers makes Callers.
func NewCallers(p CallersParams) *Callers { return &Callers{p: p} }

// IsSupervisor tells whether the supervisor calls, or a subagent of it, which has its conversation. Whether another conversation
// has replaced that is for SpeaksFor.
func (cs *Callers) IsSupervisor(c Call) bool {
	return c.Caller.Session == cs.p.Hub.Session && c.Caller.Pane == cs.p.Hub.Pane && c.Agent == cs.p.Hub.Agent &&
		c.Caller.Conversation != "" && cs.p.Live.Boss().Interactive(c.Entrypoint)
}

// replaced tells whether another conversation is known to have taken the place of the caller's. While none is known, as
// before the hooks found a new server, nobody can say so.
func (cs *Callers) replaced(a agents.Agent, by store.Caller) bool {
	now := a.Conversation(by.Pane)
	return now != "" && now != by.Conversation
}

// SpeaksFor refuses a caller that names another agent than the one its session, or its conversation, is known with. The
// name gives no rights: who may do what still goes by the session, the pane and the conversation. It refuses one whose
// conversation was replaced too.
func (cs *Callers) SpeaksFor(ctx context.Context, name string, by store.Caller) error {
	own, err := cs.p.Agents.Get(name)
	if err != nil {
		return store.Refuse("%v", err)
	}
	if by.Session != "" && by.Session == cs.p.Hub.Session && by.Pane == cs.p.Hub.Pane && name != cs.p.Hub.Agent {
		return errWrongCaller
	}
	for _, a := range cs.p.Agents.All() {
		if a.Name() != name && by.Conversation != "" && a.Conversation(by.Pane) == by.Conversation {
			return errWrongCaller
		}
	}
	if by.Conversation != "" && cs.replaced(own, by) {
		return errReplaced
	}
	by.Window = cs.p.Hub.Window
	another, err := cs.p.Store.WithAnother(ctx, by, name)
	if err != nil {
		return fmt.Errorf("read which agent is there: %w", err)
	}
	if another {
		return errWrongCaller
	}
	return nil
}
