//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/hooks"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	// cardSeen is whether the card is on screen from its start, or to its answers when it is taller than that
	cardSeen = `((ask, at, answers) => ask.height > 0 && ask.top >= at.top - 1 && (ask.top <= at.top + 9 || (answers ?? ask.bottom) <= at.bottom + 1))(
  ...['ask', 'talk'].map((id) => document.getElementById(id).getBoundingClientRect()), document.querySelector('#ask :is(.choice, .field, .row)')?.getBoundingClientRect().top)`
	cardOverTop = "document.getElementById('ask').getBoundingClientRect().top < document.getElementById('talk').getBoundingClientRect().top"
	askForm     = "document.querySelector('#ask form') !== null"
)

// longTalk reports so much that the details of its task scroll far.
func (c *claude) longTalk() {
	c.h.t.Helper()
	for n := range 18 {
		c.run("stage", "planning", fmt.Sprintf("step %d %s", n, strings.Repeat("long ", 50)))
	}
}

func (p *page) scrollTalk(to int) {
	p.t.Helper()
	p.eval(fmt.Sprintf("document.getElementById('talk').scrollTop = %d", to))
}

// answersOf are the texts of the user to a task with the question each was typed for, oldest first.
func (h *hub) answersOf(task int64) []reply {
	h.t.Helper()
	h.settles()
	res := []reply{}
	require.NoError(h.t, h.db.SelectContext(h.t.Context(), &res, `SELECT m.text, m.need FROM messages m JOIN log l ON l.id = m.log
WHERE m.task = ? AND l.author = ? AND l.id > (SELECT min(id) FROM log WHERE task = m.task) ORDER BY l.id`, task, store.AuthorUser))
	return res
}

type reply struct {
	Text string `db:"text"`
	Need int64  `db:"need"`
}

// refusedByEsc has Esc close the question of a Claude, which ends its turn.
func (c *claude) refusedByEsc(call string) {
	c.h.onKeys(c.session, func(string) {
		c.adds(returned(call, row{"is_error": true, "content": "no"}),
			timed("user", -.002, row{"message": row{"content": []row{{"type": "text", "text": "[Request interrupted by user for tool use]"}}}}))
		c.h.app.ChangeSession(c.session, func(s *agtermtest.Session) { s.Left.Screen, s.Status = idleScreen, "idle" })
		c.hook(hooks.Interrupt)
		c.again()
	})
}

func TestKey_OneThatGotLostOffersTheSessionOnce(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").waitsOver(h.recordedScreen("cut"), "Bash", runsBeside())
	p := h.openAtPrompt()
	h.front.stand("/api/press", broken)
	p.press("Alt+Digit1", "Enter")
	p.until("document.getElementById('said').textContent.startsWith('It is not known')")
	assert.Equal(t, []string{"false"}, p.each("#ask .answer-there", "String(n.disabled)"))
}

func TestKey_WhatBecameOfItIsReadOverTheNextScreen(t *testing.T) {
	const ready = "document.querySelector('#ask .send')?.disabled === false"
	h := newHub(t)
	h.trio()
	c := h.claude("S3")
	c.waitsOver(h.recordedScreen("edit"), "Edit")
	p := h.openAtPrompt()
	h.front.stand("/api/press", answer(http.StatusOK, map[string]string{"result": "sent"}))
	release := h.front.hold("/api/press")
	p.press("Alt+Digit2", "Enter")
	p.rounds()
	assert.False(t, p.is(ready))
	p.openTask("two")
	p.until("!" + askForm)
	p.openTask("three")
	p.until(askForm)
	assert.False(t, p.is(ready), "a key is on its way there")
	release()
	p.until("document.getElementById('said').textContent.startsWith('Sent. Open the session')")
	c.shows(h.recordedScreen("whole_plan"), true)
	p.until("document.querySelector('#ask legend')?.textContent === 'Would you like to proceed?' && " + ready)
	assert.Contains(t, p.said(), "Sent. Open the session")

	h.front.stand("/api/press", nil)
	p.noNews(func() {
		c.shows(h.recordedScreen("edit"), true)
		p.press("Alt+Digit2", "Enter")
		p.until("document.getElementById('said').textContent.includes('no key was sent')")
	})
	p.until("document.querySelector('#ask legend')?.textContent === 'Do you want to make this edit to a.txt?'")
	assert.Contains(t, p.said(), "no key was sent")
	assert.Empty(t, h.typed("S3"))
}

