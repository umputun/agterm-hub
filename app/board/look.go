package board

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	left  = "left"
	right = "right"
)

// statuses an agent reports to agterm
const (
	statusActive    = "active"
	statusBlocked   = "blocked"
	statusCompleted = "completed"
	statusIdle      = "idle"
)

// look is agterm's tree as one round or one request read it, with its sessions corrected by what the hub knows better.
type look struct {
	tree     agterm.Tree
	sessions map[string]*agterm.Session
	light    string // what the hub's own row in the sidebar shows
}

// read reads the tree.
func (w *Window) read(ctx context.Context) (*look, error) {
	tree, err := w.Agterm.Tree(ctx, w.id)
	if err != nil {
		return nil, fmt.Errorf("read the sessions: %w", err)
	}
	res := &look{tree: tree, sessions: map[string]*agterm.Session{}}
	for _, s := range tree.Sessions() {
		if s.ID == w.Hub.Session {
			res.light = cmp.Or(s.Status, statusIdle)
			// its row in the sidebar says how the tasks stand, which is nothing about the supervisor
			s.Status, s.StatusPane, s.StatusBlink, s.ActivePanes = w.boss().Status(s.ID), left, false, nil
			if s.Status == statusActive {
				s.ActivePanes = []string{left}
			}
		}
		res.sessions[s.ID] = &s
	}
	return res, nil
}

// onScreen tells whether the user has a session before them, by itself or in the panel over the page.
func (w *Window) onScreen(s *agterm.Session, l *look) bool {
	if s.Selected {
		return true
	}
	own := l.sessions[w.Hub.Session]
	if own == nil || own.InPanel() != s.ID || !own.UnderPanel() {
		return false
	}
	// what is selected here says nothing about the Mac that shows a panel of its own
	return own.Selected || own.Panel.Session == ""
}

// pane is one of a session for the driver of the screens, with the agent that is there now: what another one left behind
// in the same pane is never taken for its own.
func (w *Window) pane(s *agterm.Session, slot string) screen.Pane {
	res := screen.Pane{Window: w.id, Session: s.ID, Slot: slot, ID: s.PaneID(slot)}
	if a, _ := w.agentIn(s, slot); a != nil {
		res.Agent = a.Name()
	}
	return res
}

// connected is the agent in a pane with its conversation, nil and "" for none that the hub can talk to.
func (w *Window) connected(s *agterm.Session, slot string) (agents.Agent, string) {
	a, _ := w.agentIn(s, slot)
	if a == nil {
		return nil, ""
	}
	return a, a.Conversation(s.PaneID(slot))
}

// agent is what runs in a pane of a session, "" for anything but an agent.
func (w *Window) agent(s *agterm.Session, slot string) screen.Agent {
	_, res := w.agentIn(s, slot)
	return res
}

// agentIn is what runs in a pane of a session. It is nil for one that works on no task, such as a second agent that the
// hub knows by its dialogs alone. One command can start both, and then the side of the pane tells which it is.
func (w *Window) agentIn(s *agterm.Session, slot string) (agents.Agent, screen.Agent) {
	args := s.Program(slot)
	a, other := w.Agents.Running(args), w.Settings().Beside(args)
	if other != "" && (a == nil || slot == right) {
		return nil, screen.Named(other)
	}
	// only an agent of the hub runs its hooks, whatever the script is called that started it
	if a == nil && len(args) > 0 && s.Shell(slot) == "" {
		a, _ = w.Agents.In(s.PaneID(slot))
	}
	if a == nil {
		return nil, ""
	}
	return a, screen.Named(a.Name())
}

// workerIn is the agent in the left pane of a session, nil for none that could work on a task.
func (w *Window) workerIn(s *agterm.Session) agents.Agent {
	if s == nil || s.PaneID(left) == "" {
		return nil
	}
	a, _ := w.agentIn(s, left)
	return a
}

// has tells whether this very agent runs in the left pane of a session, whichever one does for "".
func (w *Window) has(s *agterm.Session, name string) bool {
	there := w.workerIn(s)
	return there != nil && (name == "" || there.Name() == name)
}

// owner is the pane the status of a session is of. One that names a pane without an agent stays with that.
func (w *Window) owner(s *agterm.Session) string {
	switch {
	case s.StatusPane != "":
		return s.StatusPane
	case w.agent(s, left) != "":
		return left
	case w.agent(s, right) != "":
		return right
	}
	return ""
}

// stands is the status of a session's left pane, corrected by its log: an open question waits before a hook says so, and
// a turn that was cut off runs no Stop hook. asks is whether something waits for the user there.
func (w *Window) stands(s *agterm.Session, t agents.Turn) (status string, asks bool) {
	owned := w.owner(s) == left
	switch {
	case t.Ask != nil, s.Status == statusBlocked && owned:
		return statusBlocked, true
	case len(s.ActivePanes) == 0 && s.Status == statusActive && owned, slices.Contains(s.ActivePanes, left):
		if t.State == agents.Stopped {
			return statusBlocked, false
		}
		return statusActive, false
	case s.Status == statusCompleted && owned:
		return statusCompleted, false
	}
	return statusIdle, false
}

