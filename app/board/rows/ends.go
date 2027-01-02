package rows

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/store"
)

// how a task at work can end from the page
const (
	StopsClose  = "close"  // its session may be closed
	StopsRemove = "remove" // it only leaves the list
)

// answerDue tells whether the session's review closed after its turn ended, so that the answer is about to wake it. It
// shows idle until then.
func (m *Maker) answerDue(session string, turn agents.Turn) bool {
	gone := m.reviewClosed[session]
	return !math.IsInf(gone, 1) && turn.Ended < gone && m.p.Live.Now() < gone+StartSeconds
}

// lastWork is when the session took the last text of the user or of a program, and when it took the last work.
func (m *Maker) lastWork(ctx context.Context, t store.Task) (users, all float64, err error) {
	if users, err = m.p.Store.LastDelivered(ctx, t.ID, store.MailUser, store.MailForward, store.MailPilot, store.MailProgram); err != nil {
		return 0, 0, err
	}
	if t.Source == "" {
		all, err = m.p.Store.LastDelivered(ctx, t.ID)
		return users, all, err
	}
	// a session that was added had its work before anything was sent to it, and how to finish is no work
	return users, cmp.Or(users, t.Created), nil
}

// onlyAnswers tells whether a turn began with a question of the supervisor.
func (m *Maker) onlyAnswers(ctx context.Context, t store.Task, turn agents.Turn, delivered float64) (bool, error) {
	asks, err := m.p.Store.AsksDelivered(ctx, store.Address{
		Session:      t.Session,
		Pane:         t.Pane,
		Conversation: t.Conversation,
	})
	if err != nil {
		return false, fmt.Errorf("read what the session of task %d was asked: %w", t.ID, err)
	}
	return slices.ContainsFunc(asks, func(at float64) bool { return at > delivered && math.Abs(turn.Started-at) < AskSeconds }), nil
}

// unreported tells whether the task's turn ended without a word that it needs the user or is finished, and nobody was told
// yet. What the supervisor was told, or said, while something still ran counts only as long as something runs.
func (m *Maker) unreported(ctx context.Context, t store.Task, turn agents.Turn, lines []store.Entry, works bool) (bool, error) {
	told := lastOf(lines, func(e store.Entry) bool {
		return (e.Kind == store.KindTurn || e.Kind == store.KindContinued || e.Author == store.AuthorSupervisor) && (works || e.Reason != store.ReasonRuns)
	})
	fail := func(err error) (bool, error) { return false, fmt.Errorf("read the mail of task %d: %w", t.ID, err) }
	users, delivered, err := m.lastWork(ctx, t)
	if err != nil {
		return fail(err)
	}
	if delivered == 0 || turn.Ended <= max(delivered, told) {
		return false, nil
	}
	if m.looked(t, lines, works) && turn.LastTyped().At < turn.Started && math.Abs(turn.Started-users) > AskSeconds {
		// a turn that only answers a question of the supervisor says nothing about the task
		if only, e := m.onlyAnswers(ctx, t, turn, delivered); e != nil || only {
			return false, e
		}
	}
	mail, err := m.p.Store.Undelivered(ctx, m.p.Window)
	if err != nil {
		return fail(err)
	}
	// a remark on its way answers nothing, so what the turn asked still counts
	return !slices.ContainsFunc(mail, func(msg store.Message) bool {
		return msg.Task != nil && *msg.Task == t.ID && (msg.Kind == store.MailUser || msg.Kind == store.MailPilot || msg.Kind == store.MailProgram && msg.Need > 0)
	}), nil
}

// looked tells whether a reported wait needs no look of the supervisor. One with nothing left to end it does, unless the
// supervisor settled it as one with nothing running already.
func (m *Maker) looked(t store.Task, lines []store.Entry, works bool) bool {
	if t.Stage != store.StageWaiting || works {
		return true
	}
	for _, e := range slices.Backward(lines) {
		if e.Kind == store.KindStage && e.Context == store.StageWaiting {
			return e.Author == store.AuthorSupervisor && e.Reason != store.ReasonRuns
		}
	}
	return true
}

// Snoozed is when agterm brings the task's session back, 0 when the user did not snooze that one itself. A snoozed
// project hides its companions in the sidebar alone.
func (m *Maker) Snoozed(t store.Task, l *live.Look) float64 {
	s := l.Sessions[t.Session]
	// one snoozed in agterm can be set to show while it is blocked
	if s == nil || s.SnoozedUntil == 0 || s.SnoozeShowing || m.p.Live.Left(t, l) {
		return 0
	}
	return s.SnoozedUntil
}

// Flagged is whether the user flagged the task's session, here or in agterm, nil once that session is not the task's.
func (m *Maker) Flagged(t store.Task, l *live.Look) *bool {
	if m.p.Live.Left(t, l) {
		return nil
	}
	return &l.Sessions[t.Session].Flagged
}

// Stops is how a task at work can end, "" while it cannot. briefed are the tasks whose first words no session has taken.
func (m *Maker) Stops(t store.Task, l *live.Look, briefed map[int64]bool) string {
	if t.Result > 0 || t.Quiet || t.Stage == store.StageHalted || briefed[t.ID] {
		return ""
	}
	s, ok := m.p.Live.Find(t, l)
	switch {
	case !ok:
		return ""
	case t.Opened && s.Parent == t.Parent:
		return StopsClose
	}
	return StopsRemove
}

// Briefed is the tasks whose first words no session has taken yet.
func (m *Maker) Briefed(ctx context.Context) (map[int64]bool, error) {
	mail, err := m.p.Store.Undelivered(ctx, m.p.Window)
	if err != nil {
		return nil, fmt.Errorf("read the waiting messages: %w", err)
	}
	res := map[int64]bool{}
	for _, msg := range mail {
		// that of a note is only a shorter form of it
		if msg.Brief != "" && msg.Task != nil && msg.Kind != store.MailNotice {
			res[*msg.Task] = true
		}
	}
	return res, nil
}

// Alive tells whether a task is unfinished work in a session the hub opened, which other ones may write to. One whose turn
// was cut off is not: a line typed into its box would start it again.
func (m *Maker) Alive(t store.Task, lines []store.Entry, l *live.Look) bool {
	if t.ID == 0 || t.Archived > 0 || m.Stops(t, l, nil) != StopsClose {
		return false
	}
	turn, err := m.p.Live.TurnNow(t, false)
	return err == nil && turn.State != agents.Stopped && store.Handed(lines).State != store.StateFailed
}
