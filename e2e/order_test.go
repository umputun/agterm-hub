//go:build e2e

package e2e

import (
	"fmt"
	"maps"
	"testing"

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
	p.savesPlace(func(at *store.Place) { at.View, at.Sorted, at.TasksSorted = "chat", true, store.ByNumber })
	p.press("Control+j")
	p.savesPlace(func(at *store.Place) { at.Sorted, at.TasksSorted = true, store.ByNumber })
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

// groups are the headings of the list with the tasks under each.
func (p *page) groups() []string {
	p.t.Helper()
	return get[[]string](p, `[...document.querySelectorAll('#board .project')].map((n) =>
	  n.querySelector('h2').textContent + ': ' + [...n.querySelectorAll('h3')].map((t) => t.textContent).join(', '))`)
}

func TestOrder_ByStatusHasWhatNeedsTheUserOnTop(t *testing.T) {
	h := newHub(t)
	h.work("S1", "works", "app")
	p := h.open()
	kinds := []map[string]any{{"heading": "works", "state": "working"}, {"heading": "waits", "state": "waiting"}, {"heading": "asks", "state": "needs"},
		{"heading": "done", "state": "completed"}, {"heading": "aside", "state": "needs", "aside": true}, {"heading": "paused", "state": "paused"},
		{"heading": "stopped", "state": "stopped"}, {"heading": "snoozed", "state": "needs", "snoozed": store.Now() + 3600}, {"heading": "asks too", "state": "needs"}}
	h.front.edits("/api/state", func(reply map[string]any) {
		first, tasks := reply["tasks"].([]any)[0].(map[string]any), []any{}
		for n, kind := range kinds {
			one := maps.Clone(first)
			maps.Copy(one, kind)
			one["id"] = n + 1
			tasks = append(tasks, one)
		}
		reply["tasks"] = tasks
	})
	h.claude("S1").run("stage", "reviewing", "reading it")
	p.listHas(8)
	p.press("Control+s", "Control+s")
	want := []string{"Needs you: asks, asks too", "Completed: done, stopped", "At work: works", "Waiting: waits, aside, paused"}
	assert.Equal(t, want, p.groups())
	assert.Equal(t, 8, p.count("#board .title .place"))
	assert.Contains(t, p.attr("#sort", "title"), "Sorted by status")
	p.savesPlace(func(at *store.Place) { at.TasksSorted = store.ByStatus })
	h.restart()
	p.load()
	p.listHas(8)
	assert.Equal(t, want, p.groups())
	p.press("Control+s")
	assert.Equal(t, []string{"app"}, p.texts("#board h2"))
}

func TestOrder_ARowStaysUnderTheMouseUntilItLeavesTheList(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.press("Control+s", "Control+s")
	assert.Equal(t, []string{"At work: one, two, three"}, p.groups())
	const row = ".task:has(h3:text-is('two'))"
	require.NoError(t, p.Locator(row).Hover())
	h.claude("S3").run("need", "Push it?")
	p.until("document.querySelector('.task.needs-words') !== null")
	p.press("Shift")
	p.rounds()
	assert.Equal(t, []string{"At work: one, two, three"}, p.groups())
	p.click(row)
	assert.Equal(t, "two", p.title())
	require.NoError(t, p.Mouse().Move(1, 1))
	assert.Equal(t, []string{"Needs you: three", "At work: one, two"}, p.groups())

	require.NoError(t, p.Locator(row).Hover())
	h.claude("S1").run("need", "Merge it?")
	p.until("document.querySelectorAll('.task.needs-words').length === 2")
	p.press("Escape")
	assert.Equal(t, []string{"Needs you: one, three", "At work: two"}, p.groups())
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
