package live

import (
	"slices"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/store"
)

// Found is the session of a task whose conversation is still the one in its pane.
type Found struct {
	*agterm.Session
	Agent        agents.Agent
	Conversation string
	Midway       string // the pane whose prompt got a key and is still open
}

// Find finds the session of a task, false once it is gone, has another agent or is on another conversation.
func (r *Reader) Find(t store.Task, l *Look) (Found, bool) {
	s := l.Sessions[t.Session]
	if !r.Has(s, t.Agent) || s.PaneID(agterm.Left) != t.Pane {
		return Found{}, false
	}
	a, conversation := r.Connected(s, agterm.Left)
	if conversation == "" || conversation != t.Conversation {
		return Found{}, false
	}
	return Found{Session: s, Agent: a, Conversation: conversation}, true
}

// Left tells whether the task's session is gone or an agent there is on another conversation. A pane without its program
// yet, as after a start of agterm, is neither.
func (r *Reader) Left(t store.Task, l *Look) bool {
	s, there := l.Sessions[t.Session]
	if !there {
		return true
	}
	now := r.WorkerIn(s)
	if now == nil {
		return false
	}
	conversation := now.Conversation(s.PaneID(agterm.Left))
	return conversation != "" && (conversation != t.Conversation || t.Agent != "" && now.Name() != t.Agent)
}

// Unheard tells whether an agent is open in the task's pane that has told nothing yet, as one from before its hooks were
// installed. It can still have the task's conversation, so the task has not ended.
func (r *Reader) Unheard(t store.Task, l *Look) bool {
	if t.Conversation == "" || t.Conversation == store.NeverStarted {
		return false
	}
	s := l.Sessions[t.Session]
	return r.Has(s, t.Agent) && s.PaneID(agterm.Left) == t.Pane && r.WorkerIn(s).Conversation(t.Pane) == ""
}

// Closed tells whether a task is completed and its session gone, so that a text about it has it go on in a new one.
func (r *Reader) Closed(t store.Task, l *Look) bool {
	return t.Result > 0 && !t.Moved() && r.Left(t, l)
}

// Pane is one of a session for the driver of the screens, with the agent that is there now: what another one left behind
// in the same pane is never taken for its own.
func (r *Reader) Pane(s *agterm.Session, slot string) screen.Pane {
	res := screen.Pane{Window: r.p.Hub.Window, Session: s.ID, Slot: slot, ID: s.PaneID(slot)}
	if a, _ := r.agentIn(s, slot); a != nil {
		res.Agent = a.Name()
	}
	return res
}

// Connected is the agent in a pane with its conversation, nil and "" for none that the hub can talk to.
func (r *Reader) Connected(s *agterm.Session, slot string) (agents.Agent, string) {
	a, _ := r.agentIn(s, slot)
	if a == nil {
		return nil, ""
	}
	return a, a.Conversation(s.PaneID(slot))
}

// Agent is what runs in a pane of a session, "" for anything but an agent.
func (r *Reader) Agent(s *agterm.Session, slot string) screen.Agent {
	_, res := r.agentIn(s, slot)
	return res
}

// agentIn is what runs in a pane of a session. It is nil for one that works on no task, such as a second agent that the
// hub knows by its dialogs alone. One command can start both, and then the side of the pane tells which it is.
func (r *Reader) agentIn(s *agterm.Session, slot string) (agents.Agent, screen.Agent) {
	args := s.Program(slot)
	a, other := r.p.Agents.Running(args), r.p.Settings().Beside(args)
	if other != "" && (a == nil || slot == agterm.Right) {
		return nil, screen.Named(other)
	}
	// only an agent of the hub runs its hooks, whatever the script is called that started it
	if a == nil && len(args) > 0 && s.Shell(slot) == "" {
		a, _ = r.p.Agents.In(s.PaneID(slot))
	}
	if a == nil {
		return nil, ""
	}
	return a, screen.Named(a.Name())
}

// WorkerIn is the agent in the left pane of a session, nil for none that could work on a task.
func (r *Reader) WorkerIn(s *agterm.Session) agents.Agent {
	if s == nil || s.PaneID(agterm.Left) == "" {
		return nil
	}
	a, _ := r.agentIn(s, agterm.Left)
	return a
}

// Has tells whether this very agent runs in the left pane of a session, whichever one does for "".
func (r *Reader) Has(s *agterm.Session, name string) bool {
	there := r.WorkerIn(s)
	return there != nil && (name == "" || there.Name() == name)
}

// owner is the pane the status of a session is of. One that names a pane without an agent stays with that.
func (r *Reader) owner(s *agterm.Session) string {
	switch {
	case s.StatusPane != "":
		return s.StatusPane
	case r.Agent(s, agterm.Left) != "":
		return agterm.Left
	case r.Agent(s, agterm.Right) != "":
		return agterm.Right
	}
	return ""
}

// Stands is the status of a session's left pane, corrected by its log: an open question waits before a hook says so, and
// a turn that was cut off runs no Stop hook. asks is whether something waits for the user there.
func (r *Reader) Stands(s *agterm.Session, t agents.Turn) (status string, asks bool) {
	owned := r.owner(s) == agterm.Left
	switch {
	case t.Ask != nil, s.Status == agterm.StatusBlocked && owned:
		return agterm.StatusBlocked, true
	case len(s.ActivePanes) == 0 && s.Status == agterm.StatusActive && owned, slices.Contains(s.ActivePanes, agterm.Left):
		if t.State == agents.Stopped {
			return agterm.StatusBlocked, false
		}
		return agterm.StatusActive, false
	case s.Status == agterm.StatusCompleted && owned:
		return agterm.StatusCompleted, false
	}
	return agterm.StatusIdle, false
}

// Runs tells whether a pane of the session is at work, also after its turn while a command or an agent it started runs.
func Runs(s *agterm.Session) bool { return len(s.ActivePanes) > 0 || s.Status == agterm.StatusActive }
