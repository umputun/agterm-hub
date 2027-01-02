package live

import (
	"context"
	"errors"
	"time"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/store"
)

// why a session cannot take a text now, in words for the user
const (
	ErrEnded        = store.RefusedError("That conversation ended")
	ErrNotListening = store.RefusedError("This session cannot get messages from here until you type one prompt in it")
	ErrUnheard      = store.RefusedError("Its session is open but not connected to agterm-hub yet. Restart the agent in it, with the same conversation")
	ErrReturning    = store.RefusedError("agterm-hub has just started. Try again in a moment")
	ErrStarting     = store.RefusedError("Its agent is still starting")
	ErrWaitsThere   = store.RefusedError("It is waiting for your answer there")
	ErrUnreadable   = store.RefusedError("Its session is open and cannot be read right now. Try again in a moment. If its agent has ended, close that session, and the task goes on in a new one")
)

const (
	// WaiterBackSeconds is the time from a start of the server until the waiting hooks found it.
	WaiterBackSeconds = 10.0

	waiterStartSeconds = 3.0 // from the end of a turn until its Stop hook waits
)

// Obstacle is why the session of a task cannot take a message now, nil when it can.
func (r *Reader) Obstacle(ctx context.Context, t store.Task, l *Look) error {
	if t.Conversation == "" && l.Sessions[t.Session] != nil {
		return ErrStarting
	}
	r.Hold(ctx, t.Session, l)
	s, ok := r.Find(t, l)
	if !ok {
		if t.Result > 0 && !r.Left(t, l) {
			return ErrUnreadable
		}
		if r.Unheard(t, l) {
			return ErrUnheard
		}
		return ErrEnded
	}
	turn, err := r.Turn(s.Agent, s.Conversation, false)
	if err != nil {
		return err
	}
	for _, o := range s.Reviews {
		if o.Later == 0 && o.Pane != agterm.Right {
			return ErrWaitsThere
		}
	}
	if r.Asks(ctx, t, s, turn) {
		return ErrWaitsThere
	}
	if !s.Agent.Takes(t.Pane, turn) {
		if r.Now() < r.p.Since+WaiterBackSeconds {
			return ErrReturning
		}
		return ErrNotListening
	}
	return nil
}

// Accept tells why the task's session cannot take a message, after it waited for a waiter that is about to start. his is
// for a text the user sends, which also goes to a session whose turn was cut off.
func (r *Reader) Accept(ctx context.Context, t store.Task, l *Look, his bool) error {
	for {
		why := r.Obstacle(ctx, t, l)
		if why == nil {
			return nil
		}
		s, ok := r.Find(t, l)
		if !ok || !errors.Is(why, ErrNotListening) && !errors.Is(why, ErrReturning) {
			return why
		}
		turn, err := r.Turn(s.Agent, s.Conversation, false)
		if err != nil {
			return err
		}
		if his && s.Agent.CutOff(t.Pane, turn, r.Now()) {
			// the delivery of mail clears the mark once the text is in the record, which can still refuse it
			return nil
		}
		if errors.Is(why, ErrNotListening) && r.Now() > turn.Ended+waiterStartSeconds {
			return why
		}
		if err := sleep(ctx, 200*time.Millisecond); err != nil {
			return err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