// runs tells whether a pane of the session is at work, also after its turn while a command or an agent it started runs.
func runs(s *agterm.Session) bool { return len(s.ActivePanes) > 0 || s.Status == statusActive }

// found is the session of a task whose conversation is still the one in its pane.
type found struct {
	*agterm.Session
	agent        agents.Agent
	conversation string
	midway       string // the pane whose prompt got a key and is still open
}

// live finds the session of a task, false once it is gone, has another agent or is on another conversation.
func (w *Window) live(t store.Task, l *look) (found, bool) {
	s := l.sessions[t.Session]
	if !w.has(s, t.Agent) || s.PaneID(left) != t.Pane {
		return found{}, false
	}
	a, conversation := w.connected(s, left)
	if conversation == "" || conversation != t.Conversation {
		return found{}, false
	}
	return found{Session: s, agent: a, conversation: conversation}, true
}

// left tells whether the task's session is gone or an agent there is on another conversation. A pane without its program
// yet, as after a start of agterm, is neither.
func (w *Window) left(t store.Task, l *look) bool {
	s, there := l.sessions[t.Session]
	if !there {
		return true
	}
	now := w.workerIn(s)
	if now == nil {
		return false
	}
	conversation := now.Conversation(s.PaneID(left))
	return conversation != "" && (conversation != t.Conversation || t.Agent != "" && now.Name() != t.Agent)
}

// unheard tells whether an agent is open in the task's pane that has told nothing yet, as one from before its hooks were
// installed. It can still have the task's conversation, so the task has not ended.
func (w *Window) unheard(t store.Task, l *look) bool {
	if t.Conversation == "" || t.Conversation == store.NeverStarted {
		return false
	}
	s := l.sessions[t.Session]
	return w.has(s, t.Agent) && s.PaneID(left) == t.Pane && w.workerIn(s).Conversation(t.Pane) == ""
}

// closed tells whether a task is completed and its session gone, so that a text about it has it go on in a new one.
func (w *Window) closed(t store.Task, l *look) bool { return t.Result > 0 && !moved(t) && w.left(t, l) }

// moved tells whether another session took the task over, so that a text for it is new work.
func moved(t store.Task) bool { return t.Result > 0 && t.Stage == store.StageMoved }

// turn is the last turn of a conversation. typed is for when it matters since when the user has written nothing there, which can
// take a longer look back.
func (w *Window) turn(a agents.Agent, conversation string, typed bool) (agents.Turn, error) {
	res, err := a.Turn(conversation, typed)
	if err != nil {
		return res, fmt.Errorf("read what its agent did: %w", err)
	}
	return res, nil
}

// turnNow is the last turn of whatever conversation the agent of a task has in its pane now.
func (w *Window) turnNow(t store.Task, typed bool) (agents.Turn, error) {
	a := w.worker(t)
	return w.turn(a, a.Conversation(t.Pane), typed)
}

// dialog is what the driver of the screens has to know of a task's agent.
func (w *Window) dialog(t store.Task, s found, turn agents.Turn) screen.Status {
	res := screen.Status{Look: w.lookAt(t, s.Session, left, s.conversation), Turn: screenTurn(s.conversation, turn),
		Blocked: s.Status == statusBlocked && w.owner(s.Session) == left, Works: runs(s.Session),
		Reported: t.Need > 0 || t.Result > 0 || t.Session == w.Hub.Session}
	if at := s.agent.Prompted(s.conversation); at > 0 && res.Blocked {
		res.WentOn = turn.WentOn(at)
	}
	for _, r := range w.last.Load().rows {
		if r.Session == t.Session && r.Dialog == left {
			res.Waited = true
			res.Asked = r.Prompt
		}
	}
	return res
}

// lookAt is a pane of a task to read.
func (w *Window) lookAt(t store.Task, s *agterm.Session, slot, conversation string) screen.Look {
	covered := s.Covered(slot) || s.ScratchShown
	if s.ID == w.Hub.Session && slot == left {
		// the page lies over the supervisor, whose screen can be read under it
		covered = false
	}
	return screen.Look{Task: t.ID, Pane: w.pane(s, slot), Agent: w.agent(s, slot), Conversation: conversation, Folder: s.Cwd, Covered: covered}
}

func screenTurn(conversation string, t agents.Turn) screen.Turn {
	res := screen.Turn{Conversation: conversation, State: screen.TurnState(t.State), Ended: t.Ended}
	if t.Ask != nil {
		res.AskID, res.Context = t.Ask.ID, t.Ask.Context
		for _, q := range t.Ask.Questions {
			question := screen.Question{Text: q.Text, Header: q.Header, Multi: q.Multi}
			for _, o := range q.Options {
				question.Options, question.Notes = append(question.Options, o.Label), append(question.Notes, o.About)
			}
			res.Questions = append(res.Questions, question)
		}
	}
	for _, c := range t.Calls {
		res.Calls = append(res.Calls, screen.Call{ID: c.ID, Command: c.Command, About: c.About, Asks: c.Asks})
	}
	res.Answered = t.Answered
	return res
}

