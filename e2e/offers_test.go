//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	toThisTask = "button:text-is('Send to this task')"
	lastThree  = "[...document.querySelectorAll('#lines > .turn')].slice(-3).map((n) => n.textContent.trim())"
	askStarts  = "((ask, talk) => ask.top < talk.top)(...['ask', 'talk'].map((id) => document.getElementById(id).getBoundingClientRect()))"
	offerGone  = "document.querySelector('.task .unsent') === null && " + boxFree
	offerInAsk = "document.querySelector('#ask .unsent') !== null"
)

// offers has the supervisor put a text of the user under a task, unsent.
func (h *hub) offers(text string, task int64) {
	h.t.Helper()
	h.boss.run("offer", strconv.FormatInt(h.asked(text).ID, 10), strconv.FormatInt(task, 10))
}

func asks(question string) string {
	return "document.querySelector('#ask .md')?.textContent.trim() === " + quoted(question)
}

// tallAsk is a question higher than the page.
func tallAsk() string { return "Delete the branch?" + strings.Repeat("\\n\\nand more", 40) }

func TestOffers_ATextForMovedWorkStartsANewTaskWithOneMorePress(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.openTask("one")
	p.types("the card is hard to read")
	p.noNews(func() {
		h.claude("S1").run("moved", "S2 has it")
		p.press("Enter")
	})
	p.until("document.getElementById('said').textContent.includes('Enter now starts your text as a new task') && " + boxFree)
	p.until(boundTo + " === 'New task · it follows one'")
	assert.Equal(t, []string{"the card is hard to read", "Start new task"}, []string{p.box(), p.str("document.getElementById('send').title.split('.')[0]")})
	p.press("Enter")
	p.until(boxSent + " && " + noneOpen)
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, []any{"the card is hard to read", int64(0), store.StateOpen}, []any{sent.Text, sent.Task, sent.State})
	assert.Contains(t, sent.Context, fmt.Sprintf("follows task %d", one))
}

func TestOffers_ATextBegunBeforeTheSessionClosedGoesWithOnePress(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.openTask("one")
	p.types("the card is hard to read")
	p.noNews(func() {
		h.over("S1")
		p.press("Enter")
	})
	p.until(boxSent + " && " + noneOpen)
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, []any{"the card is hard to read", int64(0)}, []any{sent.Text, sent.Task})
	assert.Contains(t, sent.Context, fmt.Sprintf("with task %d, one", one))
}

func TestOffers_OneHasAButtonForEachPlaceItCanGo(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	for _, step := range []struct {
		text, press, held string
		task              int64
	}{{"and push it", "Send to this task", "half", one}, {"search is slow", "Start new task", "mine", 0}} {
		h.offers(step.text, one)
		p.openTask("one")
		p.until("document.querySelector('#lines .turn.unsent') !== null")
		p.press("Escape")
		p.types(step.held)
		p.click(fmt.Sprintf(".task .unsent button:text-is('%s')", step.press))
		p.until(offerGone)
		assert.Equal(t, []string{step.held, "New task"}, []string{p.box(), p.bound()})
		sent := h.newest(store.AuthorUser)
		assert.Equal(t, []any{step.text, step.task}, []any{sent.Text, sent.Task})
		p.press("Control+u")
	}
	assert.Equal(t, store.ContextSeparate, h.newest(store.AuthorUser).Context)
}

func TestOffers_OneTheUserDealtWithGoesWithOnePress(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.claude("S1").talk(prompt("go"), said("Preparing the merge", -1))
	p.untilHere("it said something", func() bool { return len(h.entries(store.Filter{Kinds: []string{store.KindSaid}})) == 1 })
	h.offers("do it now", one)
	p.openTask("one")
	p.click("#lines .unsent .close")
	p.until("document.querySelector('.unsent') === null && document.getElementById('lines').textContent.includes('Not sent')")
	last := get[[]string](p, lastThree)
	assert.Equal(t, []string{"Preparing the merge", "do it nowNot sent"}, last[len(last)-2:])
	p.quiet()
	p.sends("stop")
	p.until("(" + lastThree + ")[2].startsWith('stop')")
	assert.Equal(t, last[len(last)-2:], get[[]string](p, lastThree)[:2])
}

