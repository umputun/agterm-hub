package board

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// openAsks finds the questions of the supervisor that a session still owes an answer.
var openAsks = store.Filter{Kinds: []string{store.KindAsk}, States: []string{store.StateOpen}}

// deliver sees every waiting message through: it lets it out and has the hooks of its session look for it, or gives it up
// when nobody can read it. One that fails does not hold up the others.
func (w *Window) deliver(ctx context.Context, l *live.Look) error {
	mail, err := w.Store.Undelivered(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read the waiting messages: %w", err)
	}
	var errs []error
	for _, m := range mail {
		errs = append(errs, w.deliverOne(ctx, m, l))
	}
	return errors.Join(errs...)
}

func (w *Window) deliverOne(ctx context.Context, m store.Message, l *live.Look) error {
	if ready, err := w.ready(ctx, m, l); err != nil || !ready {
		return err
	}
	typed := m.Kind == store.MailUser || m.Kind == store.MailForward
	if !m.Out {
		// once it is out, a hook of the session can take it at any moment
		if typed {
			w.wakeTask(ctx, *m.Task, l)
		}
		if err := w.Store.LetOut(ctx, m.ID); err != nil {
			return fmt.Errorf("let out a message: %w", err)
		}
	}
	to, err := w.receiver(ctx, m)
	if err != nil {
		return err
	}
	wake := false
	if typed {
		// only for words the user typed to a task, or an Esc would be followed by the work it stopped
		if wake, err = w.cutOff(ctx, m, to); err != nil {
			return err
		}
	}
	w.live.Worker(to).Notify(m.Pane, wake)
	return nil
}

// receiver is where a message goes, in the shape of a task. One to a session that has none on the page goes to whichever
// agent has the conversation.
func (w *Window) receiver(ctx context.Context, m store.Message) (store.Task, error) {
	to := store.Task{Window: w.id, Session: m.Session, Pane: m.Pane, Conversation: m.Conversation}
	switch {
	case m.Session == w.Hub.Session:
		to.Agent = w.Hub.Agent
	case m.Task != nil:
		t, err := w.Store.Task(ctx, w.id, *m.Task)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return to, fmt.Errorf("read task %d: %w", *m.Task, err)
		}
		to.Agent = t.Agent
	}
	return to, nil
}

// ready tells whether a message can go to its session, once what the turn before it ended with is recorded, and gives up
// one that nobody can read.
func (w *Window) ready(ctx context.Context, m store.Message, l *live.Look) (bool, error) {
	if m.Session == w.Hub.Session && w.Center.Showing() {
		// the supervisor may be about to be replaced
		return false, nil
	}
	if m.Kind == store.MailNotice {
		both, err := w.bothAlive(ctx, m, l)
		if err != nil {
			return false, err
		}
		if !both {
			return false, w.giveUp(ctx, m, live.ErrEnded)
		}
	}
	if m.Conversation == "" {
		return false, w.giveUpUnstarted(ctx, m, l)
	}
	to, err := w.receiver(ctx, m)
	if err != nil {
		return false, err
	}
	if _, ok := w.live.Find(to, l); !ok {
		if m.Conversation == store.NeverStarted {
			return false, w.giveUp(ctx, m, store.RefusedError(store.ReasonUnstarted))
		}
		if w.live.Unheard(to, l) {
			if w.now() <= max(m.Created+rows.StartSeconds, w.Since+live.WaiterBackSeconds) {
				// an agent that starts again is told of within seconds
				return false, nil
			}
			return false, w.giveUp(ctx, m, live.ErrUnheard)
		}
		return false, w.giveUp(ctx, m, live.ErrEnded)
	}
	if m.Kind != store.MailJob && w.now() > m.Created+rows.StartSeconds {
		if why := w.live.Obstacle(ctx, to, l); errors.Is(why, live.ErrNotListening) {
			return false, w.giveUp(ctx, m, why)
		}
	}
	// the first text of a task has no turn before it, and before an answer there was a look at that
	late := m.Kind == store.MailProgram && m.Brief == "" && m.Need == 0
	if late || slices.Contains([]string{store.MailForward, store.MailNotice, store.MailTell}, m.Kind) {
		// once this is read, a question the turn before it ended with is not looked for any more
		if err := w.recordBefore(ctx, m, l); err != nil {
			return false, nil //nolint:nilerr // the next round tries again, and other mail does not wait for it
		}
	}
	return true, nil
}

