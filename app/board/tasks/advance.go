package tasks

import (
	"context"
	"fmt"
	"math"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// Advance binds the conversation of a new session once its agent listens.
func (st *Starts) Advance(ctx context.Context, t store.Task, l *live.Look) (rows.StartState, error) {
	lines, err := st.p.Store.Lines(ctx, st.p.Hub.Window, t.ID)
	if err != nil {
		return rows.StartFailed, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	reopen, again := store.ReopenOf(lines)
	added := t.Source != "" && !again
	s := l.Sessions[t.Session]
	if !st.arrived(s, t, added) {
		return st.noAgent(ctx, t, s != nil, again, added)
	}
	a, conversation := st.p.Live.Connected(s, agterm.Left)
	other := again && conversation != "" && conversation != reopen.Conversation
	// an added one began with its own prompt, so no first message has to wait until its agent listens
	if conversation != "" && !other && (added || a.Listens(s.PaneID(agterm.Left))) {
		b := store.Bound{Conversation: conversation, Agent: a.Name(), Pane: s.PaneID(agterm.Left), Rebrief: st.rebrief}
		if b.Companions, err = st.companions(ctx, t, b.Conversation, l); err != nil {
			return rows.StartFailed, err
		}
		if err = st.p.Store.BindConversation(ctx, t.ID, b); err != nil {
			return rows.StartFailed, fmt.Errorf("bind the conversation of task %d: %w", t.ID, err)
		}
		return rows.StartWaits, nil
	}
	asks, err := st.p.Sessions.Trust(ctx, st.place(), a.Name(), t.Session)
	if err != nil {
		return rows.StartFailed, fmt.Errorf("look at the session of task %d: %w", t.ID, err)
	}
	if asks {
		return rows.StartAsks, nil
	}
	// from the first sight of its agent, since its terminal can appear hours after the session
	if st.began[t.ID] == 0 {
		st.began[t.ID] = st.p.Live.Now()
	}
	switch late := st.p.Live.Now() > st.began[t.ID]+rows.StartSeconds; {
	case late && other:
		// the agent's own dialog can start a new one, which must not get what the user wrote for this one
		return rows.StartFailed, st.notReopened(ctx, t)
	case late:
		return rows.StartStuck, nil
	}
	return rows.StartWaits, nil
}

// arrived tells whether the agent of a task is in its session. Which one an added session has can be known only then.
func (st *Starts) arrived(s *agterm.Session, t store.Task, added bool) bool {
	return s != nil && (st.p.Live.Has(s, t.Agent) || added && st.p.Live.Has(s, ""))
}

// noAgent is for a session without the agent of its task in the left pane yet.
func (st *Starts) noAgent(ctx context.Context, t store.Task, there, again, added bool) (rows.StartState, error) {
	mail, err := st.p.Store.Undelivered(ctx, st.p.Hub.Window)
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
	case there && (added || st.p.Live.Now() < max(t.Created, t.Reported, sent)+rows.StartSeconds):
		return rows.StartWaits, nil
	case again && there:
		err = st.notReopened(ctx, t)
	case again:
		err = st.p.Store.Unopened(ctx, t.ID, "Its session was closed before its agent started")
	case there:
		// an agent started there later is about something else and must not get the message
		err = st.p.Store.BindConversation(ctx, t.ID, store.Bound{Conversation: store.NeverStarted})
	}
	if err != nil {
		return rows.StartFailed, fmt.Errorf("give up the start of task %d: %w", t.ID, err)
	}
	return rows.StartFailed, nil
}

// notReopened closes the session that did not get the conversation of a paused task, and pauses the task again.
func (st *Starts) notReopened(ctx context.Context, t store.Task) error {
	// left open, it could still come up beside the next session that opens the conversation
	if err := st.p.Agterm.CloseChecked(ctx, st.p.Hub.Window, t.Session); err != nil {
		return fmt.Errorf("close the session of task %d: %w", t.ID, err)
	}
	if err := st.p.Store.Unopened(ctx, t.ID, "Its agent did not start with that conversation"); err != nil {
		return fmt.Errorf("pause task %d again: %w", t.ID, err)
	}
	return nil
}

// companions has a task whose conversation just became known, and each other one at work, told of the other. The store asks
// inside a write, so all it can ask for is made up here.
func (st *Starts) companions(ctx context.Context, t store.Task, conversation string, l *live.Look) (store.Companions, error) {
	all, err := st.p.Store.Tasks(ctx, st.p.Hub.Window)
	if err != nil {
		return store.Companions{}, fmt.Errorf("read the tasks: %w", err)
	}
	alive := map[int64]bool{}
	for _, other := range all {
		if other.ID == t.ID {
			other.Conversation, other.Pane = conversation, l.Sessions[t.Session].PaneID(agterm.Left)
		}
		lines, err := st.p.Store.Lines(ctx, st.p.Hub.Window, other.ID)
		if err != nil {
			return store.Companions{}, fmt.Errorf("read the lines of task %d: %w", other.ID, err)
		}
		alive[other.ID] = st.p.Rows.Alive(other, lines, l)
	}
	joins := t
	joins.ID, joins.Conversation = math.MaxInt64, conversation
	fresh := t.ID == 0 && st.p.Rows.Alive(joins, nil, l)
	return store.Companions{
		Alive: func(t store.Task) bool {
			known, ok := alive[t.ID]
			// a session that is being added gets its number inside the write
			return known || !ok && fresh
		},
		Note: func(to, about store.Task, joins bool) (text, brief string) {
			n := words.Neighbor{Joins: joins, Title: about.Title, Task: about.ID, Session: about.Session, Own: to.ID}
			if to.Project != about.Project {
				n.Project = st.p.Rows.NameOf(about.Project)
			}
			own := st.p.Words(to.Agent)
			text = own.Neighbor(n)
			return text, own.NeighborAgain(text)
		},
	}, nil
}

// rebrief asks another agent for the same as the brief that waits. A program can have the name that stands for a person,
// so the source alone does not tell what that was.
func (st *Starts) rebrief(t store.Task, name, waiting string) string {
	if t.Source != rows.SourceSession || waiting == st.p.Words(t.Agent).Joined() {
		return st.p.Words(name).Joined()
	}
	return st.p.Words(name).Followed()
}
