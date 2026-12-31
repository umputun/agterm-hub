//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	counting    = "document.querySelector('.task.counting h3')?.textContent"
	clockRuns   = "document.querySelector('#clockline.running') !== null"
	clockIsGone = "document.getElementById('clockline') === null"
	clockEnds   = "document.querySelector('.task.counting').until"
	pickedPlace = "[...document.querySelectorAll('#ask .choice')].findIndex((n) => n.matches('.on'))"
	stillOn     = "document.getElementById('said').innerText === 'Autopilot is still on. no room'"
	tooLate     = "document.getElementById('said').innerText === 'Autopilot has answered this one already. The next one waits for you'"
	byItselfOn  = "document.getElementById('by-itself').ariaPressed === 'true'"
)

// longClock is a time that no test sees the end of.
var longClock = setup{settings: map[string]string{"autopilot-seconds": "30"}}

// pilots puts a task on autopilot with 1, and has it ask the user with -1.
func (h *hub) pilots(task int64, choice int) {
	h.t.Helper()
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.ChangeTask(ctx, task, store.Change{Pilot: &choice})
	})
}

// twoTasks are task one, and task two that is on autopilot.
func (h *hub) twoTasks() (one, two int64) {
	h.t.Helper()
	one, two = h.work("S1", "one", "app"), h.work("S2", "two", "web")
	h.pilots(two, 1)
	return one, two
}

// clocked is a page with task two on autopilot, whose question has a clock.
func (h *hub) clocked(text string, answers ...string) (p *page, one, two int64) {
	h.t.Helper()
	one, two = h.twoTasks()
	h.claude("S2").run("need", append([]string{text}, answers...)...)
	p = h.open()
	p.until(counting + " === 'two'")
	return p, one, two
}

// opensClocked opens task two, whose clock goes on.
func (p *page) opensClocked() {
	p.t.Helper()
	p.click(".task h3:text-is('two')")
	p.until(openTitle + " === 'two' && " + clockRuns)
}

// takenOver waits until a task asks the user, and nothing was answered for him.
func (p *page) takenOver(task int64) {
	p.t.Helper()
	p.until("document.querySelector('.task.needs') !== null && " + clockIsGone)
	p.quiet()
	assert.Equal(p.t, -1, p.h.task(task).Pilot)
	assert.Equal(p.t, "1 needs you", p.text("#attention"))
	assert.Empty(p.t, p.h.entries(store.Filter{Kinds: []string{store.KindPilot}}))
}

// takesOver presses the button that goes away as it is pressed, so it gets no click.
func (p *page) takesOver() {
	p.t.Helper()
	p.movesTo("#clockline >> text=Take over")
	require.NoError(p.t, p.Mouse().Down())
	require.NoError(p.t, p.Mouse().Up())
}

func (p *page) movesTo(selector string) {
	p.t.Helper()
	at := p.spotOf(selector)
	require.NoError(p.t, p.Mouse().Move(at.X, at.Y))
}

// spotOf is a place in an element. One that is drawn anew has none for a moment.
func (p *page) spotOf(selector string) (at playwright.Position) {
	p.t.Helper()
	p.frames()
	p.untilHere(selector+" has a place", func() bool {
		box, err := p.Locator(selector).First().BoundingBox()
		if err != nil || box == nil {
			return false
		}
		at = playwright.Position{X: box.X + 5, Y: box.Y + 5}
		return true
	})
	return at
}

