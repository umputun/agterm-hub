package agents

import (
	"errors"
	"slices"
)

// ErrNotHeld is an answer to a question that does not wait any more: it was answered in its session, or that ended.
var ErrNotHeld = errors.New("the question is not open here any more")

// State is where the last turn of a conversation stands.
type State string

// states of a turn
const (
	None    State = "none"    // there was no turn yet
	Running State = "running" // it runs, or waits for an answer
	Ended   State = "ended"
	Stopped State = "stopped" // it was cut off
	Unknown State = "unknown" // its start is out of sight
)

// Cut is what cut a turn off.
type Cut string

// causes of a turn that was cut off
const (
	Interrupted Cut = "interrupted"
	APIError    Cut = "API error"
)

// Turn is the current or last turn of a conversation. Turns that only a note of the server started are left out of it.
// Its lists are shared with other callers and never changed.
type Turn struct {
	State   State
	Started float64 // 0 when its start is out of sight
	Ended   float64 // 0 while it runs
	Since   float64 // where the part of the conversation that was read begins, 0 for all of it
	Cut     Cut     // "" for a turn that was not cut off
	Failure string  // the start of the agent's own words of an API error, "" once it went on
	Noticed bool    // a note of the server was in the mail that started it

	Said   string // the last words of this turn, "" for none
	SaidAt float64
	Reply  string // the last words of the newest turn that is over
	Typed  []Text // what the user wrote, also before this turn, as far back as was read; oldest first

	Ask        *Ask            // the question dialog that is open
	Unanswered []Question      // of a dialog the user closed, which ended the turn
	Calls      []Call          // the other calls without a result, in the order they began
	Results    map[string]bool // the ids of the calls that have one
	ResultAt   float64         // when the newest result of this turn came, 0 for none
	PRs        []string        // links of the PRs the session opened or wrote to, sorted
}

// LastTyped is what the user wrote last, empty when that is out of sight.
func (t Turn) LastTyped() Text {
	if len(t.Typed) == 0 {
		return Text{}
	}
	return t.Typed[len(t.Typed)-1]
}

// Answered tells whether the call with this id has its result.
func (t Turn) Answered(id string) bool { return t.Results[id] }

// WentOn is whether what the agent itself waited with at a time is over: a result came since, and no call from before
// that time is still open. Without the start of its turn such a call can be out of sight.
func (t Turn) WentOn(at float64) bool {
	return t.State == Running && t.Ask == nil && at >= t.Started && t.ResultAt > at && !slices.ContainsFunc(t.Calls, func(c Call) bool { return c.At <= at })
}

// Text is something the user wrote to a session.
type Text struct {
	Text string
	At   float64
	Page bool // it came from the page, not from the session's own box
}

// Call is a call that has no result yet.
type Call struct {
	ID      string
	At      float64 // when it began
	Command string  // of a shell call, "" for any other
	// About is a sentence for a prompt about this call whose screen does not tell what asks, "" when there is none
	About string
	// Asks is the only question About belongs to, "" for any
	Asks string
}

// Shell is the one shell command a turn waits with, false when it cannot be told which call asks.
func (t Turn) Shell() (Call, bool) {
	if len(t.Calls) != 1 || t.Calls[0].Command == "" {
		return Call{}, false
	}
	return t.Calls[0], true
}

// Ask is an open question dialog.
type Ask struct {
	ID        string
	Context   string // what was said right before it
	Questions []Question
}

// Question is one question of a dialog.
type Question struct {
	Text    string
	Header  string
	Multi   bool
	Options []Option
}

// Option is one answer a question offers.
type Option struct {
	Label string
	About string
}

// Pending is a question dialog that can be answered from here while it stays usable in its terminal.
type Pending struct {
	ID        string // stays as it is for as long as the question waits
	Call      string // the id of its call as in Ask, "" until the agent told of it
	At        float64
	Questions []Question
}

// Answer is what the user picked for one question: options by their place from 0, words of their own, or both.
type Answer struct {
	Choices []int
	Text    string
}
