//go:build e2e

package e2e

import (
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
	// inStep is whether the history has a step for what is open, and whether something is
	inStep     = "JSON.stringify([history.state?.open === true, ['inspect', 'chat'].some((id) => document.getElementById(id).checkVisibility())])"
	stepIsOpen = inStep + " === '[true,true]'"
	stepIsGone = inStep + " === '[false,false]'"
	stopAsks   = "!!document.getElementById('stopping')?.open"
	overBox    = "document.getElementById('talk').getBoundingClientRect().bottom - document.getElementById('send').getBoundingClientRect().bottom"
)

func phoneOf(width, height int) look { return look{width: width, height: height, touch: true} }

// fitsAPhone is fitsAFinger and that no key is named, since a phone has none.
func (p *page) fitsAPhone() {
	p.t.Helper()
	p.fitsAFinger()
	assert.True(p.t, p.is("[...document.querySelectorAll('kbd, .hint.keys')].every((n) => !n.checkVisibility())"), "a key is named")
}

// goesBack is a swipe back in the app.
func (p *page) goesBack() { p.t.Helper(); p.eval("history.back()") }

// countsSteps has window.steps count each step back.
func (p *page) countsSteps() {
	p.t.Helper()
	p.eval("() => { window.steps = 0; addEventListener('popstate', () => { window.steps++; }); }")
}

func (p *page) tapTask(title string) {
	p.t.Helper()
	p.tap(fmt.Sprintf("#board .task h3:text-is(%s)", quoted(title)))
	p.until(openTitle + " === " + quoted(title) + " && document.querySelector('#about .close') !== null")
}

func TestPhone_ThePageOfAnEmptyListFits(t *testing.T) {
	h := newHub(t)
	h.calm(ran{"Fix the lexer", "a-project-with-a-long-name", []spent{{9, 4, "implementing"}}}, ran{"Read the docs", "docs", []spent{{2, 1, "reviewing"}}})
	p := h.open(look{width: 390, height: 698, touch: true})
	p.waitFor(".calm")
	for _, size := range [][2]int{{390, 698}, {320, 568}, {760, 360}} {
		p.size(size[0], size[1])
		p.quiet()
		assert.True(t, p.is("document.getElementById('board').scrollWidth === document.getElementById('board').clientWidth"), size)
		p.fitsAPhone()
		assert.True(t, p.is(`(() => { const all = [...document.querySelectorAll('.scale span')].filter((n) => n.checkVisibility()).map((n) => n.getBoundingClientRect());
  return all.length > 0 && all.every((r, i) => !i || r.left >= all[i - 1].right); })()`), size)
	}
}

func TestPhone_ASearchTakesTheBarWhileItsWordsAreTyped(t *testing.T) {
	const tabs = "[...document.querySelectorAll('.tab')].map((n) => n.getBoundingClientRect().left)"
	h := newHub(t)
	h.work("S1", "Fix the lexer", "app")
	h.work("S2", "Read the docs", "app")
	h.claude("S1").run("stage", "planning", "reading the lexer")
	h.claude("S2").run("need", "Push the docs?")
	h.answered("what runs?", "two of them")
	h.atForge()
	for _, width := range []int{320, 568, 844} {
		p := h.open(phoneOf(width, 698))
		p.until("!document.getElementById('attention').hidden")
		at := get[[]float64](p, tabs)
		p.fitsAPhone()
		p.tap("#find")
		assert.Equal(t, "Search tasks", p.attr("#query", "placeholder"))
		assert.Equal(t, []bool{false, false}, []bool{p.sees("#to-tasks"), p.sees("#attention")})
		p.types("lexer")
		p.fitsAPhone()
		p.press("Enter")
		p.until(openTitle + " === 'Fix the lexer' && document.activeElement === document.body")
		assert.Equal(t, at, get[[]float64](p, tabs))
		assert.Equal(t, "lexer", p.str("document.getElementById('query').value"))
		assert.True(t, p.sees("#attention"))
		p.tap("#find")
		p.size(width, 300)
		assert.True(t, p.sees("#query"), "the keyboard is up, which hides the bar for any other text")
		p.press("Meta+a")
		p.types("the lexer")
		p.until("document.getElementById('hits').innerText === '1 of 2'")
		p.press("Enter")
		p.until("document.getElementById('hits').innerText === '2 of 2'")
		assert.Positive(t, p.num("document.getElementById('hits').getBoundingClientRect().left - document.getElementById('query').getBoundingClientRect().right + parseFloat(getComputedStyle(document.getElementById('query')).paddingRight)"))
		// a tap takes the focus from the search before it is a click
		const top = "document.querySelector('#about .close').getBoundingClientRect().top"
		before := p.num(top)
		p.focus("#about .close")
		assert.InDelta(t, before, p.num(top), 0)
		p.size(width, 698)
		p.tap("#find")
		p.tap("#find .tool")
		p.until("document.getElementById('query').value === '' && document.getElementById('to-tasks').checkVisibility()")
	}
}

