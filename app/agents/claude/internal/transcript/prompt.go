package transcript

import (
	"regexp"
	"slices"
	"strings"
)

// Labels are the texts that begin the mail of the hub, by which its rows are told from what was typed in the session.
// Only the first line of each counts, so the rest of a label may change. An empty one is never found.
type Labels struct {
	User    string   // over a text the user typed on the page
	Forward []string // over one the supervisor passed on, in each wording there was. Its words follow as quoted lines
	Brief   string   // over what the hub added below a text of the user
	Notice  string   // over a note of the server, which is no work
	Other   []string // over all other mail of the hub, such as a job or a question of the supervisor
}

const (
	hookMark     = "Stop hook blocking error from command "
	noteTag      = "<task-notification>"
	reminderEnd  = "</system-reminder>"
	interrupted  = "[Request interrupted"
	askInterrupt = "for tool use"
)

var (
	// hookMail is a text that a hook gave a session at the end of its turn, which Claude Code shows as an error of that hook.
	hookMail = regexp.MustCompile(`(?s)Stop hook blocking error from command "[^\n]*?": (.*?)</system-reminder>`)
	// agentLine is the label of a text that another session typed into the box. It has no-break spaces that a line of the user
	// lacks.
	agentLine = regexp.MustCompile("^From(\u00a0[^\n]+?:\u00a0| another agent session:)")
	// pasted is the block Claude Code wraps a long typed line in: its id, the text, and the id again.
	pasted = regexp.MustCompile(`(?s)^<pasted_content id="([^"]*)">\s*(.*?)\s*</pasted_content id="([^"]*)">$`)
	// betweenAgents is a copy or a broadcast between agents, which starts with the names of both sides: "one → two: ".
	betweenAgents = regexp.MustCompile(`^\S+ → \S+: `)
)

// marks tell the rows apart that Claude Code writes alike.
type marks struct {
	user, brief, notice string
	forward             []string
	mail                []string
	reported            *regexp.Regexp
}

func newMarks(l Labels, reported *regexp.Regexp) marks {
	first := func(label string) string {
		line, _, _ := strings.Cut(strings.TrimSpace(label), "\n")
		return strings.TrimSpace(line)
	}
	m := marks{
		user:     first(l.User),
		brief:    first(l.Brief),
		notice:   first(l.Notice),
		reported: reported,
		mail:     []string{"← ", "→ "},
	}
	for _, label := range slices.Concat([]string{l.User}, l.Forward, l.Other) {
		if label = first(label); label != "" {
			m.mail = append(m.mail, label)
		}
	}
	for _, label := range l.Forward {
		if label = first(label); label != "" {
			m.forward = append(m.forward, label)
		}
	}
	return m
}

// prompt is what a row says to the session.
type prompt struct {
	starts bool   // a turn begins with it
	text   string // "" for a wake-up that carries no words
	typed  bool   // the user wrote it
	page   bool
}

// prompt reads what a row says to the session. A notification and a row that Claude Code wrote by itself start a turn and
// are no text, one typed in a running turn is a text and starts none, mail of another agent is a text the user did not type.
func (m marks) prompt(r *row) prompt {
	if r.Summary || r.NoteOnly {
		return prompt{}
	}
	if r.Meta {
		return prompt{starts: r.Type == rowUser && r.PromptSource == "system"}
	}
	if r.Type == rowAttachment {
		return m.attached(r.Attachment)
	}
	if r.Type != rowUser {
		return prompt{}
	}
	if !r.Message.Content.plain {
		text := stripNoise(blocksText(r.Message.Content.blocks))
		if text == "" || strings.HasPrefix(text, interrupted) {
			return prompt{}
		}
		return prompt{starts: true, text: text, typed: true}
	}
	if mail := m.hookText(r.Message.Content.text); mail != "" {
		text, typed := m.pageText(mail)
		if text == "" {
			return prompt{starts: true, text: mail, typed: typed, page: typed}
		}
		return prompt{starts: true, text: text, typed: typed, page: true}
	}
	text := stripNoise(r.Message.Content.text)
	// a built-in command is written like a prompt, and no turn follows it
	for _, start := range []string{interrupted, "<command-name>", "<local-command-stdout>"} {
		if strings.HasPrefix(text, start) {
			return prompt{}
		}
	}
	if text == "" {
		return prompt{}
	}
	if strings.HasPrefix(text, noteTag) {
		return prompt{starts: true}
	}
	return prompt{starts: true, text: text, typed: byUser(text)}
}

// attached reads what came during a turn, which starts none.
func (m marks) attached(a *attachment) prompt {
	if text := stripNoise(queued(a)); text != "" {
		return prompt{text: text, typed: a.Origin.Kind == "human" && byUser(text)}
	}
	if a == nil || a.Type != "hook_additional_context" {
		return prompt{}
	}
	for _, part := range a.parts() {
		mail := m.fromPage(part)
		if mail == "" {
			continue
		}
		text, typed := m.pageText(mail)
		if text == "" {
			return prompt{}
		}
		return prompt{text: text, typed: typed, page: true}
	}
	return prompt{}
}

