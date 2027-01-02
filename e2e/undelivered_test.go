//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/ctl"
	hubs "github.com/umputun/agterm-hub/app/hub"
	"github.com/umputun/agterm-hub/app/store"
)

const picked = "document.querySelector('#ask .choice.on')?.dataset.text ?? ''" // the likely answer that is picked

// isAsked has a session ask a question, with likely answers or none, and opens its task with Tab.
func (p *page) isAsked(session, words string, answers ...string) {
	p.t.Helper()
	p.h.claude(session).run("need", append([]string{words}, answers...)...)
	p.until("!document.getElementById('attention').hidden")
	p.press("Tab")
	p.until(fmt.Sprintf("document.querySelector('#ask .md') !== null && !!document.querySelector('#ask #box') === %t", len(answers) > 0))
}

// undelivers has the texts that wait for their sessions fail there.
func (h *hub) undelivers() {
	h.t.Helper()
	h.change(func(ctx context.Context, s *store.Store) error {
		all, err := s.Undelivered(ctx, h.window)
		require.NotEmpty(h.t, all)
		for _, one := range all {
			if err == nil {
				err = s.FailMessage(ctx, one.ID, "It was not delivered")
			}
		}
		return err
	})
}

// sendsReply sends the user's own answer to a question of task three, held where the page cannot see it fail.
func (p *page) sendsReply() {
	p.t.Helper()
	p.isAsked("S3", "Push it?", "Yes", "No")
	p.types("yes")
	p.press("Enter")
	p.until("document.getElementById('box').value === '' && !document.getElementById('box').readOnly")
}

// sendsPick sends a likely answer to a question of task three.
func (p *page) sendsPick() {
	p.t.Helper()
	p.isAsked("S3", "Push it?", "yes", "no")
	p.quiet()
	p.press("Alt+Digit1", "Enter")
	p.until("document.getElementById('box').value === '' && !document.getElementById('box').readOnly")
}

// pickGoes ends the question of task three, which has to take the pick for it along.
func (p *page) pickGoes() {
	p.t.Helper()
	for _, one := range p.h.tasks() {
		if one.Title == "three" {
			p.h.claude("S3").run("answered", strconv.FormatInt(one.Need, 10))
		}
	}
	p.until("document.querySelectorAll('button.choice').length === 0")
	assert.Equal(p.t, []string{"", "The question went away. Your pick was not sent"}, []string{p.box(), p.said()})
	p.quiet()
	all, err := p.h.record.Drafts(p.t.Context(), p.h.window)
	require.NoError(p.t, err)
	for _, one := range all {
		assert.Empty(p.t, one.Text)
	}
}

func (h *hub) failedTexts() int {
	h.t.Helper()
	return len(h.entries(store.Filter{States: []string{store.StateFailed}}))
}

const back = "document.getElementById('box').value === 'yes' && !document.getElementById('box').readOnly"

func TestUndelivered_AnAnswerComesBackToItsQuestionOnce(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.sendsReply()
	h.undelivers()
	p.until("document.getElementById('box').value === 'yes' && document.querySelector('#ask #box') !== null")
	p.press("Meta+a", "Backspace")
	p.rounds()
	assert.Empty(t, p.box())
}

func TestUndelivered_AnAnswerThatIsRefusedIsNotTakenBackAgain(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.front.stand("/api/take-back", answer(http.StatusConflict, map[string]string{"error": "no"}))
	p.sendsReply()
	h.undelivers()
	p.until("document.getElementById('said').innerText === 'no' && !document.getElementById('box').readOnly")
	p.rounds()
	assert.Len(t, h.front.posts("/api/take-back"), 1)
}

func TestUndelivered_ATextTakenBackIsInTheBoxWhenTheNextLookFails(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.sendsReply()
	release := h.front.hold("/api/take-back")
	h.undelivers()
	p.untilHere("it is taken back", func() bool { return h.front.holding("/api/take-back") > 0 })
	h.front.stand("/api/state", answer(http.StatusInternalServerError, map[string]string{"error": "busy"}))
	release()
	p.until("document.getElementById('box').value === 'yes'")
	assert.Len(t, h.front.posts("/api/take-back"), 1)
}

func TestUndelivered_AnAnswerWaitsWhileTheUserWrites(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	p.sendsReply()
	p.types("no, wait")
	h.undelivers()
	p.waitFor("#ask .unsent")
	p.rounds()
	p.quiet()
	assert.Equal(t, []string{"no, wait", "no, wait"}, []string{p.box(), h.draft(store.ViewTasks, 0, three)})
	// a second press saved the box that was still empty over the text on its way
	p.eval("() => { const b = document.querySelector('#ask .unsent button'), box = document.getElementById('box'); box.select(); document.execCommand('delete'); b.click(); b.click(); }")
	p.until(back)
	p.quiet()
	assert.Equal(t, []string{"yes", "yes"}, []string{p.box(), h.draft(store.ViewTasks, 0, three)})
}

