package live

import (
	"context"
	"fmt"
	"slices"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/store"
)

// Turn is the last turn of a conversation. typed is for when it matters since when the user has written nothing there, which can
// take a longer look back.
func (r *Reader) Turn(a agents.Agent, conversation string, typed bool) (agents.Turn, error) {
	res, err := a.Turn(conversation, typed)
	if err != nil {
		return res, fmt.Errorf("read what its agent did: %w", err)
	}
	return res, nil
}

// TurnNow is the last turn of whatever conversation the agent of a task has in its pane now.
func (r *Reader) TurnNow(t store.Task, typed bool) (agents.Turn, error) {
	a := r.Worker(t)
	return r.Turn(a, a.Conversation(t.Pane), typed)
}

// Dialog is what the driver of the screens has to know of a task's agent.
func (r *Reader) Dialog(t store.Task, s Found, turn agents.Turn) screen.Status {
	res := screen.Status{
		Look:     r.LookAt(t, s.Session, agterm.Left, s.Conversation),
		Turn:     ScreenTurn(s.Conversation, turn),
		Blocked:  s.Status == agterm.StatusBlocked && r.owner(s.Session) == agterm.Left,
		Works:    Runs(s.Session),
		Reported: t.Need > 0 || t.Result > 0 || t.Session == r.p.Hub.Session,
	}
	if at := s.Agent.Prompted(s.Conversation); at > 0 && res.Blocked {
		res.WentOn = turn.WentOn(at)
	}
	res.Asked, res.Waited = r.p.Shown(t.Session)
	return res
}

// LookAt is a pane of a task to read.
func (r *Reader) LookAt(t store.Task, s *agterm.Session, slot, conversation string) screen.Look {
	covered := s.Covered(slot) || s.ScratchShown
	if s.ID == r.p.Hub.Session && slot == agterm.Left {
		// the page lies over the supervisor, whose screen can be read under it
		covered = false
	}
	return screen.Look{
		Task:         t.ID,
		Pane:         r.Pane(s, slot),
		Agent:        r.Agent(s, slot),
		Conversation: conversation,
		Folder:       s.Cwd,
		Covered:      covered,
	}
}

// ScreenTurn is a turn as the driver of the screens knows one.
func ScreenTurn(conversation string, t agents.Turn) screen.Turn {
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

// Hold has a session count as blocked while the prompt that got a key is still open, since agterm drops that status with
// the key. midway is the pane of that prompt, "" for none.
func (r *Reader) Hold(ctx context.Context, id string, l *Look) (midway string) {
	s := l.Sessions[id]
	if s == nil {
		return ""
	}
	if p, ok := r.p.Dialogs.Midway(ctx, []screen.Pane{r.Pane(s, agterm.Left), r.Pane(s, agterm.Right)}); ok {
		s.Status, s.StatusBlink, s.StatusPane = agterm.StatusBlocked, false, p.Slot
		return p.Slot
	}
	return ""
}

// Drawn is the turn without a question that is only in the log so far, which a check before its dialog can still refuse.
// The words before it wait with it, since its card shows them.
func (r *Reader) Drawn(ctx context.Context, t store.Task, s Found, turn agents.Turn) agents.Turn {
	held := r.holds(s, turn) && !r.p.Dialogs.Fronted(ctx, r.Pane(s.Session, agterm.Left))
	if turn.Ask == nil || held || r.p.Dialogs.Drawn(ctx, r.Dialog(t, s, turn)) {
		return turn
	}
	turn.Ask, turn.Said = nil, ""
	return turn
}

// holds tells whether a hook holds the open question of a turn, whose dialog is there by then. One that is over is let
// go, or its hook would hang on until the next event of the session.
func (r *Reader) holds(s Found, turn agents.Turn) bool {
	h, ok := s.Agent.Pending(s.Conversation)
	if !ok {
		return false
	}
	if IsOver(h, turn) {
		s.Agent.Drop(h.ID)
		return false
	}
	return OpenIn(h, turn)
}

// IsOver tells whether a turn knows that a held question was answered, or closed with the turn it was asked in.
func IsOver(h agents.Pending, turn agents.Turn) bool {
	return turn.Answered(h.Call) || max(turn.Started, turn.Ended) > h.At
}

// OpenIn tells whether a dialog that a hook holds is the one the turn waits with.
func OpenIn(h agents.Pending, turn agents.Turn) bool {
	return turn.Ask != nil && (turn.Ask.ID == h.Call || sameWords(turn.Ask.Questions, h.Questions))
}

func sameWords(a, b []agents.Question) bool {
	return slices.EqualFunc(a, b, func(x, y agents.Question) bool { return x.Text == y.Text })
}

// Asks tells whether a dialog waits in the task's agent, by its status, its log or its screen.
func (r *Reader) Asks(ctx context.Context, t store.Task, s Found, turn agents.Turn) bool {
	st := r.Dialog(t, s, turn)
	if r.p.Dialogs.Unsaid(ctx, st) {
		return true
	}
	_, asks := r.Stands(s.Session, turn)
	return asks && !r.p.Dialogs.LeftOver(ctx, st) && !r.PanelWaits(s, turn, true)
}

// WorkEnded tells whether the last turn of a session is over.
func WorkEnded(t agents.Turn) bool {
	return t.State == agents.Ended || t.State == agents.Stopped
}

// WentOn tells whether the user typed in a finished task's session since its result, or can have.
func (r *Reader) WentOn(t store.Task) (bool, error) {
	if t.Result == 0 {
		return false, nil
	}
	turn, err := r.TurnNow(t, true)
	if err != nil {
		return false, err
	}
	return r.WentOnIn(t, turn), nil
}

// WentOnIn tells it from a turn that was read already, with what the user typed. What was read need not reach back to the
// result. Once true it stays so.
func (r *Reader) WentOnIn(t store.Task, turn agents.Turn) bool {
	if max(turn.LastTyped().At, turn.Since) > t.Reported {
		r.went[t.Result] = true
	}
	return r.went[t.Result]
}
