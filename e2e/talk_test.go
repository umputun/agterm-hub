//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	talkAtEnd = "((n) => n.scrollHeight - n.scrollTop - n.clientHeight < 2)(document.getElementById('talk'))"
	askBelow  = "document.getElementById('ask').getBoundingClientRect().top > document.getElementById('talk').getBoundingClientRect().bottom"
	// lineTimes is each line of the open task: its first line of text and the time beside it
	lineTimes = `[...document.querySelectorAll('#lines > [data-id]')].map((e) => { const css = getComputedStyle(e, '::after').content; return e.textContent.trim().split('\n')[0] + '|' + (css === 'none' ? '' : css.replaceAll('"', '')); })`
	allLines  = "[...document.querySelectorAll('#lines > *')].map((n) => n.textContent.trim())"
	drawn     = "[...document.querySelectorAll('#lines > [data-id]')].map((n) => n.outerHTML)"
)

// says has the session of a task say these at work, each as a line of its own.
func (h *hub) says(task int64, texts ...string) {
	h.t.Helper()
	for _, text := range texts {
		h.writes(task, store.AuthorSession, store.KindSaid, text)
	}
}

// writes adds a line to a task.
func (h *hub) writes(task int64, author, kind, text string) {
	h.t.Helper()
	h.change(func(ctx context.Context, s *store.Store) error {
		_, err := s.Add(ctx, store.Entry{Window: h.window, View: store.ViewTasks, Author: author, Kind: kind, Text: text, Task: task}, nil)
		return err
	})
}

// dated moves these lines to a time.
func (h *hub) dated(at time.Time, lines ...store.Entry) {
	h.t.Helper()
	for _, one := range lines {
		h.sql("UPDATE log SET created = ? WHERE id = ?", float64(at.Unix()), one.ID)
	}
}

// saw marks a task as read up to a line.
func (h *hub) saw(task, line int64) {
	h.t.Helper()
	h.change(func(ctx context.Context, s *store.Store) error { return s.See(ctx, h.window, task, line) })
}

// ends has the session of a task report a result and end its turn there, so that the hub can close it.
func (c *claude) ends(text string, flags ...string) {
	c.h.t.Helper()
	c.run("finish", append([]string{text}, flags...)...)
	c.talk(prompt("go"), said(text, -1), ended(-1))
}

// longTalk gives the open task lines over several screens.
func (h *hub) longTalk(p *page, session, title string) {
	h.t.Helper()
	c := h.claude(session)
	for n := range 18 {
		c.run("stage", "planning", fmt.Sprintf("step %d ", n)+strings.Repeat("long ", 50))
	}
	p.openTask(title)
	p.until("document.getElementById('talk').scrollHeight > document.getElementById('talk').clientHeight + 400")
}

// scrollsTalk moves the talk by so much, "end" goes to its end.
func (p *page) scrollsTalk(to string) {
	p.t.Helper()
	if to == "end" {
		to = "= 1e6"
	}
	p.eval("document.getElementById('talk').scrollTop " + to)
}

// reads waits until the server has a task as read up to a line.
func (p *page) reads(task, line int64) {
	p.t.Helper()
	p.untilHere("the task is read", func() bool { return p.h.task(task).Seen >= line })
}

func last[T any](of []T) T { return of[len(of)-1] }

func TestTalk_ShowsWhatIsNewThePlanAndTheWordsOfTheUser(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	c := h.claude("S1")
	p.openTask("one")
	p.reads(one, h.lines(one)[0].ID)
	p.press("Escape")
	c.run("stage", "implementing", "writing tests")
	c.run("plan", "1", "read", "write `a.py`", "check")
	p.until("document.querySelector('.task.new p')?.innerText.trim() === 'Step 2 of 3 · write a.py'")
	assert.Equal(t, []string{"one"}, p.texts(".task.new h3"))
	at := time.Unix(int64(last(h.lines(one)).Created), 0).Format("15:04")
	p.openTask("one")
	p.until("document.querySelector('#lines').textContent.includes('writing tests')")
	assert.Equal(t, []string{"one", "New messages · " + at, "writing tests"}, get[[]string](p, allLines))
	assert.Zero(t, p.count(".plan"))
	p.quiet()
	p.press("Escape")
	p.openTask("one")
	p.until("document.querySelector('#lines .turn') !== null && document.querySelector('.divider') === null")
	assert.Equal(t, "+ Step 2 of 3 · write a.py", p.text(".plan-name"))
	p.click(".plan-name")
	assert.Equal(t, "a.py", p.text(".plan .next code"))
	c.run("plan", "2", "read", "write `a.py`", "ship")
	p.until("document.querySelector('.plan .next')?.textContent === 'ship'")
	assert.Equal(t, "a.py", p.text("#lines .step code"))
	c.run("stage", "implementing", "yes, it does", "--answer")
	p.until("document.querySelector('#lines').textContent.includes('yes, it does')")
	assert.Equal(t, []string{"Implementing", "Answer"}, p.each("#lines [data-stage]", "n.dataset.stage"))
	assert.Equal(t, "Implementing", p.text(".task.focus .phase"))
}

