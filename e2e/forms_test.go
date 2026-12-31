//go:build e2e

package e2e

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/hooks"
)

const (
	ticked = "[...document.querySelectorAll('#ask input:checked')].map((n) => n.name + n.value)"
	// the number keys that act on the form now, with the place of its question
	keysNow = "[...document.querySelectorAll('#ask .choice kbd, #ask .count')].filter((n) => n.offsetParent).map((n) => n.textContent)"
	formOn  = "document.querySelector('#ask form') !== null"
	formOff = "document.querySelector('#ask form') === null"
)

// sizes are the two questions of a dialog, the second with boxes to tick.
func sizes() []question {
	tops := choice("Pick toppings", "Cheese", "Olives", "Basil: fresh")
	tops.Multi = true
	return []question{choice("Pick a size", "Small", "Medium", "Large"), tops}
}

// asksInTerminal opens a question dialog that no hook holds, such as one from before a restart of the server.
func (c *claude) asksInTerminal(questions ...question) {
	c.h.t.Helper()
	input := row{"questions": questions}
	c.talk(prompt("go"), calls("ASK1", "AskUserQuestion", input))
	c.hook(hooks.Tool, row{"tool_name": "AskUserQuestion", "tool_use_id": "ASK1", "tool_input": input})
	c.shows(questionScreen(questions...), true)
}

func TestForm_IsAnsweredWithTheNumberKeys(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	answers := h.claude("S3").asks("Two are left.", sizes()...)
	p.until("!document.getElementById('attention').hidden")
	p.press("Tab")
	p.until(formOn)
	assert.False(t, p.sees("#box"))
	assert.Equal(t, []string{"1 of 2", "⌥1", "⌥2", "⌥3", "⌥4"}, get[[]string](p, keysNow))
	p.press("3")
	assert.Empty(t, get[[]string](p, ticked))
	p.press("Alt+Digit3", "Alt+Digit1")
	assert.Equal(t, []string{"2 of 2", "⌥1", "⌥2", "⌥3", "⌥4"}, get[[]string](p, keysNow))
	p.rounds()
	p.press("Alt+Digit3")
	assert.Equal(t, []string{"q02", "q10", "q12"}, get[[]string](p, ticked))
	p.press("Enter")
	assert.Equal(t, map[string]string{"Pick a size": "Large", "Pick toppings": "Cheese, Basil"}, answers())
	p.until(formOff)
	p.until("document.activeElement.id === 'box' || document.activeElement === document.body")
	p.types("ok")
	assert.Equal(t, "ok", p.box())
}

func TestForm_TheRecommendedOptionComesFirstAndIsSentAsTheSessionHasIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	tops := choice("Pick toppings", "Cheese: it is", "Olives", "Basil (recommended)")
	tops.Multi = true
	answers := h.claude("S3").asks("", choice("Pick a size", "Small", "Medium", "Large (Recommended): `Large` it is"), tops)
	p.openTask("three")
	p.until(formOn)
	assert.Equal(t, []string{"⌥1|Large|recommended|Large it is", "⌥2|Small", "⌥3|Medium", "⌥4|Something else",
		"⌥1|Basil|recommended", "⌥2|Cheese|it is", "⌥3|Olives", "⌥4|Something else"},
		p.each("#ask .choice", "[...n.querySelectorAll('kbd, :scope > span, em, small')].map((e) => e.matches('small') ? e.textContent : e.firstChild.textContent).join('|')"))
	assert.Empty(t, get[[]string](p, ticked))
	p.press("Alt+Digit1", "Alt+Digit1", "Alt+Digit2", "Enter")
	assert.Equal(t, map[string]string{"Pick a size": "Large (Recommended)", "Pick toppings": "Cheese, Basil (recommended)"}, answers())
}

