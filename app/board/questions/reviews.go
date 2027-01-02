package questions

import (
	"context"
	"errors"
	"fmt"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
)

// OnReview is what the user does with a review on its card.
type OnReview struct {
	Task    int64                 `json:"task"`
	Review  string                `json:"review"`
	Answers map[string]CardAnswer `json:"answers"` // by the id of the question
	Seen    string                `json:"seen"`    // the revision the card showed
}

// CardAnswer is the answer to one question of a review.
type CardAnswer struct {
	Picks []string `json:"picks"`
	Text  string   `json:"text"`
	None  bool     `json:"none"`
}

func (r OnReview) given() map[string]review.Answer {
	if r.Answers == nil {
		return nil
	}
	res := make(map[string]review.Answer, len(r.Answers))
	for id, a := range r.Answers {
		res[id] = review.Answer(a)
	}
	return res
}

// Reviews does what the user decides about the reviews his tasks wait with, on their cards.
type Reviews struct {
	p  Params
	sw *Switch
}

type reviewsStore interface {
	AskApproval(ctx context.Context, review, by string) error
	EndApproval(ctx context.Context, review string, revision int64) error
	LoseApproval(ctx context.Context, review string) error
	DropApproval(ctx context.Context, review string) error
}

// waiting is the review a task waits with, false once that is no longer the one the user was shown.
func (rv *Reviews) waiting(t store.Task, id string, l *live.Look) (review.Listed, bool) {
	if _, ok := rv.p.Live.Find(t, l); !ok {
		return review.Listed{}, false
	}
	for _, r := range rows.Listed(l.Sessions[t.Session]) {
		if r.ID == id {
			return r, true
		}
	}
	return review.Listed{}, false
}

// OpenReview shows the review a task waits for over the hub, with the answers given on its card.
func (rv *Reviews) OpenReview(ctx context.Context, req OnReview) error {
	return rv.onReview(ctx, func() error {
		t, l, err := rv.p.Rows.TaskNow(ctx, req.Task)
		if err != nil {
			return err
		}
		if over := l.Tree.ReviewOver(rv.p.Hub.Session); over != "" && over != req.Review {
			return review.ErrAnotherHere
		}
		found, ok := rv.waiting(t, req.Review, l)
		if !ok {
			return review.ErrGone
		}
		if found.Aside() {
			// agterm forgets that once it opens here, and autopilot would take the review as the user closes it
			if _, err := rv.sw.choose(ctx, t.ID, false); err != nil {
				return err
			}
		}
		open, ok := rv.p.Rows.ReadReview(ctx, found)
		if !ok {
			return review.ErrGone
		}
		if err := rv.saveAnswers(ctx, open, req); err != nil {
			return err
		}
		if err := rv.p.Center.CloseView(ctx, *l.Sessions[rv.p.Hub.Session]); err != nil {
			return fmt.Errorf("close what lies over the page: %w", err)
		}
		return rv.act(ctx, open, review.CommandMove, "", func(ctx context.Context) (agterm.Review, error) {
			return rv.p.Agterm.MoveReview(ctx, open.ID, rv.p.Hub.Session)
		})
	})
}

// PutAside is Later without the review itself: it waits on, with what the user did on it and picked on its card, and asks
// for nothing.
func (rv *Reviews) PutAside(ctx context.Context, req OnReview) error {
	return rv.onReview(ctx, func() error {
		open, err := rv.toAnswer(ctx, req)
		if err != nil {
			return err
		}
		if err := rv.saveAnswers(ctx, open, req); err != nil {
			return err
		}
		return rv.act(ctx, open, review.CommandLater, "", func(ctx context.Context) (agterm.Review, error) { return rv.p.Agterm.PutReviewAside(ctx, open.ID) })
	})
}

// Decide submits a review with the answers given on its card and what is on it already.
func (rv *Reviews) Decide(ctx context.Context, req OnReview) error {
	return rv.onReview(ctx, func() error {
		open, err := rv.toAnswer(ctx, req)
		if err != nil {
			return err
		}
		answers, err := open.Decide(req.given(), req.Seen)
		if err != nil {
			return err //nolint:wrapcheck // words for the user
		}
		return rv.submit(ctx, open, answers, "")
	})
}