func TestTalk_ALongOneOpensAtTheLineOverItsNewMessages(t *testing.T) {
	for title, one := range map[string]struct {
		session string
		before  time.Time
		top     string
	}{"one": {"S1", noon(), ".divider"}, "two": {"S2", noon(1), ".day:has(+ .divider)"}} {
		t.Run(title, func(t *testing.T) {
			h := newHub(t)
			p, first, second, _ := h.three()
			task := map[string]int64{"one": first, "two": second}[title]
			for n := range 20 {
				h.claude(one.session).run("stage", "implementing", fmt.Sprintf("note %d ", n)+strings.Repeat("words ", 40))
			}
			lines := h.lines(task)
			h.dated(one.before, lines[:11]...)
			h.dated(noon().Add(time.Hour), lines[11:]...)
			h.saw(task, lines[10].ID)
			p.openTask(title)
			p.until("document.querySelector('#lines .divider') !== null")
			assert.Equal(t, "New messages · 13:00", p.text(".divider"))
			assert.InDelta(t, lines[11].ID, p.num("Number(document.querySelector('.divider').nextElementSibling.dataset.id)"), 0)
			assert.InDelta(t, 8, p.num(fmt.Sprintf("document.querySelector('%s').getBoundingClientRect().top - document.getElementById('talk').getBoundingClientRect().top", one.top)), 3)
			assert.True(t, p.is("document.querySelector('.divider + .turn').getBoundingClientRect().bottom < document.getElementById('talk').getBoundingClientRect().bottom"))
		})
	}
}

func TestSteps_AFinishedOneStandsWhereItWasReportedAndLeavesTheMessages(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	c, steps := h.claude("S1"), []string{"one", "<b>write</b> it", "check", "ship"}
	plan := func(done string) { c.run("plan", append([]string{done}, steps...)...) }
	plan("0")
	c.run("stage", "implementing", "reading")
	h.writes(one, store.AuthorUser, store.KindText, "is it slow?")
	plan("3")
	c.run("stage", "implementing", "No, it is not.")
	h.says(one, "It takes 2 ms.", "all tests pass")
	p.openTask("one")
	p.until("document.getElementById('lines').textContent.includes('all tests pass')")
	assert.Equal(t, []string{"one", "reading", "is it slow?", "step one | 1 of 4", "step <b>write</b> it | 2 of 4", "step check | 3 of 4",
		"No, it is not.", "It takes 2 ms.", "note all tests pass"}, p.each("#lines > :not(.divider)",
		`['step', 'note'].filter((c) => n.classList.contains(c)).concat(n.innerText.trim().split(/\s*\n\s*/).join(' | ')).join(' ')`))
}

func TestSteps_AFinishedOneAloneIsNoNews(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	plan := func(done string) { h.claude("S1").run("plan", done, "read", "write", "check", "ship") }
	plan("0")
	h.longTalk(p, "S1", "one")
	p.scrollsTalk("end")
	p.reads(one, last(h.lines(one)).ID)
	plan("1")
	p.until("document.querySelectorAll('#lines .step').length === 1 && " + talkAtEnd)
	p.scrollsTalk("-= 300")
	at := p.num("document.getElementById('talk').scrollTop")
	plan("2")
	p.until("document.querySelectorAll('#lines .step').length === 2")
	p.rounds()
	assert.InDelta(t, at, p.num("document.getElementById('talk').scrollTop"), 0)
	assert.False(t, p.sees("#jump-to"))
	p.press("Escape")
	plan("3")
	p.until("document.getElementById('board').textContent.includes('Step 4 of 4')")
	assert.NotContains(t, p.texts(".task.new h3"), "one")
	p.openTask("one")
	p.until("document.querySelectorAll('#lines .step').length === 3")
	assert.Zero(t, p.count(".divider"))
}

