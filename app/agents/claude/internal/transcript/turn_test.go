package transcript

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agents"
)

func turnFrom(t *testing.T, cut bool, asked *Asked, rows ...fields) agents.Turn {
	t.Helper()
	return turnOf(withoutNotices(eventsOf(t, rows...)), cut, asked)
}

func calls(t agents.Turn) []string {
	res := make([]string, 0, len(t.Calls))
	for _, c := range t.Calls {
		res = append(res, c.ID+" "+c.Command)
	}
	return res
}

func asks(t agents.Turn) []string {
	res := []string{}
	if t.Ask != nil {
		for _, q := range t.Ask.Questions {
			res = append(res, q.Text)
		}
	}
	return res
}

func TestTurn_Running(t *testing.T) {
	rows := []fields{endedAt(0), userAt(1, "fix the bug"), claudeAt(2, callBlock("a", "Bash", fields{"command": "go test"}), callBlock("b", "Read", fields{"file_path": "/x"})),
		resultAt(3, "a", false), saidAt(4, "tests pass")}
	got := turnFrom(t, false, nil, rows...)
	assert.Equal(t, agents.Running, got.State)
	assert.Equal(t, []agents.Text{{Text: "fix the bug", At: base + 1}}, got.Typed)
	assert.Equal(t, []any{"tests pass", base + 4.0, base + 1.0, 0.0}, []any{got.Said, got.SaidAt, got.Started, got.Ended})
	assert.Equal(t, []string{"b "}, calls(got))
	assert.True(t, got.Answered("a"))
	assert.False(t, got.Answered("b"))

	got = turnFrom(t, false, nil, append(slices.Clip(rows), userAt(5, "next task"))...)
	assert.Equal(t, []any{"", 0.0}, []any{got.Said, got.SaidAt})
	assert.Equal(t, "next task", got.LastTyped().Text)
	assert.Len(t, got.Typed, 2)
}

func TestTurn_Ended(t *testing.T) {
	got := turnFrom(t, false, nil, userAt(0, "do it"), saidAt(1, "Done."), endedAt(2))
	assert.Equal(t, []any{agents.Ended, base + 2.0, "Done.", agents.Cut("")}, []any{got.State, got.Ended, got.Said, got.Cut})
}

func TestTurn_BuiltInCommandStartsNone(t *testing.T) {
	got := turnFrom(t, false, nil, userAt(0, "do it"), endedAt(1), userAt(2, "<command-name>/model</command-name>"))
	assert.Equal(t, []any{agents.Ended, "do it"}, []any{got.State, got.LastTyped().Text})
}

func TestTurn_CallThatOnlyStartedIsOpen(t *testing.T) {
	begun := rowAt(1, "call-started", fields{"toolUseId": "a", "name": "Bash", "input": fields{"command": "go test"}})
	other := claudeAt(2, callBlock("b", "Read", fields{}))
	call := claudeAt(3, callBlock("a", "Bash", fields{"command": "go test"}))
	for name, tt := range map[string]struct {
		rows []fields
		want []string
	}{
		"only started":           {[]fields{begun}, []string{"a go test"}},
		"with its row":           {[]fields{begun, other, call}, []string{"a go test", "b "}},
		"with its result":        {[]fields{begun, call, resultAt(4, "a", false)}, []string{}},
		"in a turn that is over": {[]fields{begun, endedAt(4)}, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, calls(turnFrom(t, false, nil, append([]fields{userAt(0, "fix it")}, tt.rows...)...)))
		})
	}
}

