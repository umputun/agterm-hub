package screen

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

const (
	// a command of more rows is not read at a glance, at about so many characters in a row of the card
	glanceRows = 8
	rowChars   = 80
	// barColumns is what the bar before each row of a command takes from the width of its pane
	barColumns = 4
)

// atAGlance is whether a command is short enough to say itself what it does.
func (c Command) atAGlance() bool {
	res := 0
	for ln := range strings.SplitSeq(c.Text, "\n") {
		res += 1 + max(0, size(ln)-1)/rowChars
	}
	return res <= glanceRows
}

// wholeOf finds the command of a dialog that shows only its end among those that were reported, the oldest first.
//
// Agents of one conversation ask side by side, so a command can also be one that waits behind the dialog. So there is
// none when two that end so say different things, whatever their size: either can be the one on the screen.
func wholeOf(commands []Command, shown string, hidden, width int) []Command {
	// a pane breaks a row at a space or in a word, and draws a tab as spaces
	var rows []string
	for _, ln := range rowsOf(shown) {
		parts := strings.Fields(ln)
		for i, part := range parts {
			parts[i] = regexp.QuoteMeta(part)
		}
		if len(parts) > 0 {
			rows = append(rows, strings.Join(parts, `[ \t\r\f\v\x{85}\p{Z}]+`))
		}
	}
	if len(rows) == 0 || width <= barColumns {
		return nil
	}
	end := pattern(strings.Join(rows, `\s*`) + `\s*\z`)
	var res []Command
	for _, c := range commands {
		if end.MatchString(c.Text) {
			res = append(res, c)
		}
	}
	if len(res) == 0 || slices.ContainsFunc(res, func(c Command) bool { return c.Text != res[0].Text || c.Folder != res[0].Folder }) {
		return nil
	}
	above := trimRight(res[0].Text[:end.FindStringIndex(res[0].Text)[0]])
	least, most := 0, 0
	for _, ln := range rowsOf(above) {
		ln = expandTabs(ln)
		least += 1 + max(0, size(ln)-1)/width
		most += wrappedRows(ln, width-barColumns)
	}
	// the head of the dialog is hidden too: its rule, its name and the rule over the command, with a description of some rows
	if hidden < least+3 || hidden > most+12 {
		return nil
	}
	slices.SortStableFunc(res, func(a, b Command) int { return cmp.Compare(a.At, b.At) })
	return res
}