// hookText is mail that woke the session, "" for any other text. It stands inside a reminder, which stripNoise removes
// together with the noise.
func (m marks) hookText(text string) string {
	_, body, ok := strings.Cut(text, hookMark)
	if !ok || !strings.Contains(text, noteTag) || !strings.HasPrefix(body, `"`) {
		return ""
	}
	_, body, ok = strings.Cut(body, `": `)
	if !ok {
		return ""
	}
	body, _, _ = strings.Cut(body, reminderEnd)
	body = strings.TrimSpace(body)
	if strings.HasPrefix(body, "→") || strings.HasPrefix(body, "←") || m.fromPage(body) != "" {
		return body
	}
	return ""
}

// fromPage is delivered mail from its first text of the page on, "" when it holds none. Mail of others can come first.
func (m marks) fromPage(mail string) string {
	mail = "\n\n" + mail
	first := -1
	for _, label := range append([]string{m.user}, m.forward...) {
		if label == "" {
			continue
		}
		if at := strings.Index(mail, "\n\n"+label); at >= 0 && (first < 0 || at < first) {
			first = at
		}
	}
	if first < 0 {
		return ""
	}
	return strings.TrimSpace(mail[first:])
}

// pageText is the newest text of the page in delivered mail without its label, and whether the user typed any of the mail
// to this session. One the supervisor passed on is the user's too, but answers nothing here.
func (m marks) pageText(mail string) (text string, typed bool) {
	mail = "\n\n" + mail
	last := func(label string) int {
		if label == "" {
			return -1
		}
		return strings.LastIndex(mail, "\n\n"+label)
	}
	user, forward := last(m.user), -1
	for _, label := range m.forward {
		forward = max(forward, last(label))
	}
	if forward >= 0 && forward > user {
		var quoted []string
		_, rest, _ := strings.Cut(mail[forward+2:], "\n")
		for line := range strings.Lines(rest) {
			words, ok := strings.CutPrefix(line, "> ")
			if !ok {
				break
			}
			quoted = append(quoted, words)
		}
		return strings.TrimSpace(strings.Join(quoted, "")), user >= 0
	}
	if user < 0 {
		return "", false
	}
	text = mail[user+2+len(m.user):]
	if m.brief != "" {
		text, _, _ = strings.Cut(text, "\n\n"+m.brief)
	}
	return strings.TrimSpace(text), true
}

// notices tells whether some and whether all of the mail that woke the session are notes of the server.
func (m marks) notices(text string) (some, all bool) {
	found := hookMail.FindStringSubmatch(text)
	if found == nil || m.notice == "" {
		return false, false
	}
	all = true
	for part := range strings.SplitSeq(strings.TrimSpace(found[1]), "\n\n") {
		is := strings.HasPrefix(part, m.notice)
		some, all = some || is, all && is
	}
	return some, all
}

// work tells whether a running turn got something to do in this row that is no note of the server, or reported to the hub.
func (m marks) work(r *row, p prompt) bool {
	if p.text != "" || r.Type == rowAttachment && notified(r.Attachment) {
		return true
	}
	for _, part := range r.Attachment.parts() {
		for mail := range strings.SplitSeq(part, "\n\n") {
			if betweenAgents.MatchString(mail) {
				return true
			}
			for _, start := range m.mail {
				if strings.HasPrefix(mail, start) {
					return true
				}
			}
		}
	}
	return false
}

// reports tells whether a call is a report to the hub.
func (m marks) reports(c *call) bool {
	return m.reported != nil && m.reported.MatchString(c.command())
}

// queued is a prompt that was typed while a turn ran, "" for any other attachment. Notifications come the same way.
func queued(a *attachment) string {
	if a == nil || a.Type != "queued_command" || a.CommandMode != "prompt" || a.Origin.Kind != "human" && a.Origin.Kind != "peer" {
		return ""
	}
	if a.Prompt.plain {
		return strings.TrimSpace(a.Prompt.text)
	}
	return strings.TrimSpace(strings.Join(texts(a.Prompt.blocks), "\n"))
}

// notified tells whether an attachment brings the end of background work.
func notified(a *attachment) bool {
	if a == nil || a.Type != "queued_command" {
		return false
	}
	for _, text := range append(texts(a.Prompt.blocks), a.Prompt.text) {
		if strings.HasPrefix(strings.TrimSpace(text), noteTag) {
			return true
		}
	}
	return false
}

func texts(blocks []block) []string {
	res := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if b.Type == blockText {
			res = append(res, b.Text)
		}
	}
	return res
}

// blocksText is the words of a prompt with a picture, "" for any other list: one of texts alone is a skill that was loaded.
func blocksText(blocks []block) string {
	other := false
	var words []string
	for _, b := range blocks {
		switch b.Type {
		case blockResult, blockCall:
			return ""
		case blockText:
			if b.Text != "" {
				words = append(words, b.Text)
			}
		default:
			other = true
		}
	}
	if !other {
		return ""
	}
	return strings.Join(words, " ")
}

// byUser tells whether a prompt from the box is the user's words, and not a line of another session or a shell command.
func byUser(text string) bool {
	if strings.HasPrefix(text, "<bash-") {
		return false
	}
	if found := pasted.FindStringSubmatch(text); len(found) == 4 && found[1] == found[3] {
		text = found[2]
	}
	return !agentLine.MatchString(text)
}

// stripNoise removes the blocks Claude Code adds to a text.
func stripNoise(text string) string {
	for _, tag := range []string{"system-reminder", "local-command-caveat"} {
		for {
			before, rest, ok := strings.Cut(text, "<"+tag+">")
			if !ok {
				break
			}
			_, after, _ := strings.Cut(rest, "</"+tag+">")
			text = before + after
		}
	}
	return strings.TrimSpace(text)
}
