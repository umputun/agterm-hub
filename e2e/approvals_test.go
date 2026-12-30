//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/forge/program"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	approveOn  = "document.querySelector('#ask .approve') !== null"
	draftTitle = "fix: the lexer - submit pushes, opens the PR and merges it"
)

// drafts has the session of task three wait for the approval of a draft, and opens its task.
func (p *page) drafts() (id string) {
	p.t.Helper()
	p.h.programs.sums("One job does both. The docs need their own change.")
	id = p.h.review("S3", agtermtest.Review{Tag: "draft", Title: draftTitle,
		Cards: []agtermtest.Card{remark(0, "**Size**\n\ncode: +107 -19 in 3 files\ntests: +46 in 1 file")}})
	p.openTask("three")
	p.until(approveOn + " && document.getElementById('ask').getBoundingClientRect().top >= 0")
	return id
}

// linesOf are the lines of an element as they are on screen, without empty ones.
func (p *page) linesOf(selector string) []string {
	p.t.Helper()
	res := []string{}
	for line := range strings.Lines(p.text(selector)) {
		if line = strings.TrimSpace(line); line != "" {
			res = append(res, line)
		}
	}
	return res
}

// stateOf is agterm's word for a review.
func (h *hub) stateOf(id string) string {
	h.t.Helper()
	r, ok := h.app.Review(id)
	require.True(h.t, ok)
	return r.State
}

func TestReview_OpensFromItsTaskAndLeavesTheCountOnceItIsPutAside(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.claude("S3").run("need", "The draft is open")
	id := h.review("S3", agtermtest.Review{Title: "Release plan"})
	p.until("document.querySelector('.task.needs .phase')?.textContent === 'Review waiting' && document.getElementById('attention').textContent === '1 needs you'")
	p.press("Tab")
	p.until("document.querySelector('#ask .send') !== null")
	assert.Contains(t, p.text("#ask"), "Release plan")
	assert.False(t, p.sees("#box"))
	h.app.ForgetRequests()
	p.press("Enter")
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
	p.quiet()
	assert.Empty(t, h.app.Requests("session.select"))
	p.press("Control+Enter")
	p.untilHere("its session is selected", func() bool { return len(h.app.Requests("session.select")) == 1 })
	assert.Equal(t, idOf("S3"), h.app.Requests("session.select")[0].Target)
	p.quiet()

	// its session shows it now
	assert.Empty(t, h.overHub())
	p.press("Enter")
	p.untilHere("the review is over the hub again", func() bool { return h.overHub() == id })
	h.claude("S3").run("answered", strconv.FormatInt(h.task(three).Need, 10))
	h.app.ChangeReview(id, func(r *agtermtest.Review) { r.Notes = []agtermtest.Note{{Text: "a"}, {Text: "b"}} })
	h.putsAside(id)
	p.until("document.getElementById('attention').hidden")
	assert.Equal(t, []string{"Put aside · 2 notes"}, p.texts(".task.focus .phase"))
	assert.Equal(t, "Put aside · 2 notes", p.attr("#ask", "data-name"))
	assert.Zero(t, p.count(".task.needs"))
	assert.Contains(t, p.text(".task.focus p"), "Release plan")
	p.quiet()
	p.press("Enter")
	p.untilHere("the review is over the hub once more", func() bool { return h.overHub() == id })
}

func TestReview_WhatASubmitDoesStandsUnderItsTitle(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("three")
	for title, want := range map[string][]string{
		"PR: fix the hook": {"PR: fix the hook"},
		"fix: the hook - submit pushes hook (1 commit), opens the PR": {"fix: the hook", "Submit pushes hook (1 commit), opens the PR"},
		"fix: keep - submit on screen - submit pushes it":             {"fix: keep - submit on screen", "Submit pushes it"},
		"auto-submit in pages - two decisions":                        {"auto-submit in pages - two decisions"},
	} {
		id := h.review("S3", agtermtest.Review{Title: title, Cards: []agtermtest.Card{decide(0, "Go?")}})
		p.until("document.querySelector('#ask .opens p')?.textContent === " + quoted(want[0]))
		assert.Equal(t, want, p.texts("#ask .opens p"))
		h.app.EndReview(id, false)
	}
}

func TestReview_LeavesNoCardOnceItWasSubmitted(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").talk(prompt("go"), calls("RUN1", "Bash", row{"command": "review plan.md"}))
	id := h.review("S3", agtermtest.Review{})
	p.until("document.querySelector('.task.needs') !== null")
	p.press("Tab")
	p.until("document.querySelector('#ask .send') !== null")
	h.app.EndReview(id, true)
	p.until("document.querySelector('#ask .send') === null")
	assert.Equal(t, []bool{false, true}, []bool{p.sees("#ask"), p.sees("#box")})
	assert.Zero(t, p.count(".task.needs"))
}

func TestReview_ASummaryThatComesDuringAPressLeavesTheButtonAlone(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	summed := make(chan struct{})
	h.programs.answer("claude ", func(program.Command) ([]byte, error) {
		<-summed
		return json.Marshal(row{"result": "One job does both."})
	})
	id := h.review("S3", agtermtest.Review{Tag: "draft", Title: "Release plan", Cards: releaseCards()})
	p.openTask("three")
	p.holdsDown("#ask .send")
	var came atomic.Bool
	h.front.edits("/api/state", func(state map[string]any) {
		if text, _ := json.Marshal(state); bytes.Contains(text, []byte("One job does both.")) {
			came.Store(true)
		}
	})
	close(summed)
	p.untilHere("the page has the summary", came.Load)
	p.rounds()
	p.letsGo()
	p.untilHere("the review is over the hub", func() bool { return h.overHub() == id })
	p.until("document.querySelector('#ask .about-it')?.textContent.includes('One job does both.')")
}