func TestPilot_TheSwitchIsForAllTasksAndAButtonForOne(t *testing.T) {
	h := newHub(t)
	p, one, two, three := h.three()
	pilots := func() []int { return []int{h.task(one).Pilot, h.task(two).Pilot, h.task(three).Pilot} }
	assert.Equal(t, "false", p.attr("#pilot", "aria-pressed"))
	assert.Zero(t, p.count(".task .wheel"))
	p.openTask("two")
	p.click("#about .pilot")
	p.until("document.querySelector('.task.focus .title .wheel') !== null && " + boxFree)
	assert.Equal(t, []int{0, 1, 0}, pilots())
	assert.Equal(t, "true", p.attr("#about .pilot", "aria-pressed"))
	p.click("#pilot")
	p.until("document.getElementById('pilot').ariaPressed === 'true' && document.querySelectorAll('.title .wheel').length === 3 && " + boxFree)
	p.press("Control+o")
	p.until("document.querySelector('.task.focus .title .wheel') === null")
	assert.Equal(t, []int{0, -1, 0}, pilots())
	assert.Equal(t, "false", p.attr("#about .pilot", "aria-pressed"))
	assert.Equal(t, 2, p.count(".title .wheel"))
}

func TestPilot_ANewTaskGetsTheChoiceBesideItsText(t *testing.T) {
	h := newHub(t)
	p := h.open()
	assert.False(t, p.is(byItselfOn))
	p.types("fix the export")
	p.press("Control+o")
	assert.True(t, p.is(byItselfOn))
	assert.Equal(t, "fix the export", p.box())
	p.press("Enter")
	p.until(boxSent)
	assert.Equal(t, 1, h.newest(store.AuthorUser).Pilot)
	assert.False(t, p.is(byItselfOn))
	p.click("#pilot")
	p.until(byItselfOn + " && " + boxFree)
	p.types("try a denser list")
	p.click("#by-itself")
	assert.False(t, p.is(byItselfOn))
	p.press("Enter")
	p.until(boxSent)
	entry := h.newest(store.AuthorUser)
	assert.Equal(t, -1, entry.Pilot)
	assert.True(t, p.is(byItselfOn))
	h.change(func(ctx context.Context, s *store.Store) error {
		_, err := s.FailEntry(ctx, h.window, entry.ID, "nobody took it")
		return err
	})
	p.click(".unsent:has-text('try a denser list') >> text=Put in the box")
	p.until("document.getElementById('box').value === 'try a denser list'")
	assert.False(t, p.is(byItselfOn), "the choice comes back with its text")
}

func TestPilot_ItsButtonIsOnlyBesideATextThatStartsATask(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	assert.True(t, p.sees("#by-itself"))
	p.openTask("two")
	assert.False(t, p.sees("#by-itself"))
	p.click("#to-chat")
	assert.False(t, p.sees("#by-itself"))
	p.press("Control+o")
	p.click("#to-tasks")
	p.press("Escape")
	assert.False(t, p.is(byItselfOn))
}

func TestPilot_AnItemIsReviewedWithTheChoiceBesideTheBox(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	p.openItem("three")
	p.press("Control+o")
	assert.True(t, p.is(byItselfOn))
	p.openItem("two")
	assert.False(t, p.is(byItselfOn), "the choice stays at the box it was made in")
	p.click("#to-tasks")
	assert.False(t, p.is(byItselfOn))
	p.click("#to-github")
	p.openItem("three")
	assert.True(t, p.is(byItselfOn))
	p.press("Control+r")
	p.until(atWork(1) + " && " + boxFree)
	p.check("one")
	p.check("two")
	p.press("Control+o")
	p.types("look closely")
	h.front.stand("/api/begin", answer(http.StatusConflict, map[string]string{"error": "no"}))
	p.press("Enter")
	p.until("document.getElementById('said').innerText !== '' && " + boxFree)
	assert.Equal(t, "look closely", p.box())
	assert.True(t, p.is(byItselfOn), "it stays with a text that started nothing")
	h.front.stand("/api/begin", nil)
	p.press("Control+u")
	p.click("text=Review all 2")
	p.until("document.querySelectorAll('.at-work .wheel').length === 3 && !(" + byItselfOn + ")")
	for _, task := range h.tasks() {
		assert.Equal(t, 1, task.Pilot)
	}
}

