//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

// One way through each part of the harness that the tests of a topic may not use.

func TestPilot_AQuestionGetsItsRecommendedAnswerOnceItsClockIsOver(t *testing.T) {
	h := newHub(t, setup{settings: map[string]string{"autopilot-seconds": "3"}})
	id := h.work("S1", "one", "app")
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.ChangeTask(ctx, id, store.Change{Pilot: new(1)})
	})
	h.claude("S1").run("need", "Which look?", "Light", "Dark (Recommended)")
	p := h.open()
	p.until("document.querySelector('.task.counting h3')?.textContent === 'one'")
	p.untilHere("the answer reaches the session", func() bool { return len(h.entries(store.Filter{Kinds: []string{store.KindPilot}})) == 1 })
	assert.Contains(t, h.claude("S1").takes(), "Dark")
}

func TestBox_APastedPictureGoesAlongWithTheText(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.types("look at this")
	p.pastes(2, "")
	p.until("[...document.querySelectorAll('.shot img')].filter((i) => i.naturalWidth > 0).length === 2")
	p.press("Enter")
	p.until("document.getElementById('box').value === ''")
	assert.Regexp(t, `(?s)^look at this\n.*\.png\n.*\.png$`, h.newest(store.AuthorUser).Text)
	assert.Len(t, h.pictures(), 2)
}

func TestBox_ATextThatCouldNotBeSentStays(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("two")
	p.types("and the docs")
	h.front.stand("/api/send", answer(http.StatusConflict, map[string]string{"error": "Not now"}))
	assert.Equal(t, "and the docs", p.asks("/api/send", func() { p.press("Enter") })["text"])
	assert.Equal(t, []string{"and the docs", "Not sent. Not now"}, []string{p.box(), p.said()})
	h.front.stand("/api/send", broken)
	h.front.forget()
	p.press("Enter")
	p.untilHere("it was tried again", func() bool { return len(h.front.posts("/api/send")) == 1 })
	p.quiet()
	assert.Equal(t, "and the docs", p.box())
	h.front.stand("/api/send", nil)
	p.press("Enter")
	p.until("document.getElementById('box').value === ''")
	assert.Contains(t, h.claude("S2").takes(), "and the docs")
}

func TestPage_OpensNoMenuOfTheMacAndLeavesTheClipboardAlone(t *testing.T) {
	// the menu came up on the user's screen, over whatever they did
	h := newHub(t)
	p := h.open()
	p.eval("() => { window.last = null; EventTarget.prototype.addEventListener.call(document, 'contextmenu', (e) => { window.last = e; }); }")
	p.fill("#box", "a word")
	assert.Empty(t, p.menu("#box"))
	assert.True(t, p.is("window.native && last.defaultPrevented"))
	p.eval("navigator.clipboard.writeText('mine')")
	assert.Equal(t, "mine", p.str("window.copied"))
}

func TestPage_AnAnswerThatComesAsSizesAreToldIsDrawnAfterThem(t *testing.T) {
	// regression: webkit went on with an answer between its two looks at the sizes, and the line it drew was an error of the page
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("two")
	p.types("and the docs")
	p.eval(`() => {
	  const ask = window.fetch;
	  window.fetch = (at, ...more) => at.includes('/api/send') ? new Promise((done) => {
	    const refused = { ok: false, status: 409, json: async () => ({ error: 'Not now' }) };
	    new ResizeObserver((_, own) => { own.disconnect(); done(refused); }).observe(document.getElementById('talk'));
	  }) : ask(at, ...more);
	}`)
	p.press("Enter")
	p.until("document.getElementById('said').textContent === 'Not sent. Not now' && !document.getElementById('box').readOnly")
	assert.Empty(t, p.wrong())
}