func TestReview_ThatHasToBeOpenedSaysWhatIsOnIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.programs.sums("One job does <b>both</b>, see https://example.com/a")
	id := h.review("S3", agtermtest.Review{Tag: "draft", Title: "Release plan", Cards: releaseCards()})
	p.openTask("three")
	p.until("document.querySelector('#ask .about-it')?.textContent.includes('One job')")
	assert.Zero(t, p.count("#ask :is(a, b, form, input)"))
	assert.Equal(t, []string{"Release plan", "Open review ↵", "What", "One job does <b>both</b>, see https://example.com/a", "Size", "14 words · 3 questions"}, p.linesOf("#ask"))
	h.app.EndReview(id, false)

	h.programs.sums("")
	id = h.review("S3", agtermtest.Review{Kind: "diff", Path: "git diff", Title: "git diff",
		Content: "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n+one\n two\n-three\n"})
	p.until("document.querySelector('#ask .about-it')?.textContent === 'Size1 changed file, +1 \u22121'")
	p.press("Enter")
	p.untilHere("the diff is over the hub", func() bool { return h.overHub() == id })
}

func TestReview_LinksInItsTextOpenInTheBrowser(t *testing.T) {
	// a text can be a stranger's, and over the hub a link would open with the logins of the user
	h := newHub(t)
	p, _, _, _ := h.three()
	h.review("S3", agtermtest.Review{Cards: []agtermtest.Card{decide(2, "Go?")},
		Content: "<img src=x onerror=alert(1)> see https://example.com/a and [this](/tmp/a.png)\nin one line\n"})
	p.openTask("three")
	p.until("document.querySelector('#ask .context') !== null")
	assert.Zero(t, p.count("#ask .context :is(img, br, .md)"))
	assert.Equal(t, []string{"https://example.com/a _blank"}, p.each("#ask .context a", "n.href + ' ' + n.target"))
}

func TestDraft_IsApprovedFromItsCard(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.drafts()
	assert.Equal(t, "Review waiting", p.attr("#ask", "data-name"))
	assert.Equal(t, []string{"fix: the lexer", "What", "One job does both. The docs need their own change.", "Size", "code +107 \u221219, tests +46",
		"Submit", "pushes, opens the PR and merges it", "Submit ⌘↵", "Open review ↵"}, p.linesOf("#ask"))
	p.press("Meta+Shift+Enter")
	p.quiet()
	assert.Equal(t, "open", h.stateOf(id))
	p.press("Meta+Enter")
	h.submitted(id)
	p.until("document.querySelector('#ask .approve') === null")
	assert.Empty(t, h.overHub())
	found, err := h.record.Approval(t.Context(), id)
	require.NoError(t, err)
	assert.Equal(t, []any{store.ApprovalApproved, int64(0), store.AuthorUser}, []any{found.State, found.Revision, found.By})
}

func TestDraft_WithANoteOfTheUserIsNotApprovedFromItsCard(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.drafts()
	p.press("Enter")
	p.untilHere("the draft is over the hub", func() bool { return h.overHub() == id })
	h.app.ChangeReview(id, func(r *agtermtest.Review) { r.Notes = []agtermtest.Note{{Text: "no"}} })
	h.putsAside(id)
	p.until("document.querySelector('#ask .about-it')?.textContent.includes('Notes1 of yours')")
	assert.Zero(t, p.count("#ask .approve"))
	p.press("Meta+Enter")
	p.quiet()
	assert.Equal(t, "open", h.stateOf(id))
	assert.Empty(t, h.front.posts("/api/approve"))
}

func TestDraft_ThatChangedMeanwhileIsNotApproved(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := p.drafts()
	p.noNews(func() {
		h.app.ChangeReview(id, func(r *agtermtest.Review) { r.Notes = []agtermtest.Note{{Text: "no"}} })
		h.round()
		p.click("#ask .approve")
		p.untilHere("the submit is refused", func() bool { return len(h.front.posts("/api/approve")) == 1 })
	})
	p.until("document.querySelector('#ask .approve') === null")
	p.says("This review can only be answered on its page")
	assert.Equal(t, "open", h.stateOf(id))
	_, err := h.record.Approval(t.Context(), id)
	require.ErrorIs(t, err, store.ErrNotFound)
	h.app.EndReview(id, false)
	p.until(cardGone)
	assert.Empty(t, p.said(), "why it was refused was read on the card")
}

func TestDraft_OutOfSightIsShownBeforeItIsApproved(t *testing.T) {
	h := newHub(t)
	h.trio()
	h.talksLong("S3")
	p := h.open(look{width: 1000, height: 420})
	p.openTask("three")
	p.until("document.getElementById('talk').scrollHeight > 1.5 * document.getElementById('talk').clientHeight")
	p.quiet()
	p.scrollsToTheStart()
	id := h.approves("S3", draftTitle)
	p.until(approveOn)
	p.press("Meta+Enter")
	p.until("document.querySelector('#ask .approve').getBoundingClientRect().bottom <= document.getElementById('talk').getBoundingClientRect().bottom")
	p.quiet()
	assert.Equal(t, "open", h.stateOf(id))
	p.press("Meta+Enter")
	h.submitted(id)
}
