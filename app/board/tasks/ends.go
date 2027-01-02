package tasks

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	log "github.com/go-pkgz/lgr"
	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
)

// why the session of a finished task is still open, as the page says it after "its companion"
const (
	keptOpen     = "is still open"
	keptSnoozed  = "is snoozed"
	keptOnScreen = "is open on screen"
	keptPage     = "has a page open"
	keptWork     = "is still at work"
	keptMail     = "has unread mail"
	keptText     = "has unsent text"
	keptUnread   = "could not be read"
	keptUnclosed = "could not be closed"
)

// filedMax is how many filed tasks are looked at for a session to close.
const filedMax = 60

// conversation is one conversation of a session.
type conversation struct{ session, id string }

// EndsStore is the part of the record that Ends needs.
type EndsStore interface {
	Undelivered(ctx context.Context, window string) ([]store.Message, error)
	Lists(ctx context.Context, window string) (current, filed []store.Task, err error)
	ChangeTask(ctx context.Context, id int64, ch store.Change) error
}

// EndsAgterm closes sessions.
type EndsAgterm interface {
	CloseUndoable(ctx context.Context, window, session string) error
}

// Typing tells whether an input box of an agent holds a text.
type Typing interface {
	Typing(ctx context.Context, p screen.Pane, agent screen.Agent) (bool, error)
}

// EndsParams is what Ends needs.
type EndsParams struct {
	Window  string // its id
	Store   EndsStore
	Live    *live.Reader
	Rows    *rows.Maker
	Agterm  EndsAgterm
	Dialogs Typing
}

// Ends closes the sessions of the finished tasks that the hub opened, once nothing of the user is in them. One round or
// request at a time uses it.
type Ends struct {
	p          EndsParams
	reviewGone map[string]float64    // when the reviews of a finished task's session were first seen gone, infinite while one is open
	leftOpen   map[int64]string      // why the last look at a finished task's input box left its session open
	atWork     map[conversation]bool // what works on an unfinished task
}

// NewEnds makes Ends.
func NewEnds(p EndsParams) *Ends {
	return &Ends{p: p, reviewGone: map[string]float64{}, leftOpen: map[int64]string{}, atWork: map[conversation]bool{}}
}

// Know keeps what the conversations work on. A session can go on with a task the user removed.
func (e *Ends) Know(tasks []store.Task) {
	e.atWork = map[conversation]bool{}
	for _, t := range tasks {
		if t.Result == 0 && (t.Archived == 0 || t.Stage == store.StageHalted) {
			e.atWork[conversation{t.Session, t.Conversation}] = true
		}
	}
}

// Works tells whether the conversation of a task works on an unfinished one.
func (e *Ends) Works(t store.Task) bool { return e.atWork[conversation{t.Session, t.Conversation}] }

// Kept is why the session of a finished task is still open, "" when the hub can close it now. ours is false when the hub
// never will.
func (e *Ends) Kept(ctx context.Context, t store.Task, l *live.Look) (why string, ours bool) {
	why, ours = e.kept(ctx, t, l)
	return cmp.Or(why, e.leftOpen[t.ID]), ours
}

// kept is why the session of a finished task is still open, "" when the hub can close it now. ours is false when the hub
// never will. One that cannot be read stays open, since nobody knows what is in it.
func (e *Ends) kept(ctx context.Context, t store.Task, l *live.Look) (why string, ours bool) {
	s := l.Sessions[t.Session]
	if t.Result == 0 || !t.Opened || s == nil || s.Parent != t.Parent || e.atWork[conversation{t.Session, t.Conversation}] {
		return "", false
	}
	e.p.Live.Hold(ctx, t.Session, l)
	at, ok := e.p.Live.Find(t, l)
	if !ok {
		// nobody has said yet which conversation is in it
		a, conversation := e.p.Live.Connected(s, agterm.Left)
		return keptOpen, a != nil && conversation == ""
	}
	turn, err := e.p.Live.Turn(at.Agent, at.Conversation, true)
	if err != nil {
		e.leaveOpen(t.ID, keptUnread, err)
		return keptUnread, true
	}
	if e.p.Live.WentOnIn(t, turn) || turn.State == agents.Stopped {
		return "", false
	}
	if why := e.inUse(t, s, turn, l); why != "" {
		return why, true
	}
	mail, err := e.p.Store.Undelivered(ctx, e.p.Window)
	if err != nil {
		e.leaveOpen(t.ID, keptUnread, err)
		return keptUnread, true
	}
	if s.Mail() > 0 || slices.ContainsFunc(mail, func(m store.Message) bool { return m.Task != nil && *m.Task == t.ID }) {
		return keptMail, true
	}
	return "", true
}

