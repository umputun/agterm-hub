package screen

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	commandHead = "Command"
)

var (
	// barRow is the bar before each row of a reason and of most commands.
	barRow = regexp.MustCompile(`^ │(?: |$)`)
	// cutRow is "↑ 12 more lines", which stands for rows that do not fit on the screen.
	cutRow = pattern(`^\s*↑ (\d+) more lines?\s*$`)
	// what the last rows of a prompt say, each hint as it was measured, so that a notice beside them is not taken for one
	hint = `(?:tab to amend|enter to confirm|esc to cancel|press enter to confirm or esc to cancel|ctrl\+x r to report unwanted prompt` +
		`|ctrl\+x ctrl\+k twice to stop background agents|ctrl\+g to edit in [^·]+ · [^\s]+\.md)`
	// footRow is a last row that has hints alone, with dots between them.
	footRow = pattern(`(?i)^` + hint + `(?: · ` + hint + `)*$`)
)

// prose is the rows a dialog says in words as one part, none for blank ones.
func prose(rows []string, head string) []CardPart {
	text := strings.Trim(dedent(withoutBars(rows)), "\n")
	if text == "" {
		return nil
	}
	return []CardPart{{Kind: "text", Head: head, Text: text}}
}

// card is the screen of a prompt of this agent as the parts the page shows, nil for one it cannot split with certainty.
//
// Rows are joined only in the prose of a menu: a wrap looks like a line end.
func (a Agent) card(v view, offered []choice) *Card {
	lines := rowsOf(strings.Trim(string(v), "\n"))
	first := firstOption(lines)
	menu := offered[0].key == toMark
	if _, err := strconv.Atoi(offered[0].key); first < 0 || !menu && err != nil {
		return nil
	}
	labels, end, ok := labelsOf(lines, first, offered, menu)
	if !ok {
		return nil
	}
	foot := make([]string, 0, 3)
	for _, ln := range lines[end:] {
		if !blank(ln) {
			foot = append(foot, strings.TrimSpace(ln))
		}
	}
	hidden, foot := hiddenRows(foot)
	if !footRow.MatchString(strings.Join(foot, " ")) {
		return nil
	}
	above := make([]string, 0, first)
	for _, ln := range lines[:first] {
		above = append(above, trimRight(ln))
	}
	for len(above) > 0 && above[len(above)-1] == "" {
		above = above[:len(above)-1]
	}
	var res *Card
	switch {
	case menu && hidden == 0 && a.claude():
		res = menuCard(above)
	case !menu && a.claude():
		res = claudeCard(above, hidden > 0)
	case !menu:
		res = codexCard(above)
	}
	if res == nil {
		return nil
	}
	res.Labels, res.Hidden = labels, hidden
	if res.Parts == nil {
		res.Parts = []CardPart{}
	}
	return res
}

// hiddenRows takes the row that says how much of a prompt its pane hides off the ones under its options.
func hiddenRows(foot []string) (hidden int, rest []string) {
	if len(foot) == 0 {
		return 0, foot
	}
	m := cutRow.FindStringSubmatch(foot[0])
	if m == nil {
		return 0, foot
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, foot
	}
	return n, foot[1:]
}

// labelsOf are the options, the wrapped ones whole, and the row after the last one. It is false when something else
// stands between them.
func labelsOf(lines []string, first int, offered []choice, menu bool) (labels []string, end int, ok bool) {
	labels = make([]string, 0, len(offered))
	for _, o := range offered {
		labels = append(labels, o.label)
	}
	if menu {
		return labels, first + len(offered) - 1, true
	}
	top, _ := numberedOf(lines[first])
	end = first
	n := 0
	for i := first; i < len(lines); i++ {
		row, isNumbered := numberedOf(lines[i])
		if !isNumbered || row.at != top.at {
			continue
		}
		if i != end || n == len(labels) {
			return nil, 0, false
		}
		// the rest of a wrapped option starts under its first word
		for end = i + 1; end < len(lines) && !blank(lines[end]) && indentOf(lines[end]) == row.textAt; end++ {
			labels[n] += "\n" + strings.TrimSpace(lines[end])
		}
		n++
	}
	return labels, end, true
}

func isBarred(row string) bool { return barRow.MatchString(row) }

// withoutBars is rows of a dialog without the bar or the one space before each.
func withoutBars(rows []string) string {
	res := make([]string, 0, len(rows))
	for _, ln := range rows {
		if isBarred(ln) {
			res = append(res, skip(ln, 3))
			continue
		}
		res = append(res, strings.TrimPrefix(ln, " "))
	}
	return strings.Join(res, "\n")
}
