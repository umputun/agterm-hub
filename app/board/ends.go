package board

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/hooks"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
	"github.com/umputun/agterm-hub/app/words"
)

// startState is how far the session of a task is whose conversation is not known yet.
type startState int

const (
	startFailed startState = iota
	startWaits
	startAsks   // its Claude asks whether to trust the folder
	startResume // a paused thread is waiting for its hook
	startStuck  // its Claude runs and takes no mail
)

// starting binds a task to its agent. A Codex prompt can time out before this round, but queue can wake it again.
func (w *Window) starting(ctx context.Context, t store.Task, l *look) (startState, error) {
	lines, err := w.Store.Lines(ctx, w.id, t.ID)
	if err != nil {
		return startFailed, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	reopen, again := store.ReopenOf(lines)
	s := l.sessions[t.Session]
	check := startCheck{session: s, again: again, added: t.Source != "" && !again}
	codex := t.Codex != ""
	if !w.leading(s, t) {
		return w.noAgent(ctx, t, check)
	}
	path := w.Hooks.Log(s.PaneID(left))
	conversation := stem(path)
	if (transcript.CodexThread(path) != "") != codex || codex && !hooks.HasCodexHook(s.Program(left)) {
		conversation = ""
	}
	check.conversation = conversation
	check.other = again && conversation != "" && conversation != reopen.Conversation
	// an ordinary prompt may come from /new. Only the launch hook or the saved resume id identifies this task.
	if conversation != "" && !check.other && (check.added || w.mayBind(check, codex)) {
		b := store.Bound{Conversation: conversation, Pane: s.PaneID(left)}
		if b.Companions, err = w.companions(ctx, t, b.Conversation, l); err != nil {
			return startFailed, err
		}
		if err = w.Store.BindConversation(ctx, t.ID, b); err != nil {
			return startFailed, fmt.Errorf("bind the conversation of task %d: %w", t.ID, err)
		}
		return startWaits, nil
	}
	return w.awaitStart(ctx, t, check)
}

type startCheck struct {
	session             *agterm.Session
	conversation        string
	again, other, added bool
}

func (w *Window) awaitStart(ctx context.Context, t store.Task, check startCheck) (startState, error) {
	s, again, other := check.session, check.again, check.other
	codex := t.Codex != ""
	if codex && w.began[t.ID] == 0 {
		w.began[t.ID] = w.now()
	}
	asks, err := w.Sessions.Trust(ctx, w.place(), t.Session)
	if err != nil {
		return startFailed, fmt.Errorf("look at the session of task %d: %w", t.ID, err)
	}
	if asks {
		return startAsks, nil
	}
	// from the first sight of its agent, since its terminal can appear hours after the session
	if w.began[t.ID] == 0 {
		w.began[t.ID] = w.now()
	}
	switch late := w.now() > w.began[t.ID]+startSeconds; {
	case late && again && codex && (other || !hooks.HasCodexHook(s.Program(left))):
		if err := w.Store.Unopened(ctx, t.ID, "The Codex session is no longer running this task"); err != nil {
			return startFailed, fmt.Errorf("pause task %d again: %w", t.ID, err)
		}
		return startFailed, nil
	case late && again && codex:
		// a trust prompt, sign-in or a typed command can still be open in this pane.
		return startResume, nil
	case late && other:
		// Claude's own dialog can start a new one, which must not get what the user wrote for this one
		return startFailed, w.notReopened(ctx, t)
	case late:
		return startStuck, nil
	}
	return startWaits, nil
}

// noAgent waits for the left pane to report the task agent.
func (w *Window) noAgent(ctx context.Context, t store.Task, check startCheck) (startState, error) {
	there, again, added := check.session != nil, check.again, check.added
	mail, err := w.Store.Undelivered(ctx, w.id)
	if err != nil {
		return startFailed, fmt.Errorf("read the waiting messages: %w", err)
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
	case there && (added || w.now() < max(t.Created, t.Reported, sent)+startSeconds):
		return startWaits, nil
	case again && there && t.Codex != "" && w.began[t.ID] != 0:
		err = w.Store.Unopened(ctx, t.ID, "The Codex session is no longer running this task")
	case again && there:
		err = w.notReopened(ctx, t)
	case again:
		err = w.Store.Unopened(ctx, t.ID, "Its session was closed before its agent started")
	case there:
		// an agent started there later is about something else and must not get the message
		err = w.Store.BindConversation(ctx, t.ID, store.Bound{Conversation: store.NeverStarted})
	}
	if err != nil {
		return startFailed, fmt.Errorf("give up the start of task %d: %w", t.ID, err)
	}
	return startFailed, nil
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

// answerDue tells whether the session's review closed after its turn ended, so that the answer is about to wake it. It
// shows idle until then.
func (w *Window) answerDue(session string, turn transcript.Turn) bool {
	gone := w.reviewClosed[session]
	return !math.IsInf(gone, 1) && turn.Ended < gone && w.now() < gone+startSeconds
}

// lastWork is when the session took the last text of the user, and when it took the last work.
func (w *Window) lastWork(ctx context.Context, t store.Task) (users, all float64, err error) {
	if users, err = w.Store.LastDelivered(ctx, t.ID, store.MailUser, store.MailForward, store.MailPilot); err != nil {
		return 0, 0, err //nolint:wrapcheck // the caller says what was read
	}
	if t.Source == "" {
		all, err = w.Store.LastDelivered(ctx, t.ID)
		return users, all, err //nolint:wrapcheck // the caller says what was read
	}
	// a session that was added had its work before anything was sent to it, and how to finish is no work
	return users, cmp.Or(users, t.Created), nil
}

// onlyAnswers tells whether a turn began with a question of the supervisor.
func (w *Window) onlyAnswers(ctx context.Context, t store.Task, turn transcript.Turn, delivered float64) (bool, error) {
	asks, err := w.Store.AsksDelivered(ctx, store.Address{Session: t.Session, Pane: t.Pane, Conversation: t.Conversation})
	if err != nil {
		return false, fmt.Errorf("read what the session of task %d was asked: %w", t.ID, err)
	}
	return slices.ContainsFunc(asks, func(at float64) bool { return at > delivered && math.Abs(turn.Started-at) < askSeconds }), nil
}

// unreported tells whether the task's turn ended without a word that it needs the user or is finished, and nobody was told
// yet. What the supervisor was told, or said, while something still ran counts only as long as something runs.
func (w *Window) unreported(ctx context.Context, t store.Task, turn transcript.Turn, lines []store.Entry, works bool) (bool, error) {
	told := lastOf(lines, func(e store.Entry) bool {
		return (e.Kind == store.KindTurn || e.Kind == store.KindContinued || e.Author == store.AuthorClaude) && (works || e.Reason != store.ReasonRuns)
	})
	fail := func(err error) (bool, error) { return false, fmt.Errorf("read the mail of task %d: %w", t.ID, err) }
	users, delivered, err := w.lastWork(ctx, t)
	if err != nil {
		return fail(err)
	}
	if delivered == 0 || turn.Ended <= max(delivered, told) {
		return false, nil
	}
	if w.looked(t, lines, works) && turn.LastTyped().At < turn.Started && math.Abs(turn.Started-users) > askSeconds {
		// a turn that only answers a question of the supervisor says nothing about the task
		if only, e := w.onlyAnswers(ctx, t, turn, delivered); e != nil || only {
			return false, e
		}
	}
	mail, err := w.Store.Undelivered(ctx, w.id)
	if err != nil {
		return fail(err)
	}
	// a remark on its way answers nothing, so what the turn asked still counts
	return !slices.ContainsFunc(mail, func(m store.Message) bool {
		return m.Task != nil && *m.Task == t.ID && (m.Kind == store.MailUser || m.Kind == store.MailPilot)
	}), nil
}

// looked tells whether a reported wait needs no look of the supervisor. One with nothing left to end it does, unless the
// supervisor settled it as one with nothing running already.
func (w *Window) looked(t store.Task, lines []store.Entry, works bool) bool {
	if t.Stage != store.StageWaiting || works {
		return true
	}
	for _, e := range slices.Backward(lines) {
		if e.Kind == store.KindStage && e.Context == store.StageWaiting {
			return e.Author == store.AuthorClaude && e.Reason != store.ReasonRuns
		}
	}
	return true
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
func (w *Window) kept(ctx context.Context, t store.Task, l *look) (why string, ours bool) {
	s := l.sessions[t.Session]
	if t.Result == 0 || !t.Opened || s == nil || s.Parent != t.Parent || w.atWork[conversation{t.Session, t.Conversation}] {
		return "", false
	}
	// a saved rollout cannot tell whether the user ran /new while the hub was down.
	if t.Codex != "" && !w.Hooks.CodexSeen(t.Pane, t.Conversation) {
		return "", false
	}
	w.hold(ctx, t.Session, l)
	at, ok := w.live(t, l)
	if !ok {
		// nobody has said yet which conversation is in it
		return keptOpen, w.leading(s, t) && w.Hooks.Log(s.PaneID(left)) == ""
	}
	turn, err := w.turn(at.log, true)
	if err != nil {
		w.leaveOpen(t.ID, keptUnread, err)
		return keptUnread, true
	}
	// the user went on with it there, or can have: what was read does not reach back to the result
	if max(turn.LastTyped().At, turn.Since) > t.Reported {
		w.his[filing{t.ID, t.Result}] = true
	}
	if w.his[filing{t.ID, t.Result}] || turn.State == transcript.Stopped {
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
func (w *Window) inUse(t store.Task, s *agterm.Session, turn transcript.Turn, l *look) string {
	now := w.now()
	since(w.reviewGone, s.ID, len(s.Reviews) > 0, now)
	gone := w.reviewGone[s.ID]
	switch {
	case w.snoozed(t, l) > 0:
		// agterm forgets the snooze with the session
		return keptSnoozed
	case w.onScreen(s, l):
		return keptOnScreen
	// a review can be out of sight or over another session, and ends with this one
	case s.Overlay || len(s.Pages) > 0 || len(s.Reviews) > 0:
		return keptPage
	// the answer to a review wakes the session a moment after its page closed, and it shows idle until then
	case turn.Ended < gone && now < gone+startSeconds:
		return keptWork
	// the report comes before the end of the turn it was made in
	case runs(s) || s.Status == statusBlocked || turn.State != transcript.Ended || turn.Ended < t.Reported:
		return keptWork
	}
	return ""
}

// closeDone closes the session of each finished task that the hub opened, once nothing in it is open or on screen.
func (w *Window) closeDone(ctx context.Context, l *look) error {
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
func (w *Window) closeWhenDone(ctx context.Context, t store.Task, l *look) {
	why, ours := w.kept(ctx, t, l)
	switch {
	case why == keptUnread:
		return
	case !ours || why != "":
		delete(w.leftOpen, t.ID)
		return
	}
	typing, err := w.typing(ctx, l.sessions[t.Session])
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
	for _, slot := range []string{left, right} {
		if len(s.Program(slot)) == 0 {
			continue
		}
		typing, err := w.Dialogs.Typing(ctx, pane(w.id, s, slot), w.agent(s, slot))
		if err != nil {
			return false, fmt.Errorf("look for a text in the session: %w", err)
		}
		if typing {
			return true, nil
		}
	}
	return false, nil
}

// snoozed is when agterm brings the task's session back, 0 when the user did not snooze that one itself. A snoozed
// project hides its companions in the sidebar alone.
func (w *Window) snoozed(t store.Task, l *look) float64 {
	s := l.sessions[t.Session]
	// one snoozed in agterm can be set to show while it is blocked
	if s == nil || s.SnoozedUntil == 0 || s.SnoozeShowing || w.left(t, l) {
		return 0
	}
	return s.SnoozedUntil
}

// flagged is whether the user flagged the task's session, here or in agterm, nil once that session is not the task's.
func (w *Window) flagged(t store.Task, l *look) *bool {
	if w.left(t, l) {
		return nil
	}
	return &l.sessions[t.Session].Flagged
}

// how a task at work can end from the page
const (
	stopsClose  = "close"  // its session may be closed
	stopsRemove = "remove" // it only leaves the list
)

// stops is how a task at work can end, "" while it cannot. briefed are the tasks whose first words no session has taken.
func (w *Window) stops(t store.Task, l *look, briefed map[int64]bool) string {
	if t.Result > 0 || t.Quiet || t.Stage == store.StageHalted || briefed[t.ID] {
		return ""
	}
	s, ok := w.live(t, l)
	switch {
	case !ok:
		return ""
	case t.Opened && s.Parent == t.Parent:
		return stopsClose
	}
	return stopsRemove
}

// briefed is the tasks whose first words no session has taken yet.
func (w *Window) briefed(ctx context.Context) (map[int64]bool, error) {
	mail, err := w.Store.Undelivered(ctx, w.id)
	if err != nil {
		return nil, fmt.Errorf("read the waiting messages: %w", err)
	}
	res := map[int64]bool{}
	for _, m := range mail {
		// that of a note is only a shorter form of it
		if m.Brief != "" && m.Task != nil && m.Kind != store.MailNotice {
			res[*m.Task] = true
		}
	}
	return res, nil
}

// companions has a task whose conversation just became known, and each other one at work, told of the other. The store asks
// inside a write, so all it can ask for is made up here.
func (w *Window) companions(ctx context.Context, t store.Task, conversation string, l *look) (store.Companions, error) {
	all, err := w.Store.Tasks(ctx, w.id)
	if err != nil {
		return store.Companions{}, fmt.Errorf("read the tasks: %w", err)
	}
	alive := map[int64]bool{}
	for _, other := range all {
		if other.ID == t.ID {
			other.Conversation, other.Pane = conversation, l.sessions[t.Session].PaneID(left)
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
				n.Project = w.nameOf(about.Project)
			}
			text = w.Words.Neighbor(n)
			return text, w.Words.NeighborAgain(text)
		},
	}, nil
}

// alive tells whether a task is unfinished work in a session the hub opened, which other ones may write to. One whose turn
// was cut off is not: a line typed into its box would start it again.
func (w *Window) alive(t store.Task, lines []store.Entry, l *look) bool {
	if t.ID == 0 || t.Archived > 0 || w.stops(t, l, nil) != stopsClose {
		return false
	}
	turn, err := w.turn(w.Hooks.Log(t.Pane), false)
	return err == nil && turn.State != transcript.Stopped && store.Handed(lines).State != store.StateFailed
}

func (w *Window) mayBind(check startCheck, codex bool) bool {
	pane := check.session.PaneID(left)
	if codex {
		return check.again || w.Hooks.CodexStarted(pane, check.conversation)
	}
	return w.Hooks.Listens(pane)
}
