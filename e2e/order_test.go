//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	listEnd   = "((n) => n.scrollTop > 0 && n.scrollHeight - n.scrollTop - n.clientHeight < 2)(document.getElementById('board'))"
	eventsEnd = "((n) => n.scrollTop > 0 && n.scrollHeight - n.scrollTop - n.clientHeight < 2)(document.getElementById('events'))"
	doneToday = "document.getElementById('done-count').textContent"
	grouped   = "document.querySelectorAll('.project').length"
	listSeen  = "document.getElementById('board').checkVisibility()"
	openTab   = "document.querySelector('.tab.on').id"
)

// fourDone are completed tasks one and three in app, two and four in web. By time four is the oldest, then one, three and two.
func (h *hub) fourDone() *page {
	h.t.Helper()
	for n, one := range []struct {
		title, project string
		ago            float64
	}{{"one", "app", 30}, {"two", "web", 10}, {"three", "app", 20}, {"four", "web", 40}} {
		session := fmt.Sprintf("S%d", n+1)
		id := h.work(session, one.title, one.project)
		h.claude(session).run("finish", "done")
		h.sql("UPDATE tasks SET reported = ? WHERE id = ?", store.Now()-60*one.ago, id)
	}
	return h.open()
}

// crowd is more than a list can show: task 1 to 10 completed a minute apart at noon, 11 to 20 at work, each in its own
// project. The list of tasks is scrolled by 90.
func (h *hub) crowd(l look) (p *page, ids []int64) {
	h.t.Helper()
	for n := 1; n <= 20; n++ {
		ids = append(ids, h.work(fmt.Sprintf("S%d", n), fmt.Sprintf("task %d", n), fmt.Sprintf("p%d", n)))
		if n <= 10 {
			h.done(ids, n)
		}
	}
	l.height = 420
	p = h.open(l)
	p.standsAt(noon())
	p.until("document.querySelectorAll('#board .task').length === 10")
	p.eval("() => { document.getElementById('board').scrollTop = 90; }")
	return p, ids
}

func (h *hub) done(ids []int64, n int) {
	h.t.Helper()
	h.claude(fmt.Sprintf("S%d", n)).run("finish", fmt.Sprintf("done %d", n))
	h.sql("UPDATE tasks SET archived = ?, reported = ? WHERE id = ?", store.Now(), float64(noon().Unix()-int64(60*(20-n))), ids[n-1])
}

func TestOrder_TheWayUpFromTheBoxLeadsToTheNewestCompletedTask(t *testing.T) {
	h := newHub(t)
	p := h.fourDone()
	p.click("#to-done")
	assert.Equal(t, []string{"four", "one", "three", "two"}, p.titles())
	for _, step := range [][2]string{{"ArrowDown", ""}, {"ArrowUp", "two"}, {"ArrowUp", "three"}, {"ArrowUp", "one"}, {"ArrowUp", "four"}, {"ArrowUp", "four"}, {"ArrowDown", "one"},
		{"Escape", ""}, {"ArrowUp", "two"}, {"ArrowDown", ""}, {"ArrowUp", "two"}, {"ArrowUp", "three"}, {"Control+s", "three"}, {"ArrowUp", "one"}, {"ArrowDown", "three"}, {"ArrowDown", "four"}} {
		p.press(step[0])
		assert.Equal(t, step[1], p.title(), step[0])
	}
	p.press("Escape", "Control+s")
	p.press("Control+f")
	p.types("app")
	p.until(rowCount + " === 2")
	p.press("Enter")
	p.until(openTitle + " === 'three'")
}

