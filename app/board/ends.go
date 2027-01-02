package board

import (
	"context"
	"fmt"
	"math"
	"slices"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// starting binds the conversation of a new session once its agent listens.
func (w *Window) starting(ctx context.Context, t store.Task, l *live.Look) (rows.StartState, error) {
	lines, err := w.Store.Lines(ctx, w.id, t.ID)
	if err != nil {
		return rows.StartFailed, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	reopen, again := store.ReopenOf(lines)
	added := t.Source != "" && !again
	s := l.Sessions[t.Session]
	if !w.arrived(s, t, added) {
		return w.noAgent(ctx, t, s != nil, again, added)
	}
	a, conversation := w.live.Connected(s, agterm.Left)
	other := again && conversation != "" && conversation != reopen.Conversation
	// an added one began with its own prompt, so no first message has to wait until its agent listens
	if conversation != "" && !other && (added || a.Listens(s.PaneID(agterm.Left))) {
		b := store.Bound{Conversation: conversation, Agent: a.Name(), Pane: s.PaneID(agterm.Left), Rebrief: w.rebrief}
		if b.Companions, err = w.companions(ctx, t, b.Conversation, l); err != nil {
			return rows.StartFailed, err
		}
		if err = w.Store.BindConversation(ctx, t.ID, b); err != nil {
			return rows.StartFailed, fmt.Errorf("bind the conversation of task %d: %w", t.ID, err)
		}
		return rows.StartWaits, nil
	}
	asks, err := w.Sessions.Trust(ctx, w.place(), a.Name(), t.Session)
	if err != nil {
		return rows.StartFailed, fmt.Errorf("look at the session of task %d: %w", t.ID, err)
	}
	if asks {
		return rows.StartAsks, nil
	}
	// from the first sight of its agent, since its terminal can appear hours after the session
	if w.began[t.ID] == 0 {
		w.began[t.ID] = w.now()
	}
	switch late := w.now() > w.began[t.ID]+rows.StartSeconds; {
	case late && other:
		// the agent's own dialog can start a new one, which must not get what the user wrote for this one
		return rows.StartFailed, w.notReopened(ctx, t)
	case late:
		return rows.StartStuck, nil
	}
	return rows.StartWaits, nil
}

// arrived tells whether the agent of a task is in its session. Which one an added session has can be known only then.
func (w *Window) arrived(s *agterm.Session, t store.Task, added bool) bool {
	return s != nil && (w.live.Has(s, t.Agent) || added && w.live.Has(s, ""))
}

// noAgent is for a session without the agent of its task in the left pane yet.
func (w *Window) noAgent(ctx context.Context, t store.Task, there, again, added bool) (rows.StartState, error) {
	mail, err := w.Store.Undelivered(ctx, w.id)
	if err != nil {
		return rows.StartFailed, fmt.Errorf("read the waiting messages: %w", err)
	}
	// its first message waits since the session was there
	sent := 0.0
	for _, m := range mail {
		if m.Task != nil && *m.Task == t.ID && (sent == 0 || m.Created < sent) {
			sent = m.Created
		}
	}
	switch {
	// a session that a job opens while the display sleeps gets its shell only when the display wakes
	case there && (added || w.now() < max(t.Created, t.Reported, sent)+rows.StartSeconds):
		return rows.StartWaits, nil
	case again && there:
		err = w.notReopened(ctx, t)
	case again:
		err = w.Store.Unopened(ctx, t.ID, "Its session was closed before its agent started")
	case there:
		// an agent started there later is about something else and must not get the message
		err = w.Store.BindConversation(ctx, t.ID, store.Bound{Conversation: store.NeverStarted})
	}
	if err != nil {
		return rows.StartFailed, fmt.Errorf("give up the start of task %d: %w", t.ID, err)
	}
	return rows.StartFailed, nil
}

// notReopened closes the session that did not get the conversation of a paused task, and pauses the task again.
func (w *Window) notReopened(ctx context.Context, t store.Task) error {
	// left open, it could still come up beside the next session that opens the conversation
	if err := w.Agterm.CloseChecked(ctx, w.id, t.Session); err != nil {
		return fmt.Errorf("close the session of task %d: %w", t.ID, err)
	}
	if err := w.Store.Unopened(ctx, t.ID, "Its agent did not start with that conversation"); err != nil {
		return fmt.Errorf("pause task %d again: %w", t.ID, err)
	}
	return nil
}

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

// kept is why the session of a finished task is still open, "" when the hub can close it now. ours is false when the hub
// never will. One that cannot be read stays open, since nobody knows what is in it.
func (w *Window) kept(ctx context.Context, t store.Task, l *live.Look) (why string, ours bool) {
	s := l.Sessions[t.Session]
	if t.Result == 0 || !t.Opened || s == nil || s.Parent != t.Parent || w.atWork[conversation{t.Session, t.Conversation}] {
		return "", false
	}
	w.live.Hold(ctx, t.Session, l)
	at, ok := w.live.Find(t, l)
	if !ok {
		// nobody has said yet which conversation is in it
		a, conversation := w.live.Connected(s, agterm.Left)
		return keptOpen, a != nil && conversation == ""
	}
	turn, err := w.live.Turn(at.Agent, at.Conversation, true)
	if err != nil {
		w.leaveOpen(t.ID, keptUnread, err)
		return keptUnread, true
	}
	// the user went on with it there, or can have: what was read does not reach back to the result
	if max(turn.LastTyped().At, turn.Since) > t.Reported {
		w.his[filing{t.ID, t.Result}] = true
	}
	if w.his[filing{t.ID, t.Result}] || turn.State == agents.Stopped {
		return "", false
	}
	if why := w.inUse(t, s, turn, l); why != "" {
		return why, true
	}
	mail, err := w.Store.Undelivered(ctx, w.id)
	if err != nil {
		w.leaveOpen(t.ID, keptUnread, err)
		return keptUnread, true
	}
	if s.Mail() > 0 || slices.ContainsFunc(mail, func(m store.Message) bool { return m.Task != nil && *m.Task == t.ID }) {
		return keptMail, true
	}
	return "", true
}

// inUse is what the session of a finished task still shows or does.
func (w *Window) inUse(t store.Task, s *agterm.Session, turn agents.Turn, l *live.Look) string {
	now := w.now()
	rows.SeenGone(w.reviewGone, s.ID, len(s.Reviews) > 0, now)
	gone := w.reviewGone[s.ID]
	switch {
	case w.maker.Snoozed(t, l) > 0:
		// agterm forgets the snooze with the session
		return keptSnoozed
	case w.live.OnScreen(s, l):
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

// closeDone closes the session of each finished task that the hub opened, once nothing in it is open or on screen.
func (w *Window) closeDone(ctx context.Context, l *live.Look) error {
	current, filed, err := w.Store.Lists(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read the tasks: %w", err)
	}
	for _, t := range append(slices.Clone(current), filed[:min(len(filed), closedMax)]...) {
		w.closeWhenDone(ctx, t, l)
	}
	return nil
}

// closeWhenDone closes the session of one finished task. One that cannot be read or closed holds up no other.
func (w *Window) closeWhenDone(ctx context.Context, t store.Task, l *live.Look) {
	why, ours := w.kept(ctx, t, l)
	switch {
	case why == keptUnread:
		return
	case !ours || why != "":
		delete(w.leftOpen, t.ID)
		return
	}
	typing, err := w.typing(ctx, l.Sessions[t.Session])
	if err != nil {
		// a text of the user can be in it, so it stays open until it can be read
		w.leaveOpen(t.ID, keptUnread, err)
		return
	}
	if typing {
		w.leftOpen[t.ID] = keptText
		return
	}
	if err = w.Agterm.CloseUndoable(ctx, w.id, t.Session); err != nil {
		w.leaveOpen(t.ID, keptUnclosed, err)
		return
	}
	delete(w.leftOpen, t.ID)
	// one that the user brings back with undo is theirs to close
	no := false
	if err = w.Store.ChangeTask(ctx, t.ID, store.Change{Opened: &no}); err != nil {
		log.Printf("[WARN] the closed session of task %d still counts as open: %v", t.ID, err)
	}
}

// leaveOpen keeps why the session of a finished task is still open, and logs what failed there once.
func (w *Window) leaveOpen(id int64, why string, err error) {
	if w.leftOpen[id] != why {
		log.Printf("[WARN] the session of finished task %d %s: %v", id, why, err)
	}
	w.leftOpen[id] = why
}

// typing tells whether an input box of the session holds a text.
func (w *Window) typing(ctx context.Context, s *agterm.Session) (bool, error) {
	for _, slot := range []string{agterm.Left, agterm.Right} {
		if len(s.Program(slot)) == 0 {
			continue
		}
		typing, err := w.Dialogs.Typing(ctx, w.live.Pane(s, slot), w.live.Agent(s, slot))
		if err != nil {
			return false, fmt.Errorf("look for a text in the session: %w", err)
		}
		if typing {
			return true, nil
		}
	}
	return false, nil
}

// companions has a task whose conversation just became known, and each other one at work, told of the other. The store asks
// inside a write, so all it can ask for is made up here.
func (w *Window) companions(ctx context.Context, t store.Task, conversation string, l *live.Look) (store.Companions, error) {
	all, err := w.Store.Tasks(ctx, w.id)
	if err != nil {
		return store.Companions{}, fmt.Errorf("read the tasks: %w", err)
	}
	alive := map[int64]bool{}
	for _, other := range all {
		if other.ID == t.ID {
			other.Conversation, other.Pane = conversation, l.Sessions[t.Session].PaneID(agterm.Left)
		}
		lines, err := w.Store.Lines(ctx, w.id, other.ID)
		if err != nil {
			return store.Companions{}, fmt.Errorf("read the lines of task %d: %w", other.ID, err)
		}
		alive[other.ID] = w.alive(other, lines, l)
	}
	joins := t
	joins.ID, joins.Conversation = math.MaxInt64, conversation
	fresh := t.ID == 0 && w.alive(joins, nil, l)
	return store.Companions{
		Alive: func(t store.Task) bool {
			known, ok := alive[t.ID]
			// a session that is being added gets its number inside the write
			return known || !ok && fresh
		},
		Note: func(to, about store.Task, joins bool) (text, brief string) {
			n := words.Neighbor{Joins: joins, Title: about.Title, Task: about.ID, Session: about.Session, Own: to.ID}
			if to.Project != about.Project {
				n.Project = w.maker.NameOf(about.Project)
			}
			own := w.wordsFor(to.Agent)
			text = own.Neighbor(n)
			return text, own.NeighborAgain(text)
		},
	}, nil
}

// alive tells whether a task is unfinished work in a session the hub opened, which other ones may write to. One whose turn
// was cut off is not: a line typed into its box would start it again.
func (w *Window) alive(t store.Task, lines []store.Entry, l *live.Look) bool {
	if t.ID == 0 || t.Archived > 0 || w.maker.Stops(t, l, nil) != rows.StopsClose {
		return false
	}
	turn, err := w.live.TurnNow(t, false)
	return err == nil && turn.State != agents.Stopped && store.Handed(lines).State != store.StateFailed
}