// a permission that timed out runs no hook, and its session counted as one that waits.
func TestTurn_WentOn(t *testing.T) {
	ask := claudeAt(2, callBlock("a", "Bash", fields{"command": "make"}), callBlock("b", "Read", fields{}))
	next := claudeAt(6, callBlock("c", "Bash", fields{"command": "ls"}))
	begun := rowAt(2, "call-started", fields{"toolUseId": "b", "name": "Read", "input": fields{}})
	late := claudeAt(6, callBlock("b", "Read", fields{}))
	for name, tt := range map[string]struct {
		rows []fields
		want bool
	}{
		"it waits":                       {[]fields{ask}, false},
		"the call beside it ended":       {[]fields{ask, resultAt(5, "b", false)}, false},
		"the row of a call came late":    {[]fields{begun, claudeAt(2, callBlock("a", "Bash", fields{})), resultAt(5, "a", true), late}, false},
		"both ended":                     {[]fields{ask, resultAt(5, "b", false), resultAt(5, "a", true)}, true},
		"the next call runs":             {[]fields{ask, resultAt(5, "b", false), resultAt(5, "a", true), next}, true},
		"a question beside it is open":   {[]fields{ask, claudeAt(3, callBlock("q", toolAsk, fields{})), resultAt(5, "b", false), resultAt(5, "a", true)}, false},
		"another turn began":             {[]fields{ask, resultAt(5, "b", false), resultAt(5, "a", true), userAt(6, "and this"), next, resultAt(7, "c", false)}, false},
		"the results are from before it": {[]fields{ask, resultAt(3, "b", false), resultAt(3, "a", false)}, false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, turnFrom(t, false, nil, append([]fields{userAt(0, "fix it")}, tt.rows...)...).WentOn(base+4))
		})
	}
	assert.False(t, turnFrom(t, true, nil, resultAt(5, "b", false)).WentOn(base+4), "its start is out of sight")
}

func TestTurn_OpenQuestions(t *testing.T) {
	ask := callBlock("q", "AskUserQuestion", fields{"questions": []any{
		fields{"question": "Rebase?", "header": "Git", "options": []any{fields{"label": "Yes", "description": "rewrites history"}, fields{"label": "No"}}},
		fields{"question": "Which?", "header": "Pick", "multiSelect": true}}})
	rows := []fields{userAt(0, "go"), claudeAt(1, textBlock("checking history"), callBlock("b", "Bash", fields{"command": "git log"})), resultAt(2, "b", false),
		saidAt(3, "the branch is behind."), claudeAt(4, textBlock("two ways to fix it."), ask)}
	got := turnFrom(t, false, nil, rows...)
	assert.Equal(t, &agents.Ask{ID: "q", Context: "the branch is behind.\n\ntwo ways to fix it.", Questions: []agents.Question{
		{Text: "Rebase?", Header: "Git", Options: []agents.Option{{Label: "Yes", About: "rewrites history"}, {Label: "No"}}},
		{Text: "Which?", Header: "Pick", Multi: true, Options: []agents.Option{}}}}, got.Ask)
	assert.Empty(t, got.Calls)

	got = turnFrom(t, false, nil, append(slices.Clip(rows), resultAt(5, "q", false))...)
	assert.Nil(t, got.Ask)
	assert.True(t, got.Answered("q"))
}

func TestTurn_QuestionAHookReported(t *testing.T) {
	asked := &Asked{ID: "q", At: base + 10, Input: json.RawMessage(`{"questions":[{"question":"Merge it?","options":[{"label":"Yes"}]}]}`)}
	starts, says, asking := userAt(1, "fix"), saidAt(8, "It is fixed."), claudeAt(9, askBlock("Merge it?"))
	tests := []struct {
		name string
		rows []fields
		cut  bool
		open bool
	}{
		{"only reported", []fields{starts, says}, false, true},
		{"in the log too", []fields{starts, says, asking}, false, true},
		{"beside the end of another call", []fields{starts, says, resultAt(12, "other", false)}, false, true},
		{"answered", []fields{starts, says, asking, resultAt(20, "q", false)}, false, false},
		{"answered with its row out of sight", []fields{resultAt(12, "other", false)}, true, false},
		{"answered before a part without times", []fields{{"type": "assistant"}}, true, false},
		{"closed", []fields{starts, says, userAt(20, "[Request interrupted by user]")}, false, false},
		{"the turn ended", []fields{starts, says, endedAt(20)}, false, false},
		{"another turn", []fields{starts, says, userAt(20, "next")}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := turnFrom(t, tt.cut, asked, tt.rows...)
			if !tt.open {
				assert.Nil(t, got.Ask)
				return
			}
			assert.Equal(t, &agents.Ask{ID: "q", Context: "It is fixed.", Questions: []agents.Question{{Text: "Merge it?", Options: []agents.Option{{Label: "Yes"}}}}}, got.Ask)
		})
	}
}

