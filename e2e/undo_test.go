//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"

	"github.com/playwright-community/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	clearCross = "[aria-label='Clear text']"
	pickedOnes = "document.querySelectorAll('.choice.on').length"
)

// asksAgain has a Claude ask its task, whose card is open once this returns.
func (p *page) asksAgain(c *claude, text string, answers ...string) {
	p.t.Helper()
	c.run("need", append([]string{text}, answers...)...)
	p.until("document.querySelector('.task.focus, .task.needs') !== null")
	p.openTask("one")
	p.until("document.getElementById('ask').textContent.includes(" + quoted(text) + ") && document.querySelector('#ask #box') !== null && " + boxFree)
}

// putBack types a text and leaves its place for a moment, after which the page itself puts it into the box. A browser can
// take several steps of typed words back at once.
func (p *page) putBack(text string) {
	p.t.Helper()
	p.types(text)
	p.press("Control+j", "Control+j")
	p.until("document.getElementById('box').value === " + quoted(text))
}

func TestClear_TheTextGoesInOnePressAndUndoBringsItBack(t *testing.T) {
	const height = "document.getElementById('box').offsetHeight"
	text := "one\ntwo\nthree"
	h := newHub(t)
	p := h.open()
	p.pastesPictures(1)
	low := p.num(height)
	for name, clears := range map[string]func(){"the cross": func() { p.click(clearCross) }, "the key": func() { p.press("Control+u") }} {
		assert.False(t, p.sees(clearCross), name)
		p.fill("#box", text)
		p.reload()
		p.until("document.getElementById('box').value !== '' && " + pastedPictures + " === 1")
		high := p.num(height)
		p.eval("document.getElementById('box').setSelectionRange(5, 5)")
		clears()
		assert.Equal(t, []string{"", "box"}, []string{p.box(), p.str(focused)}, name)
		assert.InDelta(t, low, p.num(height), 0, name)
		p.press("Meta+z")
		p.until("document.getElementById('box').value !== ''")
		assert.Equal(t, text, p.box(), name)
		assert.InDelta(t, high, p.num(height), 0, name)
		clears()
		p.reload()
		p.until(pastedPictures + " === 1")
		assert.Empty(t, p.box(), name)
		assert.Equal(t, h.pictures()[0], h.draft(store.ViewTasks, 0, 0), name)
	}
}

func TestClear_WorksInAChatAndInAQuestion(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	for _, tt := range []struct {
		view string
		task int64
		goes func()
	}{
		{store.ViewChat, 0, func() { p.press("Control+j") }},
		{store.ViewTasks, one, func() { p.press("Control+j"); p.asksAgain(h.claude("S1"), "Push it?", "yes") }},
	} {
		tt.goes()
		p.types("not yet")
		p.quiet()
		assert.Equal(t, "not yet", h.draft(tt.view, 0, tt.task))
		p.click(clearCross)
		assert.Empty(t, p.box())
		p.quiet()
		assert.Empty(t, h.draft(tt.view, 0, tt.task))
		p.types("no")
		p.press("Control+u")
		assert.Empty(t, p.box())
	}
}

func TestClear_CanBeUndoneAfterThePageLookedForNews(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	for text, puts := range map[string]func(){"a new task": func() { p.putBack("a new task") }, "in chat": func() {
		p.press("Control+j")
		p.types("in chat")
		p.press("Control+j")
		p.openTask("one")
		p.press("Control+j")
	}} {
		puts()
		p.until("document.getElementById('box').value === " + quoted(text))
		p.press("Control+u")
		p.rounds(2)
		p.quiet()
		p.press("Meta+z")
		p.quiet()
		assert.Equal(t, text, p.box())
		p.press("Control+u")
		if text == "in chat" {
			p.press("Control+j", "Control+n")
		}
	}
}

func TestClear_AnUndoneAnswerIsNeverForAnotherQuestion(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S2").run("need", "Delete it?", "yes", "no")
	for name, turns := range map[string]func(){"another task": func() { p.click("text=two") }, "a new question": func() { h.claude("S1").run("need", "Delete it?", "yes", "no") }} {
		p.asksAgain(h.claude("S1"), "Push it?", "yes", "no")
		p.types("yes")
		p.press("Control+j", "Control+j")
		p.openTask("one")
		p.until("document.getElementById('box').value === 'yes'")
		p.press("Control+u")
		assert.Empty(t, p.box(), name)
		turns()
		p.until("document.getElementById('ask').textContent.includes('Delete it?')")
		p.quiet()
		p.press("Meta+z")
		p.quiet()
		assert.Empty(t, p.box(), name)
		p.types("no")
		p.press("Meta+z", "Meta+z")
		p.quiet()
		assert.Empty(t, p.box(), name)
		p.press("Enter")
		p.quiet()
		assert.Empty(t, h.front.posts("/api/send"), name)
	}
}

func TestClear_APickDoesNotComeBackAsOwnWords(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.asksAgain(h.claude("S1"), "Push it?", "yes", "no")
	p.press("Alt+Digit1")
	assert.Equal(t, "yes", p.box())
	assert.True(t, p.is(pickedOnes+" === 1"))
	p.press("Control+u")
	assert.Empty(t, p.box())
	assert.True(t, p.is(pickedOnes+" === 0"))
	p.press("Meta+z")
	p.quiet()
	assert.Empty(t, p.box())
	assert.Empty(t, h.drafts(store.ViewTasks))
	p.press("Alt+Digit2")
	assert.Equal(t, "no", p.box())
}