// cutOff tells whether only the mark of a turn that was cut off before a text was typed holds it back.
func (w *Window) cutOff(ctx context.Context, m store.Message, to store.Task) (bool, error) {
	typed, err := w.Store.TypedAt(ctx, m)
	if err != nil {
		return false, fmt.Errorf("read when a text was typed: %w", err)
	}
	a := w.live.Worker(to)
	turn, err := w.live.Turn(a, a.Conversation(m.Pane), false)
	if err != nil {
		return false, err
	}
	return a.CutOff(m.Pane, turn, typed), nil
}

// bothAlive tells whether both companions of a note are still at work.
func (w *Window) bothAlive(ctx context.Context, m store.Message, l *live.Look) (bool, error) {
	for _, id := range []*int64{m.Task, m.Routes} {
		if id == nil {
			return false, nil
		}
		t, err := w.Store.Task(ctx, w.id, *id)
		if err != nil {
			return false, ignoreMissing(err)
		}
		lines, err := w.Store.Lines(ctx, w.id, t.ID)
		if err != nil {
			return false, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
		}
		if !w.alive(t, lines, l) {
			return false, nil
		}
	}
	return true, nil
}

// giveUpUnstarted ends a message whose agent will not start. The text a task began with stays for a new start.
func (w *Window) giveUpUnstarted(ctx context.Context, m store.Message, l *live.Look) error {
	if m.Task == nil {
		if m.Kind == store.MailJob {
			return w.giveUp(ctx, m, live.ErrEnded)
		}
		return nil
	}
	lines, err := w.Store.Lines(ctx, w.id, *m.Task)
	if err != nil {
		return fmt.Errorf("read the lines of task %d: %w", *m.Task, err)
	}
	first := slices.Contains([]string{store.MailUser, store.MailProgram}, m.Kind) && m.Log == store.Handed(lines).ID
	if first || !slices.Contains([]string{store.MailForward, store.MailJob, store.MailUser, store.MailProgram}, m.Kind) {
		return nil
	}
	t, err := w.Store.Listed(ctx, w.id, *m.Task)
	if err != nil {
		return err
	}
	if t.Stage != store.StageStopped {
		if t.Session == "" || l.Sessions[t.Session] != nil {
			return nil
		}
		// a session that was just bound can be newer than the tree of this round
		now, err := w.live.Read(ctx)
		if err != nil || now.Sessions[t.Session] != nil {
			return err
		}
	}
	return w.giveUp(ctx, m, store.RefusedError(store.ReasonUnstarted))
}

// giveUp ends a message. A dropped question of the supervisor is answered by closeAsks, and a new supervisor is told anew.
func (w *Window) giveUp(ctx context.Context, m store.Message, why error) error {
	var err error
	switch m.Kind {
	case store.MailUser, store.MailForward, store.MailPilot, store.MailProgram:
		err = w.Store.FailMessage(ctx, m.ID, why.Error())
	default:
		err = w.Store.DropMessage(ctx, m.ID)
	}
	if err != nil {
		return fmt.Errorf("give up a message: %w", err)
	}
	return nil
}

// recordBefore keeps the end of the turn before a remark or a note.
func (w *Window) recordBefore(ctx context.Context, m store.Message, l *live.Look) error {
	t, err := w.Store.Listed(ctx, w.id, *m.Task)
	if err != nil {
		return err
	}
	sending := m.Kind == store.MailForward || m.Kind == store.MailProgram || t.Need > 0
	if !sending {
		offered, e := w.Store.Entries(ctx, w.id, store.Filter{Tasks: []int64{t.ID}, States: []string{store.StateFailed}, Reason: store.ReasonOffered})
		if e != nil {
			return fmt.Errorf("read what was offered to task %d: %w", t.ID, e)
		}
		// the page shows something that the user can send with one press
		sending = len(offered) > 0
	}
	_, err = w.recordEnded(ctx, t, l, sending)
	return err
}

// recordEnded keeps a turn that can ask what the user has not seen, before a text goes to its session, and tells whether
// there was one. Without sending, a turn whose session still has work under way in its other pane is left for later.
func (w *Window) recordEnded(ctx context.Context, t store.Task, l *live.Look, sending bool) (bool, error) {
	r, err := w.rowNow(ctx, t, l, sending)
	if err != nil {
		return false, err
	}
	return r.Turn.End != nil, w.recordTurn(ctx, r)
}