func TestSteps_OneBesideAQuestionChangesNothingOfWhenThatIsRead(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	plan := func(done string) { h.claude("S1").run("plan", done, "read", "write", "check") }
	plan("0")
	h.longTalk(p, "S1", "one")
	p.scrollsTalk("end")
	p.reads(one, last(h.lines(one)).ID)
	p.scrollsTalk("-= 300")
	plan("1")
	h.claude("S1").run("need", "Merge it?")
	plan("2")
	need := h.task(one).Need
	p.until("document.querySelectorAll('#lines .step').length === 2 && document.querySelector('#ask .md') !== null")
	p.eval("document.querySelectorAll('#lines .step')[1].scrollIntoView({ block: 'end' })")
	p.quiet()
	assert.True(t, p.is(askBelow))
	assert.Less(t, h.task(one).Seen, need)
	p.click("#jump-to")
	p.reads(one, need)
}

func TestTalk_ATallReplyIsFollowedToItsStartAlsoWithStepsAfterIt(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	plan := func(done int) {
		h.claude("S1").run("plan", strconv.Itoa(done), "read", "write", "check", "ship")
	}
	plan(0)
	h.longTalk(p, "S1", "one")
	for _, step := range []struct {
		done int
		day  time.Time
	}{{3, noon()}, {4, noon(1)}} {
		p.scrollsTalk("end")
		h.writes(one, store.AuthorClaude, store.KindText, "a tall one"+strings.Repeat("\n\nand more", 40))
		h.dated(step.day, h.lines(one)...)
		plan(step.done)
		p.until(fmt.Sprintf("document.querySelectorAll('#lines .step').length === %d", step.done))
		assert.InDelta(t, 8, p.num("[...document.querySelectorAll('#lines .turn')].at(-1).getBoundingClientRect().top - document.getElementById('talk').getBoundingClientRect().top"), 3)
	}
}

func TestResult_AFinishedTaskTellsHowItRan(t *testing.T) {
	h := newHub(t)
	h.checkout("app")
	flown, plain := h.work("S1", "one", "app"), h.work("S2", "two", "app")
	h.sql("UPDATE tasks SET flew = 1, origin = 'nightly' WHERE id = ?", flown)
	h.claude("S1").ends("It works.")
	h.claude("S2").ends("It works.")
	p := h.open()
	p.openTask("one")
	p.until("document.querySelector('#lines .ends') !== null")
	began := store.Now() - 60
	told := func(task int64, facts map[string]any) store.Facts {
		data, err := json.Marshal(facts)
		require.NoError(t, err)
		return store.Facts{Result: h.task(task).Result, Task: task, Data: string(data)}
	}
	// of the second one little is known, as of a task from before this was kept
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.KeepFacts(ctx, told(flown, map[string]any{"origin": "nightly", "added": true, "began": began, "flew": 1, "auto": 3, "work": 2880, "waited": 4320, "yours": 1,
			"rounds": 2, "prs": []string{"https://github.com/owner/app/pull/8", "https://github.com/a/b/pull/9"}, "models": []string{"claude-opus-5-6"}, "efforts": []string{"high"},
			"accounts": []string{"claude2"}, "tokens": 46900}),
			told(plain, map[string]any{"origin": "", "added": false, "began": began, "flew": -1, "auto": 0, "work": 60, "waited": nil}))
	})
	const rows = "[...document.querySelectorAll('#lines .ends + .facts > *')].map((n) => n.textContent.trim())"
	p.until(rows + ".length > 0")
	start := time.Unix(int64(began), 0).Format("15:04")
	assert.Equal(t, []string{"Started by", "nightly, " + start, "Autopilot", "on, answered 3 questions, you answered 1", "Time", "48m of work, waited 1h 12m for you",
		"Review", "revmux, 2 rounds", "PRs", "#8 a/b#9", "Claude", "Opus 5.6, high, on claude2, 47k tokens written"}, get[[]string](p, rows))
	p.click("#to-done")
	p.openTask("two")
	p.until(rows + ".join() === " + quoted("Started by,you, "+start+",Time,1m, waits for you included"))
	assert.Equal(t, []string{"one"}, p.each(".task:has(.wheel) h3", "n.textContent"))
	p.press("Escape", "Control+f")
	p.types("nightly autopilot")
	p.until("document.querySelectorAll('.task').length === 1")
	assert.Equal(t, []string{"one"}, p.titles())
}

