package board

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	tick = 1500 * time.Millisecond
	// how long rounds can fail before the window ends: a page whose rounds have stopped looks alive and never changes
	goneAfter = 5 * time.Minute
)

// ErrAway is an agterm that did not answer for too long.
var ErrAway = errors.New("agterm did not answer for 5 minutes")

// staleError is a round that could not read how the tasks stand, so the page keeps showing old rows.
type staleError struct{ error }

func (s staleError) Unwrap() error { return s.error }

// brokenError is a panic. The other windows go on after it.
type brokenError struct {
	what  any
	stack []byte
}

func (b *brokenError) Error() string { return fmt.Sprintf("it broke: %v", b.what) }

func broken(what any) error { return &brokenError{what: what, stack: debug.Stack()} }

// Run makes rounds until the context ends. It returns nil once the session of the hub is gone, which ends this window.
func (w *Window) Run(ctx context.Context) error {
	var failing time.Time
	var with error
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		err := w.Round(ctx)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errNoHub):
			return nil
		case err == nil:
			failing, with = time.Time{}, nil
		default:
			if with == nil || err.Error() != with.Error() {
				log.Printf("[WARN] a round failed in window %s: %v", w.id, err)
				if b, ok := errors.AsType[*brokenError](err); ok {
					log.Printf("[ERROR] %s", b.stack)
				}
			}
			with = err
			if stale := (staleError{}); !errors.As(err, &stale) {
				// the rows are new, and what one task failed at is tried again
				failing = time.Time{}
				break
			}
			if failing.IsZero() {
				failing = w.Now()
			}
			if w.Now().Sub(failing) >= goneAfter {
				return fmt.Errorf("%w: %w", ErrAway, err)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		case <-w.wake:
		}
	}
}

// Round brings the board in line with the sessions once.
func (w *Window) Round(ctx context.Context) (err error) {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer func() {
		if what := recover(); what != nil {
			err = staleError{broken(what)}
		}
	}()
	return w.round(ctx)
}

// job runs what takes too long for a round.
func (w *Window) job(do func()) {
	w.going.Add(1)
	w.jobs.Go(func() {
		defer w.going.Add(-1)
		defer func() {
			if what := recover(); what != nil {
				log.Printf("[ERROR] a job of window %s broke: %v\n%s", w.id, what, debug.Stack())
			}
		}()
		do()
	})
}

// AtWork tells whether something goes on beside the rounds, such as a session that is being opened or an answer of
// autopilot.
func (w *Window) AtWork() bool { return w.going.Load() > 0 }

// Wait returns once nothing is at work for this window. It is for after Run.
func (w *Window) Wait() { w.jobs.Wait() }

// again is a round right after something the user did. What fails in it is left to the next one.
func (w *Window) again(ctx context.Context) {
	if err := w.round(ctx); err != nil && ctx.Err() == nil {
		log.Printf("[DEBUG] the round after a request failed in window %s: %v", w.id, err)
	}
}

func (w *Window) round(ctx context.Context) error {
	if w.last.Load().name == "" {
		w.named(ctx)
	}
	// each read of the tree holds agterm's main thread, which draws all of its windows
	owes, err := w.owes(ctx)
	if err != nil {
		return staleError{err}
	}
	if owes {
		l, e := w.read(ctx)
		if e != nil {
			return staleError{e}
		}
		if l.sessions[w.Hub.Session] == nil {
			return errNoHub
		}
		err = errors.Join(w.openAssigned(ctx), w.deliver(ctx, l), w.closeAsks(ctx, l))
	}
	if e := w.refresh(ctx); e != nil {
		return staleError{errors.Join(e, err)}
	}
	// the tree the rows were made from: the user can have opened a session since the round began
	l := w.last.Load().look
	err = errors.Join(err, w.surfaceUnheard(ctx, l), w.settleQuiet(ctx, l), w.keepPictures(ctx), w.recordTurns(ctx))
	w.settleReviews(ctx, l)
	w.Center.BringBack(ctx, *l.sessions[w.Hub.Session])
	err = errors.Join(err, w.tellSupervisor(ctx, l), w.closeDone(ctx, l))
	leftSome, leftErr := w.fileLeft(ctx, l)
	oldSome, oldErr := w.fileOld(ctx)
	err = errors.Join(err, leftErr, oldErr)
	if leftSome || oldSome {
		err = errors.Join(err, w.refresh(ctx))
	}
	return errors.Join(err, w.showLight(ctx))
}

// named reads the name of the window, which the page shows. A window without one is no failure.
func (w *Window) named(ctx context.Context) {
	if name, err := w.Agterm.WindowName(ctx, w.id); err == nil && name != "" {
		next := *w.last.Load()
		next.name = name
		w.last.Store(&next)
	}
}

// owes tells whether a session has to be opened, a message delivered or a question answered before the rows are made.
func (w *Window) owes(ctx context.Context) (bool, error) {
	tasks, err := w.Store.Tasks(ctx, w.id)
	if err != nil {
		return false, fmt.Errorf("read the tasks: %w", err)
	}
	if slices.ContainsFunc(tasks, w.toOpen) {
		return true, nil
	}
	mail, err := w.Store.Undelivered(ctx, w.id)
	if err != nil {
		return false, fmt.Errorf("read the waiting messages: %w", err)
	}
	asks, err := w.Store.Entries(ctx, w.id, openAsks)
	if err != nil {
		return false, fmt.Errorf("read the open questions: %w", err)
	}
	return len(mail) > 0 || len(asks) > 0, nil
}