func TestUndelivered_APickStaysAPick(t *testing.T) {
	const twoAnswers = " && document.querySelectorAll('button.choice').length === 2"
	for name, steps := range map[string]func(h *hub, p *page){
		"by itself": func(h *hub, p *page) {
			h.undelivers()
		},
		"with a press": func(h *hub, p *page) {
			p.types("no, wait")
			h.undelivers()
			p.waitFor("#ask .unsent")
			// in one step: with an empty box it comes back by itself at the next round
			p.eval("() => { document.getElementById('box').select(); document.execCommand('delete'); document.querySelector('#ask .unsent button').click(); }")
		},
		"from the list": func(h *hub, p *page) {
			p.press("Escape")
			h.undelivers()
			p.click(".task .unsent button")
		},
		"under a review": func(h *hub, p *page) {
			h.undelivers()
			id := h.review("S3", agtermtest.Review{Title: "Look at this"})
			p.until("document.querySelectorAll('button.choice').length === 0")
			p.click("#lines .unsent button")
			p.rounds()
			assert.Empty(p.t, p.box())
			assert.Equal(p.t, 1, h.failedTexts())
			h.app.EndReview(id, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			p, _, _, _ := h.three()
			p.sendsPick()
			steps(h, p)
			p.until(back + twoAnswers + " && (" + picked + ") === 'yes'")
			p.pickGoes()
		})
	}
}

func TestUndelivered_PuttingAPickBackLeavesATextForAnotherTaskWhereItIs(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.sendsPick()
	p.press("Escape")
	p.openTask("one")
	p.types("half a thought")
	h.undelivers()
	p.click(".task .unsent button")
	p.until(openTitle + " === 'three' && " + back + " && (" + picked + ") === 'yes'")
	assert.Equal(t, "Draft: half a thought", p.text(".task .held"))
	assert.Zero(t, h.failedTexts())
	p.openTask("one")
	assert.Equal(t, []string{"half a thought", "half a thought"}, []string{p.box(), h.draft(store.ViewTasks, 0, one)})
}

func TestTalk_ATextPassedOnDoesNotMoveWhatIsRead(t *testing.T) {
	// a text sent to another task counted as sent here
	h := newHub(t)
	p, one, two, _ := h.three()
	p.fillsTalk("one")
	p.eval("document.getElementById('talk').scrollTop = 200")
	p.quiet()
	entry := h.asked("shorten the title").ID
	h.boss.run("offer", strconv.FormatInt(h.asked("yes").ID, 10), strconv.FormatInt(two, 10))
	p.click("#board .unsent >> text=Send to this task")
	p.until("document.querySelectorAll('#board .unsent').length === 0 && !document.getElementById('box').readOnly")
	p.rounds()
	h.boss.run("forward", strconv.FormatInt(entry, 10), strconv.FormatInt(one, 10))
	assert.Contains(t, h.claude("S1").takes(), "shorten the title")
	p.until("document.getElementById('lines').textContent.includes('shorten the title')")
	assert.Less(t, p.num("document.getElementById('talk').scrollTop"), 400.)
	assert.True(t, p.sees("#jump-to"))
	p.types("and this")
	p.press("Enter")
	p.until("document.getElementById('lines').textContent.includes('and this') && ((talk) => talk.scrollHeight - talk.scrollTop - talk.clientHeight < 2)(document.getElementById('talk'))")
}

func TestUndelivered_ATextOfAProgramIsNamedAndHasNothingToPress(t *testing.T) {
	h := newHub(t)
	p, _, two, _ := h.three()
	p.openTask("two")
	_, err := ctl.Run(t.Context(), h.socket(), ctl.Request{Name: hubs.Control, Args: []string{"send", strconv.FormatInt(two, 10), "and the docs"}})
	require.NoError(t, err)
	const line = "document.querySelector('#lines .turn.auto')?.innerText.trim().split(/\\n+/).join(' / ')"
	p.until(line + " === 'A program / and the docs / Waiting for the session'")
	assert.Equal(t, []string{"Copy message"}, p.menu("#lines .turn.auto"), "its words can be a stranger's")
	p.press("Escape")
	h.undelivers()
	p.until(line + " === 'A program / and the docs / Not read'")
	assert.Zero(t, p.count("#lines .turn.auto button, .unsent"))
	assert.Empty(t, p.box())
}