func TestOrder_TheSortButtonGivesItsPlaceToASearchInANarrowBar(t *testing.T) {
	h := newHub(t)
	p := h.fourDone()
	h.work("S9", "one that asks", "app")
	h.claude("S9").run("need", "Push it?")
	p.until("!document.getElementById('attention').hidden")
	const places = "['#attention', '#find', '#to-tasks'].map((at) => document.querySelector(at).getBoundingClientRect().left)"
	for _, width := range []int{720, 481} {
		p.size(width, 700)
		p.click("#to-tasks")
		p.click("#find")
		p.types("one")
		was := get[[]float64](p, places)
		p.click("#to-done")
		assert.Equal(t, "one", p.str("document.getElementById('query').value"))
		assert.Equal(t, was, get[[]float64](p, places), "%d wide", width)
		assert.False(t, p.sees("#sort"))
		for _, order := range [][]string{{"one", "three", "four", "two"}, {"four", "one", "three", "two"}} {
			p.press("Control+s")
			assert.Equal(t, order, p.titles())
		}
		p.click("#find .tool")
		p.press("Escape")
	}
}

func TestOrder_ThePhoneHasTheSortButtonOverCompleted(t *testing.T) {
	h := newHub(t)
	h.fourDone()
	p := h.open(phone)
	p.tap("#to-done")
	p.until("document.getElementById('sort').checkVisibility()")
	assert.Zero(t, p.count("header #sort"))
	assert.True(t, p.sees("#sorting #sort span"))
	p.tap("#sort")
	assert.Equal(t, []string{"one", "three", "four", "two"}, p.titles())
	assert.Equal(t, "true", p.attr("#sort", "aria-pressed"))
}

func TestOrder_ANarrowWindowKeepsThePlaceOfBothListsBesideAnOpenTask(t *testing.T) {
	h := newHub(t)
	p, _ := h.crowd(look{width: 700})
	p.click(".task:has(h3:text-is('task 13'))")
	p.until("!" + listSeen)
	p.click("#to-done")
	p.until(rowCount + " === 10 && " + listEnd)
	p.press("ArrowUp")
	p.until(openTitle + " === 'task 10' && !" + listSeen)
	p.press("Escape")
	p.until(listEnd)
	p.press("ArrowUp")
	p.until("!" + listSeen)
	p.click("#to-tasks")
	p.press("Escape")
	p.until("document.querySelector('.task h3').textContent === 'task 11' && " + listSeen)
	p.quiet()
	assert.InDelta(t, 90, p.num(boardTop), 0.5)
}

// webkit reports no new size of a list that is hidden and shown again within one frame
func TestOrder_ATaskClosedInTheFrameItOpenedKeepsThePlaceOfBothLists(t *testing.T) {
	h := newHub(t)
	p, _ := h.crowd(look{width: 700})
	const inOneFrame = `([title, tab]) => new Promise((done) => {
  new MutationObserver((_, own) => {
    if (document.getElementById('board').checkVisibility()) return;
    own.disconnect();
    document.getElementById(tab).click();
    done();
  }).observe(document.getElementById('app'), { attributeFilter: ['class'] });
  [...document.querySelectorAll('.task')].find((n) => n.querySelector('h3').textContent === title).click();
})`
	p.quiet()
	p.eval(inOneFrame, []any{"task 13", "to-done"})
	p.until(rowCount + " === 10 && " + listEnd)
	p.quiet()
	p.eval(inOneFrame, []any{"task 9", "to-tasks"})
	p.until("document.querySelector('.task h3').textContent === 'task 11' && " + listSeen)
	p.quiet()
	assert.InDelta(t, 90, p.num(boardTop), 0.5)
}

func TestOrder_CompletedStaysAtItsEndWhileTheBoxUnderItGrows(t *testing.T) {
	h := newHub(t)
	p, _ := h.crowd(look{width: 700})
	p.click("#to-done")
	p.until(listEnd)
	p.types("a")
	for range 4 {
		p.press("Shift+Enter")
		p.types("b")
		p.quiet()
		assert.True(t, p.is(listEnd))
	}
	p.press("Control+u")
	p.quiet()
	assert.True(t, p.is(listEnd))

	p.press("Control+f")
	p.types("task")
	p.until(rowCount + " === 10 && " + listEnd)
	p.click("#to-tasks")
	p.until("document.querySelector('.task h3').textContent === 'task 11'")
	assert.Zero(t, p.num(boardTop))
}

