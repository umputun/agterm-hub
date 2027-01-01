package transcript

import (
	"encoding/json"
	"slices"
	"strings"
)

// State is where the last turn of a session stands.
type State string

// states of a turn
const (
	None    State = "none"    // there was no turn yet
	Running State = "running" // it runs, or waits for an answer
	Ended   State = "ended"
	Stopped State = "stopped" // it was cut off, and no Stop hook ran
	Unknown State = "unknown" // its start is out of sight
)

// Cut is what cut a turn off.
type Cut string

// causes of a turn that was cut off
const (
	Interrupted Cut = "interrupted"
	APIError    Cut = "API error"
)

// Turn is what a log says about the current or last turn of its session. Turns that only a note of the server started
// are left out of it. Its lists are shared with other callers and never changed.
type Turn struct {
	State   State
	Started float64 // 0 when its start is out of sight
	Ended   float64 // 0 while it runs
	Since   float64 // where the part of the log that was read begins, 0 for a log read whole
	Cut     Cut     // "" for a turn that was not cut off
	Failure string  // the start of Claude Code's own words of an API error, "" once its Claude went on
	Noticed bool    // a note of the server was in the mail that started it

	Said   string // the last words of this turn, "" for none
	SaidAt float64
	Reply  string // the last words of the newest turn that is over
	Typed  []Text // what the user wrote, also before this turn, as far back as the log was read; oldest first

	Ask        *Ask       // the question dialog that is open
	Unanswered []Question // of a dialog the user closed, which ended the turn
	Calls      []Call     // the other calls without a result, in the order they began
	ResultAt   float64    // when the newest result of this turn came, 0 for none
	PRs        []string   // links of the PRs the session opened or wrote to, sorted

	results map[string]bool
}

// LastTyped is what the user wrote last, empty when that is out of sight.
func (t Turn) LastTyped() Text {
	if len(t.Typed) == 0 {
		return Text{}
	}
	return t.Typed[len(t.Typed)-1]
}

// Answered tells whether the call with this id has its result.
func (t Turn) Answered(id string) bool { return t.results[id] }

// WentOn is whether what the Claude itself waited with at a time is over: a result came since, and no call from before
// that time is still open. Without the start of its turn such a call can be out of sight.
func (t Turn) WentOn(at float64) bool {
	return t.State == Running && t.Ask == nil && at >= t.Started && t.ResultAt > at && !slices.ContainsFunc(t.Calls, func(c Call) bool { return c.At <= at })
}

// Call is a tool call.
type Call struct {
	ID    string
	Name  string
	At    float64        // when it began
	Input map[string]any // texts over 8000 characters are cut, but for a command
}

// Command is the command of a shell call, "" for any other.
func (c Call) Command() string {
	res, _ := c.Input["command"].(string)
	return res
}

// Ask is an open question dialog.
type Ask struct {
	ID        string
	Context   string // what was said right before it
	Questions []Question
}

// Question is one question of a dialog.
type Question struct {
	Text    string   `json:"question"`
	Header  string   `json:"header"`
	Multi   bool     `json:"multiSelect"`
	Options []Option `json:"options"`
}

// Option is one answer a question offers.
type Option struct {
	Label string `json:"label"`
	About string `json:"description"`
}

// Asked is a question as a hook reported it, since Claude Code can write its row only together with the answer.
type Asked struct {
	ID    string
	At    float64
	Input json.RawMessage // what the call was given
}

// call is the reported question as the call its row will have.
func (a *Asked) call() *Call { return input(a.Input).call(a.ID, toolAsk) }

// questions are those of a call for a dialog.
func (c *Call) questions() []Question {
	data, err := json.Marshal(c.Input)
	if err != nil {
		return nil
	}
	var in struct {
		Questions []Question `json:"questions"`
	}
	if err := json.Unmarshal(data, &in); err != nil && !onlyTypes(err) {
		return nil
	}
	for i := range in.Questions {
		if in.Questions[i].Options == nil {
			in.Questions[i].Options = []Option{}
		}
	}
	return in.Questions
}

// folder makes a turn of events.
type folder struct {
	turn    Turn
	open    []*Call
	said    []string          // since the last call
	lead    map[string]string // what was said right before each call
	refused []Question        // of the dialog whose result is the last thing that came
	last    State             // Running after a start, Ended after an end
}

