package screen

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	esc   = "\x1b"
	enter = "\r"
	up    = "\x1b[A"
	down  = "\x1b[B"
	right = "\x1b[C"

	// toMark stands for a key where a row of a menu has none: the mark has to be moved there first
	toMark = ""
)

// choice is one answer to a prompt, by what it says and the key it takes.
type choice struct {
	label string
	key   string
}

var (
	escRow = choice{"Esc, cancel", esc}
	// a menu whose rows cannot be told apart is left to the arrows
	arrows = []choice{{"Down", down}, {"Up", up}, {"Enter, take the marked one", enter}, escRow}
)

var (
	// markRow is a row of a menu with the mark before it, markSign the mark of any row of a text.
	markRow = pattern(`^\s*[❯›>]\s`)
	// numberedRow is an option "❯ 2. Yes": what is before the number, the number, the dot with its spaces, and the label.
	numberedRow = pattern(`^(\s*(?:[❯›>]\s*)?)(\d+)(\.\s+)(.*)$`)
	markSign    = pattern(`(?m)^(\s*)[❯›>](\s)`)
	// callSign is the dot before what an agent said or ran.
	callSign = pattern(`(?m)^(\s*)[⏺•◦](\s)`)
	// boxSign is the box of an option that can be ticked.
	boxSign   = regexp.MustCompile(`^\[[ ✔]\]`)
	escWord   = regexp.MustCompile(`\besc\b`)
	enterWord = regexp.MustCompile(`\benter\b`)
	// asksRow is the start of a question of a prompt.
	asksRow = pattern(`^\s*(?:Do you want|Would you like) to `)
)

// numbered is a row that starts with a number. at and textAt are the columns of the number and of what follows it.
type numbered struct {
	digits string
	number int
	at     int
	textAt int
	text   string
}

func numberedOf(line string) (numbered, bool) {
	m := numberedRow.FindStringSubmatch(line)
	if m == nil {
		return numbered{}, false
	}
	n, err := strconv.Atoi(m[2])
	at := size(m[1])
	return numbered{digits: m[2], number: n, at: at, textAt: at + size(m[2]) + size(m[3]), text: m[4]}, err == nil
}

// view is the text on the screen of a pane.
type view string

// steady is a screen without the marks before the lines of the conversation, one of which blinks while a call waits.
func (v view) steady() view { return view(callSign.ReplaceAllString(string(v), "$1 $2")) }

// unmarked is a screen without the mark of the cursor, the same whichever row of a menu it is on.
func (v view) unmarked() view { return view(unmarked(string(v))) }

func unmarked(text string) string { return markSign.ReplaceAllString(text, "$1 $2") }

func (v view) rows() []string { return rowsOf(string(v)) }

func markedAt(lines []string) int {
	for i, ln := range slices.Backward(lines) {
		if markRow.MatchString(ln) {
			return i
		}
	}
	return -1
}

// markedRow is what the row with the mark of the cursor says, "" on a screen without one.
func (v view) markedRow() string {
	lines := v.rows()
	i := markedAt(lines)
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(lines[i][len(markRow.FindString(lines[i])):])
}

// foot is the end of a screen while a prompt is open on it, where it says how to leave it, else "".
func (v view) foot() string {
	lines := filled(v.rows())
	foot := strings.ToLower(strings.Join(lines[max(0, len(lines)-2):], " "))
	for _, at := range escWord.FindAllStringIndex(foot, -1) {
		if !strings.HasPrefix(foot[at[1]:], " to interrupt") {
			return foot
		}
	}
	return ""
}

// menuRows are the options of a menu without numbers, none when its rows cannot be told apart, such as with a
// description between them.
func menuRows(lines []string, marked int) []string {
	first, last := marked, marked
	for first > 0 && !blank(lines[first-1]) {
		first--
	}
	for last+1 < len(lines) && !blank(lines[last+1]) {
		last++
	}
	rows := strings.Split(unmarked(strings.Join(lines[first:last+1], "\n")), "\n")
	width := 0
	for _, i := range edges(lines, "─") {
		width = max(width, size(lines[i]))
	}
	// without a rule nothing says how wide the pane is, and the rest of a wrapped option stands like one of its own
	if width == 0 || len(rows) < 2 {
		return nil
	}
	names := make([]string, 0, len(rows))
	for i, ln := range rows {
		_, isNumbered := numberedOf(ln)
		if isNumbered || indentOf(ln) != indentOf(rows[0]) || i > 0 && cutByWidth(rows[i-1], ln, width) {
			return nil
		}
		names = append(names, strings.TrimSpace(ln))
	}
	if hasDuplicates(names) {
		return nil
	}
	return names
}

// choices are the answers that the prompt on a screen takes, none for any other screen.
//
// The caret waits on the mark of the cursor, in codex right after it. Further in, the row is a text field that can look
// the same, and a digit would be typed into it.
func (v view) choices(caret int) []choice {
	lines, foot := v.rows(), v.foot()
	marked := markedAt(lines)
	if foot == "" || marked < 0 || caret < indentOf(lines[marked]) || caret > indentOf(lines[marked])+1 {
		return nil
	}
	if at, ok := numberedOf(lines[marked]); ok {
		return numberedChoices(lines, marked, at.at, foot)
	}
	if !enterWord.MatchString(foot) {
		return nil
	}
	names := menuRows(lines, marked)
	if len(names) == 0 {
		return arrows
	}
	res := make([]choice, 0, len(names)+1)
	for _, name := range names {
		res = append(res, choice{name, toMark})
	}
	return append(res, escRow)
}

// numberedChoices are the numbered options in one column, from the last one up to the first.
func numberedChoices(lines []string, marked, column int, foot string) []choice {
	var res []choice
	below := 0
	for i, ln := range slices.Backward(lines) {
		row, ok := numberedOf(ln)
		if !ok || row.at != column { // a number in another column is one of a description
			continue
		}
		if len(res) > 0 && row.number != below-1 {
			return nil
		}
		res, below = append(res, choice{trimRight(row.text), row.digits}), row.number
		if row.digits != "1" {
			continue
		}
		if i > marked || len(res) > 9 { // a digit is one key, so a tenth row has none
			return nil
		}
		slices.Reverse(res)
		if boxSign.MatchString(row.text) {
			// a digit only ticks a box, and Right goes on from there
			res = append(res, choice{"Right, go on", right})
		}
		if strings.Contains(foot, "esc skip") {
			return append(res, choice{"Esc, skip", esc})
		}
		return append(res, escRow)
	}
	return nil
}

// firstOption is the row where the options of the prompt on a screen start, whichever of them is marked, -1 for none.
func firstOption(lines []string) int {
	marked := markedAt(lines)
	if marked < 0 {
		return -1
	}
	at, isNumbered := numberedOf(lines[marked])
	one := -1
	for i := marked; i >= 0 && one < 0; i-- {
		if row, ok := numberedOf(lines[i]); ok && row.digits == "1" && (!isNumbered || row.at == at.at) {
			one = i
		}
	}
	if isNumbered {
		return one
	}
	first := marked
	for first > 0 && !blank(lines[first-1]) {
		first--
	}
	return max(first, one) // the row under boxes to tick has no number
}

// closesList is in the foot of a list the user opened in the session, which is closed and answers nothing.
var closesList = pattern(`\besc\s+to\s+(?:close|exit)\b`)