func TestTurn_QuestionClosedWithoutAnAnswer(t *testing.T) {
	ask, refused := claudeAt(1, askBlock("Merge?")), resultAt(2, "q", true)
	cut, closed := userAt(4, []any{textBlock("[Request interrupted by user]")}), userAt(4, []any{textBlock("[Request interrupted by user for tool use]")})
	for name, tt := range map[string]struct {
		rows []fields
		want bool
	}{
		"closed":                           {[]fields{refused, closed}, true},
		"refused by a check":               {[]fields{refused, cut}, false},
		"another call after a refused one": {[]fields{refused, saidAt(3, "Then this."), closed}, false},
		"a turn after it":                  {[]fields{refused, closed, userAt(5, "go on")}, false},
		"answered":                         {[]fields{resultAt(2, "q", false), closed}, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := turnFrom(t, false, nil, append([]fields{userAt(0, "fix"), ask}, tt.rows...)...)
			if !tt.want {
				assert.Empty(t, got.Unanswered)
				return
			}
			assert.Equal(t, []agents.Question{{Text: "Merge?", Options: []agents.Option{{Label: "Yes"}}}}, got.Unanswered)
			assert.Equal(t, []any{agents.Stopped, agents.Interrupted, base + 4.0}, []any{got.State, got.Cut, got.Ended})
		})
	}
}

func TestTurn_NewOneDropsWhatTheLastOneSaid(t *testing.T) {
	got := turnFrom(t, false, nil, userAt(0, "one"), saidAt(1, "One is done"), endedAt(2), userAt(3, "two"), userAt(4, "[Request interrupted by user]"))
	assert.Equal(t, []any{agents.Stopped, agents.Interrupted, "two", "", base + 4.0}, []any{got.State, got.Cut, got.LastTyped().Text, got.Said, got.Ended})
}

func TestTurn_CutOffByAnAPIError(t *testing.T) {
	failed := saidAt(2, "API Error: overloaded\nTry again later")
	failed["isApiErrorMessage"] = true
	got := turnFrom(t, false, nil, userAt(0, "go"), saidAt(1, "I look"), failed)
	assert.Equal(t, []any{agents.Stopped, agents.APIError, base + 2.0, "API Error: overloaded"}, []any{got.State, got.Cut, got.Ended, got.Failure})
	long := saidAt(2, strings.Repeat("ä", 5000))
	long["isApiErrorMessage"] = true
	assert.Equal(t, strings.Repeat("ä", failureMax-1)+"…", turnFrom(t, false, nil, userAt(0, "go"), long).Failure)
	assert.Empty(t, turnFrom(t, false, nil, userAt(0, "go"), failed, saidAt(2, "Done"), endedAt(2)).Failure, "it went on")
	assert.Empty(t, turnFrom(t, false, nil, userAt(0, "go"), failed, userAt(3, "again")).Failure)
	assert.Equal(t, agents.Ended, turnFrom(t, false, nil, userAt(0, "go"), failed, endedAt(3)).State)
	assert.Equal(t, agents.Running, turnFrom(t, false, nil, userAt(0, "go"), failed, userAt(3, "again")).State)
}

// a retry after /login has no prompt, and its turn kept the mark of the error
func TestTurn_GoesOnByItselfAfterAnAPIError(t *testing.T) {
	failed, again := saidAt(1, "Login expired"), saidAt(4, "API Error: overloaded")
	failed["isApiErrorMessage"], again["isApiErrorMessage"] = true, true
	went := claudeAt(2, callBlock("a", "Bash", fields{"command": "go test"}))
	begun := rowAt(2, "call-started", fields{"toolUseId": "a", "name": "Bash", "input": fields{"command": "go test"}})
	tests := []struct {
		name  string
		rows  []fields
		cut   bool
		state agents.State
		cause agents.Cut
		ended float64
		calls []string
	}{
		{"at work", []fields{userAt(0, "go"), failed, went}, false, agents.Running, "", 0, []string{"a go test"}},
		{"at a call without its row yet", []fields{userAt(0, "go"), failed, begun}, false, agents.Running, "", 0, []string{"a go test"}},
		{"its start is out of sight", []fields{failed, went}, true, agents.Unknown, "", 0, []string{"a go test"}},
		{"after an end of the failed turn", []fields{userAt(0, "go"), failed, endedAt(1), went}, false, agents.Running, "", 0, []string{"a go test"}},
		{"after such an end with its start out of sight", []fields{failed, endedAt(1), went}, true, agents.Unknown, "", 0, []string{"a go test"}},
		{"another error", []fields{userAt(0, "go"), failed, went, resultAt(3, "a", false), again}, false, agents.Stopped, agents.APIError, base + 4, []string{}},
		{"over", []fields{userAt(0, "go"), failed, went, resultAt(3, "a", false), endedAt(5)}, false, agents.Ended, "", base + 5, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := turnFrom(t, tt.cut, nil, tt.rows...)
			assert.Equal(t, []any{tt.state, tt.cause, tt.ended, tt.calls}, []any{got.State, got.Cut, got.Ended, calls(got)})
		})
	}

	got := turnFrom(t, false, nil, userAt(0, "go"), failed, claudeAt(2, textBlock("Two ways."), askBlock("Which?")))
	assert.Equal(t, []string{"Two ways.", "Two ways."}, []string{got.Said, got.Ask.Context})
	got = turnFrom(t, false, nil, userAt(0, "go"), failed, went)
	assert.Equal(t, []any{"", 0.0}, []any{got.Said, got.SaidAt})
}

