package board

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/umputun/agterm-hub/app/board/history"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
)

// errNoHub ends a window: the hub's own session is not in agterm any more.
var errNoHub = errors.New("the session of the hub is gone")

// refresh makes the rows anew from a fresh tree, and publishes them. It is called with busy held.
func (w *Window) refresh(ctx context.Context) error {
	// before the tree: a session added between the two reads would look gone, and a quiet task is then forgotten
	tasks, filed, err := w.Store.Lists(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read the tasks: %w", err)
	}
	l, err := w.live.Read(ctx)
	if err != nil {
		return err
	}
	if l.Sessions[w.Hub.Session] == nil {
		return errNoHub
	}
	// the user can have cleared it in agterm, which forgets it over a restart too
	w.lit.shown = l.Light
	homes, projects, found := w.settleProjects(ctx, l)

	now := w.now()
	sorted := w.sorted(tasks, filed, now)
	lines, err := w.Store.LinesOf(ctx, w.id, store.Filter{Tasks: store.IDs(slices.Concat(tasks, sorted.done, sorted.ran))})
	if err != nil {
		return err
	}
	told, err := w.Store.WithFacts(ctx)
	if err != nil {
		return fmt.Errorf("read what has facts: %w", err)
	}
	w.maker.Know(homes, told)
	if err = w.makeRows(ctx, tasks, filed, lines, l); err != nil {
		return err
	}
	w.watchFiling(ctx, lines)
	w.working = w.maker.Holders(ctx, slices.Concat(tasks, sorted.done), lines, now)

	shown := slices.DeleteFunc(slices.Clone(tasks), func(t store.Task) bool { return t.Quiet })
	next := &snapshot{look: l, rows: w.rows, done: w.maker.FiledRows(ctx, sorted.done, lines, l, false), older: sorted.older,
		events: history.NewestEvents(slices.Concat(shown, sorted.done), lines, now), working: w.working, light: w.lit.lit, projects: projects, repos: w.repos(ctx, projects), found: found,
		name: w.last.Load().name, oldRules: w.Center.OldRules(), style: styleIn(w.AgtermSettings), ready: true}
	if len(shown) > 0 {
		w.days.Skip()
	} else {
		ended := history.Ended{All: sorted.finished, Ran: sorted.ran, Lines: lines}
		if next.day, err = w.days.Of(ctx, ended, sorted.done, l, w.last.Load().day != nil); err != nil {
			return err
		}
	}
	w.last.Store(next)
	return nil
}

// lists are the completed tasks by where the page shows them.
type lists struct {
	finished []store.Task // all
	done     []store.Task // filed lately, the newest result first
	older    []store.Task // filed before those
	ran      []store.Task // of the page about the day, none while there is a task
}

// sorted leaves out a task that was taken off unfinished or that moved, which is filed too and is no finished work. It goes
// by the time of filing: one filed late with an old result would else go from Tasks out of sight.
func (w *Window) sorted(tasks, filed []store.Task, now float64) lists {
	var res lists
	since := now - float64(w.Settings().CompletedHours)*3600
	for _, t := range filed {
		if t.Result == 0 || t.Stage == store.StageMoved {
			continue
		}
		res.finished = append(res.finished, t)
		if t.Archived >= since {
			res.done = append(res.done, t)
		} else {
			res.older = append(res.older, t)
		}
	}
	slices.SortStableFunc(res.done, func(a, b store.Task) int { return cmp.Compare(b.Result, a.Result) })
	if !slices.ContainsFunc(tasks, func(t store.Task) bool { return !t.Quiet }) {
		// the day can be one whose tasks were filed long ago
		res.ran = history.LastDay(res.finished)
	}
	return res
}

// settleProjects finds the home of each project and the projects with a session, and has the forges of the window
// found, which is also how many projects work can start in.
func (w *Window) settleProjects(ctx context.Context, l *live.Look) (homes map[string]rows.Home, projects []string, found int) {
	homes = map[string]rows.Home{}
	open := map[string]bool{}
	var folders []string
	for _, s := range w.live.TopLevel(l) {
		// flows open the sessions of every project in such a workspace, which says nothing about the window
		if slices.Contains(w.Settings().SkipWorkspaces, s.Workspace) {
			if at := sessions.Checkout(cmp.Or(s.Cwd, "/")); at != "" {
				open[at] = true
			}
			continue
		}
		folder := cmp.Or(s.Cwd, "/")
		folders = append(folders, folder)
		project := projectOf(folder)
		open[project] = true
		folderName, at := filepath.Base(project), rows.Home{Workspace: s.Workspace, Name: s.Name}
		if s.Workspace == w.Settings().NewProjects {
			at.Name = ""
		}
		// the folder of a session follows its cd, so one from elsewhere must not rename a project that has its own
		if had, ok := homes[project]; !ok || at.Name == folderName && had.Name != folderName {
			homes[project] = at
		}
	}
	projects = slices.Sorted(maps.Keys(open))
	all := w.Sessions.Projects(projects)
	w.Forges.Settle(ctx, w.id, forge.View{Sessions: folders, Projects: all})
	return homes, projects, len(all)
}

