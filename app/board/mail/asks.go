package mail

import (
	"context"
	"fmt"
	"math"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// CloseAsks answers for a session that ended its turn, or itself, without the answer it was asked for.
//
// The last words of a turn that was asked more than one thing are the answer to none of those still open.
func (d *Delivery) CloseAsks(ctx context.Context, l *live.Look) error {
	asks, err := d.p.Store.Entries(ctx, d.p.Hub.Window, openAsks)
	if err != nil {
		return fmt.Errorf("read the open questions: %w", err)
	}
	of, order := map[string][]unanswered{}, []string{}
	for _, ask := range asks {
		u, err := d.leftUnanswered(ctx, ask, l)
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
		answers := store.Filter{
			Kinds:   []string{store.KindAnswer},
			Context: at,
			Later:   since,
		}
		replied, err := d.p.Store.Entries(ctx, d.p.Hub.Window, answers)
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
			if err := d.answerFor(ctx, u.ask, text); err != nil {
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
func (d *Delivery) leftUnanswered(ctx context.Context, ask store.Entry, l *live.Look) (*unanswered, error) {
	mail, err := d.p.Store.Mail(ctx, ask.ID)
	if err != nil {
		return nil, fmt.Errorf("read the mail of a question: %w", err)
	}
	to := ask.Asked()
	at := store.Task{Window: d.p.Hub.Window, Session: to.Session, Pane: to.Pane, Conversation: to.Conversation}
	s, ok := d.p.Live.Find(at, l)
	switch {
	case !ok && !d.p.Live.Unheard(at, l):
		return nil, d.answerFor(ctx, ask, "(that session ended before it answered)")
	case len(mail) == 0:
		return nil, d.answerFor(ctx, ask, "(it could not be delivered)")
	case mail[0].Delivered == nil, !ok:
		return nil, nil //nolint:nilnil // nothing to say about it yet
	}
	came := *mail[0].Delivered
	turn, err := d.p.Live.Turn(s.Agent, s.Conversation, false)
	if err != nil || !live.WorkEnded(turn) || turn.Ended < came {
		return nil, err
	}
	if turn.State == agents.Stopped {
		return nil, d.answerFor(ctx, ask, "(its turn was cut off before it answered)")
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

func (d *Delivery) answerFor(ctx context.Context, ask store.Entry, text string) error {
	to := ask.Asked()
	by := store.Caller{Window: d.p.Hub.Window, Session: to.Session, Pane: to.Pane, Conversation: to.Conversation}
	// one the session answered in this moment is refused
	if _, err := d.p.Store.Answer(ctx, by, ask.ID, text); err != nil && !store.IsRefused(err) {
		return fmt.Errorf("answer for a session: %w", err)
	}
	return nil
}