func TestResult_StaysAsItWasWhenTheTaskGoesOn(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	c := h.claude("S1")
	h.sql("UPDATE tasks SET created = created - 7530, opened = 0 WHERE id = ?", one)
	c.run("plan", "1", "read")
	c.ends("It works.")
	p.openTask("one")
	p.until("document.querySelector('#lines .ends')?.textContent === 'Done1 step · took 2h 5m'")
	h.sql("UPDATE tasks SET created = created - 3600 WHERE id = ?", one)
	p.until("document.querySelector('.task .spent')?.textContent === 'took 3h 5m'")
	before := get[[]string](p, drawn)
	c.listen()
	p.types("and the footer")
	p.press("Enter")
	p.until(boxEmpty + " && document.querySelectorAll('#lines .you').length === 2")
	p.untilHere("its session has it", func() bool { return strings.Contains(strings.Join(c.got(), "\n"), "and the footer") })
	c.run("stage", "implementing", "on the footer")
	p.until("document.getElementById('lines').textContent.includes('on the footer')")
	assert.Zero(t, h.task(one).Result)
	assert.Equal(t, before, get[[]string](p, drawn)[:len(before)])
	c.ends("The footer too.")
	// between midnight and one the first result is from yesterday, and the day is named over its end
	p.until("document.querySelectorAll('#lines .result + .ends, #lines .result + .day + .ends').length === 2")
	assert.Equal(t, before, get[[]string](p, drawn)[:len(before)])
}

func TestTalk_APressOnALinkIsKeptWhileThereIsNews(t *testing.T) {
	const link = "[the review](https://www.example.com/a)"
	for place, one := range map[string]struct{ opens, more func(h *hub, p *page) }{
		"#asked": {func(h *hub, _ *page) { h.tells("say", h.asked("why?"), link) }, func(h *hub, _ *page) { h.tells("say", h.newest(store.AuthorUser), "more") }},
		"#lines": {func(h *hub, p *page) { h.claude("S1").run("stage", "reviewing", link); p.openTask("one") },
			func(h *hub, _ *page) { h.claude("S1").adds(said("more", 0)) }},
		"#dialogue": {func(h *hub, p *page) { h.answered("where?", link); p.press("Control+j"); p.click(".chat-row") },
			func(h *hub, _ *page) { h.tells("answer", h.newest(store.AuthorUser), "more") }},
	} {
		t.Run(place[1:], func(t *testing.T) {
			h := newHub(t)
			h.trio()
			p := h.open()
			one.opens(h, p)
			p.waitFor(place + " a")
			p.rounds()
			require.NoError(t, p.Locator(place+" a").Hover())
			require.NoError(t, p.Mouse().Down())
			one.more(h, p)
			h.claude("S3").run("need", "Which color?")
			p.until(oneNeeds)
			p.rounds()
			assert.NotContains(t, p.text(place), "more")
			opened := p.asks("/api/web", func() { require.NoError(t, p.Mouse().Up()) })
			assert.Equal(t, "https://www.example.com/a", opened["url"])
			p.until(fmt.Sprintf("document.querySelector('%s').textContent.includes('more')", place))
		})
	}
}

func TestTalk_APressInTheHeaderIsKeptWhileTheTaskReports(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	require.NoError(t, p.Locator("#about .stop").Hover())
	require.NoError(t, p.Mouse().Down())
	h.claude("S1").run("stage", "reviewing", "the first round runs")
	p.until("document.querySelector('.task .phase').textContent === 'In review'")
	p.rounds()
	require.NoError(t, p.Mouse().Up())
	p.until("document.getElementById('stopping').open")
	p.press("Escape")
	p.until("document.querySelector('#about .phase').textContent === 'In review'")
}

func TestResult_StaysOnTheListUntilItWasReadAndLeft(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.claude("S1").ends("All **done** [a](http://e.example.com) [b](javascript:alert(1)).")
	p.until("document.querySelector('.task.complete.new h3')?.textContent === 'one'")
	p.openTask("one")
	p.until("document.querySelector('#inspect strong')?.textContent === 'done'")
	assert.Contains(t, p.titles(), "one")
	assert.Zero(t, p.count("#board a"))
	assert.Equal(t, []string{"a"}, p.texts("#inspect a"))
	p.press("Escape")
	p.until("![...document.querySelectorAll('.task h3')].some((e) => e.textContent === 'one')")
	assert.Equal(t, "1", p.text("#done-count"))
	p.click("#to-done")
	assert.Equal(t, []string{"one"}, p.titles())
	p.openTask("one")
	p.click("#to-tasks")
	assert.Equal(t, []string{"three", "two"}, slices.Sorted(slices.Values(p.titles())))
	assert.False(t, p.sees("#inspect"))
	assert.NotZero(t, h.task(one).Archived)
}