// repos are the addresses of the projects and of the repos in the settings. The page leaves the owner out of their names,
// which it shows with any other repo.
func (w *Window) repos(ctx context.Context, projects []string) []string {
	var res []string
	for _, project := range projects {
		if at := w.Forges.Address(ctx, project); at != "" {
			res = append(res, at)
		}
	}
	for _, repo := range w.Settings().GithubRepos {
		res = append(res, "github.com/"+repo)
	}
	slices.Sort(res)
	return slices.Compact(res)
}

// makeRows makes a row for each task that is not filed. One that cannot be made has the error in its place, and no other
// one is held up by it.
func (w *Window) makeRows(ctx context.Context, tasks, filed []store.Task, lines map[int64][]store.Entry, l *live.Look) error {
	briefed, err := w.maker.Briefed(ctx)
	if err != nil {
		return err
	}
	w.pilot.clocks.Tick(w.now())
	// a session can go on with a task the user removed
	w.atWork = map[conversation]bool{}
	for _, t := range slices.Concat(tasks, filed) {
		if t.Result == 0 && (t.Archived == 0 || t.Stage == store.StageHalted) {
			w.atWork[conversation{t.Session, t.Conversation}] = true
		}
	}
	latest := map[conversation]store.Task{}
	for _, t := range tasks {
		at := conversation{t.Session, t.Conversation}
		if old := latest[at]; t.Result > old.Result || t.Result > 0 && t.Result == old.Result && t.ID > old.ID {
			latest[at] = t
		}
	}
	made := make([]*rows.Row, 0, len(tasks))
	for _, t := range tasks {
		own := conversation{t.Session, t.Conversation}
		// what a session shows belongs to the task it works on, or else to the one it finished last
		passed := t.Result > 0 && (w.atWork[own] || latest[own].ID != t.ID)
		r, err := w.fullRow(ctx, t, l, lines[t.ID], passed, briefed)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r = w.maker.RowOf(ctx, t, lines[t.ID], false)
			r.State, r.Line = rows.Unknown, err.Error()
		}
		made = append(made, r)
	}
	w.rows = made
	return nil
}

// fullRow is the row of a task with all that depends on its session, and what the record has to follow of it.
func (w *Window) fullRow(ctx context.Context, t store.Task, l *live.Look, lines []store.Entry, passed bool, briefed map[int64]bool) (*rows.Row, error) {
	var r *rows.Row
	var err error
	if passed {
		r = w.maker.RowOf(ctx, t, lines, false)
		r.Closed = w.live.Closed(t, l)
	} else if r, err = w.maker.Row(ctx, t, l, lines, false); err != nil {
		return nil, err
	}
	if r.State == rows.Completed {
		if why, ours := w.kept(ctx, t, l); ours {
			r.State, r.Kept = store.StageFinalizing, cmp.Or(why, w.leftOpen[t.ID])
		}
	}
	r.Stops = w.maker.Stops(t, l, briefed)
	if !passed {
		r.Snoozed = w.maker.Snoozed(t, l)
		r.Flagged = w.maker.Flagged(t, l)
	}
	if s := l.Sessions[t.Session]; s != nil {
		r.Parent = s.Parent
	}
	if err = w.follow(ctx, t, r); err != nil {
		return nil, err
	}
	for _, said := range []*rows.Said{r.Now, r.Turn.Unanswered} {
		if said == nil {
			continue
		}
		if err = w.Store.KeepSaid(ctx, t, said.Text, said.At); err != nil {
			return nil, fmt.Errorf("keep what the session of task %d said: %w", t.ID, err)
		}
	}
	r.Clock, err = w.pilot.clock(ctx, t, r, l, lines)
	return r, err
}

