package questions

import (
	"context"
	"fmt"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	pilotLate = "Autopilot has answered this one already. The next one waits for you"
	errFlown  = store.RefusedError("Autopilot has answered it already")
)

// Switch is which questions autopilot may answer: the switch of the window, the choice of each task, and the clock of
// each question, which decides who was first.
type Switch struct {
	p      Params
	clocks *clocks
}

type switchStore interface {
	Autopilot(ctx context.Context, window string) (bool, error)
	SetAutopilot(ctx context.Context, window string, on bool) error
	AnswersItself(ctx context.Context, t store.Task) (bool, error)
	SetMark(ctx context.Context, m store.Mark, on bool) error
	Tasks(ctx context.Context, window string) ([]store.Task, error)
	Task(ctx context.Context, window string, id int64) (store.Task, error)
	Listed(ctx context.Context, window string, id int64) (store.Task, error)
	ChangeTask(ctx context.Context, id int64, ch store.Change) error
}

// OnPilot tells whether a task goes on by itself, by its own choice or else by the switch of the window.
func (sw *Switch) OnPilot(ctx context.Context, task int64) (bool, error) {
	t, err := sw.p.Store.Task(ctx, sw.p.Hub.Window, task)
	if err != nil {
		return false, store.IgnoreMissing(err)
	}
	if t.Pilot != 0 {
		return t.Pilot > 0, nil
	}
	on, err := sw.p.Store.Autopilot(ctx, sw.p.Hub.Window)
	if err != nil {
		return false, fmt.Errorf("read the switch of autopilot: %w", err)
	}
	return on, nil
}

// StopClock ends the clock over the question a task has, whose answer somebody else gives. The switch of autopilot stays.
func (sw *Switch) StopClock(task int64) error {
	return sw.clocks.decide(func(turn deciding) error {
		if turn.answered(task) {
			return errFlown
		}
		turn.letGo(task)
		return nil
	})
}

// choose sets one task on autopilot or has it ask the user, and tells whether that came too late for the question it has.
func (sw *Switch) choose(ctx context.Context, task int64, on bool) (late bool, err error) {
	t, err := sw.p.Store.Listed(ctx, sw.p.Hub.Window, task)
	if err != nil {
		return false, err
	}
	err = sw.clocks.decide(func(turn deciding) error {
		choice := 1
		if !on {
			choice = -1
			sent, e := sw.p.Store.AnswersItself(ctx, t)
			if e != nil {
				return fmt.Errorf("read the answer of autopilot: %w", e)
			}
			late = sent || turn.answered(t.ID)
		}
		if err = sw.p.Store.ChangeTask(ctx, t.ID, store.Change{Pilot: &choice}); err != nil {
			return fmt.Errorf("choose autopilot for task %d: %w", t.ID, err)
		}
		if !on {
			turn.letGo(t.ID)
		}
		return nil
	})
	return late, err
}

// FreshRow is a row with what the user chose since it was made. The row itself is never changed.
func (sw *Switch) FreshRow(ctx context.Context, r *rows.Row) (*rows.Row, error) {
	t, err := sw.p.Store.Task(ctx, sw.p.Hub.Window, r.ID)
	if err != nil {
		return r, store.IgnoreMissing(err)
	}
	clock := r.Clock
	if clock != nil && clock.State == string(clockRuns) {
		on, err := sw.OnPilot(ctx, r.ID)
		if err != nil {
			return r, err
		}
		switch now, ok := sw.clocks.now(r.ID); {
		case !on:
			clock = nil
		case ok && now.state == clockRuns && now.until != clock.Until:
			clock = &rows.Clock{State: clock.State, Until: now.until, Choice: clock.Choice}
		}
	}
	if t.Pilot == r.Pilot && clock == r.Clock {
		return r, nil
	}
	res := *r
	res.Pilot, res.Clock = t.Pilot, clock
	return &res, nil
}

// SwitchPilot turns autopilot on or off for all tasks that have no choice of their own.
func (sw *Switch) SwitchPilot(ctx context.Context, on bool) error {
	defer sw.p.Board.Wake()
	return sw.clocks.decide(func(turn deciding) error {
		if err := sw.p.Store.SetAutopilot(ctx, sw.p.Hub.Window, on); err != nil {
			return fmt.Errorf("switch autopilot: %w", err)
		}
		if on {
			return nil
		}
		all, err := sw.p.Store.Tasks(ctx, sw.p.Hub.Window)
		if err != nil {
			return fmt.Errorf("read the tasks: %w", err)
		}
		for _, t := range all {
			if t.Pilot == 0 {
				turn.letGo(t.ID)
			}
		}
		return nil
	})
}

// ConfirmPilot keeps that the user read what autopilot does.
func (sw *Switch) ConfirmPilot(ctx context.Context) error {
	return sw.p.Store.SetMark(ctx, store.MarkAutopilot, true)
}

// ChoosePilot sets one task on autopilot or has it ask the user, and tells whether that came too late.
func (sw *Switch) ChoosePilot(ctx context.Context, task int64, on bool) (late bool, err error) {
	defer sw.p.Board.Wake()
	return sw.choose(ctx, task, on)
}

// ChoosePilots does so for the tasks the user picked, and gives those it came too late for or that are gone.
func (sw *Switch) ChoosePilots(ctx context.Context, picked []int64, on bool) []tasks.Refusal {
	defer sw.p.Board.Wake()
	res := []tasks.Refusal{}
	for _, id := range picked {
		late, err := sw.choose(ctx, id, on)
		switch {
		case err != nil:
			res = append(res, tasks.Refusal{Task: id, Error: err.Error()})
		case late:
			res = append(res, tasks.Refusal{Task: id, Error: pilotLate})
		}
	}
	return res
}

// TakeOver has a task ask the user from now on, when its question has a clock that runs. Without one nothing changes.
func (sw *Switch) TakeOver(task int64) {
	defer sw.p.Board.Wake()
	ctx := context.Background()
	err := sw.clocks.decide(func(turn deciding) error {
		if !turn.goesOn(task) {
			return nil
		}
		asks := -1
		if err := sw.p.Store.ChangeTask(ctx, task, store.Change{Pilot: &asks}); err != nil {
			return fmt.Errorf("take task %d over: %w", task, err)
		}
		turn.letGo(task)
		return nil
	})
	if err != nil {
		log.Printf("[WARN] %v", err)
	}
}

// RestartClock gives the question of a task the user opened its full time.
func (sw *Switch) RestartClock(task int64) {
	sw.clocks.again(task, sw.p.Live.Now())
}