func TestForm_TakesTheUsersOwnWords(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	answers := h.claude("S3").asks("", sizes()...)
	p.openTask("three")
	p.until(formOn)
	p.click("text=Something else")
	p.types("size 42")
	assert.Equal(t, "size 42", p.str("document.querySelector('#ask input[type=text]').value"))
	p.press("Enter")
	assert.Equal(t, "q1", p.str("document.activeElement.name"))
	// an answer ticked before went out alone while the field for the words was still empty
	p.press("Alt+Digit2", "Alt+Digit4", "Enter")
	p.quiet()
	assert.Empty(t, h.front.posts("/api/answer"))
	p.types("but none of the rest, 2 plain")
	p.press("Enter")
	assert.Equal(t, map[string]string{"Pick a size": "size 42", "Pick toppings": "Olives, but none of the rest, 2 plain"}, answers())
	p.until(formOff)
}

func TestForm_AQuestionWithoutItsDialogTakesNothingAway(t *testing.T) {
	// one that flashed by took a reported question off the page
	h := newHub(t)
	p, _, _, _ := h.three()
	p.isAsked("S3", "Push it?", "Yes", "No")
	p.press("Alt+Digit2")
	const look = "['.task.focus', '#ask', '#attention'].map((at) => document.querySelector(at).textContent)"
	before := get[[]string](p, look)
	c := h.claude("S3")
	c.talk(prompt("go"), calls("ASK0", "AskUserQuestion", row{"questions": sizes()}))
	c.shows("esc to interrupt\n", false)
	p.rounds()
	assert.Equal(t, before, get[[]string](p, look))
	c.adds(returned("ASK0"))
	p.rounds()
	assert.Equal(t, before, get[[]string](p, look))
	assert.Equal(t, "No", p.box())
	c.asks("", sizes()...)
	p.until(formOn)
	assert.Contains(t, p.text("#ask"), "Pick a size")
}

func TestForm_StaysWhileItsAnswerIsOnItsWayAndSaysWhatBecameOfIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").asks("", sizes()...)
	p.openTask("three")
	p.until(formOn)
	p.press("Alt+Digit3", "Alt+Digit1", "Alt+Digit3")
	p.eval("window.form = document.querySelector('#ask form')")
	h.front.stand("/api/answer", answer(http.StatusConflict, map[string]any{"error": "Finish it in the session", "final": true}))
	release := h.front.hold("/api/answer")
	p.press("Enter")
	p.untilHere("the answer is on its way", func() bool { return len(h.front.posts("/api/answer")) == 1 })
	// what its session shows meanwhile does not take the place of the form
	h.claude("S3").shows("something else\n", true)
	p.rounds()
	assert.True(t, p.is("window.form === document.querySelector('#ask form') && form.querySelector('.send').disabled"))
	release()
	p.until("document.getElementById('said').textContent.includes('Finish it in the session')")
	p.until("window.form === document.querySelector('#ask form')")
	assert.Contains(t, p.text("#ask form .note"), "Finish it in the session")
	assert.True(t, p.is("form.querySelector('.send').disabled && form.querySelector('.answer-there') !== null"), "it is not known what the dialog holds")
}

func TestForm_AnAnswerThatFailedLeavesNothingBehindForTheNextTry(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	answers := h.claude("S3").asks("", sizes()...)
	p.openTask("three")
	p.until(formOn)
	p.press("Alt+Digit3", "Alt+Digit1", "Alt+Digit3")
	h.front.stand("/api/answer", answer(http.StatusConflict, map[string]any{"error": "The session is not showing it"}))
	p.press("Enter")
	p.until("document.getElementById('said').textContent.includes('is not showing')")
	h.front.stand("/api/answer", nil)
	p.until("document.querySelector('#ask .send')?.disabled === false")
	p.click("#ask .send")
	assert.Equal(t, map[string]string{"Pick a size": "Large", "Pick toppings": "Cheese, Basil"}, answers())
	p.until(formOff)
	assert.Empty(t, p.said())
}

func TestForm_GoesWhenTheDialogGoesOnInTheSession(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	c := h.claude("S3")
	c.asksInTerminal(sizes()...)
	p.openTask("three")
	p.until(formOn)
	p.press("Alt+Digit3")
	c.shows(questionScreen(sizes()[1]), true)
	p.until("document.querySelector('#ask .screen') !== null")
	assert.Contains(t, p.text("#ask .screen"), "Pick toppings")
	assert.NotContains(t, p.text("#ask"), "Pick a size")
	c.shows(questionScreen(sizes()...), true)
	p.until("document.querySelector('#ask .screen') === null")
	assert.Equal(t, []string{"q02"}, get[[]string](p, ticked))
}