func TestReply_IsOrangeAndCountsUntilItsEndWasOnScreen(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.claude("S2").ends("fixed")
	h.claude("S1").ends("Every 10 minutes.", "--answer")
	p.until(oneNeeds)
	assert.Equal(t, []string{"one Answered"}, p.each(".task.needs", "n.querySelector('h3').textContent + ' ' + n.querySelector('.phase').textContent"))
	p.until("document.querySelector('.event .unread-answer')?.textContent === 'Answered'")
	p.until("document.getElementById('done-count').textContent === '1'")
	p.press("Tab")
	p.until("document.querySelector('.turn.result')?.textContent.includes('Every 10 minutes.')")
	p.until("document.getElementById('attention').hidden && !document.querySelector('.task.needs') && document.querySelector('#about .phase').textContent === 'Completed'")
	p.press("Escape")
	p.until("![...document.querySelectorAll('.task h3')].some((e) => e.textContent === 'one')")
	p.untilHere("it is filed", func() bool { return h.task(one).Archived > 0 })
}

func TestReply_ALongOneOpensAtItsStartAndStaysOrangeUntilTheUserScrolledToItsEnd(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").ends("The start.\n\n"+paragraphs("A line", 80)+"\n\nThe end.", "--answer")
	p.until("!document.getElementById('attention').hidden")
	for range 2 {
		p.press("Tab")
		p.until("document.querySelector('.turn.result') !== null")
		p.quiet()
		assert.True(t, p.is("document.querySelector('.turn.result').getBoundingClientRect().top >= document.getElementById('talk').getBoundingClientRect().top"))
		assert.Equal(t, "Answered", p.text("#about .phase.asks"))
	}
	p.scrollsTalk("end")
	p.until("document.getElementById('attention').hidden")
}

func TestReply_TabBringsOneThatCameUnderTheLinesTheUserReads(t *testing.T) {
	for shown, session := range map[int]string{0: "S1", 12: "S2"} {
		t.Run(fmt.Sprintf("%d pixels of it on screen", shown), func(t *testing.T) {
			h := newHub(t)
			p, one, two, _ := h.three()
			title, task := "one", one
			if session == "S2" {
				title, task = "two", two
			}
			for n := range 60 {
				h.writes(task, store.AuthorSession, store.KindStage, fmt.Sprintf("Line %d", n))
			}
			p.openTask(title)
			p.until("document.getElementById('talk').scrollHeight > 2 * document.getElementById('talk').clientHeight")
			p.quiet()
			p.scrollsTalk("= 0")
			h.claude(session).ends("Every 10 minutes.", "--answer")
			p.until("document.querySelector('.turn.result') !== null && !document.getElementById('attention').hidden")
			if shown > 0 {
				p.scrollsTalk(fmt.Sprintf("+= document.querySelector('.turn.result').getBoundingClientRect().top - document.getElementById('talk').getBoundingClientRect().bottom + %d", shown))
			}
			p.quiet()
			assert.True(t, p.sees("#attention"))
			p.press("Tab")
			p.until("document.getElementById('attention').hidden")
		})
	}
}

func TestReply_OneTheServerDidNotTakeAsReadIsToldAgain(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.claude("S1").ends("Every 10 minutes.", "--answer")
	p.until("!document.getElementById('attention').hidden")
	h.front.stand("/api/seen", answer(409, map[string]string{"error": "busy"}))
	p.press("Tab")
	p.untilHere("it was told", func() bool { return len(h.front.posts("/api/seen")) > 0 })
	h.front.stand("/api/seen", nil)
	p.reads(one, h.task(one).Result)
	p.until("document.getElementById('attention').hidden")
}

func TestReply_TabDoesNotLeadBackToOneTheUserJustRead(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S2").run("need", "Push it?")
	h.claude("S1").ends("Every 10 minutes.", "--answer")
	p.until("document.getElementById('attention').textContent.startsWith('2 need you')")
	h.front.stand("/api/seen", answer(200, map[string]any{}))
	p.press("Tab")
	p.until(oneNeeds)
	for range 2 {
		p.press("Tab")
		assert.Equal(t, "two", p.title())
	}
}