func TestPilot_TheWheelBesideReviewIsTheChoiceOfThatButton(t *testing.T) {
	const lit = "['#item-about .pilot', '#picks .pilot', '#by-itself'].map((at) => document.querySelector(at)?.ariaPressed === 'true').join()"
	for name, tt := range map[string]struct {
		on    bool
		steps []string
		pilot int
	}{
		"off": {false, []string{"true,false,true", "true,false,false", "true,true,true"}, 1},
		"on":  {true, []string{"false,true,false", "false,true,true", "false,false,false"}, -1},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			h.change(func(ctx context.Context, s *store.Store) error { return s.SetAutopilot(ctx, h.window, tt.on) })
			p, _, _, _ := h.threeItems()
			p.openItem("three")
			p.click("#item-about .pilot")
			assert.Equal(t, tt.steps[0], p.str(lit))
			p.check("one")
			assert.Equal(t, tt.steps[1], p.str(lit))
			p.click("#picks .pilot")
			assert.Equal(t, tt.steps[2], p.str(lit))
			p.click("#picks .pilot")
			p.click("#item-about >> text=Review")
			p.until("document.querySelector('#item-about .send')?.textContent === 'Open task' && " + boxFree)
			p.click("#picks >> text=Review it")
			p.until(atWork(2))
			tasks := h.tasks()
			assert.Equal(t, []int{tt.pilot, 0}, []int{tasks[0].Pilot, tasks[1].Pilot})
			assert.Zero(t, p.count("#item-about .pilot"))
		})
	}
}

func TestPilot_AQuestionWithAClockDoesNotAskTheUser(t *testing.T) {
	const left = "parseFloat(document.querySelector('.task.counting').style.getPropertyValue('--left'))"
	h := newHub(t, longClock)
	p, _, two := h.clocked("Which look?", "Dark (Recommended)", "Light")
	assert.Regexp(t, `^Goes on in \d+ s$`, p.text(".task.counting .phase"))
	assert.Equal(t, "Takes “Dark”. Which look?", p.text(".task.counting p"))
	assert.False(t, p.sees("#attention"))
	assert.Zero(t, p.count(".task.needs, .glyph.blink"))
	assert.Equal(t, "2 at work", p.text("#overview-about .state"))
	at := p.num(left)
	assert.InDelta(t, .95, at, .06)
	p.until(fmt.Sprintf("%s < %f", left, at-.005))
	p.press("Tab")
	assert.Empty(t, p.title())
	for _, key := range []string{"ArrowUp", "Escape", "ArrowUp", "ArrowRight", "ArrowLeft"} {
		p.press(key)
	}
	require.NoError(t, p.Mouse().Wheel(0, 50))
	p.quiet()
	assert.Equal(t, 1, h.task(two).Pilot, "looking at it leaves its clock")
	assert.True(t, p.is(counting+" === 'two'"))
}

func TestPilot_WithoutARecommendedAnswerTheSessionDecides(t *testing.T) {
	h := newHub(t, longClock)
	p, _, _ := h.clocked("Which look?", "Dark", "Light")
	assert.Equal(t, "Lets the session decide. Which look?", p.text(".task.counting p"))
	p.opensClocked()
	assert.Regexp(t, `^The session decides this itself in \d+ s$`, p.text("#clockline b"))
}

