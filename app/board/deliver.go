package board

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

// openAsks finds the questions of the supervisor that a session still owes an answer.
var openAsks = store.Filter{Kinds: []string{store.KindAsk}, States: []string{store.StateOpen}}

// deliver sees every waiting message through: it lets it out and has the hooks of its session look for it, or gives it up
// when nobody can read it. One that fails does not hold up the others.
func (w *Window) deliver(ctx context.Context, l *look) error {
	mail, err := w.Store.Undelivered(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read the waiting messages: %w", err)
	}
	w.Hooks.CheckWakes(ctx, w.id, mail)
	var errs []error
	for _, m := range mail {
		errs = append(errs, w.deliverOne(ctx, m, l))
	}
	return errors.Join(errs...)
}

func (w *Window) deliverOne(ctx context.Context, m store.Message, l *look) error {
	if ready, err := w.ready(ctx, m, l); err != nil || !ready {
		return err
	}
	typed := m.Kind == store.MailUser || m.Kind == store.MailForward
	if log := w.Hooks.Log(m.Pane); transcript.CodexThread(log) != "" {
		if ok, err := w.wakeCodex(ctx, log, m, typed); err != nil || !ok {
			return err
		}
	}
	if !m.Out {
		// once it is out, a hook of the session can take it at any moment
		if typed {
			w.wakeTask(ctx, *m.Task, l)
		}
		if err := w.Store.LetOut(ctx, m.ID); err != nil {
			return fmt.Errorf("let out a message: %w", err)
		}
	}
	wake := false
	if typed {
		// only for words the user typed to a task, or an Esc would be followed by the work it stopped
		var err error
		if wake, err = w.cutOff(ctx, m); err != nil {
			return err
		}
	}
	w.Hooks.Deliver(m.Pane, wake)
	return nil
}

// ready tells whether a message can go to its session, once what the turn before it ended with is recorded, and gives up
// one that nobody can read.
func (w *Window) ready(ctx context.Context, m store.Message, l *look) (bool, error) {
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
			return false, w.giveUp(ctx, m, errEnded)
		}
	}
	if m.Conversation == "" {
		return false, w.giveUpUnstarted(ctx, m, l)
	}
	to := store.Task{Window: w.id, Session: m.Session, Pane: m.Pane, Conversation: m.Conversation}
	if _, ok := w.live(to, l); !ok {
		if m.Conversation == store.NeverStarted {
			return false, w.giveUp(ctx, m, store.RefusedError(store.ReasonUnstarted))
		}
		if w.unheard(to, l) {
			if w.now() <= max(m.Created+startSeconds, w.Since+waiterBackSeconds) {
				// a Claude that starts again is told of within seconds
				return false, nil
			}
			return false, w.giveUp(ctx, m, errUnheard)
		}
		return false, w.giveUp(ctx, m, errEnded)
	}
	codex := transcript.CodexThread(w.Hooks.Log(m.Pane)) != ""
	if (codex || m.Kind != store.MailJob) && w.now() > m.Created+startSeconds {
		if why := w.obstacle(ctx, to, l); errors.Is(why, errNotListening) {
			if codex {
				why = store.RefusedError("Codex did not collect this message. Check the task hook in /hooks and the Codex command")
			}
			return false, w.giveUp(ctx, m, why)
		}
	}
	if slices.Contains([]string{store.MailForward, store.MailNotice, store.MailTell}, m.Kind) {
		// once this is read, a question the turn before it ended with is not looked for any more
		if err := w.recordBefore(ctx, m, l); err != nil {
			return false, nil //nolint:nilerr // the next round tries again, and other mail does not wait for it
		}
	}
	return true, nil
}

// cutOff tells whether only the mark of a turn that was cut off before a text was typed holds it back.
func (w *Window) cutOff(ctx context.Context, m store.Message) (bool, error) {
	typed, err := w.Store.TypedAt(ctx, m)
	if err != nil {
		return false, fmt.Errorf("read when a text was typed: %w", err)
	}
	turn, err := w.turn(w.Hooks.Log(m.Pane), false)
	if err != nil {
		return false, err
	}
	return w.Hooks.CutOff(m.Pane, turn, typed), nil
}