// inUse is what the session of a finished task still shows or does.
func (e *Ends) inUse(t store.Task, s *agterm.Session, turn agents.Turn, l *live.Look) string {
	now := e.p.Live.Now()
	rows.SeenGone(e.reviewGone, s.ID, len(s.Reviews) > 0, now)
	gone := e.reviewGone[s.ID]
	switch {
	case e.p.Rows.Snoozed(t, l) > 0:
		// agterm forgets the snooze with the session
		return keptSnoozed
	case e.p.Live.OnScreen(s, l):
		return keptOnScreen
	// a review can be out of sight or over another session, and ends with this one
	case s.Overlay || len(s.PaneOverlays) > 0 || len(s.Pages) > 0 || len(s.Reviews) > 0:
		return keptPage
	// the answer to a review wakes the session a moment after its page closed, and it shows idle until then
	case turn.Ended < gone && now < gone+rows.StartSeconds:
		return keptWork
	// the report comes before the end of the turn it was made in
	case live.Runs(s) || s.Status == agterm.StatusBlocked || turn.State != agents.Ended || turn.Ended < t.Reported:
		return keptWork
	}
	return ""
}

// Close closes the session of each finished task that the hub opened, once nothing in it is open or on screen.
func (e *Ends) Close(ctx context.Context, l *live.Look) error {
	current, filed, err := e.p.Store.Lists(ctx, e.p.Window)
	if err != nil {
		return fmt.Errorf("read the tasks: %w", err)
	}
	for _, t := range append(slices.Clone(current), filed[:min(len(filed), filedMax)]...) {
		e.closeWhenDone(ctx, t, l)
	}
	return nil
}

// closeWhenDone closes the session of one finished task. One that cannot be read or closed holds up no other.
func (e *Ends) closeWhenDone(ctx context.Context, t store.Task, l *live.Look) {
	why, ours := e.kept(ctx, t, l)
	switch {
	case why == keptUnread:
		return
	case !ours || why != "":
		delete(e.leftOpen, t.ID)
		return
	}
	typing, err := e.typing(ctx, l.Sessions[t.Session])
	if err != nil {
		// a text of the user can be in it, so it stays open until it can be read
		e.leaveOpen(t.ID, keptUnread, err)
		return
	}
	if typing {
		e.leftOpen[t.ID] = keptText
		return
	}
	if err = e.p.Agterm.CloseUndoable(ctx, e.p.Window, t.Session); err != nil {
		e.leaveOpen(t.ID, keptUnclosed, err)
		return
	}
	delete(e.leftOpen, t.ID)
	// one that the user brings back with undo is theirs to close
	no := false
	if err = e.p.Store.ChangeTask(ctx, t.ID, store.Change{Opened: &no}); err != nil {
		log.Printf("[WARN] the closed session of task %d still counts as open: %v", t.ID, err)
	}
}

// leaveOpen keeps why the session of a finished task is still open, and logs what failed there once.
func (e *Ends) leaveOpen(id int64, why string, err error) {
	if e.leftOpen[id] != why {
		log.Printf("[WARN] the session of finished task %d %s: %v", id, why, err)
	}
	e.leftOpen[id] = why
}

// typing tells whether an input box of the session holds a text.
func (e *Ends) typing(ctx context.Context, s *agterm.Session) (bool, error) {
	for _, slot := range []string{agterm.Left, agterm.Right} {
		if len(s.Program(slot)) == 0 {
			continue
		}
		typing, err := e.p.Dialogs.Typing(ctx, e.p.Live.Pane(s, slot), e.p.Live.Agent(s, slot))
		if err != nil {
			return false, fmt.Errorf("look for a text in the session: %w", err)
		}
		if typing {
			return true, nil
		}
	}
	return false, nil
}