func TestPhone_EverythingFitsAFingerAndNamesNoKey(t *testing.T) {
	for _, width := range []int{320, 844} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			h := newHub(t)
			h.programs.sums("One job does both.")
			h.work("S1", "a title that is much too long for one row of a phone, so it takes the second one too", "app")
			for n, title := range []string{"ask", "form", "review"} {
				h.work(fmt.Sprintf("S%d", n+2), title, "another-project")
			}
			h.session(agtermtest.Session{ID: "S5", Name: "done", Cwd: h.project("app")})
			finished := h.claude("S5")
			finished.talk(prompt("go"))
			finished.run("add", "done")
			finished.run("finish", "all of it")
			h.claude("S1").run("plan", "1", "Read", "Build", "Ship")
			h.claude("S2").run("need", "Which one?", "The first (Recommended)", "The second")
			h.claude("S3").asks("", choice("Which size?", "Medium: fits", "Large"), choice("Which color?", "Red", "Blue"))
			h.review("S4", agtermtest.Review{Cards: []agtermtest.Card{decide(5, "Merge it?", "Hold", "Merge (Recommended)")}})
			h.answered("what runs?", "two of them")
			p := h.open(phoneOf(width, 698))
			p.fitsAPhone()
			for title, card := range map[string]string{"a title": "#about .stop", "ask": "#ask #box", "form": "#ask form", "review": "#ask form"} {
				p.tap(fmt.Sprintf("#board .task h3:text-matches('^%s')", title))
				p.waitFor(card)
				p.fitsAPhone()
				if title == "a title" {
					p.tap("#about .stop")
					p.until(stopAsks)
					p.fitsAPhone()
					p.tap("#stopping .below .tool")
					p.until("!" + stopAsks)
				}
				p.tap("#about .close")
				p.until("document.getElementById('inspect').hidden")
			}
			p.tap("#to-done")
			p.until("document.getElementById('sort').checkVisibility()")
			p.fitsAPhone()
			p.tap("#board .task h3")
			p.until("document.querySelector('.turn.result') !== null")
			p.fitsAPhone()
			p.tap("#to-chat")
			p.until("document.querySelector('.chat-row') !== null")
			p.fitsAPhone()
			if width < 600 {
				assert.Greater(t, p.num("document.querySelector('.chat-row .what').getBoundingClientRect().width"), float64(width)*.8)
			}
			p.tap(".chat-row")
			p.until("document.querySelector('.reply') !== null")
			p.fitsAPhone()
		})
	}
}

func TestPhone_BackLeadsToTheListAndNoWayOutLeavesAStep(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.work("S2", "two", "app")
	h.answered("what runs?", "two of them")
	p := h.open(phone)
	for _, tt := range []struct{ view, row string }{{"tasks", "#board .task h3"}, {"chat", ".chat-row"}} {
		p.tap("#to-" + tt.view)
		p.waitFor(tt.row)
		require.True(t, p.is(stepIsGone))
		p.tap(tt.row)
		p.until(stepIsOpen)
		p.goesBack()
		p.until(stepIsGone)
		assert.True(t, p.sees(tt.row))
	}
	for _, way := range []string{"#about .close", "#to-chat"} {
		p.tap("#to-tasks")
		p.tapTask("one")
		p.until(stepIsOpen)
		p.tap(way)
		p.until(stepIsGone)
	}
	p.tap("#to-tasks")
	p.tapTask("one")
	p.eval("() => { document.querySelector('#about .close').click(); document.querySelectorAll('#board .task h3')[1].click(); }")
	p.quiet()
	assert.True(t, p.is(stepIsOpen), "one opened right after another closed stays open")
	p.goesBack()
	p.until(stepIsGone)
}

