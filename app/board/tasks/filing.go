package tasks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
)

const errWentOnNow = store.RefusedError("It went on meanwhile")

// Done is a completed task to file, with the result its row showed.
type Done struct {
	Task   int64 `json:"task"`
	Result int64 `json:"result"`
}

// filing is a completed task with its result, or one whose session closed with 0.
type filing struct{ task, result int64 }

// FilingStore is the part of the record that Filing needs.
type FilingStore interface {
	Archive(ctx context.Context, f store.Filing) (bool, error)
	KeepDone(ctx context.Context, task, result int64) error
	Task(ctx context.Context, window string, id int64) (store.Task, error)
	Listed(ctx context.Context, window string, id int64) (store.Task, error)
	See(ctx context.Context, window string, task, line int64) error
}

// FilingParams is what Filing needs.
type FilingParams struct {
	Window   string // its id
	Store    FilingStore
	Ends     *Ends
	Picks    *Picks
	Board    Board
	Settings func() config.Settings
}

// Filing takes what is over off the list: what the user read and left, what they picked, and what has shown for long that
// it is over.
type Filing struct {
	p     FilingParams
	first time.Time // when it was made
	// what stands below is used with the lock of the board
	leaving map[int64]int64    // the results of the tasks the user read and left
	over    map[filing]float64 // since when each row that leaves by itself has shown that it is over
}

// NewFiling makes a Filing.
func NewFiling(p FilingParams) *Filing {
	return &Filing{p: p, first: time.Now(), leaving: map[int64]int64{}}
}

// Watch keeps since when each row that leaves by itself has shown that it is over.
func (f *Filing) Watch(ctx context.Context, lines map[int64][]store.Entry) {
	now, next := f.awake(), map[filing]float64{}
	for _, r := range f.p.Board.Rows() {
		var at filing
		switch {
		case r.State == rows.Completed && !r.Sending && !r.Quiet && !r.Held && r.Snoozed == 0:
			at = filing{r.ID, r.Result}
			if !slices.ContainsFunc(lines[r.ID], func(e store.Entry) bool { return e.Kind == store.KindDone && e.ID > r.Result }) {
				// the next round tries again
				_ = f.p.Store.KeepDone(ctx, r.ID, r.Result)
			}
		// one the user started here can be started again and goes to no other list, so it waits until it was opened
		case r.Why == rows.WhyClosed && r.Added && !r.Sending && !r.Quiet && len(r.Unsent) == 0:
			at = filing{r.ID, 0}
		default:
			continue
		}
		if !r.Answer {
			next[at] = cmp.Or(f.over[at], now)
		}
	}
	f.over = next
}

// Old files each task whose row has long shown that it is over, read or not.
func (f *Filing) Old(ctx context.Context) (bool, error) {
	some, errs := false, []error(nil)
	for at, since := range f.over {
		if f.awake()-since < float64(f.p.Settings().FileMinutes)*60 {
			continue
		}
		done, err := f.p.Store.Archive(ctx, store.Filing{
			Window: f.p.Window,
			Task:   at.task,
			Result: at.result,
			Unread: true,
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("file task %d: %w", at.task, err))
		}
		some = some || done
	}
	return some, errors.Join(errs...)
}

// canLeave tells whether a task the user read and left can be filed now. One that went on is not looked at again.
func (f *Filing) canLeave(ctx context.Context, id, result int64, l *live.Look) (bool, error) {
	t, err := f.p.Store.Task(ctx, f.p.Window, id)
	gone := errors.Is(err, store.ErrNotFound)
	if err != nil && !gone {
		return false, fmt.Errorf("read task %d: %w", id, err)
	}
	i := slices.IndexFunc(f.p.Board.Rows(), func(r *rows.Row) bool { return r.ID == id })
	if gone || i < 0 || t.Result != result || t.Archived > 0 || result == 0 && f.p.Board.Rows()[i].Why != rows.WhyClosed {
		delete(f.leaving, id)
		return false, nil
	}
	if r := f.p.Board.Rows()[i]; r.State == rows.Needs || r.State == rows.Unknown || r.Held || r.Snoozed > 0 {
		return false, nil
	}
	_, ours := f.p.Ends.Kept(ctx, t, l)
	return !ours, nil
}