func TestOffers_AYesGoesToANewerQuestionOnlyWithItInView(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.offers("yes", one)
	h.claude("S3").permits("make build", "Build it")
	p.openTask("three")
	p.until("document.querySelector('#ask form') !== null && document.querySelector('.task .unsent') !== null")
	assert.Zero(t, p.count(".moved"))
	send := rowOf(one) + " .unsent " + toThisTask
	p.oldNews(func() {
		h.claude("S1").run("need", "Delete the branch?\\n- all of it")
		p.click(send)
		p.until("document.getElementById('said').textContent === 'Not sent. The task has a new question' && " + boxFree)
		assert.True(t, p.sees("#said"))
		p.click(send)
		p.quiet()
		assert.Empty(t, h.waiting())
	})
	p.until("document.querySelector('.task .moved')?.textContent === 'It asks now: “Delete the branch? all of it”'")
	p.click(send)
	p.until(offerGone)
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, []any{"yes", h.task(one).Asked}, []any{sent.Text, sent.ReplyTo})
}

func TestOffers_ATextIsNotSentToAQuestionBelowWhatTheUserReads(t *testing.T) {
	for _, begun := range []string{"before", "after"} {
		t.Run("begun "+begun, func(t *testing.T) {
			h := newHub(t)
			p, one, _, _ := h.three()
			p.longTalk("one", "S1")
			h.claude("S1").run("need", "Commit it?", "Yes", "No")
			p.until(asks("Commit it?"))
			p.scrolls(1000000)
			p.quiet()
			if begun == "before" {
				p.types("yes")
			}
			p.scrolls(100)
			h.claude("S1").run("need", "Push to master?", "Yes", "No")
			p.until(asks("Push to master?"))
			assert.True(t, p.is("((ask, talk) => ask.top > talk.bottom)(...['ask', 'talk'].map((id) => document.getElementById(id).getBoundingClientRect()))"))
			if begun == "after" {
				p.eval("() => { const b = document.getElementById('box'); b.value = 'yes'; b.dispatchEvent(new Event('input', { bubbles: true })); }")
			}
			p.focus("#box")
			p.scrolls(100)
			p.press("Enter")
			p.quiet()
			assert.Empty(t, h.waiting())
			assert.True(t, p.is(askInView))
			assert.Equal(t, "yes", p.box())
			assert.Contains(t, p.said(), "new question")
			p.press("Enter")
			p.until(boxSent)
			assert.Equal(t, []any{"yes", h.task(one).Asked}, []any{h.newest(store.AuthorUser).Text, h.newest(store.AuthorUser).ReplyTo})
		})
	}
}

func TestOffers_OneAnswersNoQuestionThatWasNotOnScreen(t *testing.T) {
	for name, own := range map[string]look{"mac": {}, "phone": phone} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			one := h.work("S1", "one", "app")
			p := h.open(own)
			press := p.click
			if own.touch {
				press = func(at string, _ ...string) { p.tap(at) }
			}
			for n := range 18 {
				h.claude("S1").run("stage", "planning", fmt.Sprintf("step %d %s", n, strings.Repeat("long ", 50)))
			}
			press(".task")
			p.until("document.getElementById('talk').scrollHeight > document.getElementById('talk').clientHeight + 400")
			writes := func(text string) {
				p.eval("(text) => { const b = document.getElementById('box'); b.value = text; b.dispatchEvent(new Event('input', { bubbles: true })); }", text)
				p.untilHere("the text is saved", func() bool { return h.draft(store.ViewTasks, 0, one) == text })
				d, err := h.record.Draft(t.Context(), store.Box{Window: h.window, View: store.ViewTasks, Task: one})
				require.NoError(t, err)
				assert.Zero(t, d.Need, "it is no answer to the question")
			}
			writes("my own words")
			h.offers("yes", one)
			h.claude("S1").run("need", tallAsk())
			p.until(offerInAsk)
			p.eval("() => document.querySelector('#ask .unsent .acts').scrollIntoView({ block: 'start' })")
			assert.True(t, p.is(askStarts))
			press("#ask .unsent " + toThisTask)
			p.quiet()
			assert.Empty(t, h.waiting())
			assert.True(t, p.is(askInView))
			assert.Equal(t, "my own words", p.box())
			writes("my own words, more")
			press("#ask .unsent " + toThisTask)
			p.until("document.querySelector('#ask .unsent') === null && " + boxFree)
			assert.Equal(t, []any{"yes", h.task(one).Asked}, []any{h.newest(store.AuthorUser).Text, h.newest(store.AuthorUser).ReplyTo})
			assert.Equal(t, "my own words, more", p.box())
		})
	}
}

