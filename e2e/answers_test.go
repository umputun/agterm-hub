//go:build e2e

package e2e

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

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