// Left files each task the user has read and left. One whose session waits, or could not be read, stays, since a filed
// row shows no dialog, and so does a snoozed one until its time.
func (f *Filing) Left(ctx context.Context, l *live.Look) (bool, error) {
	some, errs := false, make([]error, 0, len(f.leaving))
	for id, result := range f.leaving {
		done, err := f.fileOne(ctx, id, result, l)
		some, errs = some || done, append(errs, err)
	}
	return some, errors.Join(errs...)
}

func (f *Filing) fileOne(ctx context.Context, id, result int64, l *live.Look) (bool, error) {
	if leaves, err := f.canLeave(ctx, id, result, l); err != nil || !leaves {
		return false, err
	}
	if result > 0 {
		// one whose companion closed in this round had no completed row yet, and a filed one gets none
		if err := f.p.Store.KeepDone(ctx, id, result); err != nil {
			return false, fmt.Errorf("complete task %d: %w", id, err)
		}
	}
	done, err := f.p.Store.Archive(ctx, store.Filing{Window: f.p.Window, Task: id, Result: result})
	if err != nil {
		return false, fmt.Errorf("file task %d: %w", id, err)
	}
	if done || result == 0 {
		delete(f.leaving, id)
	}
	return done, nil
}

// Leave files a finished task whose result the user has seen, now or once its session is closed, or with no result one
// whose session closed before it.
func (f *Filing) Leave(ctx context.Context, task, result int64) error {
	f.p.Board.Lock()
	defer f.p.Board.Unlock()
	t, err := f.p.Store.Listed(ctx, f.p.Window, task)
	if err != nil {
		return err
	}
	f.leaving[t.ID] = result
	if err := f.fileNow(ctx); err != nil {
		log.Printf("[DEBUG] task %d leaves the list with a later round: %v", task, err)
	}
	return nil
}

// fileNow files what the user left. A dialog can have opened since the last round, so the rows are made again first.
func (f *Filing) fileNow(ctx context.Context) error {
	if err := f.p.Board.Refresh(ctx); err != nil {
		return err
	}
	some, err := f.Left(ctx, f.p.Board.Look())
	if err != nil || !some {
		return err
	}
	return f.p.Board.Refresh(ctx)
}

// TakeOff files the completed tasks the user picked and drops those whose session is gone, and gives those that stay with
// the reason.
func (f *Filing) TakeOff(ctx context.Context, done []Done, gone []int64) []Refusal {
	f.p.Board.Lock()
	defer f.p.Board.Unlock()
	res, tried := []Refusal{}, []int64{}
	for _, d := range done {
		if err := f.readAndLeave(ctx, d); err != nil {
			res = append(res, Refusal{Task: d.Task, Error: err.Error()})
			continue
		}
		tried = append(tried, d.Task)
	}
	for _, id := range gone {
		if err := f.p.Picks.dropLost(ctx, id); err != nil {
			res = append(res, Refusal{Task: id, Error: err.Error()})
		}
	}
	// it closes the sessions that are ready for it, which would hold their results back
	f.p.Board.Again(ctx)
	var failed error
	if slices.ContainsFunc(tried, func(id int64) bool { _, held := f.leaving[id]; return held }) {
		failed = f.fileNow(ctx)
	}
	for _, id := range tried {
		_, held := f.leaving[id]
		// one that cannot be filed now is not filed behind the user's back later
		delete(f.leaving, id)
		t, err := f.p.Store.Task(ctx, f.p.Window, id)
		if err != nil || t.Archived > 0 {
			continue
		}
		why := errWentOnNow.Error()
		switch {
		case held && failed != nil:
			why = "It could not be filed now. Try it again"
		case held:
			why = "It stays, since its session still has something open"
		}
		res = append(res, Refusal{Task: id, Error: why})
	}
	return res
}

func (f *Filing) readAndLeave(ctx context.Context, d Done) error {
	t, err := f.p.Store.Listed(ctx, f.p.Window, d.Task)
	if err != nil {
		return err
	}
	if d.Result == 0 || t.Result != d.Result {
		return errWentOnNow
	}
	if err := f.p.Store.See(ctx, f.p.Window, t.ID, d.Result); err != nil {
		return fmt.Errorf("keep that task %d was read: %w", t.ID, err)
	}
	f.leaving[t.ID] = d.Result
	return nil
}

// awake is the time since the start without what the Mac slept, never 0. Nobody sees a page meanwhile. Only a time right
// from time.Now has the clock that stops then.
func (f *Filing) awake() float64 { return 1 + time.Since(f.first).Seconds() }
