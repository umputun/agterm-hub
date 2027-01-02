package tasks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// ReplyMax is how much of the last word of a session others read.
const ReplyMax = 600

// startedBefore is what a session that takes over from one that is gone is told.
const startedBefore = "An earlier session worked on this and is gone. See what it left in the files before you start."

const (
	errHasSession   = store.RefusedError("That task has a session")
	errNotFromHere  = store.RefusedError("It was not started from this page")
	errAnswerOnWay  = store.RefusedError("Your answer is still on its way to it")
	errSessionMoved = store.RefusedError("Its session changed meanwhile, so nothing was done")
	errReviewHere   = store.RefusedError("Its review is still open here. Press Open review, then answer or close it first")
	errNoFlag       = store.RefusedError("Only a task whose session is open and works on it can be flagged")
	errNoSnooze     = store.RefusedError("Only a task whose session works on it can be snoozed")
)

// ways to end a task at work
const (
	PickPause      = "pause"
	PickStop       = "stop"
	PickStopRemove = "stop-remove"
	PickRemove     = "remove"
)

// lengths of a snooze
var lengths = map[string]time.Duration{"1h": time.Hour, "4h": 4 * time.Hour, "8h": 8 * time.Hour,
	"1d": 24 * time.Hour, "2d": 48 * time.Hour, "1w": 7 * 24 * time.Hour}

// ErrValue is a request that no page makes.
var ErrValue = errors.New("no such value")

// Stop is a task to end, as its row was when the user chose to.
type Stop struct {
	Task         int64  `json:"task"`
	Session      string `json:"session"`
	Conversation string `json:"conversation"`
	Parent       string `json:"parent"`
}

// Refusal is why one of several tasks or items was left out.
type Refusal struct {
	Task  int64    `json:"task,omitempty"`
	Item  inbox.ID `json:"item,omitempty"`
	Error string   `json:"error"`
}

// PicksStore is the part of the record that Picks needs.
type PicksStore interface {
	CanEnd(ctx context.Context, seen store.Task, remove bool) error
	Halt(ctx context.Context, seen store.Task, remove bool) error
	Pause(ctx context.Context, seen store.Task, how store.Reopen) error
	Resume(ctx context.Context, task int64, text string) error
	Restart(ctx context.Context, a store.Again) error
	DropTask(ctx context.Context, window string, task, lost int64) error
	Lines(ctx context.Context, window string, task int64) ([]store.Entry, error)
	Listed(ctx context.Context, window string, id int64) (store.Task, error)
	ChangeTask(ctx context.Context, id int64, ch store.Change) error
}

// PicksAgterm closes, hides and marks the sessions of tasks.
type PicksAgterm interface {
	CloseChecked(ctx context.Context, window, session string, companions ...string) error
	Snooze(ctx context.Context, window, session string, until time.Time) error
	Unsnooze(ctx context.Context, window, session string) error
	FlagSession(ctx context.Context, window, session string, on bool) error
}

// PicksSessions knows how a conversation is opened again.
type PicksSessions interface {
	// Reopen is how the conversation of a task can be opened again after a pause.
	Reopen(node agterm.Session, task store.Task) (store.Reopen, error)
}

// PicksParams is what Picks needs.
type PicksParams struct {
	Hub      store.Hub
	Store    PicksStore
	Live     *live.Reader
	Rows     *rows.Maker
	Delivery *mail.Delivery
	Unsent   *mail.Unsent
	Starts   *Starts
	Agterm   PicksAgterm
	Sessions PicksSessions
	Board    Board
	// Answering tells whether an answer of the user is being typed into the task's session right now
	Answering func(task int64) bool
	// Words are the texts as the agent of this name reads them
	Words func(agent string) *words.Words
	Now   func() time.Time
}

// Picks does to tasks what the user picked: start again, go on, pause, stop, remove, snooze and flag.
type Picks struct{ p PicksParams }

// NewPicks makes Picks.
func NewPicks(p PicksParams) *Picks { return &Picks{p: p} }

