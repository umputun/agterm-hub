//go:build e2e

package e2e

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

// holdsDown puts the mouse on an element and presses it without letting go.
func (p *page) holdsDown(selector string) {
	p.t.Helper()
	p.waitFor(selector)
	require.NoError(p.t, p.Locator(selector).First().Hover())
	require.NoError(p.t, p.Mouse().Down())
}

func (p *page) letsGo() { p.t.Helper(); require.NoError(p.t, p.Mouse().Up()) }

// marksWord selects the first word of an element with a double click. What the first press asks for is drawn before the
// second one, or that would mark a word in a row that is about to be replaced.
func (p *page) marksWord(selector string) {
	p.t.Helper()
	p.waitFor(selector)
	require.NoError(p.t, p.Locator(selector).First().Click(playwright.LocatorClickOptions{Position: &playwright.Position{X: 8, Y: 8}}))
	p.quiet()
	require.NoError(p.t, p.Mouse().Down(playwright.MouseDownOptions{ClickCount: new(2)}))
	require.NoError(p.t, p.Mouse().Up(playwright.MouseUpOptions{ClickCount: new(2)}))
}

// finishes has a session end its work and its turn, after which the hub closes it.
func (h *hub) finishes(session, text string) {
	h.t.Helper()
	c := h.claude(session)
	c.run("finish", text)
	c.talk(prompt("go"), said(text), ended(-1))
	c.deaf()
}

func rowTitled(title string) string { return fmt.Sprintf(".task:has(h3:text-is(%s))", quoted(title)) }

// fillsTalk gives a task a conversation taller than its panel, and opens it.
func (p *page) fillsTalk(title string) {
	p.t.Helper()
	for i := range 18 {
		p.h.claude("S1").run("stage", "planning", fmt.Sprintf("step %d ", i)+strings.Repeat("long ", 50))
	}
	p.openTask(title)
	p.until("document.getElementById('talk').scrollHeight > document.getElementById('talk').clientHeight + 400")
}

func TestPlace_ATaskThatIsOnNoListAnyMoreDoesNotOpenAfterARestart(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.quiet()
	h.change(func(ctx context.Context, s *store.Store) error {
		at := store.NewPlace(h.window)
		at.Task = 999
		return s.SavePlace(ctx, at)
	})
	h.restart()
	p.reload()
	p.waitFor(".task")
	p.savesPlace(func(*store.Place) {})
	assert.Equal(t, []string{"", ""}, []string{p.title(), p.said()})
}

func TestPlace_CompletedComesBackWithItsOrderAndOpenTask(t *testing.T) {
	h := newHub(t)
	p, _, two, _ := h.three()
	for _, session := range []string{"S1", "S3", "S2"} {
		h.finishes(session, "done")
	}
	p.click("#to-done")
	p.until("document.querySelectorAll('.task.complete').length === 3")
	p.press("Control+s")
	p.openTask("two")
	p.savesPlace(func(at *store.Place) { at.View, at.Task, at.Sorted = "completed", two, true })
	titles := p.titles()
	h.restart()
	p.reload()
	p.until(openTitle + " === 'two' && document.getElementById('to-done').classList.contains('on')")
	assert.Equal(t, titles, p.titles())
	assert.Equal(t, "true", p.attr("#sort", "aria-pressed"))
}

func TestPlace_TheOpenChatIsOpenAgainUnlessItWasCleared(t *testing.T) {
	h := newHub(t)
	first, second := h.answered("what runs?", "Nothing."), h.answered("what waits?", "Two reviews.")
	p := h.open()
	p.press("Control+j")
	p.click("text=what runs?")
	at := func(chat int64) func(*store.Place) {
		return func(at *store.Place) { at.View, at.Chat = store.ViewChat, chat }
	}
	p.savesPlace(at(first))
	h.restart()
	p.reload()
	p.until("document.querySelector('.chat-row.focus h3')?.textContent === 'what runs?' && document.querySelector('.reply')?.textContent.trim() === 'Nothing.'")
	p.quiet()
	h.change(func(ctx context.Context, s *store.Store) error { return s.ClearChat(ctx, h.window, first) })
	h.restart()
	p.reload()
	p.until("document.querySelectorAll('.chat-row').length === 1")
	p.savesPlace(at(0))
	assert.False(t, p.sees("#chat"))
	assert.Zero(t, p.count(".chat-row.focus"))
	p.click("text=what waits?")
	p.savesPlace(at(second))
}

