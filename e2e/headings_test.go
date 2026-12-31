//go:build e2e

package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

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