func TestOrder_NewWorkSentFromAMovedTaskShowsItsRowInANarrowWindow(t *testing.T) {
	h := newHub(t)
	p, _ := h.crowd(look{width: 700})
	h.claude("S20").run("moved", "Session X has it")
	p.click(".task:has(h3:text-is('task 20'))")
	p.until(openTitle + " === 'task 20' && document.getElementById('field').matches('.starts') && document.querySelector('#about .phase')?.textContent === 'Moved'")
	p.types("go on")
	p.click("#to-done")
	p.focus("#box")
	p.press("Enter")
	p.until(boxSent)
	assert.Len(t, h.front.posts("/api/send"), 1)
	p.until(openTitle + " === '' && document.getElementById('board').textContent.includes('go on')")
	p.quiet()
	assert.True(t, p.is(listEnd))
}

func TestOrder_WhatTheUserReadsInCompletedStaysOnScreen(t *testing.T) {
	h := newHub(t)
	p, _ := h.crowd(look{})
	p.click("#to-done")
	p.until(listEnd)
	const seen = "((row, list) => row.top >= list.top - 1 && row.bottom <= list.bottom + 1)(...['.task.focus', '#board'].map((n) => document.querySelector(n).getBoundingClientRect()))"
	for range 8 {
		p.press("ArrowUp")
		assert.True(t, p.is(seen))
	}
	p.quiet()
	assert.Equal(t, "task 3", p.title())
	assert.True(t, p.is(seen))
	p.press("Escape")

	p.eval("() => { document.getElementById('board').scrollTop = 80; }")
	p.quiet()
	const at = "[...document.querySelectorAll('.task')].find((n) => n.textContent.includes('task 6')).getBoundingClientRect().top"
	was := p.num(at)
	h.claude("S1").run("stage", "planning", "more")
	p.until(rowCount + " === 9")
	assert.InDelta(t, was, p.num(at), 1)
}

func TestOrder_CompletedOpensAtItsNewestTaskAndFollowsItUntilTheUserScrollsUp(t *testing.T) {
	h := newHub(t)
	p, ids := h.crowd(look{})
	const last = "[...document.querySelectorAll('.came')].at(-1).textContent"
	p.click("#to-done")
	p.until("document.querySelectorAll('.came').length === 10 && " + listEnd + " && " + eventsEnd)
	assert.Equal(t, "task 10", p.titles()[9])
	assert.Contains(t, p.str(last), "done 10")
	p.click("#to-tasks")
	assert.InDelta(t, 90, p.num(boardTop), 0.5)
	p.click("#to-done")
	p.until(listEnd + " && " + eventsEnd)
	finish := func(n int) {
		h.done(ids, n)
		p.until(fmt.Sprintf("[...document.querySelectorAll('.task h3')].at(-1).textContent === 'task %d'", n))
	}
	finish(11)
	p.until(listEnd + " && " + eventsEnd)
	p.press("Control+f")
	p.types("task")
	p.until(rowCount + " === 11 && " + listEnd)
	p.press("Escape")
	p.until(rowCount + " === 11 && " + listEnd + " && " + eventsEnd)
	p.size(1100, 400)
	p.until(listEnd + " && " + eventsEnd)
	// a redraw before the scroll event took both back to their end
	p.eval("() => { for (const id of ['board', 'events']) document.getElementById(id).scrollTop -= 120; document.getElementById('full').click(); }")
	p.until("!(" + listEnd + ") && !(" + eventsEnd + ")")
	const tops = "['board', 'events'].map((id) => document.getElementById(id).scrollTop)"
	was := get[[]float64](p, tops)
	finish(12)
	p.quiet()
	assert.Equal(t, was, get[[]float64](p, tops))
	p.press("Control+s")
	p.until(grouped + " === 12 && " + listEnd)
}

