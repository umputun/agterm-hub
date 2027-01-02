package screen

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// warning is what Claude Code says of a prompt that blocks itself, without the time left.
const warning = "⚠ Claude Code will automatically block this request,\n to avoid holding up an unattended session"

// countdownSlack is how far two reads of one countdown can differ. With more, the next prompt could pass for this one.
const countdownSlack = 2 * time.Second

const (
	planAsks   = "Would you like to proceed?"
	endHead    = "End of the command"
	reasonHead = "Why it asks"
	allowAsk   = "Allow this command?"
)

var (
	// countdownText is the warning that a prompt blocks itself, broken over lines anywhere: how far it is indented, then the
	// minutes, if any, and the seconds.
	countdownText = pattern(`(?m)^( *)⚠\s` + strings.NewReplacer(" ", `\s+`, "TIME", `(?:(\d+)[:m]\s*)?(\d+)s?`).Replace(
		"Claude Code will automatically block this request in TIME, to avoid holding up an unattended session"))
	// asksNext is the question of a prompt as the next thing on the screen, asksLater one further down.
	asksNext  = pattern(`^\s+Do you want to `)
	asksLater = pattern(`\n *Do you want to `)
	// reportHint is a hint at the end of a row that is no part of it.
	reportHint = pattern(`\s{2,}ctrl\+x r to report unwanted prompt$`)
	// hookSettings is what Claude Code says of a hook that asked for the prompt. Its last rows only name the settings.
	hookSettings = pattern(`(?m)^( │ Hook \w+:[^\s]+ requires confirmation(?s:.)*?)(?:\n │)? \[settings\]\n settings\.json to update hooks$`)
	// menuBar is the bar before a row of a preview, with the space after it.
	menuBar = regexp.MustCompile(`^ *│(?: |$)`)
	// menuStart is how far a row is indented, with its bar if it has one.
	menuStart = regexp.MustCompile(`^ *│?`)
	// blankRows is two and more empty rows.
	blankRows = regexp.MustCompile(`\n{3,}`)
	// bashRow is the head of a prompt about a command, with the subagent that runs it, if any.
	bashRow = regexp.MustCompile(`^ Bash command(?: · (from the .+ agent))?$`)
)

// countdown finds the warning of Claude Code itself in a screen: the one right over the last question, since one in a
// command is not its own. It gives the places of the match and its groups, nil for none.
func (v view) countdown() []int {
	screen := string(v)
	for _, at := range countdownText.FindAllStringSubmatchIndex(screen, -1) {
		rest := screen[at[1]:]
		if next := asksNext.FindStringIndex(rest); len(next) > 0 && !asksLater.MatchString(rest[next[1]:]) {
			return at
		}
	}
	return nil
}

// timeLeft is how long a prompt still waits before it blocks itself, false for one that waits for good.
func (v view) timeLeft() (time.Duration, bool) {
	at := v.countdown()
	if at == nil {
		return 0, false
	}
	var res time.Duration
	if at[4] >= 0 {
		res = seconds(string(v[at[4]:at[5]])) * 60
	}
	return res + seconds(string(v[at[6]:at[7]])), true
}

func seconds(digits string) time.Duration {
	res, err := time.ParseDuration(digits + "s")
	if err != nil {
		return 0
	}
	return res
}

// uncounted is a Claude's screen without the time left, which changes each second.
func (v view) uncounted() view {
	at := v.countdown()
	if at == nil {
		return v
	}
	return v[:at[3]] + warning + v[at[1]:]
}

// dialog is what of a Claude's screen is its dialog, and whether all of it is there.
//
// It starts at the first rule in the first column. Of one taller than its pane that rule is out of sight, and a plan
// has another right over its question, which is no start: what stands over that one is the plan.
func (v view) dialog() (dialog view, whole bool) {
	lines := v.rows()
	tops := edges(lines, "─")
	if len(tops) == 0 {
		return v, false
	}
	top := tops[0]
	if top+1 < len(lines) && strings.TrimSpace(lines[top+1]) == planAsks {
		return v, false
	}
	return view(strings.Join(lines[top:], "\n")), true
}

// waiting is what of a screen of this agent stays the same while its prompt waits: over a Claude's dialog the conversation goes
// on, such as the seconds of a call that runs.
func (a Agent) waiting(v view) view {
	if a.claude() {
		dialog, _ := v.dialog()
		v = dialog.uncounted()
	}
	return view(strings.Trim(string(v), "\n"))
}

// blockText is the rows of a block between two rules. Claude Code sets the bars before all of its rows or before none,
// also before the only row of some commands.
func blockText(rows []string) string {
	if !slices.ContainsFunc(rows, func(ln string) bool { return !isBarred(ln) }) {
		return withoutBars(rows)
	}
	res := make([]string, 0, len(rows))
	for _, ln := range rows {
		res = append(res, strings.TrimPrefix(ln, " "))
	}
	return strings.Join(res, "\n")
}