// StartAgain opens a new session for a task that has none any more, for a paused one with the conversation it had.
func (p *Picks) StartAgain(ctx context.Context, task int64) error {
	return p.p.Board.Write(ctx, func() error {
		t, line, err := p.lost(ctx, task)
		switch {
		case err != nil:
			return err
		case t.Stage == store.StagePaused:
			return p.p.Store.Resume(ctx, t.ID, p.p.Words(t.Agent).Resumed())
		case t.Source != "":
			return errNotFromHere
		}
		lines, err := p.p.Store.Lines(ctx, p.p.Hub.Window, t.ID)
		if err != nil {
			return fmt.Errorf("read the lines of task %d: %w", t.ID, err)
		}
		before := ""
		if t.HadLast(lines) != "" {
			before = startedBefore
			if t.Reply != "" {
				before += " Its last word: " + words.LastRunes(t.Reply, ReplyMax)
			}
		}
		again := store.Again{
			Task:  t.ID,
			Lost:  line,
			Brief: p.p.Words(t.Agent).Continues(),
			Words: func(l store.Later, brief string) string {
				parts := []string{before}
				if len(l.User) > 0 {
					parts = append(parts, words.Later+"\n"+words.Quoted(strings.Join(l.User, "\n")))
				}
				if len(l.Program) > 0 {
					parts = append(parts, words.LaterProgram+"\n"+words.Quoted(strings.Join(l.Program, "\n")))
				}
				return strings.TrimSpace(strings.Join(append(parts, brief), "\n\n"))
			},
		}
		return p.p.Store.Restart(ctx, again)
	})
}