func TestOrder_TheListIsSortedAlsoWhileItsTextIsSelected(t *testing.T) {
	h := newHub(t)
	p := h.fourDone()
	p.click("#to-done")
	spot, err := p.Locator(".task .what p").First().BoundingBox()
	require.NoError(t, err)
	require.NoError(t, p.Mouse().Move(spot.X+2, spot.Y+8))
	require.NoError(t, p.Mouse().Down())
	require.NoError(t, p.Mouse().Move(spot.X+15, spot.Y+8))
	require.NoError(t, p.Mouse().Move(spot.X+30, spot.Y+8))
	require.NoError(t, p.Mouse().Up())
	assert.NotEmpty(t, p.str("String(getSelection())"))
	p.press("Control+s")
	assert.Equal(t, []string{"one", "three", "four", "two"}, p.titles())
	assert.Equal(t, "true", p.attr("#sort", "aria-pressed"))
}

func TestOrder_EachListHasItsOwnAlsoAfterARestart(t *testing.T) {
	h := newHub(t)
	p, _, two, _ := h.three()
	h.claude("S2").run("finish", "done")
	h.sql("UPDATE tasks SET archived = ? WHERE id = ?", store.Now(), two)
	h.work("S4", "four", "web")
	p.until(doneToday + " === '1' && " + rowCount + " === 3")
	icon := func() string {
		return p.str("['under', 'flat'].filter((c) => document.querySelector(`#sort .${c}`).checkVisibility()).join() + ' ' + " + grouped)
	}
	assert.Equal(t, "under 2", icon())
	p.click("#to-done")
	assert.Equal(t, "flat 0", icon())
	p.click("#to-tasks")
	p.click("#sort")
	assert.Equal(t, "flat 0", icon())
	assert.Equal(t, []string{"app", "app", "web"}, p.texts(".task .title b"))
	p.click("#to-done")
	p.press("Control+s")
	assert.Equal(t, "under 1", icon())
	p.click("#to-tasks")
	assert.Equal(t, "flat 0", icon())
	p.press("Control+j", "Control+s")
	p.savesPlace(func(at *store.Place) { at.View, at.Sorted, at.TasksSorted = "chat", true, false })
	p.press("Control+j")
	p.savesPlace(func(at *store.Place) { at.Sorted, at.TasksSorted = true, false })
	h.restart()
	p.load()
	p.until(rowCount + " === 3")
	assert.Equal(t, "flat 0", icon())
	p.click("#to-done")
	assert.Equal(t, "under 1", icon())
	p.click("#to-tasks")
	p.quiet()

	handy := h.open(look{width: phone.width, height: phone.height, touch: true, again: true})
	handy.until(rowCount + " === 3")
	assert.Zero(t, handy.num(grouped))
	assert.False(t, handy.sees("#sort"))
}

func TestOrder_TheListOfEachForgeKeepsItsOwnOverARestart(t *testing.T) {
	h := newHub(t)
	h.bothForges()
	p := h.open(look{width: 1500})
	const groups = "document.querySelectorAll('#item-list .project').length"
	p.click("#to-github")
	p.click("#sort")
	p.savesPlace(func(at *store.Place) { at.View, at.GithubSorted = "github", true })
	h.restart()
	p.load()
	p.until("document.getElementById('to-github').classList.contains('on') && document.querySelector('#item-list .item') !== null")
	assert.Equal(t, "true", p.attr("#sort", "aria-pressed"))
	assert.Positive(t, p.num(groups))
	p.click("#to-gitlab")
	assert.Equal(t, "false", p.attr("#sort", "aria-pressed"))
	assert.Zero(t, p.num(groups))
	p.click("#sort")
	p.click("#to-github")
	p.click("#sort")
	p.savesPlace(func(at *store.Place) { at.View, at.GitlabSorted = "github", true })
}