func TestPilot_WhatTheUserDoesAtTheCardTakesItOverAndStillCounts(t *testing.T) {
	held := func(at string) func(p *page) {
		return func(p *page) {
			p.movesTo(at)
			require.NoError(p.t, p.Mouse().Down())
			p.until(clockIsGone)
			p.quiet()
			assert.Equal(p.t, -1, p.h.tasks()[1].Pilot, "a press that is still held")
			require.NoError(p.t, p.Mouse().Up())
		}
	}
	picks := func(place string) string { return pickedPlace + " === " + place }
	for name, tt := range map[string]struct {
		does func(p *page)
		then string
	}{
		"a press on an answer":  {func(p *page) { p.click("#ask .choice >> text=Light") }, picks("1")},
		"a key for an answer":   {func(p *page) { p.press("Alt+Digit2") }, picks("1")},
		"an arrow":              {func(p *page) { p.press("ArrowUp") }, "document.activeElement.matches('.choice')"},
		"a letter":              {func(p *page) { p.types("no") }, "document.getElementById('box').value === 'no'"},
		"the button":            {func(p *page) { p.takesOver() }, picks("-1")},
		"held on the question":  {held("#ask >> text=Which look?"), picks("-1")},
		"held on an answer":     {held("#ask .choice >> text=Light"), picks("1")},
		"held on the take over": {held("#clockline >> text=Take over"), picks("-1")},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t, longClock)
			p, _, two := h.clocked("Which look?", "Dark (Recommended)", "Light")
			p.opensClocked()
			p.eval("() => { window.kept = document.querySelector('#ask .choice'); window.stood = window.kept.getBoundingClientRect().top; }")
			tt.does(p)
			assert.True(t, p.is(clockIsGone+" && document.querySelector('#ask .choice') === window.kept"))
			assert.True(t, p.is("Math.abs(window.kept.getBoundingClientRect().top - window.stood) < 1"), "the card stays where it is")
			p.takenOver(two)
			assert.True(t, p.is(tt.then))
		})
	}
}

func TestPilot_WordsTypedAtAQuestionWithoutAnswersTakeItOver(t *testing.T) {
	h := newHub(t, longClock)
	p, _, two := h.clocked("What is wrong there?")
	p.opensClocked()
	p.until("document.querySelector('#ask #box') !== null")
	p.types("the shadow")
	p.until(clockIsGone + " && document.querySelector('#ask .md') !== null && document.querySelector('#ask #box') === null")
	p.types(" is off")
	p.quiet()
	assert.Equal(t, []string{"the shadow is off", ""}, []string{p.box(), p.said()})
	assert.Equal(t, -1, h.task(two).Pilot)
	asked := h.task(two).Asked
	p.press("Enter")
	p.until(boxSent)
	assert.Equal(t, []reply{{Text: "the shadow is off", Need: asked}}, h.answersOf(two))
}

func TestPilot_OpeningATaskGivesItsQuestionTheFullTime(t *testing.T) {
	h := newHub(t, longClock)
	p, _, two := h.clocked("Which look?", "Dark (Recommended)", "Light")
	first := p.num(clockEnds)
	h.front.hold("/api/leave")
	release := h.front.hold("/api/draft")
	p.openTask("one")
	p.types("for one")
	p.opensClocked()
	p.until(fmt.Sprintf("%s > %f", clockEnds, first+.001))
	p.untilHere("a draft waits in line", func() bool { return h.front.holding("/api/draft") > 0 })
	before := p.num(clockEnds)
	opened := make(chan int, 1)
	go func() {
		code, _, _ := h.send("/api/open-task", map[string]any{"task": two})
		opened <- code
	}()
	p.untilHere("another program has it opened", func() bool { return len(opened) > 0 })
	assert.Equal(t, http.StatusOK, <-opened)
	p.until(fmt.Sprintf("%s > %f", clockEnds, before+.001))
	p.click("#ask .choice >> text=Light")
	p.untilHere("the task is taken over", func() bool { return h.task(two).Pilot == -1 })
	release()
}

func TestPilot_APressThatCouldNotBeToldLeavesTheClock(t *testing.T) {
	h := newHub(t, longClock)
	p, _, two := h.clocked("Which look?", "Dark (Recommended)", "Light")
	p.opensClocked()
	h.front.stand("/api/pilot", answer(http.StatusConflict, map[string]string{"error": "no room"}))
	refuses := h.front.hold("/api/pilot")
	p.takesOver()
	assert.True(t, p.is(clockIsGone))
	// a round is under way as the refusal comes, and has nothing new to say
	news := h.front.hold("/api/state")
	p.untilHere("a round is under way", func() bool { return h.front.holding("/api/state") > 0 })
	refuses()
	p.until(stillOn)
	news()
	p.until(clockRuns + " && document.querySelector('.task.counting') !== null")
	assert.Equal(t, 1, h.task(two).Pilot)
}

