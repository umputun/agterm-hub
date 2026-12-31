//go:build e2e

package e2e

import (
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

func TestAnswer_APromptThePageCannotAnswerLeadsToItsSession(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").shows("Which file?\n> \n", true)
	shown := func() bool { return h.panel() == idOf("S1") }
	p.click(rowTitled("one") + " .answer-there")
	p.untilHere("the session is over the hub", shown)
	p.quiet()
	h.app.ChangeSession("HUB", func(s *agtermtest.Session) {
		s.Overlays = slices.DeleteFunc(s.Overlays, func(o agtermtest.Overlay) bool { return o.Kind == "session" })
	})
	p.openTask("one")
	p.click("#inspect .answer-there")
	p.untilHere("the session is over the hub again", shown)
}

func TestNewTask_LeavesTheTextOfAnOpenTaskThere(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.isAsked("S3", "Does it feel right?", "Yes", "No")
	assert.Contains(t, p.text("#fresh"), "⌃N")
	p.openTask("three")
	p.press("Control+n")
	p.until(openTitle + " === '' && " + focused + " === 'box'")
	assert.Equal(t, "New task", p.bound())
	p.openTask("three")
	p.types("looks good")
	p.press("Control+n")
	assert.Equal(t, []string{"", "", "New task"}, []string{p.box(), p.title(), p.bound()})
	p.openTask("three")
	assert.Equal(t, "looks good", p.box())
}

func TestNewTask_LeadsFromCompletedBackToTheTasks(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").run("need", "Push it?")
	h.finishes("S1", "done")
	p.until("document.getElementById('done-count').textContent === '1' && !document.getElementById('attention').hidden")
	const tab = "document.querySelector('.tab.on').id"
	p.openTask("three")
	p.types("looks good")
	p.click("#to-done")
	p.press("Control+Shift+n")
	assert.Equal(t, "to-done", p.str(tab))
	p.press("Control+n")
	assert.Equal(t, []string{"to-tasks", "", ""}, []string{p.str(tab), p.box(), p.said()})
	p.openTask("three")
	assert.Equal(t, "looks good", p.box(), "an answer begun before that is for no new task")
	p.click("#to-done")
	p.openTask("one")
	p.click("#fresh")
	assert.Equal(t, "to-tasks", p.str(tab))
	assert.False(t, p.sees("#inspect"))
	p.click("#to-done")
	p.openTask("one")
	p.types("another one")
	p.press("Control+n")
	assert.Equal(t, []string{"to-tasks", ""}, []string{p.str(tab), p.box()})
}

func TestAnswer_AQuestionAndThePlaceToAnswerItAreOneBlock(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	p.isAsked("S3", `Does it feel right?\n1. drag it\n2. flick it`, "Yes, finish it", "No")
	assert.Equal(t, []string{"drag it", "flick it", "Yes, finish it", "No"}, p.texts("#ask li, #ask .choice > span"))
	assert.Equal(t, []string{"", "box"}, []string{p.box(), p.str(focused)})
	assert.Zero(t, p.count("footer textarea"))
	p.click("text=Yes, finish it")
	assert.Equal(t, "Yes, finish it", p.box())
	p.press("Alt+Digit2")
	assert.Equal(t, []string{"No", "No"}, []string{p.box(), p.str(picked)})
	p.types(", it jumps")
	p.click("text=Yes, finish it")
	assert.Equal(t, []string{"No, it jumps", ""}, []string{p.box(), p.str(picked)}, "a press on an answer leaves the user's own words")
	p.press("Enter")
	p.until("document.getElementById('box').value === '' && document.getElementById('ask').children.length === 0")
	assert.NotEmpty(t, p.text(".turn.you:last-child .wait"))
	assert.False(t, p.sees("#attention"))
	assert.Equal(t, "No, it jumps", h.newest(store.AuthorUser).Text)
	assert.Equal(t, three, h.newest(store.AuthorUser).Task)
	assert.Contains(t, h.claude("S3").takes(), "No, it jumps")
	p.until("document.querySelector('footer #box') !== null && document.querySelector('.turn .wait') === null")
	assert.Equal(t, "box", p.str(focused))
}

func TestAnswer_AQuestionFitsTheWindow(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.isAsked("S3", "Push it?", "Yes, push it and tell me when it is done")
	for width, share := range map[int]float64{1291: .5, 560: 1} {
		p.size(width, 700)
		p.quiet()
		got := get[[2]float64](p, "((n) => [n.offsetWidth / innerWidth, n.scrollWidth - n.clientWidth])(document.getElementById('inspect'))")
		assert.InDelta(t, share, got[0], .005, width)
		assert.Zero(t, got[1], width)
	}
}

func TestBox_KeepsTextAndCaretOverARedrawOfTheQuestion(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.isAsked("S3", "Push it?")
	p.types("yes, all")
	p.press("ArrowLeft", "ArrowLeft", "ArrowLeft")
	h.claude("S1").run("stage", "planning", "reading")
	p.until("document.querySelector('.task.new p')?.textContent === 'reading'")
	p.types("not ")
	assert.Equal(t, "yes, not all", p.box())
}

func TestAnswer_AQuestionIsReplacedAlsoWhenTheDetailsFailOnce(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	p.isAsked("S3", "Commit it?")
	p.until("document.querySelectorAll('.task.new').length === 0")
	p.untilHere("the question is read", func() bool { return h.task(three).Seen >= h.task(three).Asked })
	var failed atomic.Int32
	h.front.stand("/api/task", func(w http.ResponseWriter, r *http.Request) {
		failed.Add(1)
		h.front.stand("/api/task", nil)
		answer(http.StatusInternalServerError, map[string]string{"error": "busy"})(w, r)
	})
	h.claude("S3").run("need", "Push it?")
	p.until("document.querySelector('#ask .md')?.textContent.trim() === 'Push it?'")
	assert.NotZero(t, failed.Load())
}

func TestRow_ShowsItsQuestionAlsoWhileARemarkIsOnItsWay(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.claude("S3").run("need", "Push it?", "Yes", "No")
	h.boss.run("forward", strconv.FormatInt(h.asked("shorten the title").ID, 10), strconv.FormatInt(three, 10))
	p.until("document.querySelector('.task.needs p')?.textContent === 'Push it?'")
}