// lost is a task that can be started again or taken off the list, with the line of the text its session never got, 0 for
// none.
func (p *Picks) lost(ctx context.Context, id int64) (t store.Task, line int64, err error) {
	t, l, err := p.p.Rows.TaskNow(ctx, id)
	if err != nil {
		return t, 0, err
	}
	if t.Archived > 0 {
		return t, 0, store.ErrNotListed
	}
	r, err := p.p.Rows.RowNow(ctx, t, l, false)
	if err != nil {
		return t, 0, err
	}
	if p.p.Starts.Opening(t.ID) || !r.Again {
		return t, 0, errHasSession
	}
	lines, err := p.p.Store.Lines(ctx, p.p.Hub.Window, t.ID)
	if err != nil {
		return t, 0, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	if start := store.Handed(lines); start.State == store.StateFailed {
		line = start.ID
	}
	return t, line, nil
}

// Drop takes a task whose session is gone off the list.
func (p *Picks) Drop(ctx context.Context, task int64) error {
	return p.p.Board.Write(ctx, func() error { return p.dropLost(ctx, task) })
}

func (p *Picks) dropLost(ctx context.Context, task int64) error {
	t, line, err := p.lost(ctx, task)
	if err != nil {
		return err
	}
	if err = p.p.Store.DropTask(ctx, p.p.Hub.Window, t.ID, line); err != nil {
		return fmt.Errorf("drop task %d: %w", t.ID, err)
	}
	return nil
}

// GoOn has paused tasks go on, and gives those that do not with the reason.
func (p *Picks) GoOn(ctx context.Context, tasks []int64) []Refusal {
	return p.each(ctx, tasks, func(id int64) error {
		t, err := p.p.Store.Listed(ctx, p.p.Hub.Window, id)
		if err != nil {
			return err
		}
		return p.p.Store.Resume(ctx, t.ID, p.p.Words(t.Agent).Resumed())
	})
}

// each does one thing to every task the user picked, and gives those it failed for with the reason.
func (p *Picks) each(ctx context.Context, tasks []int64, act func(id int64) error) []Refusal {
	p.p.Board.Lock()
	defer p.p.Board.Unlock()
	defer p.p.Board.Again(ctx)
	res := []Refusal{}
	for _, id := range tasks {
		if err := act(id); err != nil {
			res = append(res, Refusal{Task: id, Error: err.Error()})
		}
	}
	return res
}

// ShowTask puts the task of a flow on the page before it needs the user.
func (p *Picks) ShowTask(ctx context.Context, task int64) error {
	return p.p.Board.Write(ctx, func() error {
		t, err := p.p.Store.Listed(ctx, p.p.Hub.Window, task)
		if err != nil {
			return err
		}
		no := false
		return p.p.Store.ChangeTask(ctx, t.ID, store.Change{Quiet: &no})
	})
}

// StopOne ends a task at work as the user picked it, while its session is still the one the dialog showed.
func (p *Picks) StopOne(ctx context.Context, task Stop, pick string) error {
	return p.p.Board.Write(ctx, func() error { return p.end(ctx, task, pick) })
}

// Stop ends the tasks the user picked and gives those that go on with the reason.
func (p *Picks) Stop(ctx context.Context, tasks []Stop, pick string) []Refusal {
	of, all := map[int64]Stop{}, make([]int64, len(tasks))
	for i, t := range tasks {
		of[t.Task], all[i] = t, t.Task
	}
	return p.each(ctx, all, func(id int64) error { return p.end(ctx, of[id], pick) })
}

func (p *Picks) end(ctx context.Context, seen Stop, pick string) error {
	if !slices.Contains([]string{PickPause, PickStop, PickStopRemove, PickRemove}, pick) {
		return fmt.Errorf("%w: %s", ErrValue, pick)
	}
	t, l, err := p.p.Rows.TaskNow(ctx, seen.Task)
	if err != nil {
		return err
	}
	if p.p.Answering(t.ID) {
		return errAnswerOnWay
	}
	briefed, err := p.p.Rows.Briefed(ctx)
	if err != nil {
		return err
	}
	remove := pick == PickRemove || pick == PickStopRemove
	// one saved from here on would have the task refuse its end once its session is closed
	defer p.p.Unsent.Hold()()
	if err = p.p.Store.CanEnd(ctx, t, remove); err != nil {
		return store.ForUser(err)
	}
	stops, s := p.p.Rows.Stops(t, l, briefed), l.Sessions[t.Session]
	if stops == "" || pick != PickRemove && stops != rows.StopsClose || t.Session != seen.Session || t.Conversation != seen.Conversation || s.Parent != seen.Parent {
		return errSessionMoved
	}
	if slices.ContainsFunc(s.Reviews, func(r agterm.OpenReview) bool { return r.ShownOver == p.p.Hub.Session }) {
		return errReviewHere
	}
	var how store.Reopen
	if pick == PickPause {
		if how, err = p.p.Sessions.Reopen(*s, t); err != nil {
			return err
		}
	}
	// a page that goes away does not leave a task without its session
	ctx = context.WithoutCancel(ctx)
	if pick != PickRemove {
		if err := p.closeNow(ctx, t.Session); err != nil {
			return err
		}
	}
	if pick == PickPause {
		return store.ForUser(p.p.Store.Pause(ctx, t, how))
	}
	return store.ForUser(p.p.Store.Halt(ctx, t, remove))
}

// closeNow closes a session without undo, with which its shell would run on and could still push while the row says that
// it was stopped.
func (p *Picks) closeNow(ctx context.Context, session string) error {
	err := p.p.Agterm.CloseChecked(ctx, p.p.Hub.Window, session)
	if err == nil {
		return nil
	}
	// a call that timed out can have closed it all the same
	if l, look := p.p.Live.Read(ctx); look == nil && l.Sessions[session] == nil {
		return nil
	}
	return store.RefusedError("Its session was not closed: " + strings.TrimSpace(err.Error()))
}

// Snooze hides tasks at work for one of the times, "" brings them back, and gives the refused ones with the reason.
func (p *Picks) Snooze(ctx context.Context, tasks []int64, length string) []Refusal {
	var l *live.Look
	return p.each(ctx, tasks, func(id int64) error {
		t, err := p.p.Store.Listed(ctx, p.p.Hub.Window, id)
		if err != nil {
			return err
		}
		if l == nil {
			if l, err = p.p.Live.Read(ctx); err != nil {
				return err
			}
		}
		if length == "" {
			if p.p.Rows.Snoozed(t, l) == 0 {
				return nil
			}
			return p.p.Agterm.Unsnooze(ctx, p.p.Hub.Window, t.Session)
		}
		long, ok := lengths[length]
		if !ok {
			return fmt.Errorf("%w: %s", ErrValue, length)
		}
		briefed, err := p.p.Rows.Briefed(ctx)
		if err != nil {
			return err
		}
		if p.p.Rows.Stops(t, l, briefed) == "" {
			return errNoSnooze
		}
		return p.p.Agterm.Snooze(ctx, p.p.Hub.Window, t.Session, p.p.Now().Add(long))
	})
}

// Flag marks the session of a task in agterm, or takes the mark off. agterm alone keeps it, so it ends with the session.
func (p *Picks) Flag(ctx context.Context, task int64, on bool) error {
	p.p.Board.Lock()
	defer p.p.Board.Unlock()
	defer p.p.Board.Again(ctx)
	t, l, err := p.p.Rows.TaskNow(ctx, task)
	if err != nil {
		return err
	}
	// the session can work on another task by now, whose flag this would be
	offered := slices.ContainsFunc(p.p.Board.Rows(), func(r *rows.Row) bool { return r.ID == t.ID && r.Flagged != nil })
	if !offered || p.p.Live.Left(t, l) {
		return errNoFlag
	}
	if err := p.p.Agterm.FlagSession(ctx, p.p.Hub.Window, t.Session, on); err != nil {
		return store.RefusedError("Its flag was not changed: " + strings.TrimSpace(err.Error()))
	}
	return nil
}

// Answered brings a task back once the user answered what its session showed.
func (p *Picks) Answered(ctx context.Context, task int64) {
	p.p.Board.Lock()
	defer p.p.Board.Unlock()
	if p.p.Delivery.WakeTask(ctx, task, p.p.Board.Look()) {
		p.p.Board.Again(ctx)
	}
}
