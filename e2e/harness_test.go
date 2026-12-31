//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

// One way through each part of the harness that the tests of a topic may not use.

func TestDialog_AQuestionIsAnsweredOnThePage(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	answers := h.claude("S1").asks("Two looks fit.", choice("Which look?", "Dark: easy at night", "Light"), choice("How wide?", "Full", "Half"))
	p := h.open()
	p.openTask("one")
	p.until("document.querySelectorAll('#ask .choice').length > 0")
	p.click("#ask .choice >> text=Light")
	p.until("document.querySelector('#ask').innerText.includes('How wide?')")
	p.click("#ask .choice >> text=Half")
	p.click("#ask .send")
	assert.Equal(t, map[string]string{"Which look?": "Light", "How wide?": "Half"}, answers())
	p.until("document.querySelector('#ask .choice') === null")
}

func TestDialog_ACommandIsAllowedOnThePage(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").permits("touch made.txt", "Create an empty file")
	p := h.open()
	p.openTask("one")
	p.until("document.querySelector('#ask')?.innerText.includes('touch made.txt')")
	p.click("#ask .choice >> text=/^Yes/ >> nth=0")
	p.click("#ask .send")
	p.untilHere("the key is typed", func() bool { return len(h.typed("S1")) > 0 })
	assert.Equal(t, []string{"1"}, h.typed("S1"))
	p.until("document.querySelector('#ask .choice') === null")
}

func TestReview_ItsQuestionsAreAnsweredInTheCard(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	id := h.review("S1", agtermtest.Review{Cards: []agtermtest.Card{decide(5, "Merge `it`?", "Hold: no post", "Merge (Recommended)"), remark(5, "not sure"), decide(0, "What name?")}})
	p := h.open()
	p.openTask("one")
	p.waitFor("#ask form.decisions")
	p.click("#ask .choice >> text=Hold")
	p.click("#ask .choice >> text=Your answer")
	p.types("lexer")
	p.press("Meta+Enter")
	got := h.submitted(id)
	assert.Equal(t, []string{"Hold"}, got["A1"].Picks)
	assert.Equal(t, "lexer", got["A3"].Text)
}

func TestReview_ADraftIsApprovedFromItsCard(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	id := h.approves("S1", "feat: one job - submit pushes and opens the PR")
	p := h.open()
	p.openTask("one")
	p.waitFor("#ask .approve")
	assert.Contains(t, p.text("#ask"), "One job does both.")
	p.click("#ask .approve")
	h.submitted(id)
}

func TestReview_OpensOverTheHubAndEndsThere(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	id := h.review("S1", agtermtest.Review{Kind: "diff", Content: "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n"})
	p := h.open()
	p.openTask("one")
	p.waitFor("#ask .review")
	p.press("Enter")
	p.untilHere("it is open", func() bool { return h.overHub() == id })
	h.app.EndReview(id, true)
	p.until("document.querySelector('#ask .review') === null")
}

func TestChat_AnAnswerIsNewUntilItWasRead(t *testing.T) {
	h := newHub(t)
	first := h.answered("what runs?", "Nothing.")
	assert.Equal(t, first, h.answered("and what waits?", "Two reviews.", first))
	h.answered("which is next?", "The lexer.")
	p := h.open()
	p.press("Control+j")
	p.until("document.querySelectorAll('.chat-row').length === 2")
	assert.Equal(t, []string{"Two reviews.", "The lexer."}, p.texts(".chat-row p"))
}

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

func TestServer_APageLoadedAfterARestartGoesOnWhereItWas(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("two")
	p.types("half a ")
	p.quiet()
	p.savesPlace(func(at *store.Place) { at.Task = h.tasks()[1].ID })
	h.restart()
	p.reload()
	p.until(openTitle + " === 'two'")
	h.claude("S1").run("stage", "implementing", "Writes the lexer")
	p.until("document.querySelector('#board').innerText.includes('Writes the lexer')")
	p.types("sentence")
	p.quiet()
	assert.Equal(t, "half a sentence", p.box())
	assert.Equal(t, []string{"two", "half a sentence"}, []string{p.title(), h.draft(store.ViewTasks, 0, h.tasks()[1].ID)})
}

