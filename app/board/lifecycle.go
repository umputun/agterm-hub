package board

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/hooks"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// what a session that takes over from one that is gone is told, and how much of its last word
const (
	startedBefore = "An earlier session worked on this and is gone. See what it left in the files before you start."
	replyMax      = 600
	unsure        = "The hub restarted while a session was opening for this. Look for that session before you start it again"
)

const (
	errHasSession   = store.RefusedError("That task has a session")
	errNotFromHere  = store.RefusedError("It was not started from this page")
	errAnswerOnWay  = store.RefusedError("Your answer is still on its way to it")
	errSessionMoved = store.RefusedError("Its session changed meanwhile, so nothing was done")
	errReviewHere   = store.RefusedError("Its review is still open here. Press Open review, then answer or close it first")
	errWentOnNow    = store.RefusedError("It went on meanwhile")
	errNoFlag       = store.RefusedError("Only a task whose session is open and works on it can be flagged")
	errNoSnooze     = store.RefusedError("Only a task whose session works on it can be snoozed")
)

// ways to end a task at work
const (
	pickPause      = "pause"
	pickStop       = "stop"
	pickStopRemove = "stop-remove"
	pickRemove     = "remove"
)

// lengths of a snooze
var lengths = map[string]time.Duration{"1h": time.Hour, "4h": 4 * time.Hour, "8h": 8 * time.Hour,
	"1d": 24 * time.Hour, "2d": 48 * time.Hour, "1w": 7 * 24 * time.Hour}

// ErrValue is a request that no page makes.
var ErrValue = errors.New("no such value")

// openAssigned opens a session for each task that has none, one after another. Many that open side by side keep agterm so
// busy that some are given up as not there in time. One that hangs holds up no other. One begun by a server that died is
// left to the user.
func (w *Window) openAssigned(ctx context.Context) error {
	w.small.Lock()
	free := true
	for _, began := range w.opening {
		free = free && w.now() > began+startSeconds
	}
	w.small.Unlock()
	tasks, err := w.Store.Tasks(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read the tasks: %w", err)
	}
	for _, t := range tasks {
		if !w.toOpen(t) {
			continue
		}
		if t.Stage == store.StageOpening {
			// it can have been opened since the list was read
			if t, err = w.task(ctx, t.ID); err != nil {
				return err
			}
			if t.Session == "" && t.Stage == store.StageOpening && !w.isOpening(t.ID) {
				if err := w.stored(w.Store.Unopened(ctx, t.ID, unsure)); err != nil {
					return err
				}
			}
			continue
		}
		if !free {
			continue
		}
		free = false
		opening := store.StageOpening
		if err := w.Store.ChangeTask(ctx, t.ID, store.Change{Stage: &opening}); err != nil {
			return fmt.Errorf("open a session for task %d: %w", t.ID, err)
		}
		w.small.Lock()
		w.opening[t.ID] = w.now()
		w.small.Unlock()
		w.job(func() { w.openTask(context.WithoutCancel(ctx), t) })
	}
	return nil
}

// resumed checks for a manually opened thread even when that Codex has no hook.
func (w *Window) resumed(s *agterm.Session, how store.Reopen) bool {
	if (w.executor(s) || how.Codex && len(s.Program(left)) == 0) && stem(w.Hooks.Log(s.PaneID(left))) == how.Conversation {
		return true
	}
	if !how.Codex || how.Conversation == "" {
		return false
	}
	for _, slot := range []string{left, right} {
		pane := s.PaneID(slot)
		// only a process with the hook can supersede its resume arguments via /new.
		if thread := stem(w.Hooks.Log(pane)); hooks.HasCodexHook(s.Program(slot)) && thread != "" && w.Hooks.CodexSeen(pane, thread) {
			if thread == how.Conversation {
				return true
			}
			continue
		}
		args := config.Unwrap(s.Program(slot))
		name := config.Foreground(args)
		if name == "" || name != "codex" && name != command(how.Launcher) && name != command(w.Settings().Codex) {
			continue
		}
		if i := slices.Index(args, "resume"); i >= 0 && slices.Contains(args[i+1:], how.Conversation) {
			return true
		}
	}
	return false
}

