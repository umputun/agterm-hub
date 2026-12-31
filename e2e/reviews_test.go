//go:build e2e

package e2e

import (
	"encoding/json"
	"strings"

	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/forge/program"
)

// document is the text of a review that has no other one. Its lines 5 and 11 are what a question can be about.
const document = "# Doc\n\n## One\n\nThe fix `works`.\n\nlong details\n\n---\n\nTwo parts are left.\n"

// decide is a question of a review at a line of its text, 0 for all of it. An answer can have a note after ": ", and
// one that ends in " (Recommended)" is the recommended one.
func decide(line int, text string, answers ...string) agtermtest.Card {
	res := agtermtest.Card{Text: text, Options: []agtermtest.Option{}}
	if line > 0 {
		res.Anchor.Lines = &agtermtest.Lines{First: line, Last: line}
	}
	for _, one := range answers {
		label, note, _ := strings.Cut(one, ": ")
		label, best := strings.CutSuffix(label, " (Recommended)")
		res.Options = append(res.Options, agtermtest.Option{Label: label, Description: note, Recommended: best})
	}
	return res
}

// remark is a note of the session at a line of its review, 0 for all of it.
func remark(line int, text string) agtermtest.Card {
	res := decide(line, text)
	res.Kind = "remark"
	return res
}

// review has a session wait with a review. Without content it is document.
func (h *hub) review(session string, r agtermtest.Review) (id string) {
	h.t.Helper()
	r.Session = idOf(session)
	if r.Content == "" {
		r.Content = document
	}
	return h.app.AddReview(r)
}

// submitted waits until a review is submitted, and gives what it was submitted with by its cards, A1 for the first one.
func (h *hub) submitted(id string) map[string]agtermtest.Reply {
	h.t.Helper()
	var res agtermtest.Review
	h.eventually("the review is submitted", func() bool {
		res, _ = h.app.Review(id)
		return res.State == "submitted"
	})
	return res.Replies
}

// sums has claude -p answer with this text for each review and each long command.
func (p *programs) sums(text string) {
	p.answer("claude ", func(program.Command) ([]byte, error) { return json.Marshal(row{"result": text}) })
}

// approves has a session wait for the approval of a draft, with its summary on the card.
func (h *hub) approves(session, title string) (id string) {
	h.t.Helper()
	h.programs.sums("One job does both.")
	id = h.review(session, agtermtest.Review{Tag: "draft", Title: title})
	h.round()
	h.eventually("the summary is there", func() bool { return len(h.programs.ran("claude ")) > 0 })
	return id
}

// panel is the session that is open over the hub, "" for none.
func (h *hub) panel() string {
	h.t.Helper()
	s, ok := h.app.Session("HUB")
	require.True(h.t, ok)
	for _, one := range s.Overlays {
		if one.Kind == "session" {
			return one.Source
		}
	}
	return ""
}

// folder is the folder whose files are open over the hub, "" for none.
func (h *hub) folder() string {
	h.t.Helper()
	s, ok := h.app.Session("HUB")
	require.True(h.t, ok)
	for _, one := range s.Overlays {
		if one.Kind == "folder" {
			return one.Source
		}
	}
	return ""
}

// overHub is the review that is open over the hub, "" for none.
func (h *hub) overHub() string {
	h.t.Helper()
	s, ok := h.app.Session("HUB")
	require.True(h.t, ok)
	for _, one := range s.Overlays {
		if one.Kind == "review" {
			return one.Source
		}
	}
	return ""
}
