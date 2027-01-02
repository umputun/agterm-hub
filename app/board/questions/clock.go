package questions

import (
	"math"
	"sync"
	"time"
)

const (
	// how long a question can still show after its answer was given
	goneSeconds = 30
	// without a round for so long the Mac slept or the server was held up, and the user had no time to look
	gapSeconds = 10
)

// clockState is where the question of a task stands.
type clockState string

// ClockFailed is the state of a row's clock whose answer could not be given, so that the user has to.
const ClockFailed = "failed"

// states of a question
const (
	clockRuns   clockState = "running" // its time runs
	clockSends  clockState = "sending" // its answer is on its way, or was given and the question still shows
	clockWaits  clockState = "waits"   // it is the user's
	clockFailed clockState = ClockFailed
)

// taken gives the places of the options to take, none when the session is to decide by itself. marks says which options the
// session recommends, in its own order, and with several also which ones it ticked.
func taken(marks []bool, several bool) []int {
	res := []int{}
	for i, mark := range marks {
		if mark && (several || len(res) == 0) {
			res = append(res, i)
		}
	}
	return res
}

// taskClock is where the question of one task stands. Until is the wall time in seconds when a running clock ends, or by when
// a given answer has to show.
type taskClock struct {
	key   string // names the question
	state clockState
	until float64
}

// clocks holds the clock of each task on autopilot. Its lock decides who was first, an answer or the user.
type clocks struct {
	length func() time.Duration

	mu   sync.Mutex
	all  map[int64]*taskClock
	last float64
}

// startClocks makes clocks that run for length, which can change between two questions.
func startClocks(length func() time.Duration) *clocks {
	return &clocks{length: length, all: map[int64]*taskClock{}}
}

// tick begins a round. After a gap all times start again. now is wall time, since the monotonic one stands still in sleep.
func (c *clocks) tick(now float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gap := now - c.last; c.last != 0 && (gap < 0 || gap > gapSeconds) {
		for _, clock := range c.all {
			switch {
			case clock.state == clockRuns:
				clock.until = c.end(now)
			case clock.state == clockSends && !clock.handing():
				clock.until = now + goneSeconds
			}
		}
	}
	c.last = now
}

// keep gives the clock of a task's question after this round, a new one when the question is another one. goes is whether
// a new one may run.
func (c *clocks) keep(task int64, key string, goes bool, now float64) taskClock {
	c.mu.Lock()
	defer c.mu.Unlock()
	clock := c.all[task]
	switch {
	case clock == nil || clock.key != key && !clock.handing():
		clock = &taskClock{key: key, state: clockWaits}
		if goes {
			clock.state, clock.until = clockRuns, c.end(now)
		}
		c.all[task] = clock
	case clock.state == clockSends && now > clock.until:
		clock.state, clock.until = clockFailed, 0
	}
	return *clock
}

// drop forgets the clock of a task that asks nothing autopilot may answer.
func (c *clocks) drop(task int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if clock := c.all[task]; clock != nil && !clock.handing() {
		delete(c.all, task)
	}
}

// again gives a running clock its full time.
func (c *clocks) again(task int64, now float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if clock := c.all[task]; clock != nil && clock.state == clockRuns {
		clock.until = c.end(now)
	}
}

// now is the clock of a task as it stands, false without one.
func (c *clocks) now(task int64) (taskClock, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if clock := c.all[task]; clock != nil {
		return *clock, true
	}
	return taskClock{}, false
}

// sent ends what send began. A question that is still there some time after its answer was given waits for the user.
func (c *clocks) sent(task int64, now float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if clock := c.all[task]; clock != nil && clock.handing() {
		clock.until = now + goneSeconds
	}
}

// fail has a question wait for the user whose answer could not be given.
func (c *clocks) fail(task int64, key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if clock := c.all[task]; clock != nil && clock.key == key {
		clock.state, clock.until = clockFailed, 0
	}
}

// decide runs what depends on who was first, an answer or the user, while no clock changes. It must be short, and may only
// use the clocks through turn.
func (c *clocks) decide(what func(turn deciding) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return what(deciding{clocks: c})
}

// deciding is the clocks inside decide.
type deciding struct{ clocks *clocks }

// handing tells whether an answer to the task is on its way right now.
func (t deciding) handing(task int64) bool {
	clock := t.clocks.all[task]
	return clock != nil && clock.handing()
}

// answered tells whether it is too late to take the question of the task over.
func (t deciding) answered(task int64) bool {
	clock := t.clocks.all[task]
	return clock != nil && clock.state == clockSends
}

// goesOn tells whether the question of the task is to be answered without the user, or just was.
func (t deciding) goesOn(task int64) bool {
	clock := t.clocks.all[task]
	return clock != nil && (clock.state == clockRuns || clock.state == clockSends)
}

// letGo ends the clock of a question that waits for the user from now on, unless its answer is out.
func (t deciding) letGo(task int64) {
	if !t.answered(task) {
		delete(t.clocks.all, task)
	}
}

// send marks the answer to this very question as on its way, false when its time is not over. The user can have opened
// the task since the round that found it over.
func (t deciding) send(task int64, key string, now float64) bool {
	clock := t.clocks.all[task]
	if clock == nil || clock.key != key || clock.state != clockRuns || now < clock.until {
		return false
	}
	clock.state, clock.until = clockSends, math.Inf(1)
	return true
}

func (c *clocks) end(now float64) float64 { return now + c.length().Seconds() }

// handing tells whether the answer is on its way and has not arrived.
func (c *taskClock) handing() bool { return c.state == clockSends && math.IsInf(c.until, 1) }