func TestClear_WordsAfterAPickAnswerTheQuestionOnScreen(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open()
	c := h.claude("S1")
	for name, clears := range map[string]func(){
		"the key": func() { p.press("Control+u") }, "the cross": func() { p.click(clearCross) },
		"the key in the box": func() { p.click("#box"); p.press("Control+u") },
	} {
		p.asksAgain(c, "Push it?", "yes", "no")
		p.quiet()
		p.press("Alt+Digit1")
		// marked words hold what is on screen
		p.quiet()
		require.NoError(t, p.Dblclick("#ask .md p", playwright.PageDblclickOptions{Position: &playwright.Position{X: 8, Y: 8}}))
		c.run("need", "Delete it?")
		p.until("document.querySelector('.task.focus').textContent.includes('Delete it?')")
		p.quiet()
		require.Contains(t, p.text("#ask"), "Push it?", name)
		p.noNews(func() {
			clears()
			p.types("no")
		})
		p.until("document.getElementById('ask').textContent.includes('Delete it?')")
		p.press("Enter")
		p.until("!['', 'Sending'].includes(document.getElementById('said').innerText) && " + boxFree)
		assert.Equal(t, "no", p.box(), name)
		p.press("Control+u", "Escape")
	}
	assert.Empty(t, h.answersOf(h.tasks()[0].ID))
}

func TestClear_TheKeyInAFormLeavesTheTextOfTheBox(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open()
	p.openTask("one")
	p.types("later")
	h.claude("S1").asks("", choice("Which size?", "Medium", "Large"))
	p.until(askForm)
	p.click("text=Something else")
	p.types("size 42")
	p.press("Control+u")
	assert.Equal(t, []string{"size 42", "later"}, []string{p.str("document.querySelector('#ask input[type=text]').value"), p.box()})
}

func TestClear_NothingGoesWhileItIsOnItsWay(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.pastesPictures(1)
	p.types("use blue")
	h.front.stand("/api/send", answer(http.StatusConflict, map[string]string{"error": "Not now"}))
	release := h.front.hold("/api/send")
	p.press("Enter")
	p.untilHere("it is on its way", func() bool { return h.front.holding("/api/send") == 1 })
	p.types(" and red")
	p.press("Enter", "Control+u")
	p.eval("document.querySelector(\"" + clearCross + "\").click(); document.querySelector(\"" + takeAway + "\").click()")
	assert.Equal(t, "use blue", p.box())
	release()
	p.until(boxFree)
	assert.Equal(t, "use blue", p.box())
	assert.True(t, p.is(pastedPictures+" === 1"))
	assert.Len(t, h.front.posts("/api/send"), 1)

	p.asksAgain(h.claude("S1"), "Push it?", "yes", "no")
	p.quiet()
	p.press("Alt+Digit1")
	release = h.front.hold("/api/send")
	p.press("Enter")
	p.untilHere("the pick is on its way", func() bool { return h.front.holding("/api/send") == 1 })
	p.press("Control+u")
	assert.Equal(t, "yes", p.box())
	release()
	p.until(boxFree)
}

func TestClear_ALongTextLeavesTheTalkWhereItIs(t *testing.T) {
	const top = "document.getElementById('talk').scrollTop"
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").longTalk()
	p := h.open()
	p.openTask("one")
	p.until("document.getElementById('lines').textContent.includes('step 17')")
	p.types("a")
	p.press("Control+j", "Control+j")
	p.openTask("one")
	p.press(strings.Split(strings.Repeat("Shift+Enter ", 5)+"Shift+Enter", " ")...)
	p.scrollTalk(200)
	p.quiet()
	at := p.num(top)
	p.press("Control+u")
	p.quiet()
	assert.InDelta(t, at, p.num(top), 2)
}

func TestBox_ATextTheUserComesBackToHasTheCaretAtItsEnd(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.types("fix it")
	p.press("ArrowLeft", "ArrowLeft", "ArrowLeft")
	p.openTask("one")
	p.types("X")
	assert.Equal(t, "X", p.box())
	p.press("Control+n")
	p.types("Y")
	assert.Equal(t, "fix itY", p.box())
	p.press("Control+u")
	p.putBack("one")
	p.types(" two")
	assert.Equal(t, "one two", p.box())
}

func TestBox_ATextThatWasNotDeliveredComesBackToIt(t *testing.T) {
	h := newHub(t)
	id := h.work("S1", "one", "app")
	p := h.open()
	p.openTask("one")
	p.types("use blue")
	p.press("Enter")
	p.until(boxSent)
	p.press("Escape")
	h.app.Close("S1")
	p.types("x")
	p.click("text=Put in the box")
	p.until("document.getElementById('box').value === 'use blue' && " + boxFree)
	p.quiet()
	assert.Equal(t, "one", p.title())
	assert.Equal(t, "use blue", h.draft(store.ViewTasks, 0, id))
	p.savesPlace(func(at *store.Place) { at.Task = id })
	p.reload()
	p.until("document.getElementById('box').value === 'use blue' && " + openTitle + " === 'one'")
	p.press("Escape")
	assert.Equal(t, "x", p.box())
}
