//go:build e2e

package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

// One way through each part of the harness that the tests of a topic may not use.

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

func TestCalm_AnEmptyListTellsTheDay(t *testing.T) {
	h := newHub(t)
	h.calm(ran{"Fix the lexer", "app", []spent{{3, 2, "implementing"}, {2, 1, "reviewing"}}}, ran{"Read the docs", "docs", []spent{{1.5, 1, "analyzing"}}})
	p := h.open(look{})
	p.waitFor(".calm")
	assert.Equal(t, []string{"2done today", "2h 30mof work", "2h 0mthe longest task", "2at once at most"}, p.texts(".figures div"))
	assert.Equal(t, []string{"app", "docs"}, p.texts(".hours .own .place"))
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