// claudeCard is a dialog of Claude Code from its rows above the options, nil for one that cannot be split with
// certainty.
func claudeCard(rows []string, cut bool) *Card {
	asked := len(rows)
	for i, ln := range rows {
		if asksRow.MatchString(ln) {
			asked = i
		}
	}
	asks := make([]string, 0, 1)
	for _, ln := range rows[asked:] {
		asks = append(asks, strings.TrimSpace(ln))
	}
	ask, rows := strings.Join(asks, "\n"), rows[:asked]
	// a plan has one more rule, right above its question
	plan := ask != "" && len(rows) > 0 && isEdge(rows[len(rows)-1], "─")
	if plan {
		rows = rows[:len(rows)-1]
	}
	var warned []CardPart
	if above, ok := strings.CutSuffix(strings.TrimRight(strings.Join(rows, "\n"), "\n"), "\n "+warning); ok {
		warned = []CardPart{{Kind: "warning", Text: strings.Replace(warning, "\n ", "\n", 1)}}
		rows = strings.Split(above, "\n")
	}
	tops := edges(rows, "─")
	if cut {
		if len(tops) > 0 {
			return nil
		}
		return cutCard(rows, ask, warned)
	}
	if len(tops) != 1 {
		return nil
	}
	return wholeCard(rows[tops[0]+1:], ask, plan, warned)
}

// cutCard is a command whose start is out of sight.
func cutCard(rows []string, ask string, warned []CardPart) *Card {
	dashes := edges(rows, "╌")
	if len(dashes) != 1 || ask != permissionAsks {
		return nil
	}
	tail := rows[:dashes[0]]
	if len(tail) == 0 || slices.ContainsFunc(tail, func(ln string) bool { return !isBarred(ln) }) {
		return nil
	}
	parts := []CardPart{{Kind: "command", Head: endHead, Text: withoutBars(tail)}}
	parts = append(parts, reason(rows[dashes[0]+1:], reasonHead)...)
	return &Card{Ask: allowAsk, Parts: append(parts, warned...)}
}

// wholeCard is a dialog from its rows under the first rule: a header, what it is about, a block between two dashed
// rules, and why it asks.
func wholeCard(rows []string, ask string, plan bool, warned []CardPart) *Card {
	dashes := edges(rows, "╌")
	if len(dashes) != 0 && len(dashes) != 2 || !strings.HasSuffix(ask, "?") {
		return nil
	}
	first, last := len(rows), len(rows)
	var block string
	if len(dashes) == 2 {
		first, last = dashes[0], dashes[1]
		block = blockText(rows[first+1 : last])
	}
	if first == 0 {
		return nil
	}
	after := rows[min(last+1, len(rows)):]
	head := reportHint.ReplaceAllString(rows[0], "") // the prompt of a subagent names a key in its header
	about := rows[1:first]
	bash := bashRow.FindStringSubmatch(head)
	if bash == nil {
		parts := prose(append([]string{head}, about...), "")
		if len(dashes) > 0 {
			parts = append(parts, CardPart{Kind: blockKind(head, plan), Text: block})
		}
		parts = append(parts, reason(after, "")...)
		return &Card{Ask: ask, Parts: append(parts, warned...)}
	}
	if len(dashes) == 0 {
		return nil
	}
	if ask == permissionAsks {
		ask = allowAsk
	}
	var parts []CardPart
	if bash[1] != "" {
		parts = append(parts, CardPart{Kind: "text", Text: bash[1]})
	}
	for _, said := range prose(about, "") {
		said.Text = "Claude says: " + said.Text
		parts = append(parts, said)
	}
	parts = append(parts, CardPart{Kind: "command", Head: commandHead, Text: block})
	parts = append(parts, reason(after, reasonHead)...)
	return &Card{Ask: ask, Parts: append(parts, warned...)}
}

func blockKind(head string, plan bool) string {
	switch {
	case plan:
		return "plan"
	case head == " Edit file":
		return "edit"
	}
	return "command"
}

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

// reason is the rows between the block of a dialog and its question, without where a hook that asked is set up.
func reason(rows []string, head string) []CardPart {
	return prose(strings.Split(hookSettings.ReplaceAllString(strings.Join(rows, "\n"), "$1"), "\n"), head)
}

// unwrapped joins the rows of a dialog's own prose that only the width of its pane had cut.
func unwrapped(rows []string, width int) []string {
	var res []string
	before := ""
	for i, row := range rows {
		text := menuBar.ReplaceAllString(row, "")
		// an app of the list is a row of its own
		alike := i > 0 && menuStart.FindString(row) == menuStart.FindString(before) && !strings.HasPrefix(strings.TrimSpace(text), "◉")
		joined := alike && cutByWidth(before, text, width)
		before = row
		if joined {
			res[len(res)-1] += " " + strings.TrimSpace(text)
			continue
		}
		res = append(res, row)
	}
	return res
}

// menuCard is the first row and the other rows of a Claude Code menu, from those above its options. What stands behind
// bars there are the words of the session.
func menuCard(rows []string) *Card {
	tops := edges(rows, "─")
	if len(tops) != 1 {
		return nil
	}
	rows = unwrapped(rows[tops[0]+1:], size(rows[tops[0]]))
	for len(rows) > 0 && blank(rows[0]) {
		rows = rows[1:]
	}
	if len(rows) == 0 || slices.ContainsFunc(rows, func(ln string) bool { return strings.HasPrefix(ln, "╌") }) {
		return nil
	}
	res := &Card{Ask: strings.TrimSpace(rows[0])}
	for i := 1; i < len(rows); {
		said, end := menuBar.MatchString(rows[i]), i
		var block []string
		for ; end < len(rows) && menuBar.MatchString(rows[end]) == said; end++ {
			block = append(block, menuBar.ReplaceAllString(rows[end], ""))
		}
		i = end
		text := strings.Trim(dedent(strings.Join(block, "\n")), "\n")
		if text == "" {
			continue
		}
		if said {
			text = "Claude says: " + text
		} else {
			text = blankRows.ReplaceAllString(text, "\n\n")
		}
		res.Parts = append(res.Parts, CardPart{Kind: "text", Text: text})
	}
	return res
}