// toOpen tells whether a task still needs a session.
func (w *Window) toOpen(t store.Task) bool {
	return t.Session == "" && (t.Stage == "" || t.Stage == store.StageOpening) && !w.isOpening(t.ID)
}

// recordTurns keeps the ends of turns that did not say where their tasks stand.
func (w *Window) recordTurns(ctx context.Context) error {
	errs := make([]error, 0, len(w.rows))
	for _, r := range w.rows {
		errs = append(errs, w.recordTurn(ctx, r))
	}
	return errors.Join(errs...)
}

func (w *Window) recordTurn(ctx context.Context, r *Row) error {
	if r.end == nil {
		return nil
	}
	turn := store.Turn{Task: r.ID, Reply: r.end.said, Ended: r.end.at}
	if r.end.runs {
		turn.Reason = store.ReasonRuns
	}
	if err := w.Store.EndTurn(ctx, turn); err != nil {
		return fmt.Errorf("keep the end of a turn of task %d: %w", r.ID, err)
	}
	return nil
}

// settleQuiet shows a task a flow added once it needs the user, and forgets one that ended without that.
func (w *Window) settleQuiet(ctx context.Context, l *look) error {
	var rows []*Row
	var errs []error
	changed := false
	for _, r := range w.rows {
		now := r
		if r.Quiet {
			var err error
			if now, err = w.settled(ctx, r, l); err != nil {
				errs, now = append(errs, err), r
			}
		}
		if now != nil {
			rows = append(rows, now)
		}
		changed = changed || now != r
	}
	if changed {
		w.rows = rows
		next := *w.last.Load()
		next.rows = rows
		w.last.Store(&next)
	}
	return errors.Join(errs...)
}

// settled is the row of a quiet task as it is from now on, nil for one that is forgotten.
func (w *Window) settled(ctx context.Context, r *Row, l *look) (*Row, error) {
	t, err := w.Store.Task(ctx, w.id, r.ID)
	if err != nil {
		return nil, fmt.Errorf("read task %d: %w", r.ID, err)
	}
	switch {
	case r.State == rowNeeds, r.State == store.StageStopped && !r.Again && r.Why != whyUnheard, len(r.Unsent) > 0:
		no := false
		if err := w.Store.ChangeTask(ctx, r.ID, store.Change{Quiet: &no}); err != nil {
			return nil, fmt.Errorf("show task %d: %w", r.ID, err)
		}
		shown := *r
		shown.Quiet = false
		return &shown, nil
	case r.Result > 0 || r.Again && w.left(t, l):
		gone, err := w.Store.Forget(ctx, r.ID)
		if err != nil {
			return nil, fmt.Errorf("forget task %d: %w", r.ID, err)
		}
		if gone {
			w.forget(r)
			return nil, nil //nolint:nilnil // no row is what it comes to
		}
	}
	return r, nil
}

// forget keeps which items a finished task had that is deleted now, until the lists of the forges were read again.
func (w *Window) forget(r *Row) {
	if r.Result == 0 {
		return
	}
	for ref, h := range w.working {
		if h.task == r.ID {
			w.forgotten[ref] = h
		}
	}
}

// keepPictures copies the pictures that were named since the last look.
func (w *Window) keepPictures(ctx context.Context) error {
	w.picturing.Lock()
	defer w.picturing.Unlock()
	lines, err := w.Store.Entries(ctx, w.id,
		store.Filter{After: w.pictured, AnyTask: true, Kinds: []string{store.KindStage, store.KindSaid, store.KindNeed, store.KindResult}},
		store.Filter{After: w.pictured, Authors: []string{store.AuthorSupervisor}, Kinds: []string{store.KindText}})
	if err != nil {
		return fmt.Errorf("read the new lines: %w", err)
	}
	if len(lines) == 0 {
		return nil
	}
	current, filed, err := w.Store.Lists(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read the tasks: %w", err)
	}
	projects := map[int64]string{0: ""}
	for _, t := range slices.Concat(current, filed) {
		projects[t.ID] = t.Project
	}
	for _, line := range lines {
		if project, ok := projects[line.Task]; ok {
			w.Images.Keep(line, project)
		}
		w.pictured = line.ID
	}
	return nil
}

// settleReviews forgets what the reviews that ended were about, and brings a snoozed task back once its review ended over
// the hub.
func (w *Window) settleReviews(ctx context.Context, l *look) {
	open, visits := map[string]bool{}, map[string]string{}
	for _, s := range l.sessions {
		for _, r := range s.Reviews {
			open[r.ID] = true
			if r.ShownOver == w.Hub.Session {
				visits[r.ID] = s.ID
			}
		}
	}
	for id := range w.texts {
		if !open[id] {
			delete(w.texts, id)
		}
	}
	for id, session := range w.visits {
		s := l.sessions[session]
		if s == nil || open[id] {
			continue
		}
		for _, r := range w.rows {
			if r.Session == session {
				w.wakeTask(ctx, r.ID, l)
			}
		}
	}
	w.visits = visits
}

// wakeTask ends the snooze of a task the user goes on with, and tells whether there was one. What was sent stands also
// when agterm refuses.
func (w *Window) wakeTask(ctx context.Context, id int64, l *look) bool {
	t, err := w.task(ctx, id)
	if err != nil || w.snoozed(t, l) == 0 {
		return false
	}
	if err := w.Agterm.Unsnooze(ctx, w.id, t.Session); err != nil {
		log.Printf("[WARN] task %d stays snoozed: %v", id, err)
		return false
	}
	return true
}