// hold has a session count as blocked while the prompt that got a key is still open, since agterm drops that status with
// the key. midway is the pane of that prompt, "" for none.
func (w *Window) hold(ctx context.Context, id string, l *look) (midway string) {
	s := l.sessions[id]
	if s == nil {
		return ""
	}
	if p, ok := w.Dialogs.Midway(ctx, []screen.Pane{w.pane(s, left), w.pane(s, right)}); ok {
		s.Status, s.StatusBlink, s.StatusPane = statusBlocked, false, p.Slot
		return p.Slot
	}
	return ""
}

// drawn is the turn without a question that is only in the log so far, which a check before its dialog can still refuse.
// The words before it wait with it, since its card shows them.
func (w *Window) drawn(ctx context.Context, t store.Task, s found, turn agents.Turn) agents.Turn {
	held := w.holds(s, turn) && !w.Dialogs.Fronted(ctx, w.pane(s.Session, left))
	if turn.Ask == nil || held || w.Dialogs.Drawn(ctx, w.dialog(t, s, turn)) {
		return turn
	}
	turn.Ask, turn.Said = nil, ""
	return turn
}

// holds tells whether a hook holds the open question of a turn, whose dialog is there by then. One that is over is let
// go, or its hook would hang on until the next event of the session.
func (w *Window) holds(s found, turn agents.Turn) bool {
	h, ok := s.agent.Pending(s.conversation)
	if !ok {
		return false
	}
	if isOver(h, turn) {
		s.agent.Drop(h.ID)
		return false
	}
	return openIn(h, turn)
}

// asks tells whether a dialog waits in the task's agent, by its status, its log or its screen.
func (w *Window) asks(ctx context.Context, t store.Task, s found, turn agents.Turn) bool {
	st := w.dialog(t, s, turn)
	if w.Dialogs.Unsaid(ctx, st) {
		return true
	}
	_, asks := w.stands(s.Session, turn)
	return asks && !w.Dialogs.LeftOver(ctx, st) && !w.panelWaits(s, turn, true)
}

// obstacle is why the session of a task cannot take a message now, nil when it can.
func (w *Window) obstacle(ctx context.Context, t store.Task, l *look) error {
	if t.Conversation == "" && l.sessions[t.Session] != nil {
		return errStarting
	}
	w.hold(ctx, t.Session, l)
	s, ok := w.live(t, l)
	if !ok {
		if t.Result > 0 && !w.left(t, l) {
			return errUnreadable
		}
		if w.unheard(t, l) {
			return errUnheard
		}
		return errEnded
	}
	turn, err := w.turn(s.agent, s.conversation, false)
	if err != nil {
		return err
	}
	for _, r := range s.Reviews {
		if r.Later == 0 && r.Pane != right {
			return errWaitsThere
		}
	}
	if w.asks(ctx, t, s, turn) {
		return errWaitsThere
	}
	if !s.agent.Takes(t.Pane, turn) {
		if w.now() < w.Since+waiterBackSeconds {
			return errReturning
		}
		return errNotListening
	}
	return nil
}

// accept tells why the task's session cannot take a message, after it waited for a waiter that is about to start. his is
// for a text the user sends, which also goes to a session whose turn was cut off.
func (w *Window) accept(ctx context.Context, t store.Task, l *look, his bool) error {
	for {
		why := w.obstacle(ctx, t, l)
		if why == nil {
			return nil
		}
		s, ok := w.live(t, l)
		if !ok || !errors.Is(why, errNotListening) && !errors.Is(why, errReturning) {
			return why
		}
		turn, err := w.turn(s.agent, s.conversation, false)
		if err != nil {
			return err
		}
		if his && s.agent.CutOff(t.Pane, turn, w.now()) {
			// deliver clears the mark once the text is in the record, which can still refuse it
			return nil
		}
		if errors.Is(why, errNotListening) && w.now() > turn.Ended+waiterStartSeconds {
			return why
		}
		if err := sleep(ctx, 200*time.Millisecond); err != nil {
			return err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// topLevel is the user's own sessions of the window, those the hub opened last: no companion, no remote one and not the hub.
func (w *Window) topLevel(l *look) []*agterm.Session {
	var own, opened []*agterm.Session
	for _, s := range l.tree.Sessions() {
		switch {
		case s.ID == w.Hub.Session || !s.TopLevel():
		case s.Workspace == w.Settings().NewProjects:
			opened = append(opened, l.sessions[s.ID])
		default:
			own = append(own, l.sessions[s.ID])
		}
	}
	return append(own, opened...)
}

// since keeps when something was first seen gone: infinite while it is there.
func since(at map[string]float64, key string, there bool, now float64) {
	switch {
	case there:
		at[key] = forever
	case math.IsInf(at[key], 1):
		at[key] = now
	}
}