func TestSelection_HoldsBackTheNewsOfAnOpenTask(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.openTask("one")
	p.marksWord("#inspect .words")
	h.claude("S1").run("finish", "merged")
	p.rounds()
	assert.Equal(t, "one", p.str("String(getSelection()).trim()"), "it can still be copied")
	assert.Less(t, h.task(one).Seen, h.task(one).Result, "a result behind it is not read")
	p.click("#name")
	p.until("document.getElementById('inspect').textContent.includes('merged')")
	p.untilHere("the result is read", func() bool { return h.task(one).Seen >= h.task(one).Result })
}

func TestPress_OnARowIsKeptWhileTheListHasNews(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	for _, one := range []struct{ row, session, who, count string }{{"one", "S2", "two", "1 needs you"}, {"three", "S1", "one", "2 need you"}} {
		p.holdsDown(rowTitled(one.row))
		h.claude(one.session).run("need", "Which color?", "Yes", "No")
		p.until("document.getElementById('attention').textContent === " + quoted(one.count))
		p.letsGo()
		p.until(openTitle + " === " + quoted(one.row))
		p.waitFor(".task.needs h3:text-is(" + quoted(one.who) + ")")
	}
	p.types("use blue")
	p.press("Enter")
	p.until("document.getElementById('box').value === ''")
	assert.Equal(t, "use blue", h.newest(store.AuthorUser).Text)
	assert.Equal(t, three, h.newest(store.AuthorUser).Task)
}

func TestPress_ThatWasNoClickHoldsTheListOnlyWhileItLasts(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.holdsDown(".task .check")
	h.claude("S2").run("need", "Which color?", "Yes", "No")
	p.until("document.getElementById('attention').textContent === '1 needs you'")
	assert.Zero(t, p.count(".task.needs"))
	require.NoError(t, p.Mouse().Move(1, 1))
	p.letsGo()
	p.eval("getSelection().removeAllRanges()")
	p.until("document.querySelectorAll('.task.needs').length === 1")
	assert.NotEmpty(t, p.menu(".task .check"))
	h.claude("S3").run("need", "Which size?", "Yes", "No")
	p.rounds()
	assert.Equal(t, 1, p.count(".task.needs"))
	assert.True(t, p.sees("#menu"))
	p.press("Escape")
	p.until("document.querySelectorAll('.task.needs').length === 2")
	assert.Zero(t, p.count(".task.focus"))
}

func TestPress_TheListGoesOnAfterTextWasDraggedOutOfIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	p.marksWord(rowTitled("one") + " h3")
	p.until("String(getSelection()) === 'one'")
	p.eval("document.addEventListener('dragstart', () => { window.dragged = true; })")
	require.NoError(t, p.Locator(rowTitled("one")+" h3").Hover(playwright.LocatorHoverOptions{Position: &playwright.Position{X: 8, Y: 8}}))
	require.NoError(t, p.Mouse().Down())
	// webkit takes a drag of selected text for one only after it was held a moment
	p.eval("new Promise((done) => later(done, 200))")
	to := get[[2]float64](p, "((r) => [r.x + 40, r.y + 10])(document.getElementById('box').getBoundingClientRect())")
	require.NoError(t, p.Mouse().Move(to[0], to[1], playwright.MouseMoveOptions{Steps: new(8)}))
	p.letsGo()
	assert.True(t, p.is("window.dragged"))
	p.eval("getSelection().removeAllRanges()")
	h.claude("S2").run("need", "Which color?", "Yes", "No")
	p.until("document.querySelectorAll('.task.needs').length === 1")
}

func TestPress_ATextBegunAfterOneIsNotForAQuestionThatIsNotDrawnYet(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.openTask("one")
	p.waitFor("#lines .turn")
	p.quiet()
	p.holdsDown("#lines .turn")
	var knows atomic.Bool
	h.front.edits("/api/task", func(reply map[string]any) {
		if strings.Contains(fmt.Sprint(reply), "Which color?") {
			knows.Store(true)
		}
	})
	h.claude("S1").run("need", "Which color?")
	p.untilHere("the page has the question", knows.Load)
	p.noNews(func() {
		assert.Zero(t, p.count("#ask > *"))
		p.letsGo()
		p.types("use blue")
		p.quiet()
	})
	all, err := h.record.Drafts(t.Context(), h.window)
	require.NoError(t, err)
	for _, one := range all {
		if one.Text != "" {
			assert.Equal(t, "use blue", one.Text)
			assert.Zero(t, one.Need)
		}
	}
	assert.Equal(t, "use blue", h.draft(store.ViewTasks, 0, one))
}

