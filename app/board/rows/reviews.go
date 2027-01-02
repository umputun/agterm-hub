package rows

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/review"
)

// Listed is the open reviews of a session and its panes as the tree has them, hidden, put aside or shown over another
// session too.
func Listed(s *agterm.Session) []review.Listed {
	if s == nil {
		return nil
	}
	res := make([]review.Listed, len(s.Reviews))
	for i, r := range s.Reviews {
		res[i] = review.Listed{
			ID:        r.ID,
			Title:     r.Title,
			Tag:       r.Tag,
			Pane:      r.Pane,
			Later:     r.Later,
			Notes:     r.Notes,
			ShownOver: r.ShownOver,
		}
	}
	return res
}

// FirstReview is the next review of a session with what is on it, nil for none. Those that ended since the tree was read
// are taken off the session.
func (m *Maker) FirstReview(ctx context.Context, s *agterm.Session) *review.Open {
	for {
		next, ok := review.Next(Listed(s))
		if !ok {
			return nil
		}
		if open, there := m.ReadReview(ctx, next); there {
			return &open
		}
		var rest []agterm.OpenReview
		for _, r := range s.Reviews {
			if r.ID != next.ID {
				rest = append(rest, r)
			}
		}
		s.Reviews = rest
	}
}

// ReadReview is a review with what is on it, false for one that ended since. One that cannot be read can only be opened.
func (m *Maker) ReadReview(ctx context.Context, l review.Listed) (review.Open, bool) {
	now, err := m.Shown(ctx, l.ID, false)
	if err != nil {
		return l.Unread(), true
	}
	if _, ok := m.texts[l.ID]; !ok && now.State == review.StateOpen {
		all, err := m.Shown(ctx, l.ID, true)
		if err != nil {
			return l.Unread(), true
		}
		text, err := review.NewText(all)
		if err != nil {
			return l.Unread(), true
		}
		m.texts[l.ID] = text
	}
	return l.Read(now, m.texts[l.ID])
}

// Shown is a review as agterm keeps it, in the shape its rules know.
func (m *Maker) Shown(ctx context.Context, id string, content bool) (review.Shown, error) {
	r, err := m.p.Agterm.Review(ctx, id, content)
	if err != nil {
		return review.Shown{}, fmt.Errorf("read a review: %w", err)
	}
	var res review.Shown
	if err := recast(r, &res); err != nil {
		return review.Shown{}, err
	}
	if !content {
		res.Content = nil
	}
	return res, nil
}

// recast copies what two types say in the same JSON.
func recast(from, to any) error {
	data, err := json.Marshal(from)
	if err != nil {
		return fmt.Errorf("read what agterm said: %w", err)
	}
	if err := json.Unmarshal(data, to); err != nil {
		return fmt.Errorf("read what agterm said: %w", err)
	}
	return nil
}

// reviewRow has a row say that a review waits.
func (m *Maker) reviewRow(r *Row, o review.Open) {
	r.State, r.Need, r.Review, r.Line = Needs, 0, o.ID, o.Line()
	r.Aside, r.Notes = o.Aside(), o.Did
	var summary *string
	if r.Decisions = o.Decisions(); r.Decisions == nil {
		summary = m.SummaryOf(o)
	}
	r.Preview = o.Preview(summary)
}

// SummaryOf says what a review is about, nil while that is written and for one that cannot be read.
func (m *Maker) SummaryOf(o review.Open) *string {
	if o.Text == nil {
		return nil
	}
	// a draft can be approved by its summary alone, which then has to know its end
	return m.p.Summaries.Review(o.ID, o.Title, o.Text.Words, o.Text.Pinned, o.Draft())
}

// KeepTexts forgets what the reviews say that are not open any more.
func (m *Maker) KeepTexts(open map[string]bool) {
	maps.DeleteFunc(m.texts, func(id string, _ *review.Text) bool { return !open[id] })
}