// Approve submits a draft from its card.
func (rv *Reviews) Approve(ctx context.Context, req OnReview) error {
	return rv.onReview(ctx, func() error {
		open, err := rv.toAnswer(ctx, req)
		if err != nil {
			return err
		}
		answers, err := open.Approve(req.Seen, rv.p.Rows.SummaryOf(open))
		if err != nil {
			return err //nolint:wrapcheck // words for the user
		}
		return rv.submit(ctx, open, answers, store.AuthorUser)
	})
}

// onReview does something to a review and makes the rows again, also after a refusal: the user reads why beside what is
// true of the review by then.
func (rv *Reviews) onReview(ctx context.Context, what func() error) error {
	rv.p.Board.Lock()
	defer rv.p.Board.Unlock()
	err := what()
	rv.p.Board.Again(ctx)
	return err
}

// toAnswer is the review with what is on it, refused while it is open here.
func (rv *Reviews) toAnswer(ctx context.Context, req OnReview) (review.Open, error) {
	t, l, err := rv.p.Rows.TaskNow(ctx, req.Task)
	if err != nil {
		return review.Open{}, err
	}
	found, ok := rv.waiting(t, req.Review, l)
	if !ok {
		return review.Open{}, review.ErrGone
	}
	if l.Tree.ReviewOver(rv.p.Hub.Session) == req.Review {
		return review.Open{}, review.ErrHere
	}
	open, ok := rv.p.Rows.ReadReview(ctx, found)
	if !ok {
		return review.Open{}, review.ErrGone
	}
	return open, nil
}

func (rv *Reviews) saveAnswers(ctx context.Context, open review.Open, req OnReview) error {
	answers, err := open.Save(req.given(), req.Seen)
	if err != nil || answers == nil {
		return err //nolint:wrapcheck // words for the user
	}
	return rv.act(ctx, open, review.CommandAnswer, "", func(ctx context.Context) (agterm.Review, error) {
		return rv.p.Agterm.AnswerReview(ctx, open.ID, rv.picked(*answers))
	})
}

// submit submits a review. by is who approves a draft with it, "" for a review that approves nothing.
func (rv *Reviews) submit(ctx context.Context, open review.Open, answers review.Answers, by string) error {
	return rv.act(ctx, open, review.CommandSubmit, by, func(ctx context.Context) (agterm.Review, error) {
		return rv.p.Agterm.SubmitReview(ctx, open.ID, rv.picked(answers))
	})
}

// picked are the answers to a review as agterm takes them.
func (rv *Reviews) picked(a review.Answers) agterm.Answers {
	res := agterm.Answers{Revision: a.Revision, Cards: make(map[string]agterm.CardPick, len(a.Cards))}
	for id, card := range a.Cards {
		res.Cards[id] = agterm.CardPick(card)
	}
	return res
}

// act does something to a review once. What agterm refused, or what nobody knows of, is never tried again.
func (rv *Reviews) act(ctx context.Context, open review.Open, what review.Command, by string, do func(ctx context.Context) (agterm.Review, error)) error {
	if by != "" {
		// before the submit, or the script that posts the draft would find nothing after a crash
		if err := rv.p.Store.AskApproval(ctx, open.ID, by); err != nil {
			return fmt.Errorf("record the approval: %w", err)
		}
	}
	// a page that goes away does not leave it half done
	ctx = context.WithoutCancel(ctx)
	after, err := do(ctx)
	if err == nil {
		if by == "" {
			return nil
		}
		if after.State != review.StateSubmitted {
			return store.IgnoreLate(rv.p.Store.LoseApproval(ctx, open.ID))
		}
		return store.IgnoreLate(rv.p.Store.EndApproval(ctx, open.ID, after.Revision))
	}
	if refused, ok := errors.AsType[*agterm.RefusedError](err); ok {
		if by != "" {
			if err = rv.p.Store.DropApproval(ctx, open.ID); err != nil {
				return fmt.Errorf("drop the approval: %w", err)
			}
		}
		return what.Refused(refused.Text)
	}
	if by != "" {
		// before the review is read again, since what that says can be the work of another submit
		if err = rv.p.Store.LoseApproval(ctx, open.ID); err != nil {
			return fmt.Errorf("record the approval: %w", err)
		}
	}
	log.Printf("[WARN] review %s was not confirmed: %v", what, err)
	now, err := rv.p.Rows.Shown(ctx, open.ID, false)
	if err != nil {
		return review.Unconfirmed("", by != "")
	}
	return review.Unconfirmed(now.State, by != "")
}