// checkReopen looks beyond this window only for a Codex resume. Two writers would share one log.
func (w *Window) checkReopen(ctx context.Context, how store.Reopen) error {
	ids := []string{w.id}
	if how.Codex {
		windows, err := w.Agterm.Windows(ctx)
		if err != nil {
			return fmt.Errorf("look for the thread in other windows: %w", err)
		}
		for _, win := range windows {
			if win.Open && win.ID != w.id {
				ids = append(ids, win.ID)
			}
		}
	}
	for _, id := range ids {
		tree, err := w.Agterm.Tree(ctx, id)
		if err != nil {
			return fmt.Errorf("look for the conversation: %w", err)
		}
		for _, s := range tree.Sessions() {
			if w.resumed(&s, how) {
				return store.RefusedError(fmt.Sprintf("its conversation is still open in the session %s, close that one first", s.Name))
			}
		}
	}
	return nil
}

// openTask starts a session for the task under that of its project. Its first message waits until that Claude listens.
func (w *Window) openTask(ctx context.Context, t store.Task) {
	defer w.Wake()
	defer func() {
		w.small.Lock()
		defer w.small.Unlock()
		delete(w.opening, t.ID)
	}()
	err := w.openIt(ctx, t)
	if err == nil {
		return
	}
	log.Printf("[WARN] no session was opened for task %d: %v", t.ID, err)
	if err = w.stored(w.Store.Unopened(ctx, t.ID, "No session was opened: "+err.Error())); err != nil {
		log.Printf("[ERROR] task %d stays without a session: %v", t.ID, err)
	}
}

func (w *Window) openIt(ctx context.Context, t store.Task) error {
	lines, err := w.Store.Lines(ctx, w.id, t.ID)
	if err != nil {
		return fmt.Errorf("read its lines: %w", err)
	}
	o := sessions.Opening{Place: w.place(), Hub: w.Hub.Session, Project: t.Project, Title: t.Title}
	if how, again := store.ReopenOf(lines); again {
		if err = w.checkReopen(ctx, how); err != nil {
			return err
		}
		o.How = &how
	}
	made, err := w.Sessions.Open(ctx, o)
	if err != nil {
		return err //nolint:wrapcheck // words for the user
	}
	w.busy.Lock()
	defer w.busy.Unlock()
	delete(w.began, t.ID)
	if err := w.Store.BindSession(ctx, t.ID, store.Opened{Session: made.Session, Pane: made.PaneID, Parent: made.Parent, Codex: made.Codex}); err != nil {
		if closing := w.Agterm.CloseSession(ctx, w.id, made.Session); closing != nil {
			log.Printf("[WARN] the session of task %d stays open: %v", t.ID, closing)
		}
		return fmt.Errorf("keep its session: %w", err)
	}
	return nil
}