func TestPilot_AFailedPressLeavesTheOtherTaskThatWasTakenOverAlone(t *testing.T) {
	h := newHub(t, longClock)
	one, two := h.twoTasks()
	h.pilots(one, 1)
	for _, session := range []string{"S1", "S2"} {
		h.claude(session).run("need", "Which look?", "Dark (Recommended)", "Light")
	}
	p := h.open()
	p.until("document.querySelectorAll('.task.counting').length === 2")
	h.front.stand("/api/pilot", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var asked struct{ Task int64 }
		if _ = json.Unmarshal(body, &asked); asked.Task == one {
			answer(http.StatusConflict, map[string]string{"error": "no room"})(w, r)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.front.pass.ServeHTTP(w, r)
	})
	release := h.front.hold("/api/pilot")
	for _, title := range []string{"one", "two"} {
		p.openTask(title)
		p.takesOver()
	}
	p.eval(`() => { window.back = 0; new MutationObserver(() => { window.back += [...document.querySelectorAll('.task.counting h3')].filter((n) => n.textContent === 'two').length; })
		.observe(document.getElementById('app'), { subtree: true, childList: true, attributes: true }); }`)
	p.rounds()
	release()
	p.until(stillOn + " && " + counting + " === 'one' && document.querySelector('.task.needs h3')?.textContent === 'two'")
	p.quiet()
	assert.True(t, p.is("window.back === 0"))
	assert.Equal(t, []int{1, -1}, []int{h.task(one).Pilot, h.task(two).Pilot})
}

func TestPilot_APressAtAnAnswerOnItsWayIsTooLate(t *testing.T) {
	h := newHub(t, longClock)
	p, _, _ := h.clocked("Which look?", "Dark (Recommended)", "Light")
	p.opensClocked()
	h.front.edits("/api/state", func(reply map[string]any) {
		for _, one := range reply["tasks"].([]any) {
			if clock, ok := one.(map[string]any)["clock"].(map[string]any); ok {
				clock["state"] = "sending"
			}
		}
	})
	h.front.stand("/api/pilot", answer(http.StatusOK, map[string]any{"ok": true, "late": true}))
	p.until("document.querySelector('#clockline.sending') !== null")
	p.eval(`() => { window.asked = 0; new MutationObserver(() => { window.asked += document.querySelectorAll('.task.needs').length; })
		.observe(document.getElementById('app'), { subtree: true, childList: true, attributes: true }); }`)
	p.movesTo("#ask .choice >> text=Light")
	require.NoError(t, p.Mouse().Down())
	p.quiet()
	require.NoError(t, p.Mouse().Up())
	p.until(tooLate)
	p.quiet()
	assert.True(t, p.is("window.asked === 0"), "it never asks the user")
}

func TestPilot_ADialogAndAReviewAreTakenOverByTheKeyThatSendsThem(t *testing.T) {
	for name, tt := range map[string]struct {
		asks func(h *hub)
		key  string
	}{
		"a dialog": {func(h *hub) { h.claude("S2").asks("", choice("Which fruit?", "Apple", "Pear")) }, "Enter"},
		"a review": {func(h *hub) {
			h.review("S2", agtermtest.Review{Title: "Doc", Cards: []agtermtest.Card{decide(5, "Which look?", "Dark (Recommended)", "Light")}})
		}, "Meta+Enter"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t, longClock)
			_, two := h.twoTasks()
			tt.asks(h)
			p := h.open()
			p.until(counting + " === 'two'")
			p.opensClocked()
			p.until(askForm)
			p.press(tt.key)
			p.until(clockIsGone)
			p.takenOver(two)
		})
	}
}

