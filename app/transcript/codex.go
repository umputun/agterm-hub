package transcript

import (
	"path/filepath"
	"regexp"
	"strings"
)

const threadID = `[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}`

var (
	rollout    = regexp.MustCompile(`^rollout-.*-(` + threadID + `)\.jsonl$`)
	threadName = regexp.MustCompile(`^` + threadID + `$`)
)

// CodexThread is the id at the end of a Codex rollout name, empty for another log.
func CodexThread(path string) string {
	if m := rollout.FindStringSubmatch(filepath.Base(path)); m != nil {
		return m[1]
	}
	return ""
}

type codexEvent struct {
	TurnID  string `json:"turn_id"`
	Type    string `json:"type"`
	Last    string `json:"last_agent_message"`
	Message string `json:"message"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
	Role    string `json:"role"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	Item struct {
		Exit    *int     `json:"exit_code"`
		Output  string   `json:"aggregated_output"`
		Command []string `json:"command"`
		Type    string   `json:"type"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"item"`
}

// a rollout contains the model input too. Only turn events belong on the page.
func (c codexEvent) event(at float64, off int64, m marks) (event, bool) {
	e := event{off: off, at: at, cut: c.interrupted()}
	switch c.Type {
	case "task_started":
		e.turnID = c.TurnID
		e.starts = true
	case "task_complete":
		if c.Error != nil {
			e.parts = []part{{kind: partFailed, text: failureLine(c.Error.Message)}}
			break
		}
		e.ended = true
		if c.Last != "" {
			e.claude, e.words = true, true
			e.parts = []part{{kind: partSaid, text: c.Last}}
		}
	case "turn_aborted":
		e.parts = []part{{kind: partCut}}
	case "error":
		e.parts = []part{{kind: partFailed, text: failureLine(c.Message)}}
	case "item_completed":
		if c.Item.Type == "CommandExecution" {
			e.work = m.reported != nil && m.reported.MatchString(strings.Join(c.Item.Command, " "))
			return e, e.work
		}
		if c.Item.Type != "UserMessage" {
			return event{}, false
		}
		for _, block := range c.Item.Content {
			if block.Text == CodexSignal {
				e.signal = true
				continue
			}
			if block.Text != "" {
				e.work = true
				e.codex = true
				e.typed = &Text{At: at, Text: block.Text}
				break
			}
		}
		return e, e.signal || e.typed != nil
	default:
		return event{}, false
	}
	return e, true
}

// CodexSignal starts a turn without exposing a message on the command line.
const CodexSignal = "Read the pending task from the agterm-hub hook. If no message arrived, do nothing and say so."

// CodexMail marks work delivered by the hook, which the fixed prompt alone cannot prove.
const CodexMail = "agterm-hub task mail:"

// CodexNotice labels hook context made entirely of notes, including a tell.
const CodexNotice = "agterm-hub notices only:"

// afterHeader removes only the CLI truncation header before the hook context.
func afterHeader(text string) string {
	if !strings.HasPrefix(text, "Warning: truncated output") {
		return text
	}
	_, rest, _ := strings.Cut(text, "\n")
	if strings.HasPrefix(rest, "Total output lines:") {
		_, rest, _ = strings.Cut(rest, "\n")
	}
	return strings.TrimLeft(rest, "\r\n")
}

// the prompt hook adds a developer message after task_started, before the reply.
func (c codexEvent) context(at float64, off int64) (event, bool) {
	if c.Type == "message" && c.Role == "developer" {
		for _, block := range c.Content {
			text := afterHeader(block.Text)
			if strings.HasPrefix(text, CodexNotice+"\n") {
				return event{at: at, off: off, noted: true, onlyFor: true}, true
			}
			if strings.HasPrefix(text, CodexMail+"\n") {
				return event{at: at, off: off, work: true}, true
			}
		}
	}
	return event{}, false
}

func (c *codexEvent) interrupted() bool {
	return c.Type == "turn_aborted" || c.Type == "error" || c.Type == "task_complete" && c.Error != nil
}

// withoutWakes keeps the last real turn visible even if a later signal got no mail.
// A running attempt still counts as running, so it cannot get a second signal.
func withoutWakes(events []event) ([]event, float64, float64) {
	var kept []event
	var start, end float64
	from, first := 0, -1
	signal, mail := false, false
	for i, e := range events {
		if e.starts {
			first, signal, mail = i, false, false
		}
		if first < 0 {
			continue
		}
		signal = signal || e.signal
		mail = mail || e.work || e.noted
		if !e.ended && !e.cut {
			continue
		}
		if signal && !mail {
			start, end = events[first].at, e.at
			kept = append(kept, events[from:first]...)
			from = i + 1
		}
		first = -1
	}
	if from == 0 {
		return events, 0, 0
	}
	return append(kept, events[from:]...), start, end
}
