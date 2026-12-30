//go:build e2e

package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

const longTitle = "wait for a page to finish loading before the files are dropped, also in a window that was just restored"

// flow is a session that a program opened for a review, with the title of what it reviews in its bar, and adds itself.
func (h *hub) flow(session, title, about string) *claude {
	h.t.Helper()
	h.session(agtermtest.Session{ID: session, Name: "app", Cwd: h.project("app"), Context: about})
	c := h.claude(session)
	c.talk(prompt("/review"))
	c.run("add", title, "--from", "nightly")
	return c
}

func TestHeading_ATaskOfAFlowNamesItAndCanOnlyLeaveOnceItsSessionIsGone(t *testing.T) {
	h := newHub(t)
	c := h.flow("S1", "PR #168", "")
	p := h.open()
	p.rounds()
	assert.Empty(t, p.titles())
	c.run("need", "Merge it?")
	p.until("document.querySelector('.task .source')?.textContent === 'nightly'")
	id := h.tasks()[0].ID
	h.app.Close("S1")
	p.openTask("PR #168")
	p.waitFor("text=Take off the list")
	assert.Zero(t, p.count("text=Start again"))
	p.click("text=Take off the list")
	p.until("document.querySelectorAll('.task').length === 0")
	assert.NotZero(t, h.task(id).Archived)
}

func TestHeading_AReviewHasTheTitleOfItsPullRequest(t *testing.T) {
	h := newHub(t)
	h.flow("S1", "PR #168", "pr #168: "+longTitle).run("need", "Merge it?")
	p := h.open()
	assert.Equal(t, []string{"PR #168: " + longTitle}, p.titles())
	assert.Equal(t, []bool{true, true}, get[[]bool](p, `(([title, flow, act]) => [title.right <= flow.left, flow.right <= act.left])(
  ['h3', '.source', '.act'].map((at) => document.querySelector('.task ' + at).getBoundingClientRect()))`))
	p.fill("#query", "loading 168")
	assert.Equal(t, []string{"PR #168: " + longTitle}, p.titles())
	p.fill("#query", "")
	p.click(".task")
	p.until("document.querySelector('#about h2')?.textContent.startsWith('PR #168: wait for a page')")
	p.quiet()
	assert.NotContains(t, p.text("#lines"), "loading")
}

func TestHeading_TheBoxNamesAReviewAsItsRowDoes(t *testing.T) {
	h := newHub(t, setup{settings: map[string]string{"shown-sources": "nightly"}})
	first, second := h.flow("S1", "PR #1", "pr #1: "+longTitle), h.flow("S2", "PR #2", "pr #2: "+longTitle)
	p := h.open()
	bound := func(want string) {
		t.Helper()
		p.untilHere("the box is for "+want, func() bool { return p.bound() == want })
	}
	p.click("text=PR #1:")
	bound("To · app · PR #1: " + longTitle)
	assert.False(t, p.sees("#to"))
	first.run("moved", "S2 has it")
	bound("New task · it follows PR #1: " + longTitle)
	assert.Equal(t, []bool{true, true}, get[[]bool](p, `(([label, fresh, line]) => [label.right <= fresh.left, fresh.right <= line.right])(
  ['to', 'fresh', 'field'].map((id) => document.getElementById(id).getBoundingClientRect()))`))
	p.click("text=PR #2:")
	bound("To · app · PR #2: " + longTitle)
	second.run("finish", "reviewed")
	h.app.Close("S2")
	bound("Continue · app · PR #2: " + longTitle)
}