func TestKey_APressAnswersNoPromptWhoseStartWasNotOnScreen(t *testing.T) {
	for _, tt := range []struct {
		name, answer string
		look         look
		prompt       func(c *claude)
	}{
		{"with a click", "1", look{width: 1291, height: 420}, func(c *claude) { c.permits("touch made.txt", "Create an empty file") }},
		{"with a tap", "2", look{width: 390, height: 420, touch: true}, func(c *claude) { c.waitsOver(c.h.recordedScreen("whole_plan"), "ExitPlanMode") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHub(t)
			h.work("S1", "one", "app")
			c := h.claude("S1")
			c.longTalk()
			p := h.open(tt.look)
			press := p.click
			if tt.look.touch {
				press = func(selector string, _ ...string) { p.tap(selector) }
			}
			press(".task h3")
			p.until("document.getElementById('lines').textContent.includes('step 17')")
			p.scrollTalk(100)
			tt.prompt(c)
			p.until("document.querySelector('#ask form .choice') !== null")
			assert.False(t, p.is(cardSeen))
			p.eval("document.querySelector('#ask .choice').scrollIntoView({ block: 'start' })")
			p.quiet()
			require.True(t, p.is(cardOverTop))
			press(fmt.Sprintf("#ask .choice >> nth=%d", int(tt.answer[0]-'1')))
			press("#ask form .send")
			p.quiet()
			assert.Empty(t, h.typed("S1"))
			assert.True(t, p.is(cardSeen))
			press("#ask form .send")
			p.untilHere("a key is typed", func() bool { return len(h.typed("S1")) > 0 })
			p.until("!" + askForm)
			assert.Equal(t, []string{tt.answer}, h.typed("S1"))
		})
	}
}

func TestCard_AQuestionWithoutLikelyAnswersIsALineOverTheUsualBox(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.claude("S3").run("need", "What is wrong there?\n\nA screenshot helps.")
	h.claude("S2").run("need", "Push it?", "Yes", "No")
	p.until("document.getElementById('attention').textContent === '2 need you'")
	assert.Equal(t, []string{"three false", "two true"}, p.each(".task:is(.needs, .needs-words)", "n.querySelector('h3').textContent + ' ' + n.classList.contains('needs')"))
	p.openTask("three")
	p.until("document.querySelector('#ask .md') !== null && " + boxFree)
	assert.Zero(t, p.count("#ask #box"))
	p.pastes(1, "")
	p.until("document.querySelectorAll('#shots img').length === 1")
	need := h.task(three).Asked
	p.types("first line")
	p.press("Shift+Enter")
	p.types("second line")
	p.press("Enter")
	p.until(boxSent)
	require.Len(t, h.pictures(), 1)
	assert.Equal(t, []reply{{"first line\nsecond line\n" + h.pictures()[0], need}}, h.answersOf(three))
	assert.Contains(t, h.claude("S3").takes(), "second line")
	p.until("document.getElementById('attention').textContent === '1 needs you' && document.querySelector('.task.needs-words') === null")
}

func TestCard_OneTheUserClosesIsALineOverTheUsualBox(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.claude("S3").run("need", "Push it?", "Yes (Recommended)", "No")
	p.until("!document.getElementById('attention').hidden")
	p.press("Tab")
	p.until("document.querySelector('#ask #box') !== null")
	p.press("Alt+Digit1")
	p.click("#ask > .leave")
	p.until("document.querySelector('#ask .choice') === null && document.querySelector('#ask #box') === null && " + boxFree)
	assert.Equal(t, []string{"", "1 needs you", "box"}, []string{p.box(), p.text("#attention"), p.str(focused)})
	assert.Equal(t, 1, p.count(".task.focus.needs-words"))
	assert.Equal(t, []string{"Yes (Recommended)", "No"}, p.texts("#ask li"))
	need := h.task(three).Asked
	p.types("only after the tests")
	p.press("Enter")
	p.until(boxSent)
	assert.Equal(t, []reply{{"only after the tests", need}}, h.answersOf(three))
}