func TestPhone_BackLeavesAnUnsentReplyAtItsTask(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").run("need", "Which one?")
	p := h.open(phone)
	p.tapTask("one")
	p.until("document.querySelector('#ask .md') !== null")
	p.tap("#box")
	p.types("the first")
	p.countsSteps()
	p.goesBack()
	p.until("window.steps === 1 && " + stepIsGone)
	assert.Equal(t, "Draft: the first", p.text(".task .held"))
	p.tapTask("one")
	p.until(stepIsOpen)
	assert.Equal(t, "the first", p.box())
}

func TestPhone_BackClosesOnlyWhatIsOverATaskAndNotAChoiceOnItsWay(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open(phone)
	p.tapTask("one")
	p.tap("#about .stop")
	p.until(stopAsks)
	p.goesBack()
	p.until("!" + stopAsks + " && " + stepIsOpen)

	p.tap("#box")
	p.pastes(1, "")
	p.until("document.querySelectorAll('#shots img').length === 1")
	p.tap("#send")
	p.until("document.querySelector('#lines .pics img')?.naturalWidth > 0 && " + boxSent)
	release := h.front.hold("/api/send")
	p.tap("#box")
	p.types("go on")
	p.tap("#send")
	p.until("!(" + boxFree + ")")
	p.tap("#lines .pics img")
	p.until("document.getElementById('large').open")
	p.goesBack()
	p.until("!document.getElementById('large').open && " + stepIsOpen)
	release()
	p.until(boxSent)

	h.front.hold("/api/stop")
	p.countsSteps()
	p.tap("#about .stop")
	p.until(stopAsks)
	p.tap("#stopping .pick")
	p.untilHere("the choice is on its way", func() bool { return h.front.holding("/api/stop") == 1 })
	p.goesBack()
	p.until("window.steps === 1 && history.state?.open")
	assert.True(t, p.is(stopAsks))
}

func TestPhone_ATaskOpenAtAReloadHasOneStep(t *testing.T) {
	h := newHub(t)
	id := h.work("S1", "one", "app")
	p := h.open(phone)
	p.tapTask("one")
	p.until(stepIsOpen)
	p.quiet()
	p.savesPlace(func(at *store.Place) { at.Task = id })
	steps := p.num("history.length")
	p.reload()
	p.until(stepIsOpen)
	assert.InDelta(t, steps, p.num("history.length"), 0)
	p.goesBack()
	p.until(stepIsGone)
}

func TestPage_KeepsNoStepsOnTheMac(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	steps := p.num("history.length")
	p.openTask("one")
	p.waitFor("#about .close")
	assert.InDelta(t, steps, p.num("history.length"), 0)
	assert.True(t, p.is("history.state === null"))
}

func TestPhone_AnItemIsReviewedAndHiddenByATapAndLeftByBack(t *testing.T) {
	const closed = "document.getElementById('item').hidden && !document.getElementById('items').hidden && !history.state?.open"
	h := newHub(t)
	one := h.itemOf(5, "one")
	h.itemOf(6, "a title that is much too long for one row of a phone, so it takes the second one too")
	h.atForge()
	p := h.open(phone)
	open := func() {
		p.tap("#item-list h3:text-is('one')")
		p.waitFor("#thread .post")
	}
	p.tap("#to-github")
	p.fitsAPhone()
	open()
	p.fitsAPhone()
	p.goesBack()
	p.until(closed)
	open()
	p.tap("#item-about .close")
	p.until(closed)
	open()
	p.tap("#item-about .send")
	p.until("document.querySelector('#item-about .send')?.textContent === 'Open task'")
	assert.Equal(t, []string{"Review app PR 5"}, h.taskTitles())
	assert.Equal(t, "BODY", p.str("document.activeElement.tagName"))
	p.quiet()
	p.tap("text=Hide")
	p.until("document.getElementById('item').hidden")
	require.Len(t, h.front.posts("/api/hide"), 1)
	assert.InDelta(t, one, h.front.posts("/api/hide")[0]["item"], 0)
}

func TestPhone_ItemsArePickedAndReviewedByATap(t *testing.T) {
	h := newHub(t)
	for n, title := range []string{"one", "two", "three"} {
		h.itemOf(5+n, title)
	}
	h.atForge()
	p := h.open(phone)
	p.tap("#to-github")
	p.waitFor("#item-list .item")
	p.tap("#item-list .item:has-text('one') .check")
	p.tap("#item-list .item:has-text('three') .check")
	p.until("document.querySelectorAll('#item-list .picked').length === 2")
	p.fitsAPhone()
	p.size(320, 568)
	// as wide as with ten of them
	p.eval("document.querySelector('#picks b').textContent = '10 picked'; document.querySelector('#picks .send').firstChild.data = 'Review all 10 '")
	p.fitsAPhone()
	p.tap("#picks .send")
	p.until("document.querySelectorAll('#item-list .at-work').length === 2 && !document.querySelector('#item-list .picked')")
	assert.ElementsMatch(t, []string{"Review app PR 5", "Review app PR 7"}, h.taskTitles())
}