func TestPilot_AReviewSaysWhatItTakesAndAPickTakesItOver(t *testing.T) {
	h := newHub(t, longClock)
	_, two := h.twoTasks()
	h.review("S2", agtermtest.Review{Title: "Doc", Cards: []agtermtest.Card{decide(5, "Which look?", "Dark (Recommended)", "Light")}})
	p := h.open()
	p.until(counting + " === 'two'")
	p.opensClocked()
	assert.Regexp(t, `^Autopilot takes the recommended answer in \d+ s$`, p.text("#clockline b"))
	p.click("#ask .choice >> text=Light")
	p.takenOver(two)
	assert.True(t, p.is("[...document.querySelectorAll('#ask .choice input')].slice(0, 2).map((n) => n.checked).join() === 'false,true'"))
}

func TestPilot_WhatWasPickedBeforeTheClockCameTakesTheQuestionOver(t *testing.T) {
	for name, away := range map[string]bool{"with the task open": false, "with another one open": true} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t, longClock)
			_, two := h.twoTasks()
			h.app.Select("S2")
			h.review("S2", agtermtest.Review{Title: "Doc", Cards: []agtermtest.Card{decide(5, "Which look?", "Dark (Recommended)", "Light")}})
			p := h.open()
			p.openTask("two")
			p.click("#ask .decisions >> text=Light")
			assert.True(t, p.is(clockIsGone))
			assert.Equal(t, 1, h.task(two).Pilot)
			if away {
				p.openTask("one")
			}
			h.app.Select("HUB")
			p.untilHere("the task is taken over", func() bool { return h.task(two).Pilot == -1 })
		})
	}
}

func TestPilot_TurnedOnOverAQuestionItLeavesAnAnswerThatWasBegun(t *testing.T) {
	need := func(c *claude) { c.run("need", "Which look?", "Dark (Recommended)", "Light") }
	for name, tt := range map[string]struct {
		asks  func(c *claude)
		press string
		turns string
		pilot int
	}{
		"a likely answer":  {need, "#ask .choice >> text=Light", "#pilot", -1},
		"a dialog":         {func(c *claude) { c.asks("", choice("Which fruit?", "Apple", "Pear")) }, "#ask .choice >> text=Pear", "#pilot", -1},
		"only a press":     {need, "#ask >> text=Which look?", "#about .pilot", 1},
		"nothing was done": {need, "", "#pilot", 0},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t, longClock)
			one, two := h.work("S1", "one", "app"), h.work("S2", "two", "web")
			tt.asks(h.claude("S2"))
			p := h.open()
			p.openTask("two")
			p.waitFor("#ask .choice")
			if tt.press != "" {
				p.click(tt.press)
			}
			p.click(tt.turns)
			if tt.pilot == -1 {
				p.untilHere("the task is taken over", func() bool { return h.task(two).Pilot == -1 })
				assert.Zero(t, h.task(one).Pilot)
				return
			}
			p.until(clockRuns)
			p.quiet()
			assert.Equal(t, tt.pilot, h.task(two).Pilot)
		})
	}
}

func TestPilot_WhatItChoseStandsInTheConversation(t *testing.T) {
	h := newHub(t, setup{settings: map[string]string{"autopilot-seconds": "3"}})
	p, _, _ := h.clocked("Which look?", "Dark (Recommended)", "Light")
	p.opensClocked()
	p.eval(`() => { window.asked = []; new MutationObserver(() => { if (document.querySelector('.task.needs, #attention:not([hidden])')) window.asked.push(document.querySelector('.task.focus .phase').textContent); })
		.observe(document.getElementById('app'), { subtree: true, childList: true, attributes: true }); }`)
	p.until("document.querySelector('#ask .choice') === null")
	assert.Contains(t, h.claude("S2").takes(), "Dark")
	h.claude("S2").run("stage", "implementing", "dark it is")
	p.until("document.querySelector('.turn.auto') !== null && document.querySelector('.task.focus .phase').textContent === 'Implementing'")
	assert.Equal(t, []string{"Chose", "Dark"}, []string{p.text(".turn.auto .label"), p.text(".turn.auto .words")})
	talk := p.each("#lines .turn", "n.querySelector('.words, .md').textContent.trim()")
	require.GreaterOrEqual(t, len(talk), 3)
	assert.Equal(t, []string{"Which look?", "Dark", "dark it is"}, talk[len(talk)-3:])
	assert.Empty(t, p.str("window.asked.join()"), "it asks the user at no moment")
}