// lost is a task that can be started again or taken off the list, with the line of the text its session never got, 0 for
// none.
func (w *Window) lost(ctx context.Context, id int64) (t store.Task, line int64, err error) {
	t, l, err := w.taskNow(ctx, id)
	if err != nil {
		return t, 0, err
	}
	if t.Archived > 0 {
		return t, 0, errNotListed
	}
	r, err := w.rowNow(ctx, t, l, false)
	if err != nil {
		return t, 0, err
	}
	if w.isOpening(t.ID) || !r.Again {
		return t, 0, errHasSession
	}
	lines, err := w.Store.Lines(ctx, w.id, t.ID)
	if err != nil {
		return t, 0, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	if start := store.Handed(lines); start.State == store.StateFailed {
		line = start.ID
	}
	return t, line, nil
}

// StartAgain opens a new session for a task that has none any more, for a paused one with the conversation it had.
func (w *Window) StartAgain(ctx context.Context, task int64) error {
	return w.write(ctx, func() error {
		t, line, err := w.lost(ctx, task)
		switch {
		case err != nil:
			return err
		case t.Stage == store.StagePaused:
			return w.Store.Resume(ctx, t.ID, w.Words.Resumed())
		case t.Source != "":
			return errNotFromHere
		}
		lines, err := w.Store.Lines(ctx, w.id, t.ID)
		if err != nil {
			return fmt.Errorf("read the lines of task %d: %w", t.ID, err)
		}
		before := ""
		if t.HadLast(lines) != "" {
			before = startedBefore
			if t.Reply != "" {
				before += " Its last word: " + lastRunes(t.Reply, replyMax)
			}
		}
		return w.Store.Restart(ctx, store.Again{Task: t.ID, Lost: line, Brief: w.Words.Continues(), Words: func(later []string, brief string) string {
			parts := []string{before}
			if len(later) > 0 {
				parts = append(parts, words.Later+"\n"+words.Quoted(strings.Join(later, "\n")))
			}
			return strings.TrimSpace(strings.Join(append(parts, brief), "\n\n"))
		}})
	})
}

// GoOn has paused tasks go on, and gives those that do not with the reason.
func (w *Window) GoOn(ctx context.Context, tasks []int64) []Refusal {
	return w.each(ctx, tasks, func(id int64) error {
		t, err := w.task(ctx, id)
		if err != nil {
			return err
		}
		return w.Store.Resume(ctx, t.ID, w.Words.Resumed())
	})
}

// each does one thing to every task the user picked, and gives those it failed for with the reason.
func (w *Window) each(ctx context.Context, tasks []int64, act func(id int64) error) []Refusal {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.again(ctx)
	res := []Refusal{}
	for _, id := range tasks {
		if err := act(id); err != nil {
			res = append(res, Refusal{Task: id, Error: err.Error()})
		}
	}
	return res
}

// Drop takes a task whose session is gone off the list.
func (w *Window) Drop(ctx context.Context, task int64) error {
	return w.write(ctx, func() error { return w.dropLost(ctx, task) })
}

func (w *Window) dropLost(ctx context.Context, task int64) error {
	t, line, err := w.lost(ctx, task)
	if err != nil {
		return err
	}
	if err = w.Store.DropTask(ctx, w.id, t.ID, line); err != nil {
		return fmt.Errorf("drop task %d: %w", t.ID, err)
	}
	return nil
}

// ShowTask puts the task of a flow on the page before it needs the user.
func (w *Window) ShowTask(ctx context.Context, task int64) error {
	return w.write(ctx, func() error {
		t, err := w.task(ctx, task)
		if err != nil {
			return err
		}
		no := false
		return w.Store.ChangeTask(ctx, t.ID, store.Change{Quiet: &no})
	})
}

// StopOne ends a task at work as the user picked it, while its session is still the one the dialog showed.
func (w *Window) StopOne(ctx context.Context, task Stop, pick string) error {
	return w.write(ctx, func() error { return w.end(ctx, task, pick) })
}

// Stop ends the tasks the user picked and gives those that go on with the reason.
func (w *Window) Stop(ctx context.Context, tasks []Stop, pick string) []Refusal {
	of, all := map[int64]Stop{}, make([]int64, len(tasks))
	for i, t := range tasks {
		of[t.Task], all[i] = t, t.Task
	}
	return w.each(ctx, all, func(id int64) error { return w.end(ctx, of[id], pick) })
}

func (w *Window) end(ctx context.Context, seen Stop, pick string) error {
	if !slices.Contains([]string{pickPause, pickStop, pickStopRemove, pickRemove}, pick) {
		return fmt.Errorf("%w: %s", ErrValue, pick)
	}
	t, l, err := w.taskNow(ctx, seen.Task)
	if err != nil {
		return err
	}
	if w.isAnswered(t.ID) {
		return errAnswerOnWay
	}
	briefed, err := w.briefed(ctx)
	if err != nil {
		return err
	}
	remove := pick == pickRemove || pick == pickStopRemove
	// one saved from here on would have the task refuse its end once its session is closed
	defer w.holdDrafts()()
	if err = w.Store.CanEnd(ctx, t, remove); err != nil {
		return w.replied(err)
	}
	stops, s := w.stops(t, l, briefed), l.sessions[t.Session]
	if stops == "" || pick != pickRemove && stops != stopsClose || t.Session != seen.Session || t.Conversation != seen.Conversation || s.Parent != seen.Parent {
		return errSessionMoved
	}
	if slices.ContainsFunc(s.Reviews, func(r agterm.OpenReview) bool { return r.ShownOver == w.Hub.Session }) {
		return errReviewHere
	}
	var how store.Reopen
	if pick == pickPause {
		if how, err = w.Sessions.Reopen(*s, w.Hooks.Log(t.Pane), t); err != nil {
			return err //nolint:wrapcheck // words for the user
		}
	}
	// a page that goes away does not leave a task without its session
	ctx = context.WithoutCancel(ctx)
	if pick != pickRemove {
		if err := w.closeNow(ctx, t.Session); err != nil {
			return err
		}
	}
	if pick == pickPause {
		return w.replied(w.Store.Pause(ctx, t, how))
	}
	return w.replied(w.Store.Halt(ctx, t, remove))
}

// holdDrafts keeps every unsent text from being saved until its result is called.
func (w *Window) holdDrafts() (release func()) {
	w.saving <- struct{}{}
	return func() { <-w.saving }
}

// closeNow closes a session without undo, with which its shell would run on and could still push while the row says that
// it was stopped.
func (w *Window) closeNow(ctx context.Context, session string) error {
	err := w.Agterm.CloseChecked(ctx, w.id, session)
	if err == nil {
		return nil
	}
	// a call that timed out can have closed it all the same
	if l, look := w.read(ctx); look == nil && l.sessions[session] == nil {
		return nil
	}
	return store.RefusedError("Its session was not closed: " + strings.TrimSpace(err.Error()))
}

// Leave files a finished task whose result the user has seen, now or once its session is closed, or with no result one
// whose session closed before it.
func (w *Window) Leave(ctx context.Context, task, result int64) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	t, err := w.task(ctx, task)
	if err != nil {
		return err
	}
	w.leaving[t.ID] = result
	if err := w.fileNow(ctx); err != nil {
		log.Printf("[DEBUG] task %d leaves the list with a later round: %v", task, err)
	}
	return nil
}