func TestPhone_LittleHeightLeavesAThreadRoom(t *testing.T) {
	h := newHub(t)
	h.itemOf(5, "one")
	h.atForge()
	for _, tt := range []struct {
		look look
		bar  bool
	}{{phoneOf(844, 340), true}, {phoneOf(390, 350), false}} {
		p := h.open(tt.look)
		p.tap("#to-github")
		p.tap("#item-list >> text=one")
		p.waitFor("#thread .post")
		assert.Equal(t, tt.bar, p.sees("header"))
		assert.Greater(t, p.num("document.getElementById('thread').clientHeight"), 80.)
	}
}

func TestPhone_ATapOpensTheKeyboardOnlyInTheBox(t *testing.T) {
	const typing = focused + " === 'box'"
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").run("need", "Which one?", "The first", "The second")
	p := h.open(phone)
	assert.False(t, p.is(typing))
	p.tapTask("one")
	p.waitFor("#ask .choice")
	p.tap("#ask .choice >> nth=1")
	p.until("document.getElementById('box').value === 'The second'")
	assert.False(t, p.is(typing))
	p.tap("#box")
	assert.True(t, p.is(typing))
	p.tap("#send")
	p.until(boxSent)
	assert.Equal(t, "The second", h.newest(store.AuthorUser).Text)
}

func TestPhone_ReturnIsANewLineAndTheButtonSends(t *testing.T) {
	h := newHub(t)
	p := h.open(phone)
	for _, width := range []int{390, 844} {
		p.size(width, 698)
		p.tap("#box")
		p.types("first")
		p.press("Enter")
		p.types(strconv.Itoa(width))
		assert.Equal(t, fmt.Sprintf("first\n%d", width), p.box())
		p.tap("#send")
		p.until(boxSent)
		assert.Equal(t, fmt.Sprintf("first\n%d", width), h.newest(store.AuthorUser).Text)
	}
	p.tap("#box")
	p.types("not this")
	p.eval("document.activeElement.blur()")
	p.tap(".wipe")
	p.until("document.getElementById('box').value === ''")
}

func TestPhone_ReturnInAnAnswerOfAFormOnlyEndsTheTyping(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").asks("", choice("Which size?", "Medium", "Large"))
	p := h.open(phone)
	p.tapTask("one")
	p.waitFor("#ask form .choice")
	p.tap("text=Something else")
	p.fill("#ask input[type=text]", "size 42")
	p.focus("#ask input[type=text]")
	p.press("Enter")
	p.quiet()
	assert.True(t, p.is("document.activeElement === document.body"))
	assert.Equal(t, "size 42", p.str("document.querySelector('#ask input[type=text]').value"))
	assert.Empty(t, h.front.posts("/api/answer"))
}

func TestPhone_TheKeyboardLeavesTheSendButtonOfAQuestionInView(t *testing.T) {
	const seen = "[document.getElementById('box').getBoundingClientRect().top > document.getElementById('talk').getBoundingClientRect().top, document.getElementById('send').getBoundingClientRect().bottom <= innerHeight]"
	h := newHub(t)
	h.work("S1", "one", "app")
	c := h.claude("S1")
	c.longTalk()
	c.run("need", "Where should it come from when both the file and the page have it?", "The file", "The page", "Both of them")
	p := h.open(phone)
	p.tapTask("one")
	p.waitFor("#ask .choice")
	p.tap("#box")
	p.size(390, 355)
	p.until(seen + "[1]")
	for _, line := range []string{"the file", "but only", "for new ones"} {
		p.types(line)
		assert.Equal(t, []bool{true, true}, get[[]bool](p, seen), line)
		p.press("Enter")
	}
}