func TestStop_EndsTheSessionOfATask(t *testing.T) {
	h := newHub(t)
	id := h.work("S1", "one", "app")
	p := h.open()
	p.openTask("one")
	p.waitFor("#about .stop")
	p.press("Control+c")
	p.until("!!document.getElementById('stopping')?.open")
	p.press("2")
	p.untilHere("the task is stopped", func() bool { return h.task(id).Stage == store.StageHalted })
	assert.False(t, h.isOpen("S1"))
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

func TestTask_ShowsTheTitleOfThePRItIsNamedBy(t *testing.T) {
	h := newHub(t, setup{looks: time.Millisecond})
	h.programs.answer("gh api repos/owner/app/issues/5", says(`{"title": "Add a lexer"}`))
	h.checkout("app")
	h.work("S1", "Review PR 5", "app")
	p := h.open()
	p.until("document.querySelector('.task h3').textContent.includes('Add a lexer')")
}

func TestCalm_AnEmptyListTellsTheDay(t *testing.T) {
	h := newHub(t)
	h.calm(ran{"Fix the lexer", "app", []spent{{3, 2, "implementing"}, {2, 1, "reviewing"}}}, ran{"Read the docs", "docs", []spent{{1.5, 1, "analyzing"}}})
	p := h.open(look{})
	p.waitFor(".calm")
	assert.Equal(t, []string{"2done today", "2h 30mof work", "2h 0mthe longest task", "2at once at most"}, p.texts(".figures div"))
	assert.Equal(t, []string{"app", "docs"}, p.texts(".hours .own .place"))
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

func TestPhone_ATaskIsOpenedAndAnsweredWithAFinger(t *testing.T) {
	h := newHub(t)
	h.trio()
	p := h.open(phone)
	p.tap("#board .task >> text=two")
	p.until(openTitle + " === 'two'")
	p.fitsAFinger()
}

func TestTasks_ATurnThatEndsWithoutAReportGoesToTheSupervisor(t *testing.T) {
	h := newHub(t)
	id := h.work("S1", "one", "app")
	c := h.claude("S1")
	c.talk(prompt("go", 0), said("Which look do you want?", 0), ended(0))
	c.listen()
	h.eventually("the supervisor is asked", func() bool {
		h.round()
		return strings.Contains(strings.Join(h.boss.got(), "\n"), "Which look do you want?")
	})
	turn := h.entries(store.Filter{Kinds: []string{store.KindTurn}})[0]
	h.boss.run("settle", strconv.FormatInt(turn.ID, 10), "need", "Which look do you want?", "Dark", "Light")
	p := h.open()
	p.openTask("one")
	p.waitFor("#ask .choice >> text=Dark")
	assert.NotZero(t, h.task(id).Need)
}

func TestOverview_TheLogGoesOnPastMidnight(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open()
	p.standsAt(noon(-1))
	h.claude("S1").run("finish", "done")
	p.until("document.querySelector('#events .day')?.textContent === 'Yesterday'")
}

func TestPage_HasTheColorsOfATheme(t *testing.T) {
	h := newHub(t)
	p := h.open(look{theme: []string{"#102030", "#ffffff"}})
	assert.Equal(t, "#102030", strings.TrimSpace(p.str("getComputedStyle(document.documentElement).getPropertyValue('--agterm-background')")))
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

func TestPage_LivesOnWhenNothingIsNewWhileAnotherAnswerArrives(t *testing.T) {
	// the network inspector of this webkit reads what it has of the other answer to the same address and crashes
	h := newHub(t)
	p := h.open()
	h.front.stand("/api/state", func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("X-Answer") {
		case "half":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"half":`))
			_ = http.NewResponseController(w).Flush()
			<-t.Context().Done()
		case "same":
			w.WriteHeader(http.StatusNotModified)
		default:
			h.front.pass.ServeHTTP(w, r)
		}
	})
	assert.InDelta(t, http.StatusNotModified, p.eval(`async () => {
  const ask = (answer) => fetch('/api/state?', { headers: { 'X-Answer': answer } });
  await (await ask('half')).body.getReader().read();
  return (await ask('same')).status;
}`), 0)
}

func TestPage_AResizeLoopNamesThePartAndItsSizes(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.eval(`{
	  const n = Object.assign(document.createElement('div'), { id: 'grows' });
	  n.style.cssText = 'position:fixed;width:40px;height:20px;border:1px solid';
	  document.body.append(n);
	  new ResizeObserver(() => { n.style.width = '60px'; }).observe(n);
	}`)
	p.until("window.loops.length > 0")
	told := get[string](p, "window.loops[0]")
	assert.Contains(t, told, "ms: grows 38x18")
	assert.Contains(t, told, "the loop in 1100x760: ")
	assert.Contains(t, told, "grows 58x18 bar 0 scroll 18")
	assert.Equal(t, []string{"playwright: ResizeObserver loop completed with undelivered notifications."}, p.wrong())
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
