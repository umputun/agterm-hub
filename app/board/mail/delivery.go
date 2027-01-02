package mail

import (
	"context"
	"errors"
	"fmt"
	"slices"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
)

// openAsks finds the questions of the supervisor that a session still owes an answer.
var openAsks = store.Filter{Kinds: []string{store.KindAsk}, States: []string{store.StateOpen}}

// DeliveryStore is the part of the record that Delivery needs.
type DeliveryStore interface {
	Lines(ctx context.Context, window string, task int64) ([]store.Entry, error)
	Entries(ctx context.Context, window string, anyOf ...store.Filter) ([]store.Entry, error)
	KeepSaid(ctx context.Context, t store.Task, text string, at float64) error
	LetOut(ctx context.Context, id string) error
	Undelivered(ctx context.Context, window string) ([]store.Message, error)
	Mail(ctx context.Context, line int64) ([]store.Message, error)
	TypedAt(ctx context.Context, m store.Message) (float64, error)
	DropMessage(ctx context.Context, id string) error
	FailMessage(ctx context.Context, id, reason string) error
	Answer(ctx context.Context, by store.Caller, ask int64, text string) (store.Entry, error)
	EndTurn(ctx context.Context, e store.Turn) error
	Task(ctx context.Context, window string, id int64) (store.Task, error)
	Listed(ctx context.Context, window string, id int64) (store.Task, error)
}

// Agterm ends the snooze of a session.
type Agterm interface {
	Unsnooze(ctx context.Context, window, session string) error
}

// Center is the hub's own session.
type Center interface {
	// Showing tells whether the page or the supervisor is being put in place right now.
	Showing() bool
}

// DeliveryParams is what a Delivery needs.
type DeliveryParams struct {
	Hub    store.Hub
	Store  DeliveryStore
	Live   *live.Reader
	Rows   *rows.Maker
	Agterm Agterm
	Center Center
	Board  Board
	Since  float64 // when the server began, which the waiting hooks come back to within seconds
}

// Delivery sees the messages of one window through. One round or request at a time uses it.
type Delivery struct{ p DeliveryParams }

// NewDelivery makes a Delivery.
func NewDelivery(p DeliveryParams) *Delivery { return &Delivery{p: p} }

// Owes tells whether a message has to be delivered or a question answered before the rows are made.
func (d *Delivery) Owes(ctx context.Context) (bool, error) {
	mail, err := d.p.Store.Undelivered(ctx, d.p.Hub.Window)
	if err != nil {
		return false, fmt.Errorf("read the waiting messages: %w", err)
	}
	asks, err := d.p.Store.Entries(ctx, d.p.Hub.Window, openAsks)
	if err != nil {
		return false, fmt.Errorf("read the open questions: %w", err)
	}
	return len(mail) > 0 || len(asks) > 0, nil
}

// Deliver sees every waiting message through: it lets it out and has the hooks of its session look for it, or gives it up
// when nobody can read it. One that fails does not hold up the others.
func (d *Delivery) Deliver(ctx context.Context, l *live.Look) error {
	mail, err := d.p.Store.Undelivered(ctx, d.p.Hub.Window)
	if err != nil {
		return fmt.Errorf("read the waiting messages: %w", err)
	}
	var errs []error
	for _, m := range mail {
		errs = append(errs, d.deliverOne(ctx, m, l))
	}
	return errors.Join(errs...)
}

func (d *Delivery) deliverOne(ctx context.Context, m store.Message, l *live.Look) error {
	if ready, err := d.ready(ctx, m, l); err != nil || !ready {
		return err
	}
	typed := m.Kind == store.MailUser || m.Kind == store.MailForward
	if !m.Out {
		// once it is out, a hook of the session can take it at any moment
		if typed {
			d.WakeTask(ctx, *m.Task, l)
		}
		if err := d.p.Store.LetOut(ctx, m.ID); err != nil {
			return fmt.Errorf("let out a message: %w", err)
		}
	}
	to, err := d.receiver(ctx, m)
	if err != nil {
		return err
	}
	wake := false
	if typed {
		// only for words the user typed to a task, or an Esc would be followed by the work it stopped
		if wake, err = d.cutOff(ctx, m, to); err != nil {
			return err
		}
	}
	d.p.Live.Worker(to).Notify(m.Pane, wake)
	return nil
}

// receiver is where a message goes, in the shape of a task. One to a session that has none on the page goes to whichever
// agent has the conversation.
func (d *Delivery) receiver(ctx context.Context, m store.Message) (store.Task, error) {
	to := store.Task{Window: d.p.Hub.Window, Session: m.Session, Pane: m.Pane, Conversation: m.Conversation}
	switch {
	case m.Session == d.p.Hub.Session:
		to.Agent = d.p.Hub.Agent
	case m.Task != nil:
		t, err := d.p.Store.Task(ctx, d.p.Hub.Window, *m.Task)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return to, fmt.Errorf("read task %d: %w", *m.Task, err)
		}
		to.Agent = t.Agent
	}
	return to, nil
}