// rowNow is the row of a task with its lines as they are.
func (w *Window) rowNow(ctx context.Context, t store.Task, l *live.Look, sending bool) (*rows.Row, error) {
	lines, err := w.Store.Lines(ctx, w.id, t.ID)
	if err != nil {
		return nil, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	return w.maker.Row(ctx, t, l, lines, sending)
}

// closeAsks answers for a session that ended its turn, or itself, without the answer it was asked for.
//
// The last words of a turn that was asked more than one thing are the answer to none of those still open.
func (w *Window) closeAsks(ctx context.Context, l *live.Look) error {
	asks, err := w.Store.Entries(ctx, w.id, openAsks)
	if err != nil {
		return fmt.Errorf("read the open questions: %w", err)
	}
	of, order := map[string][]unanswered{}, []string{}
	for _, ask := range asks {
		u, err := w.leftUnanswered(ctx, ask, l)
		if err != nil {
			return err
		}
		if u == nil {
			continue
		}
		if len(of[ask.Context]) == 0 {
			order = append(order, ask.Context)
		}
		of[ask.Context] = append(of[ask.Context], *u)
	}
	for _, at := range order {
		since := math.Inf(1)
		for _, u := range of[at] {
			since = math.Min(since, u.since)
		}
		replied, err := w.Store.Entries(ctx, w.id, store.Filter{Kinds: []string{store.KindAnswer}, Context: at, Later: since})
		if err != nil {
			return fmt.Errorf("read what was answered: %w", err)
		}
		for _, u := range of[at] {
			text := u.words
			switch {
			case text == "":
				text = "(it ended its turn without an answer)"
			case len(replied) > 0 || len(of[at]) > 1:
				text = "(it was asked several things and ended its turn without an answer that can be told apart)"
			}
			if err := w.answerFor(ctx, u.ask, text); err != nil {
				return err
			}
		}
	}
	return nil
}

// unanswered is a question whose session ended its turn without a reply to it.
type unanswered struct {
	ask   store.Entry
	since float64 // when that turn began, or when the question came
	words string  // its last ones, "" for none since the question
}

// leftUnanswered is the question when its session is through with it, nil while it still works on it. One that nobody
// can answer any more gets its answer here.
func (w *Window) leftUnanswered(ctx context.Context, ask store.Entry, l *live.Look) (*unanswered, error) {
	mail, err := w.Store.Mail(ctx, ask.ID)
	if err != nil {
		return nil, fmt.Errorf("read the mail of a question: %w", err)
	}
	to := ask.Asked()
	at := store.Task{Window: w.id, Session: to.Session, Pane: to.Pane, Conversation: to.Conversation}
	s, ok := w.live.Find(at, l)
	switch {
	case !ok && !w.live.Unheard(at, l):
		return nil, w.answerFor(ctx, ask, "(that session ended before it answered)")
	case len(mail) == 0:
		return nil, w.answerFor(ctx, ask, "(it could not be delivered)")
	case mail[0].Delivered == nil, !ok:
		return nil, nil //nolint:nilnil // nothing to say about it yet
	}
	came := *mail[0].Delivered
	turn, err := w.live.Turn(s.Agent, s.Conversation, false)
	if err != nil || !workEnded(turn) || turn.Ended < came {
		return nil, err
	}
	if turn.State == agents.Stopped {
		return nil, w.answerFor(ctx, ask, "(its turn was cut off before it answered)")
	}
	res := &unanswered{ask: ask, since: came}
	if turn.Started > 0 {
		res.since = math.Min(turn.Started, came)
	}
	if turn.SaidAt > came {
		res.words = words.LastRunes(turn.Reply, rows.ResultMax)
	}
	return res, nil
}

func (w *Window) answerFor(ctx context.Context, ask store.Entry, text string) error {
	to := ask.Asked()
	by := store.Caller{Window: w.id, Session: to.Session, Pane: to.Pane, Conversation: to.Conversation}
	// one the session answered in this moment is refused
	if _, err := w.Store.Answer(ctx, by, ask.ID, text); err != nil && !store.IsRefused(err) {
		return fmt.Errorf("answer for a session: %w", err)
	}
	return nil
}
