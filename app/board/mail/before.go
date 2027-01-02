package mail

import (
	"context"
	"fmt"
	"slices"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
)

// what the page shows at a task that a text would pass by, in words for the user
const (
	errReviewOpen = store.RefusedError("A review page waits for you there")
	errOtherAgent = store.RefusedError("Its other agent waits for you there")
	errPanelOpen  = store.RefusedError("A panel open in its session waits for you there")
)

// Uncovered refuses a text while the page shows something else to answer there than the task's question.
func (d *Delivery) Uncovered(ctx context.Context, t store.Task, l *live.Look) error {
	d.p.Live.Hold(ctx, t.Session, l)
	s := l.Sessions[t.Session]
	panel := false
	if s != nil {
		// the row is from the last round, and the panel can have closed since
		_, open := s.OpenProgram()
		panel = open && slices.ContainsFunc(d.p.Board.Rows(), func(r *rows.Row) bool { return r.ID == t.ID && r.Panel })
	}
	if first := d.p.Rows.FirstReview(ctx, s); first != nil && (t.Need == 0 && !panel || !first.Aside()) {
		return errReviewOpen
	}
	if s != nil && t.Need > 0 && s.Status == agterm.StatusBlocked && s.StatusPane == agterm.Right {
		return errOtherAgent
	}
	if t.Need > 0 && panel {
		return errPanelOpen
	}
	return nil
}

// KeepWords keeps what the session said since the last round, which has no place in the conversation once a later text is
// there.
func (d *Delivery) KeepWords(ctx context.Context, t store.Task, l *live.Look) error {
	r, err := d.p.Rows.RowNow(ctx, t, l, false)
	if err != nil {
		return err
	}
	return d.KeepSaid(ctx, t, r)
}

// KeepSaid keeps what a row says of the session's words, the older first, since a line that a later one passed is left
// out.
func (d *Delivery) KeepSaid(ctx context.Context, t store.Task, r *rows.Row) error {
	for _, said := range []*rows.Said{r.Now, r.Turn.Unanswered} {
		if said == nil {
			continue
		}
		if err := d.p.Store.KeepSaid(ctx, t, said.Text, said.At); err != nil {
			return fmt.Errorf("keep what the session of task %d said: %w", t.ID, err)
		}
	}
	return nil
}

// recordBefore keeps the end of the turn before a remark or a note.
func (d *Delivery) recordBefore(ctx context.Context, m store.Message, l *live.Look) error {
	t, err := d.p.Store.Listed(ctx, d.p.Hub.Window, *m.Task)
	if err != nil {
		return err
	}
	sending := m.Kind == store.MailForward || m.Kind == store.MailProgram || t.Need > 0
	if !sending {
		offers := store.Filter{
			Tasks:  []int64{t.ID},
			States: []string{store.StateFailed},
			Reason: store.ReasonOffered,
		}
		offered, e := d.p.Store.Entries(ctx, d.p.Hub.Window, offers)
		if e != nil {
			return fmt.Errorf("read what was offered to task %d: %w", t.ID, e)
		}
		// the page shows something that the user can send with one press
		sending = len(offered) > 0
	}
	_, err = d.RecordEnded(ctx, t, l, sending)
	return err
}

// RecordEnded keeps a turn that can ask what the user has not seen, before a text goes to its session, and tells whether
// there was one. Without sending, a turn whose session still has work under way in its other pane is left for later.
func (d *Delivery) RecordEnded(ctx context.Context, t store.Task, l *live.Look, sending bool) (bool, error) {
	r, err := d.p.Rows.RowNow(ctx, t, l, sending)
	if err != nil {
		return false, err
	}
	return r.Turn.End != nil, d.RecordTurn(ctx, r)
}

// RecordTurn keeps the end of a turn that did not say where its task stands.
func (d *Delivery) RecordTurn(ctx context.Context, r *rows.Row) error {
	if r.Turn.End == nil {
		return nil
	}
	turn := store.Turn{Task: r.ID, Reply: r.Turn.End.Said, Ended: r.Turn.End.At}
	if r.Turn.End.Runs {
		turn.Reason = store.ReasonRuns
	}
	if err := d.p.Store.EndTurn(ctx, turn); err != nil {
		return fmt.Errorf("keep the end of a turn of task %d: %w", r.ID, err)
	}
	return nil
}