func TestPhone_ANewLineLeavesTheSendButtonInViewAndFree(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	c := h.claude("S1")
	c.longTalk()
	c.run("need", "Which one?", "The first", "The second")
	p := h.open(phone)
	p.tapTask("one")
	p.until("document.querySelector('#ask #box') !== null")
	p.tap("#box")
	p.size(390, 420)
	p.types("the first")
	assert.Greater(t, p.num(overBox), -1.)
	assert.False(t, p.is(cardOverTop))
	comes := func(text string) {
		c.run("stage", "planning", text)
		p.until("document.getElementById('lines').textContent.includes(" + quoted(text) + ")")
	}
	comes("still looking")
	assert.Greater(t, p.num(overBox), -1.)
	p.tap(".wipe")
	p.size(390, 355)
	comes("and still")
	p.tap("#ask .choice >> nth=1")
	p.eval("document.getElementById('send').scrollIntoView({ block: 'end' })")
	p.quiet()
	assert.True(t, p.is("((r) => document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)?.closest('button')?.id === 'send')(document.getElementById('send').getBoundingClientRect())"))
	p.scrollTalk(0)
	p.until("!document.getElementById('jump-to').hidden")
}

func TestPhone_LittleHeightKeepsWhatAStoppedTaskNeeds(t *testing.T) {
	const shown = "[...document.querySelectorAll('#about > :not(.top)')].filter((n) => n.checkVisibility()).map((n) => n.className)"
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").run("plan", "1", "Read", "Build", "Ship")
	h.app.Close("S1")
	p := h.open(phone)
	p.tapTask("one")
	p.until("document.querySelector('#about .acts') !== null")
	for _, tt := range []struct {
		width, height int
		want          []string
	}{{390, 698, []string{"state", "answer-here", "acts", "act plan-name"}}, {844, 340, []string{"answer-here", "acts", "act plan-name"}}, {390, 355, []string{"answer-here", "acts"}}} {
		p.size(tt.width, tt.height)
		assert.Equal(t, tt.want, get[[]string](p, shown))
		p.fitsAPhone()
	}
}

func TestPhone_TheKeyboardHidesTheStepsAndNotAPlanThatWaits(t *testing.T) {
	const shown = "['#ask pre.plan', '#about .plan-name', '#about .plan'].map((s) => document.querySelector(s).checkVisibility())"
	h := newHub(t)
	h.work("S1", "one", "app")
	c := h.claude("S1")
	c.run("plan", "1", "Read", "Build", "Ship")
	c.waitsOver(h.recordedScreen("whole_plan"), "ExitPlanMode")
	p := h.open(phone)
	p.tapTask("one")
	p.until("document.querySelector('#ask pre.plan') !== null")
	p.tap("#about .plan-name")
	p.until("document.querySelector('#about .plan') !== null")
	assert.Equal(t, []bool{true, true, true}, get[[]bool](p, shown))
	p.size(390, 355)
	assert.Equal(t, []bool{true, false, false}, get[[]bool](p, shown))
}

func TestPhone_ALongTextLeavesRoomWhenItIsTurned(t *testing.T) {
	h := newHub(t)
	h.answered("what runs?", "two of them")
	p := h.open(phone)
	p.tap("#to-chat")
	p.tap(".chat-row")
	p.tap("#box")
	p.types(strings.Join(strings.Split("abcdefghijkl", ""), "\n"))
	p.eval("document.activeElement.blur()")
	p.size(844, 340)
	p.until("document.getElementById('box').offsetHeight <= 120")
	p.fitsAPhone()
	assert.True(t, p.is("document.getElementById('chat-about').getBoundingClientRect().bottom <= document.querySelector('footer').getBoundingClientRect().top"))
}

func TestPhone_HeldSidewaysKeepsTheViewsUntilTheKeyboardIsUp(t *testing.T) {
	const shown = "['header', '#about .plan-name'].map((s) => document.querySelector(s).checkVisibility())"
	const room = "Math.min(document.getElementById('box').getBoundingClientRect().top - document.getElementById('talk').getBoundingClientRect().top, innerHeight - document.getElementById('send').getBoundingClientRect().bottom)"
	h := newHub(t)
	h.work("S1", "one", "app")
	c := h.claude("S1")
	c.run("plan", "1", "Read", "Build", "Ship")
	c.run("need", "Which one?", "Yes", "No")
	p := h.open(phoneOf(844, 340))
	p.tapTask("one")
	p.until("document.querySelector('#ask #box') !== null")
	p.tap("#box")
	assert.Equal(t, []bool{true, true}, get[[]bool](p, shown))
	p.size(844, 150)
	assert.Equal(t, []bool{false, false}, get[[]bool](p, shown))
	p.types("the first")
	assert.GreaterOrEqual(t, p.num(room), 0.)
	c.run("stage", "planning", "still looking")
	p.until("document.getElementById('lines').textContent.includes('still looking')")
	assert.Greater(t, p.num(room), -1.)
	p.size(844, 340)
	p.tap("#to-chat")
	p.tap("#to-tasks")
	p.until("document.getElementById('box').value === 'the first'")
}

