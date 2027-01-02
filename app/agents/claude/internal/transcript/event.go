package transcript

import (
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/agents"
)

// event is what one row says about a turn. The words of a row that say nothing about it are gone by then.
type event struct {
	off   int64   // where its line starts in the file
	at    float64 // 0 when the row has no time
	parts []part
	typed *agents.Text // what the user wrote in it

	starts  bool // a turn begins
	noted   bool // with a note of the server in the mail that started it
	onlyFor bool // and with nothing else in it
	work    bool // a running turn got something to do, or reported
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
	call   *call
	id     string
	failed bool
}

// event reads a row. The second result is false for one that says nothing at all.
func (m marks) event(r *row, off int64) (event, bool) {
	p := m.prompt(r)
	e := event{
		off:    off,
		at:     float64(r.Timestamp),
		starts: p.starts,
		claude: r.Type == rowAssistant || r.Type == rowCallStarted,
		ended:  r.Type == rowSystem && r.Subtype == turnDuration,
	}
	if p.typed {
		e.typed = &agents.Text{Text: p.text, At: e.at, Page: p.page}
	}
	if p.starts && r.Message.Content.plain {
		e.noted, e.onlyFor = m.notices(r.Message.Content.text)
	}
	switch r.Type {
	case rowCallStarted:
		e.parts = []part{{kind: partBegun, call: r.call(r.Input, r.CallID, r.Name)}}
	case rowAssistant:
		e.parts = said(r)
		blocks := slices.DeleteFunc(slices.Clone(r.Message.Content.blocks), func(b block) bool { return b.Type == "" })
		e.words = !r.APIError && len(blocks) == 1 && blocks[0].Type == blockText
	case rowUser:
		e.parts = got(r)
	}
	e.work = !p.starts && (m.work(r, p) || slices.ContainsFunc(e.parts, func(p part) bool { return p.kind == partCall && m.reports(p.call) }))
	return e, e.at > 0 || e.starts || e.ended || e.claude || e.work || len(e.parts) > 0
}

// failure is the start of the first line of an error, which can be a whole page of a proxy.
func (r *row) failure() string {
	for _, b := range r.Message.Content.blocks {
		if b.Type != blockText {
			continue
		}
		line, _, _ := strings.Cut(strings.TrimSpace(b.Text), "\n")
		if text := []rune(line); len(text) > failureMax {
			return string(text[:failureMax-1]) + "…"
		}
		return line
	}
	return ""
}

// call is a call that began with a row.
func (r *row) call(in input, id, name string) *call {
	res := in.call(id, name)
	res.At = float64(r.Timestamp)
	return res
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
			res = append(res, part{kind: partCall, call: r.call(b.Input, b.ID, b.Name)})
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
	began, over := -1, true
	for _, e := range all {
		if e.starts {
			began = -1
			if e.onlyFor && over {
				began = len(kept)
			}
			over = false
		}
		if e.work {
			began = -1
		}
		kept = append(kept, e)
		if !e.ended {
			continue
		}
		// a session can ask in plain words only, which nothing but the end of its turn shows
		if began >= 0 && !strings.Contains(lastReply(kept[began:]), "?") {
			kept = kept[:began]
		}
		began, over = -1, true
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
	return reply
}