func TestPress_AnAnswerOfTheSupervisorMovesNothingUnderIt(t *testing.T) {
	h := newHub(t)
	entry := strconv.FormatInt(h.asked("start this").ID, 10)
	h.work("S1", "one", "app")
	h.work("S2", "two", "web")
	p := h.open(look{height: 360})
	p.holdsDown(rowTitled("two"))
	h.boss.run("say", entry, strings.Repeat("Which project?\n\n", 6))
	h.claude("S1").run("need", "Which color?")
	p.until("!document.getElementById('attention').hidden")
	p.letsGo()
	p.until(openTitle + " === 'two'")
	p.press("Escape")
	p.until("document.querySelectorAll('#asked p').length === 6")
	assert.True(t, p.is("document.getElementById('footer').scrollHeight <= document.getElementById('footer').clientHeight"))
}

func TestPress_AnAnswerOfTheSupervisorDoesNotMoveTheSendButton(t *testing.T) {
	h := newHub(t)
	entry := strconv.FormatInt(h.asked("start this").ID, 10)
	p := h.open()
	p.types("paint it")
	const at = "((r) => [r.x, r.y, r.width, r.height])(document.getElementById('send').getBoundingClientRect())"
	p.waitFor("#send")
	require.NoError(t, p.Locator("#send").Hover())
	before := get[[]float64](p, at)
	require.NoError(t, p.Mouse().Down())
	h.boss.run("say", entry, strings.Repeat("Which project?\n\n", 6))
	p.until("document.querySelectorAll('#asked p').length === 6")
	assert.Equal(t, before, get[[]float64](p, at))
}

func TestPress_OnTheTextOfAButtonIsKeptWhileThePageHasNews(t *testing.T) {
	h := newHub(t)
	h.checkout("app")
	p, _, _, _ := h.three()
	h.work("S4", "four", "app")
	h.finishes("S4", "done")
	p.fillsTalk("one")
	p.eval("document.getElementById('talk').scrollTop = 200")
	h.claude("S1").run("stage", "planning", "one more")
	h.claude("S3").run("need", "Which size?")
	p.until("!document.getElementById('jump-to').hidden && !document.getElementById('attention').hidden && !document.getElementById('to-github').hidden")
	p.eval("document.addEventListener('click', (e) => { window.clicked = e.target.closest('button')?.id; e.stopPropagation(); }, true)")
	for _, one := range [][2]string{{"#send-name", "send"}, {"#attention", "attention"}, {"#done-count", "to-done"}, {"#to-github .long", "to-github"}, {"#fresh", "fresh"}, {"#jump-to", "jump-to"}} {
		p.eval("window.clicked = ''")
		if one[1] == "send" {
			p.types("x")
		}
		p.holdsDown(one[0])
		h.claude("S2").run("stage", "planning", "news for "+one[1])
		p.until("document.getElementById('board').textContent.includes('news for " + one[1] + "')")
		p.letsGo()
		assert.Equal(t, one[1], p.str("window.clicked"))
		p.press("Control+u")
	}
}

func TestPress_AQuestionThatComesOrGoesDoesNotMoveARowAway(t *testing.T) {
	h := newHub(t)
	first := h.work("S1", "task 1", "app")
	for n := 2; n < 9; n++ {
		h.work(fmt.Sprintf("S%d", n), fmt.Sprintf("task %d", n), "app")
	}
	p := h.open(look{height: 420})
	for _, one := range []struct {
		row  string
		asks bool
	}{{"task 8", true}, {"task 7", false}} {
		p.openTask("task 1")
		p.until(fmt.Sprintf("!!document.querySelector('#ask #box') === %t", !one.asks))
		p.eval("document.getElementById('board').scrollTop = 9999")
		p.holdsDown(rowTitled(one.row))
		if one.asks {
			h.claude("S1").run("need", "Which color?", "Yes", "No")
		} else {
			h.claude("S1").run("answered", strconv.FormatInt(h.task(first).Need, 10))
		}
		p.until(fmt.Sprintf("!!document.querySelector('#ask #box') === %t", one.asks))
		p.letsGo()
		p.until(openTitle + " === " + quoted(one.row))
	}
}

