package transcript

import (
	"slices"
	"strings"
)

// event is what one row says about a turn. The words of a row that say nothing about it are gone by then.
type event struct {
	codex bool
	off   int64   // where its line starts in the file
	at    float64 // 0 when the row has no time
	parts []part
	typed *Text // what the user wrote in it

	turnID  string // the id of a Codex turn
	cut     bool   // the turn ended in an error or was interrupted
	signal  bool   // a Codex wake, with or without mail
	starts  bool   // a turn begins
	noted   bool   // with a note of the server in the mail that started it
	onlyFor bool   // and with nothing else in it
	work    bool   // a running turn got something to do, or reported
	ended   bool
	claude  bool // Claude wrote it, or began a call
	words   bool // and it is a text and nothing else
}

const failureMax = 200

type partKind int

const (
	partSaid partKind = iota
	partBegun
	partCall
	partResult
	partCut      // the user ended the turn
	partCutAsked // the same, and it closed what a call showed
	partFailed   // an API error ended the turn
)

type part struct {
	kind   partKind
	text   string
	call   *Call
	id     string
	failed bool
}

// event reads a row. The second result is false for one that says nothing at all.
func (m marks) event(r *row, off int64) (event, bool) {
	if r.Payload != nil {
		switch r.Type {
		case "response_item":
			return r.Payload.context(float64(r.Timestamp), off)
		case "event_msg":
			return r.Payload.event(float64(r.Timestamp), off, m)
		}
	}
	p := m.prompt(r)
	e := event{off: off, at: float64(r.Timestamp), starts: p.starts, claude: r.Type == rowAssistant || r.Type == rowCallStarted,
		ended: r.Type == rowSystem && r.Subtype == turnDuration}
	if p.typed {
		e.typed = &Text{Text: p.text, At: e.at, Page: p.page}
	}
	if p.starts && r.Message.Content.plain {
		e.noted, e.onlyFor = m.notices(r.Message.Content.text)
	}
	switch r.Type {
	case rowCallStarted:
		e.parts = []part{{kind: partBegun, call: r.Input.call(r.CallID, r.Name)}}
	case rowAssistant:
		e.parts = said(r)
		blocks := slices.DeleteFunc(slices.Clone(r.Message.Content.blocks), func(b block) bool { return b.Type == "" })
		e.words = !r.APIError && len(blocks) == 1 && blocks[0].Type == blockText
	case rowUser:
		e.parts = got(r)
	}
	e.work = !p.starts && (m.work(r, p) || slices.ContainsFunc(e.parts, func(p part) bool { return p.kind == partCall && m.reports(p.call) }))
	return e, e.says()
}

func (e event) says() bool {
	return e.at > 0 || e.starts || e.ended || e.claude || e.work || len(e.parts) > 0
}

// failure is the start of the first line of an error, which can be a whole page of a proxy.
func (r *row) failure() string {
	for _, b := range r.Message.Content.blocks {
		if b.Type != blockText {
			continue
		}
		return failureLine(b.Text)
	}
	return ""
}

// said is what Claude wrote and called in a row. The text of an API error is Claude Code's own and no words of Claude.
func said(r *row) []part {
	if r.APIError {
		return []part{{kind: partFailed, text: r.failure()}}
	}
	var res []part
	for _, b := range r.Message.Content.blocks {
		switch b.Type {
		case blockCall:
			res = append(res, part{kind: partCall, call: b.Input.call(b.ID, b.Name)})
		case blockText:
			if strings.TrimSpace(b.Text) != "" {
				res = append(res, part{kind: partSaid, text: stripNoise(b.Text)})
			}
		}
	}
	return res
}

// got is the results of calls and the end by the user in a row.
func got(r *row) []part {
	if strings.HasPrefix(r.Message.Content.text, interrupted) {
		return []part{{kind: partCut}}
	}
	var res []part
	for _, b := range r.Message.Content.blocks {
		if b.Type == blockResult {
			res = append(res, part{kind: partResult, id: b.CallID, failed: b.Failed})
			continue
		}
		if !strings.HasPrefix(b.Text, interrupted) {
			continue
		}
		kind := partCut
		if strings.Contains(b.Text, askInterrupt) {
			kind = partCutAsked
		}
		res = append(res, part{kind: kind})
	}
	return res
}

// withoutNotices is the log without the turns that only a note of the server started, so that a session stands where the
// turn before left it. Of one that still runs only the words are left out. A turn with other work in it, a report, or a
// question at its end is one like any other.
func withoutNotices(all []event) []event {
	kept := make([]event, 0, len(all))
	began, start, over := -1, -1, true
	for _, e := range all {
		if e.starts {
			began = -1
			start = -1
			if over {
				start = len(kept)
			}
			over = false
		}
		if e.noted && start >= 0 {
			if !e.starts {
				kept[start].noted = true
			}
			if e.onlyFor {
				began = start
			}
		}
		if e.work {
			began, start = -1, -1
		}
		kept = append(kept, e)
		if !e.ended {
			continue
		}
		// a session can ask in plain words only, which nothing but the end of its turn shows
		if began >= 0 && !strings.Contains(lastReply(kept[began:]), "?") {
			kept = kept[:began]
		}
		began, start, over = -1, -1, true
	}
	if began < 0 {
		return kept
	}
	return append(kept[:began], slices.DeleteFunc(kept[began:], func(e event) bool { return e.words })...)
}

// lastReply is the last text of the newest turn that is over, which a running one has not replaced yet.
func lastReply(events []event) string {
	text, reply := "", ""
	for _, e := range events {
		if e.starts || e.ended {
			if text != "" {
				reply = text
			}
			text = ""
		}
		for _, p := range e.parts {
			if p.kind == partSaid {
				text = p.text
			}
		}
	}
	if len(events) > 0 && events[len(events)-1].ended && text != "" {
		return text
	}
	return reply
}

func failureLine(message string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	if text := []rune(line); len(text) > failureMax {
		return string(text[:failureMax-1]) + "…"
	}
	return line
}