func TestOrder_TasksInOneListStandAsTheyWereGiven(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.press("Control+s")
	assert.Equal(t, []string{"one", "two", "three"}, p.titles())
	h.claude("S1").run("stage", "planning", "reading")
	p.until("document.querySelector('.task.new p')?.textContent === 'reading'")
	assert.Equal(t, []string{"one", "two", "three"}, p.titles())
	for _, step := range [][2]string{{"ArrowUp", "three"}, {"ArrowUp", "two"}, {"ArrowUp", "one"}, {"ArrowDown", "two"}, {"Escape", ""}} {
		p.press(step[0])
		assert.Equal(t, step[1], p.title(), step[0])
	}
	p.sends("a fourth thing")
	p.until(rowCount + " === 4")
	assert.Equal(t, []string{"one", "two", "three", "a fourth thing"}, p.titles())
	assert.Zero(t, p.num(grouped))

	h.claude("S1").run("finish", "done")
	p.openTask("one")
	h.sql("UPDATE tasks SET archived = ? WHERE id = ?", store.Now(), one)
	p.until(doneToday + " === '1' && document.querySelector('.task.complete') !== null")
	p.quiet()
	assert.Equal(t, []string{"one", "two", "three", "a fourth thing"}, p.titles())
}

func TestOrder_TabFollowsThatOfTheTasksOnScreen(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	for _, session := range []string{"S1", "S2", "S3"} {
		h.claude(session).run("need", "Push it?")
	}
	p.until("document.getElementById('attention').textContent === '3 need you'")
	for _, order := range [][]string{{"one", "three", "two"}, {"one", "two", "three"}} {
		for _, want := range order {
			p.press("Tab")
			assert.Equal(t, want, p.title())
		}
		p.press("Escape", "Control+s")
	}
}

func TestOrder_TheNumberBesideCompletedIsOfTodayAndTheListHasAll(t *testing.T) {
	h := newHub(t)
	ids := []int64{}
	for n, title := range []string{"today", "filed today", "yesterday", "filed yesterday", "moved", "stopped"} {
		ids = append(ids, h.work(fmt.Sprintf("S%d", n+1), title, "app"))
	}
	for n := range 4 {
		h.claude(fmt.Sprintf("S%d", n+1)).run("finish", "done")
		h.sql("UPDATE tasks SET reported = ?, archived = ? WHERE id = ?", noon(n/2).Unix(), float64(n%2)*store.Now(), ids[n])
	}
	h.claude("S5").run("moved", "The other session has it.")
	stopped := h.task(ids[5])
	h.change(func(ctx context.Context, s *store.Store) error { return s.Halt(ctx, stopped, false) })
	p := h.open()
	p.standsAt(noon())
	p.until(doneToday + " === '2'")
	assert.Contains(t, p.text("#board"), "Stopped")
	p.click("#to-done")
	assert.ElementsMatch(t, []string{"filed today", "filed yesterday", "today", "yesterday"}, p.titles())
	p.standsAt(noon().Add(24 * time.Hour))
	p.until(doneToday + " === ''")
	assert.Len(t, p.titles(), 4)
}

func TestOrder_CompletedOpensFromChatAndChatLeadsBackToTheTasks(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.press("Control+j")
	assert.Equal(t, "to-chat", p.str(openTab))
	p.click("#to-done")
	assert.Equal(t, "to-done", p.str(openTab))
	assert.Equal(t, "Nothing completed yet.", p.text("#board"))
	p.press("Control+j", "Control+j")
	assert.Equal(t, "to-tasks", p.str(openTab))
	assert.Equal(t, []string{"one", "three", "two"}, p.titles())
}

// a list watched anew between two size checks of webkit was an error of the page
func TestOrder_ADrawAsSizesAreToldKeepsTheHiddenListOutOfThem(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open(phone)
	p.tap(".task")
	p.until("document.getElementById('talk').clientHeight > 0 && !document.getElementById('board').clientHeight")
	p.eval(`new Promise((done) => new ResizeObserver(() => {
	  document.getElementById('sort').click();
	  requestAnimationFrame(() => requestAnimationFrame(done));
	}).observe(document.getElementById('talk')))`)
	assert.Empty(t, p.wrong())
}