// fileNow files what the user left. A dialog can have opened since the last round, so the rows are made again first.
func (w *Window) fileNow(ctx context.Context) error {
	if err := w.refresh(ctx); err != nil {
		return err
	}
	some, err := w.fileLeft(ctx, w.last.Load().look)
	if err != nil || !some {
		return err
	}
	return w.refresh(ctx)
}

// TakeOff files the completed tasks the user picked and drops those whose session is gone, and gives those that stay with
// the reason.
func (w *Window) TakeOff(ctx context.Context, done []Done, gone []int64) []Refusal {
	w.busy.Lock()
	defer w.busy.Unlock()
	res, tried := []Refusal{}, []int64{}
	for _, d := range done {
		if err := w.readAndLeave(ctx, d); err != nil {
			res = append(res, Refusal{Task: d.Task, Error: err.Error()})
			continue
		}
		tried = append(tried, d.Task)
	}
	for _, id := range gone {
		if err := w.dropLost(ctx, id); err != nil {
			res = append(res, Refusal{Task: id, Error: err.Error()})
		}
	}
	// it closes the sessions that are ready for it, which would hold their results back
	w.again(ctx)
	var failed error
	if slices.ContainsFunc(tried, func(id int64) bool { _, held := w.leaving[id]; return held }) {
		failed = w.fileNow(ctx)
	}
	for _, id := range tried {
		_, held := w.leaving[id]
		// one that cannot be filed now is not filed behind the user's back later
		delete(w.leaving, id)
		t, err := w.Store.Task(ctx, w.id, id)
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

func (w *Window) readAndLeave(ctx context.Context, d Done) error {
	t, err := w.task(ctx, d.Task)
	if err != nil {
		return err
	}
	if d.Result == 0 || t.Result != d.Result {
		return errWentOnNow
	}
	if err := w.Store.See(ctx, w.id, t.ID, d.Result); err != nil {
		return fmt.Errorf("keep that task %d was read: %w", t.ID, err)
	}
	w.leaving[t.ID] = d.Result
	return nil
}

// Snooze hides tasks at work for one of the times, "" brings them back, and gives the refused ones with the reason.
func (w *Window) Snooze(ctx context.Context, tasks []int64, length string) []Refusal {
	var l *look
	return w.each(ctx, tasks, func(id int64) error {
		t, err := w.task(ctx, id)
		if err != nil {
			return err
		}
		if l == nil {
			if l, err = w.read(ctx); err != nil {
				return err
			}
		}
		if length == "" {
			if w.snoozed(t, l) == 0 {
				return nil
			}
			return w.Agterm.Unsnooze(ctx, w.id, t.Session)
		}
		long, ok := lengths[length]
		if !ok {
			return fmt.Errorf("%w: %s", ErrValue, length)
		}
		briefed, err := w.briefed(ctx)
		if err != nil {
			return err
		}
		if w.stops(t, l, briefed) == "" {
			return errNoSnooze
		}
		return w.Agterm.Snooze(ctx, w.id, t.Session, w.Now().Add(long))
	})
}

// Flag marks the session of a task in agterm, or takes the mark off. agterm alone keeps it, so it ends with the session.
func (w *Window) Flag(ctx context.Context, task int64, on bool) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.again(ctx)
	t, l, err := w.taskNow(ctx, task)
	if err != nil {
		return err
	}
	// the session can work on another task by now, whose flag this would be
	offered := slices.ContainsFunc(w.rows, func(r *Row) bool { return r.ID == t.ID && r.Flagged != nil })
	if !offered || w.left(t, l) {
		return errNoFlag
	}
	if err := w.Agterm.FlagSession(ctx, w.id, t.Session, on); err != nil {
		return store.RefusedError("Its flag was not changed: " + strings.TrimSpace(err.Error()))
	}
	return nil
}

// Answered brings a task back once the user answered what its session showed.
func (w *Window) Answered(ctx context.Context, task int64) {
	w.busy.Lock()
	defer w.busy.Unlock()
	if w.wakeTask(ctx, task, w.last.Load().look) {
		w.again(ctx)
	}
}
