package screen

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The question dialog and the plain Bash permission of Claude Code are read strictly: the screen has to say word for
// word what the log says, or the prompt is one of keys.

const (
	ownAnswer      = "Type something else" // the row of a question that takes the user's own words
	bashHead       = "Bash command"
	permissionAsks = "Do you want to proceed?"
)

// optionRow is an option "❯ 2. [✔] Yes": its number, what is in its box, if it has one, and its label.
var optionRow = pattern(`^\s*(?:❯\s*)?(\d+)\.\s+(?:\[(.)\]\s+)?(.*?)\s*$`)

// option is a numbered row of a dialog, with what is in its box.
type option struct {
	number int
	mark   string
	label  string
}

func optionOf(line string) (option, bool) {
	m := optionRow.FindStringSubmatch(line)
	if m == nil {
		return option{}, false
	}
	n, err := strconv.Atoi(m[1])
	return option{number: n, mark: m[2], label: m[3]}, err == nil
}

func optionsIn(rows []string) []option {
	var res []option
	for _, ln := range rows {
		if o, ok := optionOf(ln); ok {
			res = append(res, o)
		}
	}
	return res
}

func ticked(mark string) bool { return !blank(mark) }

// dialogRows is the dialog at the bottom of a Claude's screen, without what stands over it.
type dialogRows []string