// ready tells whether a message can go to its session, once what the turn before it ended with is recorded, and gives up
// one that nobody can read.
func (d *Delivery) ready(ctx context.Context, m store.Message, l *live.Look) (bool, error) {
	if m.Session == d.p.Hub.Session && d.p.Center.Showing() {
		// the supervisor may be about to be replaced
		return false, nil
	}
	timely, err := d.timely(ctx, m, l)
	if err != nil {
		return false, err
	}
	if !timely {
		return false, d.giveUp(ctx, m, live.ErrEnded)
	}
	if m.Conversation == "" {
		return false, d.giveUpUnstarted(ctx, m, l)
	}
	to, err := d.receiver(ctx, m)
	if err != nil {
		return false, err
	}
	if _, ok := d.p.Live.Find(to, l); !ok {
		if m.Conversation == store.NeverStarted {
			return false, d.giveUp(ctx, m, store.RefusedError(store.ReasonUnstarted))
		}
		if d.p.Live.Unheard(to, l) {
			if d.p.Live.Now() <= max(m.Created+rows.StartSeconds, d.p.Since+live.WaiterBackSeconds) {
				// an agent that starts again is told of within seconds
				return false, nil
			}
			return false, d.giveUp(ctx, m, live.ErrUnheard)
		}
		return false, d.giveUp(ctx, m, live.ErrEnded)
	}
	if m.Kind != store.MailJob && d.p.Live.Now() > m.Created+rows.StartSeconds {
		if why := d.p.Live.Obstacle(ctx, to, l); errors.Is(why, live.ErrNotListening) {
			return false, d.giveUp(ctx, m, why)
		}
	}
	// the first text of a task has no turn before it, and before an answer there was a look at that
	late := m.Kind == store.MailProgram && m.Brief == "" && m.Need == 0
	if late || m.Kind == store.MailForward || slices.Contains(store.Notes, m.Kind) {
		// once this is read, a question the turn before it ended with is not looked for any more
		if err := d.recordBefore(ctx, m, l); err != nil {
			return false, nil //nolint:nilerr // the next round tries again, and other mail does not wait for it
		}
	}
	return true, nil
}

// cutOff tells whether only the mark of a turn that was cut off before a text was typed holds it back.
func (d *Delivery) cutOff(ctx context.Context, m store.Message, to store.Task) (bool, error) {
	typed, err := d.p.Store.TypedAt(ctx, m)
	if err != nil {
		return false, fmt.Errorf("read when a text was typed: %w", err)
	}
	a := d.p.Live.Worker(to)
	turn, err := d.p.Live.Turn(a, a.Conversation(m.Pane), false)
	if err != nil {
		return false, err
	}
	return a.CutOff(m.Pane, turn, typed), nil
}

// timely is false for a message that is of use only to work that goes on, once that is over: for a note when either of its
// companions is done, for news when its task is.
func (d *Delivery) timely(ctx context.Context, m store.Message, l *live.Look) (bool, error) {
	var of []*int64
	switch m.Kind {
	case store.MailNotice:
		of = []*int64{m.Task, m.Routes}
	case store.MailNews:
		of = []*int64{m.Task}
	}
	for _, id := range of {
		if id == nil {
			return false, nil
		}
		t, err := d.p.Store.Task(ctx, d.p.Hub.Window, *id)
		if err != nil {
			return false, store.IgnoreMissing(err)
		}
		lines, err := d.p.Store.Lines(ctx, d.p.Hub.Window, t.ID)
		if err != nil {
			return false, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
		}
		if !d.p.Rows.Alive(t, lines, l) {
			return false, nil
		}
	}
	return true, nil
}

// giveUpUnstarted ends a message whose agent will not start. The text a task began with stays for a new start.
func (d *Delivery) giveUpUnstarted(ctx context.Context, m store.Message, l *live.Look) error {
	if m.Task == nil {
		if m.Kind == store.MailJob {
			return d.giveUp(ctx, m, live.ErrEnded)
		}
		return nil
	}
	lines, err := d.p.Store.Lines(ctx, d.p.Hub.Window, *m.Task)
	if err != nil {
		return fmt.Errorf("read the lines of task %d: %w", *m.Task, err)
	}
	first := slices.Contains([]string{store.MailUser, store.MailProgram}, m.Kind) && m.Log == store.Handed(lines).ID
	followed := []string{store.MailForward, store.MailJob, store.MailUser, store.MailProgram}
	if first || !slices.Contains(followed, m.Kind) {
		return nil
	}
	t, err := d.p.Store.Listed(ctx, d.p.Hub.Window, *m.Task)
	if err != nil {
		return err
	}
	if t.Stage != store.StageStopped {
		if t.Session == "" || l.Sessions[t.Session] != nil {
			return nil
		}
		// a session that was just bound can be newer than the tree of this round
		now, err := d.p.Live.Read(ctx)
		if err != nil || now.Sessions[t.Session] != nil {
			return err
		}
	}
	return d.giveUp(ctx, m, store.RefusedError(store.ReasonUnstarted))
}

// giveUp ends a message. A dropped question of the supervisor is answered by CloseAsks, and a new supervisor is told anew.
func (d *Delivery) giveUp(ctx context.Context, m store.Message, why error) error {
	var err error
	switch m.Kind {
	case store.MailUser, store.MailForward, store.MailPilot, store.MailProgram:
		err = d.p.Store.FailMessage(ctx, m.ID, why.Error())
	default:
		err = d.p.Store.DropMessage(ctx, m.ID)
	}
	if err != nil {
		return fmt.Errorf("give up a message: %w", err)
	}
	return nil
}

// WakeTask ends the snooze of a task the user goes on with, and tells whether there was one. What was sent stands also
// when agterm refuses.
func (d *Delivery) WakeTask(ctx context.Context, id int64, l *live.Look) bool {
	t, err := d.p.Store.Listed(ctx, d.p.Hub.Window, id)
	if err != nil || d.p.Rows.Snoozed(t, l) == 0 {
		return false
	}
	if err := d.p.Agterm.Unsnooze(ctx, d.p.Hub.Window, t.Session); err != nil {
		log.Printf("[WARN] task %d stays snoozed: %v", id, err)
		return false
	}
	return true
}
