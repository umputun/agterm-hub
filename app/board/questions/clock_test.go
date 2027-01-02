package questions

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const length = 10

func newClocks() *clocks { return startClocks(func() time.Duration { return length * time.Second }) }

func running(t *testing.T, c *clocks, now float64) {
	t.Helper()
	assert.Equal(t, taskClock{"q", clockRuns, now + length}, c.keep(1, "q", true, now))
}

func ask(c *clocks, what func(turn deciding) bool) (res bool) {
	_ = c.decide(func(turn deciding) error { res = what(turn); return nil })
	return res
}

func send(c *clocks, key string, now float64) bool {
	return ask(c, func(turn deciding) bool { return turn.send(1, key, now) })
}

func answered(c *clocks) bool { return ask(c, func(turn deciding) bool { return turn.answered(1) }) }

func TestPick(t *testing.T) {
	tests := []struct {
		name    string
		marks   []bool
		several bool
		want    []int
	}{
		{"the first one is recommended", []bool{true, false}, false, []int{0}},
		{"a later one is", []bool{false, true}, false, []int{1}},
		{"two are", []bool{true, true}, false, []int{0}},
		{"none is", []bool{false, false}, false, []int{}},
		{"no options", nil, false, []int{}},
		{"ticked ones of several", []bool{false, true, true}, true, []int{1, 2}},
		{"nothing ticked of several", []bool{false, false}, true, []int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, taken(tt.marks, tt.several)) })
	}
}

func TestClocks_TheTimeStartsOnce(t *testing.T) {
	c := newClocks()
	running(t, c, 100)
	assert.InDelta(t, 100+length, c.keep(1, "q", true, 105).until, 0)
}

func TestClocks_AQuestionOfTheUserGetsNoTime(t *testing.T) {
	c := newClocks()
	assert.Equal(t, taskClock{"q", clockWaits, 0}, c.keep(1, "q", false, 100))
	assert.False(t, send(c, "q", 200))
}

func TestClocks_AnotherQuestionStartsAnew(t *testing.T) {
	c := newClocks()
	running(t, c, 100)
	assert.Equal(t, taskClock{"next", clockRuns, 105 + length}, c.keep(1, "next", true, 105))
	assert.False(t, send(c, "q", 200))
}

func TestClocks_AGapStartsTheTimeAgain(t *testing.T) {
	tests := []struct {
		name      string
		now, want float64
	}{
		{"the next round", 101.5, 100}, {"a slow one", 100 + gapSeconds, 100}, {"after sleep", 500, 500}, {"the time was set back", 50, 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newClocks()
			c.tick(100)
			running(t, c, 100)
			c.tick(tt.now)
			clock, ok := c.now(1)
			require.True(t, ok)
			assert.InDelta(t, tt.want+length, clock.until, 0)
		})
	}
}

func TestClocks_AgainGivesTheFullTime(t *testing.T) {
	c := newClocks()
	c.again(1, 100)
	_, ok := c.now(1)
	assert.False(t, ok)
	running(t, c, 100)
	c.again(1, 105)
	assert.False(t, send(c, "q", 104+length))
	assert.True(t, send(c, "q", 105+length))
}

func TestClocks_AnAnsweredQuestionCannotBeTakenOver(t *testing.T) {
	c := newClocks()
	running(t, c, 100)
	assert.False(t, answered(c))
	require.True(t, send(c, "q", 100+length))
	assert.True(t, answered(c))
	_ = c.decide(func(turn deciding) error { turn.letGo(1); return nil })
	assert.True(t, ask(c, func(turn deciding) bool { return turn.handing(1) }))
	c.sent(1, 131)
	assert.True(t, answered(c))
	assert.False(t, ask(c, func(turn deciding) bool { return turn.handing(1) }))
	c.keep(1, "q", true, 132+goneSeconds)
	assert.False(t, answered(c))
}

func TestClocks_AGivenAnswerDoesNotWaitForATimeThatWasSetBack(t *testing.T) {
	c := newClocks()
	c.tick(5000)
	running(t, c, 5000)
	require.True(t, send(c, "q", 5030))
	c.sent(1, 5030)
	c.tick(100)
	assert.Equal(t, taskClock{"q", clockFailed, 0}, c.keep(1, "q", true, 101+goneSeconds))
}

func TestClocks_GoesOnOnlyWhileItRuns(t *testing.T) {
	for _, goes := range []bool{true, false} {
		c := newClocks()
		assert.False(t, ask(c, func(turn deciding) bool { return turn.goesOn(1) }))
		c.keep(1, "q", goes, 100)
		assert.Equal(t, goes, ask(c, func(turn deciding) bool { return turn.goesOn(1) }))
		_ = c.decide(func(turn deciding) error { turn.letGo(1); return nil })
		_, ok := c.now(1)
		assert.False(t, ok)
	}
}

func TestClocks_OneAnswerGoesOutOnce(t *testing.T) {
	c := newClocks()
	running(t, c, 100)
	assert.False(t, send(c, "other", 200))
	assert.True(t, send(c, "q", 200))
	assert.False(t, send(c, "q", 200))
}

func TestClocks_AnAnswerOnItsWayIsNotForgotten(t *testing.T) {
	c := newClocks()
	c.tick(100)
	running(t, c, 100)
	require.True(t, send(c, "q", 200))
	c.drop(1)
	c.tick(900)
	assert.Equal(t, taskClock{"q", clockSends, math.Inf(1)}, c.keep(1, "next", true, 900))
}

func TestClocks_AfterTheAnswer(t *testing.T) {
	tests := []struct {
		name  string
		given bool
		key   string
		now   float64
		want  clockState
	}{
		{"it shows as sent until the question is gone", true, "q", 140 + goneSeconds, clockSends},
		{"one that does not go away waits for the user", true, "q", 141 + goneSeconds, clockFailed},
		{"the next question has a clock of its own", true, "next", 141, clockRuns},
		{"a failed one waits for the user", false, "q", 141, clockFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newClocks()
			running(t, c, 100)
			require.True(t, send(c, "q", 120))
			if tt.given {
				c.sent(1, 140)
			} else {
				c.fail(1, "q")
			}
			assert.Equal(t, tt.want, c.keep(1, tt.key, true, tt.now).state)
		})
	}
}

func TestClocks_AFailedAnswerGetsNoSecondTry(t *testing.T) {
	c := newClocks()
	running(t, c, 100)
	require.True(t, send(c, "q", 120))
	c.fail(1, "another")
	assert.True(t, answered(c))
	c.fail(1, "q")
	assert.Equal(t, taskClock{"q", clockFailed, 0}, c.keep(1, "q", true, 145))
	assert.False(t, send(c, "q", 300))
	c.drop(1)
	_, ok := c.now(1)
	assert.False(t, ok)
}