// region is empty when no dialog is drawn.
//
// The conversation ends at the last "⏺" or at the echo of the last typed prompt, and the dialog begins under the first
// rule after it. Whether that is an open dialog is for its reader to say from how it ends.
func (v view) region() dialogRows {
	lines := v.rows()
	for i, ln := range lines {
		lines[i] = trimRight(ln)
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	start := 0
	for i, ln := range lines {
		_, isOption := optionOf(ln)
		if strings.HasPrefix(strings.TrimSpace(ln), "⏺") || strings.HasPrefix(ln, "❯ ") && !isOption {
			start = i + 1
		}
	}
	for i := start; i < len(lines); i++ {
		if isRule(lines[i], "─") {
			return lines[i+1:]
		}
	}
	return nil
}

func (r dialogRows) footed() bool {
	return len(r) > 0 && strings.Contains(strings.ToLower(r[len(r)-1]), "esc to cancel")
}

func (r dialogRows) editing() bool { return strings.Contains(r[len(r)-1], "ctrl+g") }

// askRows is an open question dialog under its bar, without the dialog's indent, none for any other region.
func (r dialogRows) askRows() []string {
	if !r.footed() || !strings.HasPrefix(r[0], "  Ask ") {
		return nil
	}
	res := make([]string, 0, len(r))
	for _, ln := range r[1:] {
		if ln != "" && !strings.HasPrefix(ln, "  ") {
			return nil
		}
		res = append(res, strings.TrimPrefix(ln, "  "))
	}
	return res
}

func filled(rows []string) []string {
	return slices.DeleteFunc(slices.Clone(rows), blank)
}

// headingIs is whether the rows over the first option read exactly as the question. One wider than the pane has a bar
// before each row.
func (r dialogRows) headingIs(q Question) bool {
	rows := r.askRows()
	first := slices.IndexFunc(rows, func(ln string) bool { return optionRow.MatchString(ln) })
	head := filled(rows[:max(first, 0)])
	if !slices.ContainsFunc(head, func(ln string) bool { return !strings.HasPrefix(ln, "│") }) {
		for i, ln := range head {
			head[i] = strings.TrimPrefix(ln, "│")
		}
	}
	return len(head) > 0 && words(strings.Join(head, " ")) == words(q.Text)
}

// marksOf are the marks in the boxes of a question that is open with exactly its logged options, false for any other
// screen. own is whether its last row holds an answer of the user's own by now.
//
// An open text field refuses too, since a digit would land in it.
func (r dialogRows) marksOf(q Question, own bool) ([]string, bool) {
	if !r.headingIs(q) || r.editing() {
		return nil, false
	}
	opts, n := optionsIn(r), len(q.Options)
	if len(opts) <= n {
		return nil, false
	}
	marks := make([]string, 0, n)
	for i, want := range q.Options {
		if opts[i].number != i+1 || words(opts[i].label) != words(want) || (opts[i].mark != "") != q.Multi {
			return nil, false
		}
		marks = append(marks, opts[i].mark)
	}
	last := opts[n]
	if last.number != n+1 || ticked(last.mark) != own || !own && words(last.label) != ownAnswer {
		return nil, false
	}
	return marks, true
}

// off are the options whose box is not as the pick has it.
func (p Pick) off(marks []string) []int {
	var res []int
	for i, mark := range marks {
		if ticked(mark) != slices.Contains(p.Choices, i) {
			res = append(res, i)
		}
	}
	return res
}

// reviewed is whether the last step of a dialog is open and lists exactly these answers.
func (r dialogRows) reviewed(qs []Question, picks []Pick) bool {
	rows := r.askRows()
	if len(rows) == 0 {
		return false
	}
	rows = filled(rows[:len(rows)-1])
	if len(rows) < 2 {
		return false
	}
	end := optionsIn(rows[len(rows)-2:])
	if len(end) != 2 || end[0].number != 1 || words(end[0].label) != "Submit answers" || end[1].number != 2 || words(end[1].label) != "Cancel" {
		return false
	}
	want := make([]string, 0, len(qs))
	for i, q := range qs {
		var answers []string
		for _, c := range picks[i].Choices {
			answers = append(answers, shownAnswer(q.Options[c], q.Multi))
		}
		if picks[i].Text != "" {
			answers = append(answers, shownAnswer(picks[i].Text, q.Multi))
		}
		want = append(want, regexp.QuoteMeta(words(q.Header))+": "+strings.Join(answers, ", "))
	}
	exact, err := regexp.Compile("^" + strings.Join(want, " ") + "$")
	return err == nil && exact.MatchString(words(strings.Join(rows[:len(rows)-2], " ")))
}

// shownAnswer matches an answer in the last step. One of several stands in quotes there when it holds a comma or a quote.
func shownAnswer(text string, multi bool) string {
	plain := regexp.QuoteMeta(words(text))
	if !multi {
		return plain
	}
	var quoted bytes.Buffer
	enc := json.NewEncoder(&quoted)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(text); err != nil {
		return plain
	}
	return "(?:" + plain + "|" + regexp.QuoteMeta(words(quoted.String())) + ")"
}

// onLastRow is whether the cursor is on the row that ends a question with boxes.
func (r dialogRows) onLastRow() bool {
	rows := r.askRows()
	if len(rows) == 0 {
		return false
	}
	rows = filled(rows[:len(rows)-1])
	return len(rows) > 0 && slices.Contains([]string{"❯ Submit", "❯ Next"}, words(rows[len(rows)-1]))
}

// replyField is the rows of the open text field of a question, false when it is not open. An empty one still shows its
// placeholder. A reply wider than the pane goes on under its first letter, where a row can begin like an option.
func (r dialogRows) replyField(q Question) ([]string, bool) {
	shown := r.askRows()
	if len(shown) == 0 || !r.editing() {
		return nil, false
	}
	box := ""
	if q.Multi {
		box = `\[.\] `
	}
	field := pattern(`^(❯\s*` + strconv.Itoa(len(q.Options)+1) + `\. ` + box + `)(.*)$`)
	for i, ln := range shown {
		m := field.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		rows := []string{trimRight(m[2])}
		for _, next := range shown[i+1:] {
			if blank(next) || indentOf(next) < size(m[1]) {
				break
			}
			rows = append(rows, strings.TrimSpace(next))
		}
		return rows, true
	}
	return nil, false
}

// fieldHolds is whether a text field shows exactly the reply: verbatim on one row, word for word when it wraps.
func fieldHolds(rows []string, text string) bool {
	if len(rows) == 1 {
		return rows[0] == text
	}
	return len(rows) > 0 && words(strings.Join(rows, " ")) == words(text) && words(text) == text
}

// permissionLabels are the options of an open Bash permission for exactly this command, none for any other dialog, nor
// for a command that the dialog wrapped.
func (r dialogRows) permissionLabels(command string) []string {
	if !r.footed() || command == "" {
		return nil
	}
	is := func(want string) func(string) bool {
		return func(ln string) bool { return strings.TrimSpace(ln) == want }
	}
	head, ask := slices.IndexFunc(r, is(bashHead)), slices.IndexFunc(r, is(permissionAsks))
	if head < 0 {
		return nil
	}
	var rules []int
	for i := head + 1; i < len(r); i++ {
		if isRule(r[i], "╌") {
			rules = append(rules, i)
		}
	}
	if len(rules) < 2 || ask < rules[1] || !blockIs(r[rules[0]+1:rules[1]], indentOf(r[head]), command) {
		return nil
	}
	var res []string
	for _, ln := range r[ask+1 : len(r)-1] {
		if blank(ln) {
			continue
		}
		o, ok := optionOf(ln)
		if !ok || o.number != len(res)+1 {
			return nil
		}
		// a box is no part of a permission, so what looks like one is of the label
		res = append(res, o.label)
	}
	return res
}

// blockIs is whether the rows of a block are the command line for line, behind the indent of the dialog.
func blockIs(block []string, indent int, command string) bool {
	lines := strings.Split(command, "\n")
	if len(lines) != len(block) {
		return false
	}
	for i, ln := range block {
		if lines[i] != trimRight(lines[i]) || !strings.HasPrefix(ln, strings.Repeat(" ", indent)) || skip(ln, indent) != lines[i] {
			return false
		}
	}
	return true
}

// permissionNote is what an open permission says between its command and its question, such as the folder it runs in.
func (r dialogRows) permissionNote() string {
	ask := max(0, slices.IndexFunc(r, func(ln string) bool { return strings.TrimSpace(ln) == permissionAsks }))
	rule := ask
	for i, ln := range r[:ask] {
		if isRule(ln, "╌") {
			rule = i
		}
	}
	if rule == ask {
		return ""
	}
	rows := filled(r[rule+1 : ask])
	for i, ln := range rows {
		rows[i] = strings.TrimSpace(ln)
	}
	return strings.Join(rows, "\n")
}