func TestPilot_AnAnswerThatCouldNotBeGivenAsksTheUser(t *testing.T) {
	h := newHub(t, setup{settings: map[string]string{"autopilot-seconds": "3"}})
	h.twoTasks()
	id := h.review("S2", agtermtest.Review{Title: "Doc", Cards: []agtermtest.Card{decide(5, "Which look?", "Dark (Recommended)", "Light")}})
	p := h.open()
	p.until(counting + " === 'two'")
	p.opensClocked()
	h.app.Fail(agtermtest.Fault{Cmd: "review.submit", Drop: true, Undone: true})
	p.until("document.querySelector('#clockline.failed') !== null && document.querySelector('.task.needs') !== null")
	assert.Equal(t, []string{"Autopilot could not answer this", "1 needs you"}, []string{p.text("#clockline b"), p.text("#attention")})
	p.click("#ask .choice >> text=Light")
	p.press("Meta+Enter")
	assert.Equal(t, []string{"Light"}, h.submitted(id)["A1"].Picks)
}

func TestPilot_ACopyFromAQuestionLeavesItsClock(t *testing.T) {
	h := newHub(t, longClock)
	p, _, two := h.clocked("What is wrong there?\n\n```\nmake it\n```")
	p.opensClocked()
	p.click("#ask .snippet button")
	p.until("window.copied === 'make it'")
	p.quiet()
	assert.True(t, p.is(clockRuns))
	assert.Equal(t, 1, h.task(two).Pilot)
}

func TestPilot_APhoneHasTheButtonInTheBoxAndTheClockOnTheCard(t *testing.T) {
	h := newHub(t, longClock)
	_, two := h.twoTasks()
	h.claude("S2").run("need", "Which look?", "Dark (Recommended)", "Light")
	p := h.open(phoneOf(390, 700))
	p.until(counting + " === 'two'")
	assert.False(t, p.sees("#pilot"))
	p.tap("#by-itself")
	assert.True(t, p.is(byItselfOn))
	p.fitsAFinger()
	p.tap(".task.counting h3")
	p.until(clockRuns)
	assert.Regexp(t, `^Goes on in \d+ s$`, p.text("#clockline b"))
	p.fitsAFinger()
	at := p.spotOf("text=Take over")
	require.NoError(t, p.Touchscreen().Tap(int(at.X), int(at.Y)))
	p.takenOver(two)
	p.tap("#about .pilot")
	p.until("document.querySelector('#about .pilot[aria-pressed=true]') !== null && " + clockRuns)
}

func TestPilot_ASessionReadsThePromptsForItOnceTheWheelIsPressed(t *testing.T) {
	h := newHub(t)
	one := h.work("S1", "one", "app")
	p := h.open()
	p.settings("Tasks")
	for _, prompt := range [][2]string{{"on", "/my-skill go on alone"}, {"off", "Ask me again."}} {
		row := ".prefs .setting [data-name='texts/autopilot-" + prompt[0] + ".md']"
		p.click(row)
		p.waitFor(".prefs .editing textarea")
		p.fill(".prefs .editing textarea", prompt[1])
		p.press("Meta+Enter")
		p.waitFor(row)
	}
	p.press("Escape")
	p.openTask("one")
	c := h.claude("S1")
	assert.Empty(t, c.takes())
	p.press("Control+o")
	p.untilHere("the task is on autopilot", func() bool { return h.task(one).Pilot == 1 })
	got := c.takes()
	assert.Contains(t, got, "turned autopilot on for this task")
	assert.Contains(t, got, "\n> /my-skill go on alone\n\nWhere /name in this text is one of your skills")
	assert.Empty(t, c.takes())
	p.press("Control+o")
	p.untilHere("the task asks again", func() bool { return h.task(one).Pilot == -1 })
	assert.Contains(t, c.takes(), "turned autopilot off for this task")
	assert.Empty(t, c.takes())
}