func TestForm_TheTextOfAQuestionKeepsItsParagraphsListsAndCode(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	size := choice("The restart did not run.\nMay it run later?\n\nWhat blocks it:\n- task 174 is `busy`\n- <b>the server</b> too\n\n```\n"+
		strings.Repeat("x", 300)+"\n```", "Small: for one\nor two", "Medium", "Large")
	h.claude("S3").asks("", size, sizes()[1])
	p.openTask("three")
	p.until(formOn)
	assert.Equal(t, []string{"P 600", "P 400", "UL 400", "DIV 400"}, p.each("#ask fieldset:first-child legend .md > *", "`${n.tagName} ${getComputedStyle(n).fontWeight}`"), "the question alone is bold")
	assert.Equal(t, "The restart did not run.", strings.Split(p.text("#ask legend p"), "\n")[0])
	assert.Equal(t, "1 of 2", p.text("#ask legend p .count"))
	assert.Equal(t, []string{"task 174 is busy", "<b>the server</b> too"}, p.texts("#ask legend li"))
	assert.Equal(t, "for one\nor two", p.text("#ask .choice small"))
	assert.True(t, p.is("document.getElementById('talk').scrollWidth <= document.getElementById('talk').clientWidth"))

	// a press on the button of the code sent the answers
	p.press("Alt+Digit3", "Alt+Digit1", "Alt+Digit3")
	p.click("#ask .snippet button")
	p.waitFor("#ask .copied")
	p.quiet()
	assert.Equal(t, strings.Repeat("x", 300), p.str("window.copied"))
	assert.Empty(t, h.front.posts("/api/answer"))
	h.front.stand("/api/answer", broken)
	p.click("#ask .send")
	p.until("document.querySelector('#ask .note').textContent.startsWith('It is not known')")
	assert.True(t, p.is("!document.querySelector('#ask .snippet button').disabled"))
}

func TestForm_AnArrowMovesInItAndPicksNothing(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").permits("touch made.txt", "Create an empty file")
	p.openTask("three")
	p.until(formOn)
	p.press("Enter")
	const at = "document.activeElement.value ?? document.activeElement.className"
	for _, one := range [][2]string{{"ArrowDown", "1"}, {"ArrowRight", "2"}, {"ArrowLeft", "1"}, {"ArrowUp", "0"}, {"ArrowUp", "0"}, {"ArrowRight", "1"}} {
		p.press(one[0])
		assert.Equal(t, one[1], p.str(at))
		assert.Empty(t, get[[]string](p, ticked))
	}
	p.press("Enter")
	assert.Contains(t, p.text("#ask"), "Pick an answer first")
	assert.Equal(t, "1", p.str(at))
	p.press("Space")
	assert.Equal(t, []string{"q01"}, get[[]string](p, ticked))
	p.press("ArrowDown", "Enter")
	assert.Equal(t, "2", p.str(at))
	p.quiet()
	assert.Empty(t, h.typed("S3"))
	p.press("ArrowUp", "Enter")
	p.until(formOff)
	assert.Equal(t, []string{"2"}, h.typed("S3"))
}

func TestForm_AHeldShortcutPicksOnceAndTheBoxIsWholeBehindIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").asks("", sizes()...)
	p.openTask("three")
	p.until(formOn)
	keys := p.Keyboard()
	for _, step := range []error{keys.Down("Alt"), keys.Down("Digit1"), keys.Down("Digit1"), keys.Up("Digit1"), keys.Up("Alt")} {
		require.NoError(t, step)
	}
	assert.Equal(t, []string{"q00"}, get[[]string](p, ticked))
	p.press("Control+j")
	p.until("document.getElementById('box').offsetHeight > 10")
	assert.False(t, slices.Contains(get[[]string](p, "[...document.querySelector('#to-tasks').classList]"), "on"))
}
