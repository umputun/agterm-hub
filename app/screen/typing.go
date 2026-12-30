package screen

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	emptyBoxColumn = 2 // the chevron and a space, the same in Claude Code and codex
	surveyLines    = 10
	boxLines       = 40
	foldedPaste    = "[Pasted text #"
)

var (
	// agy asks this in place of its box, so no rule of a box is under it
	agySurvey = regexp.MustCompile(`(?m)^ *\[1\] Good +\[2\] Fine +\[3\] Bad +\[0\] Skip *\n[^─]*\z`)
	boxStart  = pattern(`^\s*❯\s*(.*?)\s*$`)
	boxEnd    = pattern(`^\s*[─—-]{10,}\s*$`)
)

// Typing is whether the box of an agent holds a text that was not sent: its caret is past where an empty box has it, or
// a long paste is folded into one mark. Spaces alone are no text in the box of a Claude. A pane with no program in it is
// not to be asked about.
func (d *Driver) Typing(ctx context.Context, p Pane, agent Agent) (bool, error) {
	caret, err := d.term.Caret(ctx, p)
	if err != nil {
		return false, fmt.Errorf("read the caret: %w", err)
	}
	if caret != emptyBoxColumn {
		return d.pastStart(ctx, p, agent)
	}
	v, err := d.view(ctx, p)
	if err != nil {
		return false, err
	}
	return strings.Contains(v.boxed(), foldedPaste), nil
}

// pastStart is whether a caret that is not where an empty box has it stands for a text.
func (d *Driver) pastStart(ctx context.Context, p Pane, agent Agent) (bool, error) {
	lines, empty := boxLines, view.blankBox
	switch {
	case agent == Agy:
		lines, empty = surveyLines, view.agySurvey
	case !agent.claude():
		return true, nil
	}
	// the view can be scrolled up to a survey or an empty box, over a box with a text in it
	tail, err := d.term.Tail(ctx, p, lines)
	if err != nil {
		return false, fmt.Errorf("read the end of the pane: %w", err)
	}
	return !empty(view(tail)), nil
}

func (v view) agySurvey() bool { return agySurvey.MatchString(string(v)) }

// blankBox is whether the input box of Claude Code, the last rows between two of its rules, holds nothing but spaces.
func (v view) blankBox() bool {
	rows := v.rows()
	at := edges(rows, "─")
	if len(at) < 2 {
		return false
	}
	box := rows[at[len(at)-2]+1 : at[len(at)-1]]
	return trimRight(strings.Join(box, "")) == "❯"
}

// boxed is what stands in the box at the end of a screen.
func (v view) boxed() string {
	rows := v.rows()
	rows = rows[max(0, len(rows)-boxLines):]
	for i, row := range slices.Backward(rows) {
		m := boxStart.FindStringSubmatch(row)
		if m == nil {
			continue
		}
		parts := []string{m[1]}
		for _, ln := range rows[i+1:] {
			if boxEnd.MatchString(ln) {
				break
			}
			parts = append(parts, strings.TrimSpace(ln))
		}
		return words(strings.Join(parts, " "))
	}
	return ""
}
