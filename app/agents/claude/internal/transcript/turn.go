package transcript

import (
	"encoding/json"
	"strings"

	"github.com/umputun/agterm-hub/app/agents"
)

// Asked is a question as a hook reported it, since Claude Code can write its row only together with the answer.
type Asked struct {
	ID    string
	At    float64
	Input json.RawMessage // what the call was given
}

// call is the reported question as the call its row will have.
func (a *Asked) call() *call { return input(a.Input).call(a.ID, toolAsk) }

// questionsOf are those of a call for a dialog.
func questionsOf(c *call) []agents.Question {
	data, err := json.Marshal(c.Input)
	if err != nil {
		return nil
	}
	return Questions(data)
}

// Questions are those in what a call for a dialog was given.
func Questions(data json.RawMessage) []agents.Question {
	var in struct {
		Questions []struct {
			Text    string `json:"question"`
			Header  string `json:"header"`
			Multi   bool   `json:"multiSelect"`
			Options []struct {
				Label string `json:"label"`
				About string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(data, &in); err != nil && !onlyTypes(err) {
		return nil
	}
	if in.Questions == nil {
		return nil
	}
	res := make([]agents.Question, 0, len(in.Questions))
	for _, q := range in.Questions {
		options := make([]agents.Option, 0, len(q.Options))
		for _, o := range q.Options {
			options = append(options, agents.Option{Label: o.Label, About: o.About})
		}
		res = append(res, agents.Question{Text: q.Text, Header: q.Header, Multi: q.Multi, Options: options})
	}
	return res
}

// folder makes a turn of events.
type folder struct {
	turn    agents.Turn
	open    []*call
	said    []string          // since the last call
	lead    map[string]string // what was said right before each call
	refused []agents.Question // of the dialog whose result is the last thing that came
	last    agents.State      // Running after a start, Ended after an end
}

// turnOf reads the last turn from events without notices. cut says that the log begins before them.
func turnOf(events []event, cut bool, asked *Asked) agents.Turn {
	f := folder{turn: agents.Turn{Results: map[string]bool{}}, lead: map[string]string{}, last: agents.None}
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
		f.open, f.said, f.refused, f.last = nil, nil, nil, agents.Running
	}
	if e.ended {
		t.Ended, f.open, f.last = e.at, nil, agents.Ended
	}
	if e.claude {
		f.refused, t.Failure = nil, ""
		// after a new login Claude Code tries a failed turn again, and no prompt says so
		if t.Cut == agents.APIError {
			t.Cut, t.Ended, f.last = "", 0, agents.None
			if t.Started > 0 {
				f.last = agents.Running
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
		t.Results[p.id], t.ResultAt, f.refused = true, max(t.ResultAt, at), nil
		i := f.find(p.id)
		if i < 0 {
			return
		}
		if f.open[i].Name == toolAsk && p.failed {
			f.refused = questionsOf(f.open[i])
		}
		f.open = append(f.open[:i:i], f.open[i+1:]...)
	case partFailed:
		t.Cut, t.Ended, t.Failure = agents.APIError, at, p.text
	case partCut, partCutAsked:
		t.Cut, t.Ended, f.open = agents.Interrupted, at, nil
		// a check that refuses a question fails its call too, and this end only follows one that was on screen
		if p.kind == partCutAsked {
			t.Unanswered = f.refused
		}
	}
}

// put has a call open. One that is open already began with its first row.
func (f *folder) put(c call) {
	i := f.find(c.ID)
	if i < 0 {
		f.open = append(f.open, &c)
		return
	}
	c.At = f.open[i].At
	f.open[i] = &c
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
	if t.Results[asked.ID] || cut && t.Since == 0 || asked.At <= max(t.Started, t.Ended, t.Since) {
		return
	}
	if f.find(asked.ID) < 0 {
		f.open = append(f.open, asked.call())
	}
	if _, ok := f.lead[asked.ID]; !ok {
		f.lead[asked.ID] = strings.Join(f.said, "\n\n")
	}
}

func (f *folder) done(cut bool) agents.Turn {
	t := f.turn
	t.State = f.state(cut)
	if t.State != agents.Running && t.State != agents.Unknown {
		return t
	}
	// what a session writes as it begins can push the first prompt out of sight, and a call without a result waits all the same
	for _, c := range f.open {
		if c.Name == toolAsk {
			t.Ask = &agents.Ask{ID: c.ID, Context: f.lead[c.ID], Questions: questionsOf(c)}
			continue
		}
		t.Calls = append(t.Calls, c.pending())
	}
	return t
}

func (f *folder) state(cut bool) agents.State {
	switch {
	case f.last == agents.Ended:
		return agents.Ended
	case f.turn.Cut != "":
		return agents.Stopped
	case f.last == agents.Running:
		return agents.Running
	case cut:
		return agents.Unknown
	}
	return agents.None
}