// turnOf reads the last turn from events without notices. cut says that the log begins before them.
func turnOf(events []event, cut bool, asked *Asked) Turn {
	f := folder{turn: Turn{results: map[string]bool{}}, lead: map[string]string{}, last: None}
	for _, e := range events {
		if cut && f.turn.Since == 0 {
			f.turn.Since = e.at
		}
		f.add(e)
	}
	if asked != nil {
		f.report(asked, cut)
	}
	return f.done(cut)
}

func (f *folder) add(e event) {
	t := &f.turn
	if e.typed != nil {
		t.Typed = append(t.Typed, *e.typed)
	}
	if e.starts {
		t.Started, t.Noticed, t.Ended, t.Cut, t.Failure, t.Said, t.SaidAt, t.Unanswered = e.at, e.noted, 0, "", "", "", 0, nil
		t.ResultAt = 0
		f.open, f.said, f.refused, f.last = nil, nil, nil, Running
	}
	if e.ended {
		t.Ended, f.open, f.last = e.at, nil, Ended
	}
	if e.claude {
		f.refused, t.Failure = nil, ""
		// after a new login Claude Code tries a failed turn again, and no prompt says so
		if t.Cut == APIError {
			t.Cut, t.Ended, f.last = "", 0, None
			if t.Started > 0 {
				f.last = Running
			}
		}
	}
	for _, p := range e.parts {
		f.part(p, e.at)
	}
}

func (f *folder) part(p part, at float64) {
	t := &f.turn
	switch p.kind {
	case partSaid:
		t.Said, t.SaidAt = p.text, at
		f.said = append(f.said, p.text)
	case partBegun:
		if f.find(p.call.ID) < 0 {
			f.open = append(f.open, p.call)
		}
	case partCall:
		f.lead[p.call.ID], f.said = strings.Join(f.said, "\n\n"), nil
		f.put(*p.call)
	case partResult:
		t.results[p.id], t.ResultAt, f.refused = true, max(t.ResultAt, at), nil
		i := f.find(p.id)
		if i < 0 {
			return
		}
		if f.open[i].Name == toolAsk && p.failed {
			f.refused = f.open[i].questions()
		}
		f.open = append(f.open[:i:i], f.open[i+1:]...)
	case partFailed:
		t.Cut, t.Ended, t.Failure = APIError, at, p.text
	case partCut, partCutAsked:
		t.Cut, t.Ended, f.open = Interrupted, at, nil
		// a check that refuses a question fails its call too, and this end only follows one that was on screen
		if p.kind == partCutAsked {
			t.Unanswered = f.refused
		}
	}
}

// put has a call open. One that is open already began with its first row.
func (f *folder) put(call Call) {
	i := f.find(call.ID)
	if i < 0 {
		f.open = append(f.open, &call)
		return
	}
	call.At = f.open[i].At
	f.open[i] = &call
}

func (f *folder) find(id string) int {
	for i, c := range f.open {
		if c.ID == id {
			return i
		}
	}
	return -1
}

// report adds a question that has no row yet. The report outlives the answer, whose row can be out of sight only in a part
// of the log that begins after the question.
func (f *folder) report(asked *Asked, cut bool) {
	t := &f.turn
	if t.results[asked.ID] || cut && t.Since == 0 || asked.At <= max(t.Started, t.Ended, t.Since) {
		return
	}
	if f.find(asked.ID) < 0 {
		f.open = append(f.open, asked.call())
	}
	if _, ok := f.lead[asked.ID]; !ok {
		f.lead[asked.ID] = strings.Join(f.said, "\n\n")
	}
}

func (f *folder) done(cut bool) Turn {
	t := f.turn
	t.State = f.state(cut)
	if t.State != Running && t.State != Unknown {
		return t
	}
	// what a session writes as it begins can push the first prompt out of sight, and a call without a result waits all the same
	for _, c := range f.open {
		if c.Name == toolAsk {
			t.Ask = &Ask{ID: c.ID, Context: f.lead[c.ID], Questions: c.questions()}
			continue
		}
		t.Calls = append(t.Calls, *c)
	}
	return t
}

func (f *folder) state(cut bool) State {
	switch {
	case f.last == Ended:
		return Ended
	case f.turn.Cut != "":
		return Stopped
	case f.last == Running:
		return Running
	case cut:
		return Unknown
	}
	return None
}
