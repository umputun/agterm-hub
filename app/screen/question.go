package screen

import (
	"slices"
	"strings"
)

// asked is what a prompt of this agent asks, read off its screen, "" when it holds no question of a known shape.
//
// A command or the words of a session there can look like one, so it has to stand right over the options. Codex writes
// more under its question, which therefore has to be one of its own.
func (a Agent) asked(v view) string {
	lines := v.rows()
	above := make([]string, 0, len(lines))
	for _, ln := range lines[:max(0, firstOption(lines))] {
		above = append(above, trimRight(ln))
	}
	if a == Codex {
		asks := slices.DeleteFunc(above, func(ln string) bool { return !codexAsksRow.MatchString(ln) })
		if len(asks) != 1 {
			return ""
		}
		return strings.TrimSpace(asks[0])
	}
	asks := asksRow
	if a == Agy {
		asks = agyAsksRow
	}
	start := len(above)
	for i, ln := range above {
		if asks.MatchString(ln) {
			start = i
		}
	}
	asked := strings.TrimSpace(strings.Join(above[start:], "\n"))
	if strings.Contains(asked, "\n\n") || a != Agy && !strings.HasSuffix(asked, "?") {
		return ""
	}
	return words(agyAsksRow.ReplaceAllString(asked, ""))
}

// loggedOn is the question of a turn whose dialog is on the screen, as the log has it, else "". The log can hold one
// that is not drawn yet while an agent the session started asks something else there.
func (t Turn) loggedOn(v view) string {
	lines := v.rows()
	above := slices.Clone(lines[:max(0, firstOption(lines))])
	for i, ln := range above {
		above[i] = strings.TrimPrefix(strings.TrimSpace(ln), "│") // one wider than the pane has a bar before each row
	}
	head, res := words(strings.Join(above, " ")), ""
	for _, q := range t.Questions {
		// one question can end in the words of another
		if strings.HasSuffix(head, words(q.Text)) && size(q.Text) > size(res) {
			res = q.Text
		}
	}
	if res != "" {
		return res
	}
	// of one longer than its pane the start is out of sight, and with it the rule over the dialog
	if len(t.Questions) == 1 && len(edges(lines, "─")) == 0 && strings.Contains(v.foot(), "enter to select") {
		return t.Questions[0].Text
	}
	return ""
}

// callOn is a sentence on the call of the turn that a prompt is about, "" when its screen does not tell.
//
// The log has a call as open that waits and one that runs already, while an agent in the background asks for another.
func (t Turn) callOn(ask string) string {
	if t.AskID != "" || len(t.Calls) != 1 {
		return ""
	}
	if c := t.Calls[0]; c.Asks == "" || c.Asks == ask {
		return c.About
	}
	return ""
}