// follow keeps the clocks of a task in step with its row, one write for each change.
func (w *Window) follow(ctx context.Context, t store.Task, r *rows.Row) error {
	fail := func(err error) error { return fmt.Errorf("keep the clocks of task %d: %w", t.ID, err) }
	// the bar moves only while the session works on the task
	held := !store.IsStage(r.State) && r.State != rows.Working
	if pace, ok := t.Bar(); ok && held == (pace.Since > 0) {
		now, err := w.Store.Hold(ctx, t.ID, held)
		if err != nil {
			return fail(err)
		}
		r.Pace = store.Object(now)
	}
	if t.Flew < 1 && t.Conversation != "" && t.Result == 0 && r.State != store.StageStopped && r.State != store.StagePaused && r.State != rows.Assigning {
		on, err := w.pilot.on(ctx, t.ID)
		if err != nil {
			return fail(err)
		}
		if yes := 1; on {
			if err := w.Store.ChangeTask(ctx, t.ID, store.Change{Flew: &yes}); err != nil {
				return fail(err)
			}
		}
	}
	if rests := r.Rests(); rests != (t.IdleSince > 0) {
		var err error
		if r.Idle, r.IdleSince, err = w.Store.Rest(ctx, t.ID, rests); err != nil {
			return fail(err)
		}
	}
	return nil
}

// watchFiling keeps since when each row that leaves by itself has shown that it is over.
func (w *Window) watchFiling(ctx context.Context, lines map[int64][]store.Entry) {
	now, next := w.awake(), map[filing]float64{}
	for _, r := range w.rows {
		var at filing
		switch {
		case r.State == rows.Completed && !r.Sending && !r.Quiet && !r.Held && r.Snoozed == 0:
			at = filing{r.ID, r.Result}
			if !slices.ContainsFunc(lines[r.ID], func(e store.Entry) bool { return e.Kind == store.KindDone && e.ID > r.Result }) {
				// the next round tries again
				_ = w.Store.KeepDone(ctx, r.ID, r.Result)
			}
		// one the user started here can be started again and goes to no other list, so it waits until it was opened
		case r.Why == rows.WhyClosed && r.Added && !r.Sending && !r.Quiet && len(r.Unsent) == 0:
			at = filing{r.ID, 0}
		default:
			continue
		}
		if !r.Answer {
			next[at] = cmp.Or(w.filing[at], now)
		}
	}
	w.filing = next
}

// fileOld files each task whose row has long shown that it is over, read or not.
func (w *Window) fileOld(ctx context.Context) (bool, error) {
	some, errs := false, []error(nil)
	for at, since := range w.filing {
		if w.awake()-since < float64(w.Settings().FileMinutes)*60 {
			continue
		}
		done, err := w.Store.Archive(ctx, store.Filing{Window: w.id, Task: at.task, Result: at.result, Unread: true})
		if err != nil {
			errs = append(errs, fmt.Errorf("file task %d: %w", at.task, err))
		}
		some = some || done
	}
	return some, errors.Join(errs...)
}

// canLeave tells whether a task the user read and left can be filed now. One that went on is not looked at again.
func (w *Window) canLeave(ctx context.Context, id, result int64, l *live.Look) (bool, error) {
	t, err := w.Store.Task(ctx, w.id, id)
	gone := errors.Is(err, store.ErrNotFound)
	if err != nil && !gone {
		return false, fmt.Errorf("read task %d: %w", id, err)
	}
	i := slices.IndexFunc(w.rows, func(r *rows.Row) bool { return r.ID == id })
	if gone || i < 0 || t.Result != result || t.Archived > 0 || result == 0 && w.rows[i].Why != rows.WhyClosed {
		delete(w.leaving, id)
		return false, nil
	}
	if r := w.rows[i]; r.State == rows.Needs || r.State == rows.Unknown || r.Held || r.Snoozed > 0 {
		return false, nil
	}
	_, ours := w.kept(ctx, t, l)
	return !ours, nil
}

// fileLeft files each task the user has read and left. One whose session waits, or could not be read, stays, since a filed
// row shows no dialog, and so does a snoozed one until its time.
func (w *Window) fileLeft(ctx context.Context, l *live.Look) (bool, error) {
	some, errs := false, make([]error, 0, len(w.leaving))
	for id, result := range w.leaving {
		done, err := w.fileOne(ctx, id, result, l)
		some, errs = some || done, append(errs, err)
	}
	return some, errors.Join(errs...)
}

func (w *Window) fileOne(ctx context.Context, id, result int64, l *live.Look) (bool, error) {
	if leaves, err := w.canLeave(ctx, id, result, l); err != nil || !leaves {
		return false, err
	}
	if result > 0 {
		// one whose companion closed in this round had no completed row yet, and a filed one gets none
		if err := w.Store.KeepDone(ctx, id, result); err != nil {
			return false, fmt.Errorf("complete task %d: %w", id, err)
		}
	}
	done, err := w.Store.Archive(ctx, store.Filing{Window: w.id, Task: id, Result: result})
	if err != nil {
		return false, fmt.Errorf("file task %d: %w", id, err)
	}
	if done || result == 0 {
		delete(w.leaving, id)
	}
	return done, nil
}