func TestOffers_AQuestionTheSearchScrolledAwayCountsAsNotSeen(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.longTalk("one", "S1")
	p.press("Control+f")
	p.types("zebra")
	p.scrolls(1000000)
	p.quiet()
	h.offers("yes", one)
	h.claude("S1").run("need", tallAsk(), "Keep it", "Paint a zebra")
	p.until(offerInAsk + " && document.getElementById('hits').textContent === '1 of 1'")
	assert.True(t, p.is(askStarts))
	p.click("#ask .unsent " + toThisTask)
	p.quiet()
	assert.Empty(t, h.waiting())
	assert.True(t, p.is(askInView))
}

func TestOffers_OneAnswersAQuestionTheUserHasSeenWithOnePress(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.longTalk("one", "S1")
	h.claude("S1").run("need", tallAsk())
	p.until("document.querySelector('#ask .md') !== null")
	p.eval("() => document.getElementById('ask').scrollIntoView({ block: 'start' })")
	p.quiet()
	p.scrolls(100)
	h.offers("yes", one)
	p.until(offerInAsk)
	p.eval("() => document.querySelector('#ask .unsent .acts').scrollIntoView({ block: 'start' })")
	assert.True(t, p.is(askStarts))
	p.click("#ask .unsent " + toThisTask)
	p.until("document.querySelector('#ask .unsent') === null && " + boxFree)
	assert.Equal(t, []any{"yes", h.task(one).Asked}, []any{h.newest(store.AuthorUser).Text, h.newest(store.AuthorUser).ReplyTo})
}

func TestOffers_OneAnswersNoQuestionThatIsStillRead(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.longTalk("one", "S1")
	p.scrolls(1000000)
	p.quiet()
	release := h.front.hold("/api/task")
	h.claude("S1").run("need", "Delete the branch?", "Yes", "No")
	h.offers("yes", one)
	p.until("document.querySelector('.task.focus.needs .unsent') !== null")
	p.click("#lines .unsent " + toThisTask)
	p.rounds()
	assert.Empty(t, h.front.posts("/api/send-offered"))
	release()
	p.until(offerInAsk + " && " + askInView)
	p.click("#ask .unsent " + toThisTask)
	p.until("document.querySelector('#ask .unsent') === null && " + boxFree)
	assert.Equal(t, []any{"yes", h.task(one).Asked}, []any{h.newest(store.AuthorUser).Text, h.newest(store.AuthorUser).ReplyTo})
}

func TestOffers_AnAnswerThatCameBackAfterARestartStaysWithItsTask(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.claude("S1").run("need", "Commit it?")
	need := h.task(one).Need
	h.sql("INSERT INTO drafts (window, view, chat, task, text, conversation, need) VALUES (?, ?, 0, ?, 'yes', '', ?)", h.window, store.ViewTasks, one, need)
	h.sql("UPDATE tasks SET need = 0 WHERE id = ?", one)
	h.claude("S3").run("need", "Push it?")
	p.quiet()
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.SavePlace(ctx, store.Place{Window: h.window, View: store.ViewTasks, Task: one})
	})
	p.load()
	p.until(boxIs + "'yes' && " + openTitle + " === 'one'")
	for _, refused := range []bool{false, true} {
		if refused {
			p.press("Enter")
			p.until("document.getElementById('said').textContent.includes('That conversation ended') && " + boxFree)
		}
		p.openTask("three")
		assert.Empty(t, p.box())
		p.openTask("one")
		p.until(boxIs + "'yes' && document.querySelector('#inspect h2')?.textContent === 'one'")
	}
	p.press("Enter")
	p.until(boxSent)
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, []any{"yes", one}, []any{sent.Text, sent.Task})
}

func TestOffers_NothingIsSentPastAPromptThePageStillShows(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.offers("yes", one)
	h.app.ChangeSession("S1", func(s *agtermtest.Session) { s.Status, s.StatusPane = "blocked", "right" })
	h.claude("S1").run("need", "Push it?")
	p.openTask("one")
	p.until("document.querySelector('.task.focus p')?.textContent.startsWith('Its other agent')")
	assert.Zero(t, p.count(".unsent "+toThisTask))
	p.types("yes")
	p.oldNews(func() {
		h.app.ChangeSession("S1", func(s *agtermtest.Session) { s.Status, s.StatusPane = "idle", "" })
		h.round()
		p.press("Enter")
		p.quiet()
		assert.Equal(t, "yes", p.box())
		assert.Empty(t, h.waiting())
	})
	p.until(asks("Push it?"))
	assert.Empty(t, h.waiting())
	require.Empty(t, h.front.posts("/api/send"))
}