// bothAlive tells whether both companions of a note are still at work.
func (w *Window) bothAlive(ctx context.Context, m store.Message, l *look) (bool, error) {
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

// giveUpUnstarted ends a message whose Claude will not start. The text a task began with stays for a new start.
func (w *Window) giveUpUnstarted(ctx context.Context, m store.Message, l *look) error {
	if m.Task == nil {
		if m.Kind == store.MailJob {
			return w.giveUp(ctx, m, errEnded)
		}
		return nil
	}
	lines, err := w.Store.Lines(ctx, w.id, *m.Task)
	if err != nil {
		return fmt.Errorf("read the lines of task %d: %w", *m.Task, err)
	}
	if m.Kind != store.MailForward && m.Kind != store.MailJob && (m.Kind != store.MailUser || m.Log == store.Handed(lines).ID) {
		return nil
	}
	t, err := w.task(ctx, *m.Task)
	if err != nil {
		return err
	}
	if t.Stage != store.StageStopped {
		if t.Session == "" || l.sessions[t.Session] != nil {
			return nil
		}
		// a session that was just bound can be newer than the tree of this round
		now, err := w.read(ctx)
		if err != nil || now.sessions[t.Session] != nil {
			return err
		}
	}
	return w.giveUp(ctx, m, store.RefusedError(store.ReasonUnstarted))
}

// giveUp ends a message. A dropped question of the supervisor is answered by closeAsks, and a new supervisor is told anew.
func (w *Window) giveUp(ctx context.Context, m store.Message, why error) error {
	var err error
	switch {
	case m.Kind == store.MailUser, m.Kind == store.MailForward, m.Kind == store.MailPilot, m.Kind == store.MailJob && m.Task != nil:
		err = w.Store.FailMessage(ctx, m.ID, why.Error())
	default:
		err = w.Store.DropMessage(ctx, m.ID)
	}
	if err != nil {
		return fmt.Errorf("give up a message: %w", err)
	}
	w.Hooks.ForgetWake(m.Pane, m.ID)
	return nil
}

// recordBefore keeps the end of the turn before a remark or a note.
func (w *Window) recordBefore(ctx context.Context, m store.Message, l *look) error {
	t, err := w.task(ctx, *m.Task)
	if err != nil {
		return err
	}
	sending := m.Kind == store.MailForward || t.Need > 0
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
func (w *Window) recordEnded(ctx context.Context, t store.Task, l *look, sending bool) (bool, error) {
	r, err := w.rowNow(ctx, t, l, sending)
	if err != nil {
		return false, err
	}
	return r.end != nil, w.recordTurn(ctx, r)
}

// rowNow is the row of a task with its lines as they are.
func (w *Window) rowNow(ctx context.Context, t store.Task, l *look, sending bool) (*Row, error) {
	lines, err := w.Store.Lines(ctx, w.id, t.ID)
	if err != nil {
		return nil, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	return w.row(ctx, t, l, lines, sending)
}

// closeAsks answers for a session that ended its turn, or itself, without the answer it was asked for.
//
// The last words of a turn that was asked more than one thing are the answer to none of those still open.
func (w *Window) closeAsks(ctx context.Context, l *look) error {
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
func (w *Window) leftUnanswered(ctx context.Context, ask store.Entry, l *look) (*unanswered, error) {
	mail, err := w.Store.Mail(ctx, ask.ID)
	if err != nil {
		return nil, fmt.Errorf("read the mail of a question: %w", err)
	}
	to := ask.Asked()
	at := store.Task{Window: w.id, Session: to.Session, Pane: to.Pane, Conversation: to.Conversation}
	s, ok := w.live(at, l)
	switch {
	case !ok && !w.unheard(at, l):
		return nil, w.answerFor(ctx, ask, "(that session ended before it answered)")
	case len(mail) == 0:
		return nil, w.answerFor(ctx, ask, "(it could not be delivered)")
	case mail[0].Delivered == nil, !ok:
		return nil, nil //nolint:nilnil // nothing to say about it yet
	}
	came := *mail[0].Delivered
	turn, err := w.turn(s.log, false)
	if err != nil || !workEnded(turn) || turn.Ended < came {
		return nil, err
	}
	if turn.State == transcript.Stopped {
		return nil, w.answerFor(ctx, ask, "(its turn was cut off before it answered)")
	}
	res := &unanswered{ask: ask, since: came}
	if turn.Started > 0 {
		res.since = math.Min(turn.Started, came)
	}
	if turn.SaidAt > came {
		res.words = lastRunes(turn.Reply, resultMax)
	}
	return res, nil
}

func (w *Window) answerFor(ctx context.Context, ask store.Entry, text string) error {
	to := ask.Asked()
	by := store.Caller{Window: w.id, Session: to.Session, Pane: to.Pane, Conversation: to.Conversation}
	// one the session answered in this moment is refused
	if _, err := w.Store.Answer(ctx, by, ask.ID, text); err != nil && !isRefused(err) {
		return fmt.Errorf("answer for a session: %w", err)
	}
	return nil
}

// codexStopped also counts Esc in a signal whose turn is left out of replies.
func codexStopped(t transcript.Turn) bool {
	return t.State == transcript.Stopped || t.WakeEnded > 0 && t.WakeEnded == t.LastStop && t.WakeStarted >= t.Started
}

// wakeCodex respects Esc until the user writes again or resumes the task.
func (w *Window) wakeCodex(ctx context.Context, log string, m store.Message, typed bool) (bool, error) {
	turn, err := w.turn(log, false)
	if err != nil {
		return false, err
	}
	stop := turn.LastStop
	if turn.State == transcript.Stopped {
		stop = max(stop, turn.Ended)
	}
	stopped := codexStopped(turn)
	if stop > 0 || stopped {
		at := m.Created
		if stopped {
			at, err = w.Store.TypedAt(ctx, m)
			if err != nil {
				return false, fmt.Errorf("read when a text was typed: %w", err)
			}
		}
		// retire an interrupted message now. The next round may see a different turn.
		if stop > 0 && stop <= w.now() && at <= stop || stopped && !typed && m.Kind != store.MailJob {
			return false, w.giveUp(ctx, m, store.RefusedError("The turn was interrupted before this message was delivered"))
		}
	}
	w.Hooks.RetryCodex(m.Pane, m.ID, turn)
	// only the prompt hook already in this turn may collect mail while it runs.
	return turn.State != transcript.Running || w.Hooks.Listens(m.Pane), nil
}
