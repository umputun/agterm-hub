package board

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

// waiting is the review a task waits with, false once that is no longer the one the user was shown.
func (w *Window) waiting(t store.Task, id string, l *live.Look) (review.Listed, bool) {
	if _, ok := w.live.Find(t, l); !ok {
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
func (w *Window) OpenReview(ctx context.Context, req OnReview) error {
	return w.onReview(ctx, func() error {
		t, l, err := w.taskNow(ctx, req.Task)
		if err != nil {
			return err
		}
		if over := l.Tree.ReviewOver(w.Hub.Session); over != "" && over != req.Review {
			return review.ErrAnotherHere
		}
		found, ok := w.waiting(t, req.Review, l)
		if !ok {
			return review.ErrGone
		}
		if found.Aside() {
			// agterm forgets that once it opens here, and autopilot would take the review as the user closes it
			if _, err := w.pilot.choose(ctx, t.ID, false); err != nil {
				return err
			}
		}
		open, ok := w.maker.ReadReview(ctx, found)
		if !ok {
			return review.ErrGone
		}
		if err := w.saveAnswers(ctx, open, req); err != nil {
			return err
		}
		if err := w.Center.CloseView(ctx, *l.Sessions[w.Hub.Session]); err != nil {
			return fmt.Errorf("close what lies over the page: %w", err)
		}
		return w.act(ctx, open, review.CommandMove, "", func(ctx context.Context) (agterm.Review, error) {
			return w.Agterm.MoveReview(ctx, open.ID, w.Hub.Session)
		})
	})
}

// PutAside is Later without the review itself: it waits on, with what the user did on it and picked on its card, and asks
// for nothing.
func (w *Window) PutAside(ctx context.Context, req OnReview) error {
	return w.onReview(ctx, func() error {
		open, err := w.toAnswer(ctx, req)
		if err != nil {
			return err
		}
		if err := w.saveAnswers(ctx, open, req); err != nil {
			return err
		}
		return w.act(ctx, open, review.CommandLater, "", func(ctx context.Context) (agterm.Review, error) { return w.Agterm.PutReviewAside(ctx, open.ID) })
	})
}

// Decide submits a review with the answers given on its card and what is on it already.
func (w *Window) Decide(ctx context.Context, req OnReview) error {
	return w.onReview(ctx, func() error {
		open, err := w.toAnswer(ctx, req)
		if err != nil {
			return err
		}
		answers, err := open.Decide(req.given(), req.Seen)
		if err != nil {
			return err //nolint:wrapcheck // words for the user
		}
		return w.submit(ctx, open, answers, "")
	})
}

// Approve submits a draft from its card.
func (w *Window) Approve(ctx context.Context, req OnReview) error {
	return w.onReview(ctx, func() error {
		open, err := w.toAnswer(ctx, req)
		if err != nil {
			return err
		}
		answers, err := open.Approve(req.Seen, w.maker.SummaryOf(open))
		if err != nil {
			return err //nolint:wrapcheck // words for the user
		}
		return w.submit(ctx, open, answers, store.AuthorUser)
	})
}

// onReview does something to a review and makes the rows again, also after a refusal: the user reads why beside what is
// true of the review by then.
func (w *Window) onReview(ctx context.Context, what func() error) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	err := what()
	w.again(ctx)
	return err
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

// toAnswer is the review with what is on it, refused while it is open here.
func (w *Window) toAnswer(ctx context.Context, req OnReview) (review.Open, error) {
	t, l, err := w.taskNow(ctx, req.Task)
	if err != nil {
		return review.Open{}, err
	}
	found, ok := w.waiting(t, req.Review, l)
	if !ok {
		return review.Open{}, review.ErrGone
	}
	if l.Tree.ReviewOver(w.Hub.Session) == req.Review {
		return review.Open{}, review.ErrHere
	}
	open, ok := w.maker.ReadReview(ctx, found)
	if !ok {
		return review.Open{}, review.ErrGone
	}
	return open, nil
}

func (w *Window) saveAnswers(ctx context.Context, open review.Open, req OnReview) error {
	answers, err := open.Save(req.given(), req.Seen)
	if err != nil || answers == nil {
		return err //nolint:wrapcheck // words for the user
	}
	return w.act(ctx, open, review.CommandAnswer, "", func(ctx context.Context) (agterm.Review, error) {
		return w.Agterm.AnswerReview(ctx, open.ID, w.picked(*answers))
	})
}

// submit submits a review. by is who approves a draft with it, "" for a review that approves nothing.
func (w *Window) submit(ctx context.Context, open review.Open, answers review.Answers, by string) error {
	return w.act(ctx, open, review.CommandSubmit, by, func(ctx context.Context) (agterm.Review, error) {
		return w.Agterm.SubmitReview(ctx, open.ID, w.picked(answers))
	})
}

// picked are the answers to a review as agterm takes them.
func (w *Window) picked(a review.Answers) agterm.Answers {
	res := agterm.Answers{Revision: a.Revision, Cards: make(map[string]agterm.CardPick, len(a.Cards))}
	for id, card := range a.Cards {
		res.Cards[id] = agterm.CardPick(card)
	}
	return res
}

// act does something to a review once. What agterm refused, or what nobody knows of, is never tried again.
func (w *Window) act(ctx context.Context, open review.Open, what review.Command, by string, do func(ctx context.Context) (agterm.Review, error)) error {
	if by != "" {
		// before the submit, or the script that posts the draft would find nothing after a crash
		if err := w.Store.AskApproval(ctx, open.ID, by); err != nil {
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
			return w.stored(w.Store.LoseApproval(ctx, open.ID))
		}
		return w.stored(w.Store.EndApproval(ctx, open.ID, after.Revision))
	}
	if refused, ok := errors.AsType[*agterm.RefusedError](err); ok {
		if by != "" {
			if err = w.Store.DropApproval(ctx, open.ID); err != nil {
				return fmt.Errorf("drop the approval: %w", err)
			}
		}
		return what.Refused(refused.Text)
	}
	if by != "" {
		// before the review is read again, since what that says can be the work of another submit
		if err = w.Store.LoseApproval(ctx, open.ID); err != nil {
			return fmt.Errorf("record the approval: %w", err)
		}
	}
	log.Printf("[WARN] review %s was not confirmed: %v", what, err)
	now, err := w.maker.Shown(ctx, open.ID, false)
	if err != nil {
		return review.Unconfirmed("", by != "")
	}
	return review.Unconfirmed(now.State, by != "")
}

// taskNow is a task and the sessions as they are now.
func (w *Window) taskNow(ctx context.Context, id int64) (store.Task, *live.Look, error) {
	t, err := w.Store.Listed(ctx, w.id, id)
	if err != nil {
		return t, nil, err
	}
	l, err := w.live.Read(ctx)
	if err != nil {
		return t, nil, err
	}
	if l.Sessions[w.Hub.Session] == nil {
		return t, nil, errNoHub
	}
	return t, l, nil
}