func TestTurn_StartedByAReportOfAnAgent(t *testing.T) {
	report := userAt(2, "the report")
	report["isMeta"], report["promptSource"] = true, "system"
	got := turnFrom(t, false, nil, userAt(0, "do it"), endedAt(1), report, claudeAt(3, askBlock("Ship?")))
	assert.Equal(t, []any{agents.Running, "do it", 0.0}, []any{got.State, got.LastTyped().Text, got.Ended})
	assert.Equal(t, []string{"Ship?"}, asks(got))
}

func TestTurn_TextsAreToldByWhereTheyWereTyped(t *testing.T) {
	got := turnFrom(t, false, nil, userAt(0, "do it"), attachedAt(1, testLabels.User+" use blue"), attachedAt(2, testLabels.Forward[0]+"> shorter"),
		userAt(3, wokenBy("← done")), queuedAt(4, "human", "and green"))
	assert.Equal(t, []agents.Text{{Text: "do it", At: base}, {Text: "use blue", At: base + 1, Page: true}, {Text: "and green", At: base + 4}}, got.Typed)
}

func TestTurn_Noticed(t *testing.T) {
	note := testLabels.Notice + " a task began"
	for name, tt := range map[string]struct {
		mail string
		want bool
	}{"only a note": {note, true}, "with other mail": {note + "\n\n← done", true}, "no note": {"← done", false}} {
		t.Run(name, func(t *testing.T) {
			got := turnFrom(t, false, nil, userAt(0, "go"), endedAt(1), userAt(2, wokenBy(tt.mail)))
			assert.Equal(t, []any{agents.Running, tt.want}, []any{got.State, got.Noticed})
			assert.False(t, turnFrom(t, false, nil, userAt(0, wokenBy(tt.mail)), endedAt(1), userAt(2, "go")).Noticed)
		})
	}
}

func TestTurn_WithoutItsStart(t *testing.T) {
	bash, interrupt := claudeAt(1, callBlock("b", "Bash", fields{"command": "make x"})), userAt(2, "[Request interrupted by user]")
	tests := []struct {
		name  string
		rows  []fields
		cut   bool
		state agents.State
		calls []string
		asks  []string
	}{
		{"words", []fields{saidAt(1, "busy")}, true, agents.Unknown, []string{}, []string{}},
		{"words of a whole log", []fields{saidAt(1, "busy")}, false, agents.None, []string{}, []string{}},
		{"a question", []fields{claudeAt(1, askBlock("Ship?"))}, true, agents.Unknown, []string{}, []string{"Ship?"}},
		{"a call", []fields{bash}, true, agents.Unknown, []string{"b make x"}, []string{}},
		{"cut off", []fields{bash, interrupt}, true, agents.Stopped, []string{}, []string{}},
		{"ended", []fields{bash, endedAt(2)}, true, agents.Ended, []string{}, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := turnFrom(t, tt.cut, nil, tt.rows...)
			assert.Equal(t, []any{tt.state, 0.0, tt.calls, tt.asks}, []any{got.State, got.Started, calls(got), asks(got)})
		})
	}
}

func TestTurn_OnlyAShellCallHasACommand(t *testing.T) {
	got := turnFrom(t, false, nil, userAt(1, "fix it"), claudeAt(2, callBlock("a", "Runner", fields{"command": "make"}), callBlock("b", "Bash", fields{"command": "go test"}),
		callBlock("c", "Agent", nil), callBlock("d", "ExitPlanMode", nil)))
	assert.Equal(t, []agents.Call{{ID: "a", At: base + 2}, {ID: "b", At: base + 2, Command: "go test"}, {ID: "c", At: base + 2, About: "An agent that Claude started asks this."},
		{ID: "d", At: base + 2, About: "Claude wrote a plan and asks whether to start on it.", Asks: planAsks}}, got.Calls)
}