// goesGreen has a session end its work, which is all that runs, and waits until the row of the hub says so.
func (p *page) goesGreen(session string) {
	p.t.Helper()
	p.h.work(session, "work of "+session, "app")
	p.untilHere("the hub is at work", func() bool { return p.h.light() == "active" })
	p.h.finishes(session, "done")
	p.untilHere("the hub is green", func() bool { return p.h.light() == "completed" })
	p.rounds()
}

// light is the status of the hub's own row in agterm's sidebar.
func (h *hub) light() string {
	h.t.Helper()
	s, ok := h.app.Session("HUB")
	require.True(h.t, ok)
	return cmp.Or(s.Status, "idle")
}

func TestLight_TheFirstInputEndsTheGreenOne(t *testing.T) {
	h := newHub(t)
	p := h.open()
	for session, act := range map[string]func(){"S1": func() { p.press("ArrowUp") }, "S2": func() { p.click("#name") }, "S3": func() { p.pastes(0, "x") }} {
		p.goesGreen(session)
		h.front.forget()
		p.eval("dispatchEvent(new Event('focus'))")
		p.quiet()
		assert.Empty(t, h.front.posts("/api/touched"), session)
		assert.Equal(t, "completed", h.light(), session)
		act()
		p.untilHere("it is off", func() bool { return h.light() == "idle" })
		p.rounds() // the page can still get a state from before
		p.press("ArrowDown")
		p.quiet()
		assert.Len(t, h.front.posts("/api/touched"), 1, session)
	}
}

func TestLight_AnEscapeInTheSettingsEndsItToo(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.press("Control+,")
	p.waitFor(".prefs nav")
	p.goesGreen("S1")
	p.press("Escape")
	p.untilHere("it is off", func() bool { return h.light() == "idle" })
}

func TestLight_ARefusedInputIsMadeUpByTheNextOne(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.goesGreen("S1")
	h.front.stand("/api/touched", broken)
	p.press("ArrowUp")
	p.untilHere("it was tried", func() bool { return len(h.front.posts("/api/touched")) > 0 })
	h.front.stand("/api/touched", nil)
	p.rounds()
	p.press("ArrowUp")
	p.untilHere("it is off", func() bool { return h.light() == "idle" })
}

var filesButton = setup{settings: map[string]string{"files-button": "true"}}

func TestRow_OpensItsSessionAndItsFilesWithIcons(t *testing.T) {
	h := newHub(t, filesButton)
	p, _, _, three := h.three()
	p.click(rowTitled("three") + " .jump")
	p.untilHere("the session is over the hub", func() bool { return h.panel() == idOf("S3") })
	p.quiet()
	p.click(rowTitled("three") + " .files")
	p.untilHere("its files are over the hub", func() bool { return h.folder() == h.task(three).Project })
	p.quiet()
	assert.Empty(t, h.panel(), "they took its place")
	assert.Empty(t, p.title())
}

func TestRow_HasTheIconsTheUserWants(t *testing.T) {
	session, files := "Open session for one", "Open files of one"
	tests := []struct {
		name     string
		settings map[string]string
		icons    []string
		files    bool
	}{
		{"as built in", nil, []string{session}, false},
		{"both", map[string]string{"files-button": "true"}, []string{session, files}, true},
		{"files alone", map[string]string{"files-button": "true", "terminal-button": "false"}, []string{files}, true},
		{"none", map[string]string{"terminal-button": "false"}, []string{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHub(t, setup{settings: tt.settings})
			p, one, _, _ := h.three()
			assert.Equal(t, tt.icons, p.each(fmt.Sprintf(".task[data-id='%d'] .ways button", one), "n.getAttribute('aria-label')"))
			p.openTask("one")
			p.waitFor("#about .top .jump")
			assert.Equal(t, tt.files, p.sees("#about .top .files"))
			assert.Equal(t, map[string]any{"task": float64(one)}, p.asks("/api/open-files", func() { p.press("Control+Shift+Enter") }))
		})
	}
}