func TestPhone_TheViewsLeaveOnlyWhileATextIsTypedInATask(t *testing.T) {
	const shown = "[document.querySelector('header'), document.querySelector('#about .state')].map((n) => !!n?.checkVisibility())"
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").run("stage", "planning", "reading")
	h.answered("what runs?", "two of them")
	p := h.open(phone)
	keyboard := func(up bool) []bool {
		p.size(390, map[bool]int{true: 407, false: 698}[up])
		return get[[]bool](p, shown)
	}
	assert.Equal(t, []bool{true, false}, keyboard(true))
	p.tapTask("one")
	p.until("document.querySelector('#about .state') !== null")
	assert.Equal(t, []bool{false, false}, get[[]bool](p, shown))
	assert.Equal(t, []bool{true, true}, keyboard(false))
	p.tap("#box")
	keyboard(true)
	p.types("go on")
	p.tap("#send")
	p.until(boxSent)
	assert.Equal(t, "go on", h.newest(store.AuthorUser).Text)
	p.tap("#about .close")
	p.until("document.getElementById('inspect').hidden")
	assert.True(t, p.sees("header"))
	p.tap("#to-chat")
	p.tap(".chat-row")
	p.until("document.querySelector('.reply') !== null")
	assert.True(t, p.sees("header"))
}

func TestPhone_WhatNeedsTheUserHasRoomForItsWords(t *testing.T) {
	// its words touched both ends of its button at the edge of the screen
	const room = `(() => { const n = document.getElementById('attention'), words = document.createRange(), all = n.getBoundingClientRect();
  words.selectNodeContents(n);
  const at = words.getBoundingClientRect();
  return Math.min(at.left - all.left, all.right - at.right); })()`
	const names = "[...document.querySelectorAll('.views .tab:not([hidden])')].map((n) => n.querySelector('.short')?.checkVisibility() ? n.querySelector('.short').dataset.name : n.innerText.trim().split(/\\s/)[0]).join(' ')"
	const hundred = "((n) => { n.textContent = '100'; n.parentElement.classList.remove('bare'); })(document.getElementById('done-count'))"
	h := newHub(t)
	h.work("S1", "one", "app")
	h.atForge()
	h.claude("S1").run("need", "Which one?")
	p := h.open(phone)
	p.until("!document.getElementById('attention').hidden")
	for width, want := range map[int]string{320: "Tasks Done GH Chat", 374: "Tasks Done GH Chat", 375: "Tasks Done GH Chat", 480: "Tasks Done GH Chat", 481: "Tasks Done GitHub Chat"} {
		p.size(width, 698)
		assert.GreaterOrEqual(t, p.num(room), 6., width)
		assert.Equal(t, want, p.str(names), width)
		p.fitsAPhone()
	}
	p.eval(hundred)
	for _, width := range []int{320, 374, 375, 390, 402, 410, 411, 430} {
		p.size(width, 698)
		p.fitsAPhone()
	}
	h.session(agtermtest.Session{ID: "LAB", Name: "lab", Cwd: h.checkout("site", gitlabHost)})
	h.app.Close("OWN")
	p.until("document.getElementById('to-github').hidden && !document.getElementById('to-gitlab').hidden")
	p.eval(hundred)
	for _, width := range []int{320, 374, 375, 389, 390, 402} {
		p.size(width, 698)
		assert.Equal(t, "Tasks Done GL Chat", p.str(names), width)
		p.fitsAPhone()
	}
}

func TestPhone_OffersNoSessionSinceThatOpensOnTheMac(t *testing.T) {
	h := newHub(t, filesButton)
	h.work("S1", "one", "app")
	c := h.claude("S1")
	c.waitsOver(h.recordedScreen("whole_plan"), "ExitPlanMode")
	h.app.ChangeSession("S1", func(s *agtermtest.Session) { s.Left.Cursor = 20 })
	p := h.open(phone)
	p.tapTask("one")
	p.until("document.getElementById('about').textContent.includes('Answer in its session')")
	assert.Zero(t, p.count(".jump, .files, .answer-there"))
	p.press("Control+Enter")
	p.quiet()
	assert.Empty(t, h.front.posts("/api/open-session"))
	s, _ := h.app.Session("S1")
	assert.False(t, s.Selected)
}