func TestCard_ADialogTheUserClosesGetsEscAndTheWordsGoToTheBox(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	p.openTask("three")
	p.pastes(1, "")
	p.until("document.querySelectorAll('#shots img').length === 1")
	p.types("look")
	questions := []question{choice("Which size?", "Medium", "Large"), choice("Which color?", "Red", "Blue")}
	c := h.claude("S3")
	c.talk(prompt("go"), calls("ASK1", "AskUserQuestion", row{"questions": questions}))
	c.refusedByEsc("ASK1")
	c.shows(questionScreen(questions...), true)
	p.until(askForm)
	p.press("Escape")
	assert.Empty(t, p.title())
	assert.Empty(t, h.typed("S3"))
	p.openTask("three")
	p.until(askForm)
	p.click("text=Something else >> visible=true")
	p.types("neither")
	p.click("#ask form .choice >> text=Large")
	c.shows(strings.Replace(questionScreen(questions...), "Medium", "Med\n     ium", 1), true)
	p.until(askForm + " && document.querySelector('#ask form input[type=text]') === null")
	p.press("Control+x")
	p.until("!" + askForm + " && document.getElementById('box').value === 'look\\nneither' && " + boxFree)
	assert.Equal(t, []string{"\x1b"}, h.typed("S3"))
	assert.True(t, p.sees("footer #box"))
	assert.Equal(t, "1 needs you", p.text("#attention"))
	p.until("document.getElementById('ask').innerText.includes('Large')")
	p.quiet()
	need := h.task(three).Asked
	p.press("Enter")
	p.until(boxSent)
	assert.Equal(t, []reply{{"look\nneither\n" + h.pictures()[0], need}}, h.answersOf(three))
	asked := 0
	for _, one := range h.lines(three) {
		if strings.Contains(one.Text, "Large") {
			asked++
		}
	}
	assert.Equal(t, 1, asked)
}

func TestCard_ADialogThatWasNotOnScreenIsNeverClosed(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	c := h.claude("S1")
	c.longTalk()
	p := h.open()
	p.openTask("one")
	p.until("document.getElementById('lines').textContent.includes('step 17')")
	p.scrollTalk(100)
	c.asks("", choice("Which size?", "Medium", "Large"))
	p.until(askForm + " && !document.getElementById('jump-to').hidden")
	p.press("Control+x")
	assert.True(t, p.is(cardSeen))
	assert.Empty(t, h.front.posts("/api/close"))
	p.eval("document.activeElement.blur(); getSelection().selectAllChildren(document.querySelector('#ask .md'))")
	c.permits("touch made.txt", "Create an empty file")
	p.rounds(3)
	p.press("Control+x")
	p.until("document.body.innerText.includes('Not closed') && " + boxFree)
	assert.Empty(t, h.typed("S1"))
}

func TestKey_TheKeyboardOfAPhoneHidesTheViewsBesideAQuestion(t *testing.T) {
	// with the question open the styles for a low page came one change late, so the views stayed or were gone for good
	const shown = "['header', '#about .plan-name'].map((s) => document.querySelector(s).checkVisibility())"
	h := newHub(t)
	h.work("S1", "one", "app")
	c := h.claude("S1")
	c.run("plan", "1", "Read", "Build", "Ship")
	c.run("need", "Which one?", "Yes", "No")
	p := h.open(phone)
	p.tap(".task h3")
	p.until("document.querySelector('#ask #box') !== null")
	for _, height := range []int{355, 698, 355, 698} {
		p.size(390, height)
		assert.Equal(t, []bool{height > 480, height > 480}, get[[]bool](p, shown), height)
	}
}
