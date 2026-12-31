//go:build e2e

package e2e

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

// statusRow are the buttons over the list with their numbers, none when they do not show.
func (p *page) statusRow() []string {
	p.t.Helper()
	return get[[]string](p, "[...document.querySelectorAll('.status')].filter((n) => n.checkVisibility()).map((n) => n.textContent)")
}

// listHas waits for that many rows in the list.
func (p *page) listHas(count int) {
	p.t.Helper()
	p.until("document.querySelectorAll('#board .task').length === " + strconv.Itoa(count))
}

// byStatus are four tasks, of which one and three are in review while two and four ask something.
func (h *hub) byStatus() (*page, []int64) {
	h.t.Helper()
	ids := []int64{}
	for n, title := range []string{"one", "two", "three", "four"} {
		ids = append(ids, h.work("S"+strconv.Itoa(n+1), title, "app"))
	}
	h.claude("S1").run("stage", "reviewing", "reading it")
	h.claude("S2").run("need", "Push it?")
	h.claude("S3").run("stage", "reviewing", "reading that")
	h.claude("S4").run("need", "Merge it?")
	p := h.open()
	p.listHas(4)
	return p, ids
}

func TestStatus_ShowsItsTasksAloneUntilItIsPressedAgain(t *testing.T) {
	h := newHub(t)
	p, ids := h.byStatus()
	assert.Equal(t, []string{"Needs you2", "In review2"}, p.statusRow())
	p.click(".status.reviewing")
	assert.Equal(t, []string{"one", "three"}, p.titles())
	assert.Equal(t, "4", p.text("#tasks-count"))
	p.searchesFor("that")
	assert.Equal(t, []string{"three"}, p.titles())
	assert.Equal(t, []string{"In review1"}, p.statusRow())
	p.searchesFor("no such words")
	assert.Equal(t, []string{"In review0"}, p.statusRow())
	p.click("#find .tool")
	p.click("#to-done")
	assert.Empty(t, p.statusRow())
	p.press("Escape")
	p.click("#to-tasks")
	assert.Equal(t, []string{"one", "three"}, p.titles())
	h.claude("S1").run("stage", "waiting", "For the nightly run")
	h.claude("S3").run("stage", "finalizing", "The checks run")
	p.waitFor(".board .empty")
	assert.Equal(t, []string{"Needs you2", "In review0", "Finalizing1", "Waiting1"}, p.statusRow())
	p.click("text=Show all tasks")
	assert.Len(t, p.titles(), 4)
	assert.Equal(t, []string{"Needs you2", "Finalizing1", "Waiting1"}, p.statusRow())
	for _, step := range []struct {
		key    string
		titles []string
	}{{"Shift+ArrowRight", []string{"two", "four"}}, {"Shift+ArrowRight", []string{"three"}}, {"Shift+ArrowLeft", []string{"two", "four"}},
		{"Escape", []string{"one", "two", "three", "four"}}, {"Shift+ArrowLeft", []string{"one"}}} {
		p.press(step.key)
		assert.Equal(t, step.titles, p.titles(), step.key)
		p.types("a")
		assert.Equal(t, "a", p.box())
		p.press("Control+u")
	}
	p.click(".status.waiting")
	assert.Len(t, p.titles(), 4)
	for words, titles := range map[string][]string{"no such words": {}, "checks": {"three"}} {
		p.searchesFor(words)
		assert.Equal(t, titles, p.titles())
		assert.Empty(t, p.statusRow())
	}
	p.click("#find .tool")
	h.sql("UPDATE tasks SET archived = ? WHERE id > ?", store.Now(), ids[0])
	p.listHas(1)
	assert.Empty(t, p.statusRow())
}

func TestStatus_TheyAreThereOnlyWhileOneOfThemWouldChangeTheList(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	assert.Empty(t, p.statusRow())
	h.claude("S1").run("stage", "reviewing", "reading it")
	p.until("document.querySelectorAll('.status').length === 2")
	p.click(".status.reviewing")
	assert.Equal(t, []string{"one"}, p.titles())
	for _, session := range []string{"S2", "S3"} {
		h.claude(session).run("stage", "reviewing", "reading that")
	}
	p.listHas(3)
	assert.Empty(t, p.statusRow())
	p.press("Shift+ArrowRight")
	h.claude("S1").run("stage", "planning", "the next part")
	p.until("document.querySelectorAll('.status').length === 2")
	assert.Equal(t, []string{"one", "three", "two"}, p.titles())
	assert.Zero(t, p.count(".status[aria-pressed=true]"))
	h.claude("S1").run("stage", "reviewing", "and again")
	h.asked("a fourth thing")
	p.until("document.querySelector('.status.working') !== null && document.querySelector('.status.planning') === null")
	p.click(".status.reviewing")
	p.searchesFor("again")
	p.click("#find .tool")
	assert.Equal(t, []string{"Working1", "In review3"}, p.statusRow())
	assert.Equal(t, 1, p.count(".status.reviewing[aria-pressed=true]"))
}

func TestStatus_ASnoozedTaskIsOnlyUnderItsOwnUntilItIsBroughtBack(t *testing.T) {
	h := newHub(t)
	p, one, two, three := h.three()
	const snooze, remove = "#menu button:has(span:text-is('Snooze'))", "#menu button:has(span:text-is('Stop…'))"
	hover := func(selector string) { t.Helper(); assert.NoError(t, p.Locator(selector).Hover()) }
	asks := func(task int64, length string, press func()) {
		t.Helper()
		assert.Equal(t, map[string]any{"tasks": []any{float64(task)}, "length": length}, p.asks("/api/snooze", press))
	}
	shows := func(titles []string, count string, statuses ...string) {
		t.Helper()
		assert.Equal(t, titles, p.titles())
		assert.Equal(t, count, p.text("#tasks-count"))
		assert.Equal(t, statuses, p.statusRow())
	}
	p.openTask("two")
	p.waitFor("#about .tool")
	p.press("Control+z")
	p.waitFor("#menu")
	p.press("ArrowDown", "ArrowDown")
	asks(two, "4h", func() { p.press("Enter") })
	p.until("document.getElementById('inspect').hidden")
	shows([]string{"one", "three"}, "2", "Working2", "Snoozed1")
	assert.Equal(t, []string{"Started one", "Started three"}, p.each("#events .event", "n.querySelector('i').textContent + ' ' + n.querySelector('h3').textContent"))
	p.menu(".task >> text=one")
	hover(snooze)
	hover("#beside >> text=4 hours")
	hover(snooze)
	assert.Equal(t, []string{"Snooze"}, p.texts("#menu .at span"))
	assert.Equal(t, []string{"1 hour", "4 hours", "8 hours", "1 day", "2 days", "1 week"}, p.texts("#beside button span"))
	hover(remove)
	assert.False(t, p.sees("#beside"))
	assert.Equal(t, []string{"Stop…"}, p.texts("#menu .at span"))
	// Cross Stop on the way to a time near the bottom of the submenu.
	cross := func() {
		t.Helper()
		hover(snooze)
		stop, err := p.Locator(remove).BoundingBox()
		require.NoError(t, err)
		times, err := p.Locator("#beside").BoundingBox()
		require.NoError(t, err)
		x := stop.X + stop.Width*0.9
		if times.X < stop.X {
			x = stop.X + stop.Width*0.1
		}
		require.NoError(t, p.Mouse().Move(x, stop.Y+stop.Height/2))
	}
	cross()
	assert.True(t, p.sees("#beside"))
	p.until("document.getElementById('beside').hidden && document.querySelector('#menu .at span')?.textContent === 'Stop…'")
	cross()
	asks(one, "1w", func() { p.click("#beside >> text=1 week") })
	assert.False(t, p.sees("#menu"))
	p.menu(".task >> text=three")
	p.press("ArrowUp", "ArrowUp", "ArrowRight", "ArrowLeft", "ArrowRight")
	asks(three, "1h", func() { p.press("Enter") })
	shows([]string{}, "", "Snoozed3")
	assert.Equal(t, "All tasks are snoozed.", p.text("#board"))
	h.claude("S2").run("need", "Which color?")
	p.click("#statuses .snoozed")
	p.waitFor("#board .asks-you")
	assert.Zero(t, p.count(".task.needs"))
	assert.False(t, p.sees("#attention"))
	assert.Equal(t, 3, p.count(".task .back"))
	p.menu(".task >> text=two")
	asks(two, "", func() { p.choose("Bring it back now") })
	assert.Equal(t, []string{"one", "three"}, p.titles())
	assert.True(t, p.sees("#attention"))
}

func TestStatus_ThePickedTasksAreSnoozedAndBroughtBackTogether(t *testing.T) {
	h := newHub(t)
	p, one, two, three := h.three()
	pick := func(titles ...string) {
		for _, title := range titles {
			p.click("#board >> text="+title, "Meta")
		}
	}
	asks := func(choice, length string, tasks ...int64) {
		t.Helper()
		sent, err := json.Marshal(p.asks("/api/snooze", func() { p.choose(choice) }))
		require.NoError(t, err)
		want, err := json.Marshal(map[string]any{"tasks": tasks, "length": length})
		require.NoError(t, err)
		assert.JSONEq(t, string(want), string(sent))
	}
	p.openTask("one")
	pick("one", "three")
	p.noNews(func() {
		h.app.Close(idOf("S3"))
		p.click("#chosen >> text=Snooze")
		asks("2 days", "2d", one, three)
	})
	p.until("document.getElementById('said').innerText.includes('#" + strconv.FormatInt(three, 10) + ": Only a task whose session works')")
	assert.ElementsMatch(t, []string{"three", "two"}, p.titles())
	assert.Equal(t, "1 picked", p.text("#chosen b"))
	p.click("#chosen >> text=Clear")
	pick("two")
	p.press("Control+z")
	asks("1 hour", "1h", two)
	assert.Equal(t, []string{"three"}, p.titles())
	p.click("#statuses .snoozed")
	pick("one", "two")
	p.press("Control+z")
	asks("Bring them back now", "", one, two)
	p.listHas(0)
	assert.False(t, p.sees("#chosen"))
	p.click("#statuses .snoozed")
	h.claude("S1").run("finish", "done")
	p.waitFor(".status.finalizing")
	pick("one", "two")
	p.click("#chosen >> text=Snooze 1…")
	asks("1 hour", "1h", two)
	assert.False(t, p.sees("#chosen"))
	assert.Empty(t, p.said())
}

func TestStatus_EveryStateOfATaskIsUnderOne(t *testing.T) {
	h := newHub(t)
	kinds := []map[string]any{{"state": "needs", "aside": true}, {"state": "needs", "need": 5, "answered": true}, {"state": "completed", "sending": true},
		{"state": "completed", "answer": true, "result": 9}}
	for _, state := range []string{"assigning", "working", "analyzing", "planning", "implementing", "reviewing", "finalizing", "waiting", "needs", "completed", "moved", "stopped", "paused", "unknown"} {
		kinds = append(kinds, map[string]any{"state": state})
	}
	for _, state := range []string{"running", "sending", "failed"} {
		kinds = append(kinds, map[string]any{"state": "needs", "clock": map[string]any{"state": state, "choice": "yes", "until": store.Now() + 60}})
	}
	p, _ := h.byStatus()
	h.front.edits("/api/state", func(reply map[string]any) {
		first := reply["tasks"].([]any)[0].(map[string]any)
		tasks := make([]any, 0, len(kinds))
		for n, kind := range kinds {
			heading, _ := json.Marshal(kind)
			one := maps.Clone(first)
			maps.Copy(one, map[string]any{"aside": false, "need": 0, "id": n + 1, "heading": string(heading)})
			maps.Copy(one, kind)
			tasks = append(tasks, one)
		}
		reply["tasks"] = tasks
	})
	h.claude("S1").run("stage", "reviewing", "the next look")
	p.listHas(len(kinds))
	type status struct {
		Number string
		Titles []string
	}
	// the number of each status beside the titles its press leaves on the list
	shown := get[[]status](p, `[...Array(document.querySelectorAll('.status').length).keys()].map((n) => {
  const press = () => document.querySelectorAll('.status')[n].click();
  press();
  const res = { Number: document.querySelectorAll('.status')[n].lastElementChild.textContent, Titles: [...document.querySelectorAll('#board .task h3')].map((h) => h.textContent) };
  press();
  return res;
})`)
	all := []string{}
	for _, one := range shown {
		assert.Equal(t, one.Number, strconv.Itoa(len(one.Titles)))
		all = append(all, one.Titles...)
	}
	assert.ElementsMatch(t, p.titles(), all)
}

func TestStatus_GivesWayToNewWorkAndToATaskTheUserIsLedToButNotToAnAnswer(t *testing.T) {
	h := newHub(t)
	p, _ := h.byStatus()
	p.click(".status.needs")
	p.openTask("two")
	p.waitFor("#ask .md")
	p.types("yes")
	p.press("Enter")
	p.until("document.getElementById('box').value === '' && document.querySelectorAll('.task').length === 1")
	assert.Equal(t, []string{"four"}, p.titles())
	assert.Equal(t, "two", p.text("#inspect h2"))
	p.quiet()
	p.press("Escape")
	p.click(".status.reviewing")
	p.press("Tab")
	assert.Equal(t, "four", p.title())
	assert.Len(t, p.titles(), 4)
	p.press("Escape")
	p.click(".status.reviewing")
	p.types("a fifth thing")
	p.press("Enter")
	p.until("[...document.querySelectorAll('.task h3')].at(-1)?.textContent === 'a fifth thing'")
	assert.Len(t, p.titles(), 5)
}

func TestStatus_NeverHidesATextThatWasNotSent(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.claude("S1").run("stage", "reviewing", "reading it")
	p.waitFor(".status.reviewing")
	p.click(".status.reviewing")
	assert.Equal(t, []string{"one"}, p.titles())
	h.boss.run("offer", strconv.FormatInt(h.asked("and push it").ID, 10), strconv.FormatInt(three, 10))
	p.until("document.querySelector('.task .unsent')?.innerText.includes('and push it')")
	assert.Equal(t, []string{"one", "three"}, p.titles())
	p.click(".status.reviewing")
	p.click(".status.working")
	p.click(".hide-status")
	assert.Equal(t, []string{"one", "three"}, p.titles())
}

func TestStatus_IsHiddenByItsEyeUntilItIsPressedAgain(t *testing.T) {
	h := newHub(t)
	p, _ := h.byStatus()
	h.claude("S1").run("stage", "planning", "the next part")
	p.waitFor(".status.planning")
	hide := func(status string) { t.Helper(); p.click(".status." + status); p.click(".hide-status") }
	hidden := func() []string { t.Helper(); return p.each(".status.off", "n.dataset.status") }
	hide("reviewing")
	assert.Equal(t, []string{"one", "two", "four"}, p.titles())
	assert.Equal(t, []string{"Needs you2", "Planning1", "In review1"}, p.statusRow())
	assert.Equal(t, "4", p.text("#tasks-count"))
	p.click(".status.planning")
	assert.Equal(t, []string{"one"}, p.titles())
	p.click(".status.planning")
	assert.Equal(t, []string{"one", "two", "four"}, p.titles())
	hide("planning")
	assert.Equal(t, []string{"two", "four"}, p.titles())
	assert.Equal(t, []string{"planning", "reviewing"}, hidden())
	p.press("Shift+ArrowRight")
	assert.Equal(t, 1, p.count(".status.needs[aria-pressed=true]"))
	p.press("Shift+ArrowRight")
	assert.Zero(t, p.count(".status[aria-pressed=true]"))
	p.click(".status.planning")
	assert.Equal(t, []string{"one", "two", "four"}, p.titles())
	h.claude("S3").run("stage", "planning", "that too")
	p.listHas(4)
	assert.Equal(t, []string{"Needs you2", "Planning2", "In review0"}, p.statusRow())
	h.claude("S3").run("stage", "reviewing", "once more")
	p.listHas(3)
	p.reload()
	p.listHas(4)
	assert.Empty(t, hidden())
}

func TestStatus_AHiddenOneComesBackWithNewWorkAndWithATaskTheUserIsLedTo(t *testing.T) {
	h := newHub(t)
	p, _ := h.byStatus()
	for _, status := range []string{"needs", "reviewing"} {
		p.click(".status." + status)
		p.click(".hide-status")
	}
	assert.Equal(t, "All tasks here are hidden: Needs you, In review.", p.text("#board .empty p"))
	p.press("Tab")
	assert.Equal(t, "two", p.title())
	assert.Equal(t, []string{"two", "four"}, p.titles())
	p.press("Escape")
	h.asked("a fifth thing")
	p.waitFor(".status.working")
	p.click(".status.working")
	p.click(".hide-status")
	assert.Equal(t, 2, p.count(".status.off"))
	p.types("a sixth thing")
	p.press("Enter")
	p.until("document.querySelector('.status.off.working') === null")
	assert.Equal(t, []string{"reviewing"}, p.each(".status.off", "n.dataset.status"))
	p.click(".status.needs")
	p.click(".hide-status")
	p.click(".status.working")
	p.click(".hide-status")
	p.click("text=Show all tasks")
	assert.Zero(t, p.count(".status.off"))
	assert.Subset(t, p.titles(), []string{"one", "two", "three", "four"})
}

// flagged are the titles of the rows with a flag.
func (p *page) flagged() []string { p.t.Helper(); return p.texts(".task:has(.title .flag) h3") }

func TestFlag_IsSetInTheMenuOrInAgtermAndShowsItsTasksAlone(t *testing.T) {
	h := newHub(t)
	p, ids := h.byStatus()
	sent := p.asks("/api/flag", func() { p.picksIn(".task >> text=one", "Flag") })
	assert.Equal(t, map[string]any{"task": float64(ids[0]), "on": true}, sent)
	s, _ := h.app.Session("S1")
	assert.True(t, s.Flagged)
	h.app.ChangeSession("S2", func(s *agtermtest.Session) { s.Flagged = true })
	p.until("document.querySelector('.status.flagged b')?.textContent === '2'")
	assert.Equal(t, []string{"one", "two"}, p.flagged())
	assert.Equal(t, []string{"Flagged2", "Needs you2", "In review2"}, p.statusRow())

	p.click(".status.flagged")
	assert.Equal(t, []string{"one", "two"}, p.titles())
	assert.Zero(t, p.count(".hide-status"))
	p.openTask("one")
	p.waitFor("#about .flag")
	p.picksIn("#about h2", "Unflag")
	p.listHas(1)
	assert.Zero(t, p.count("#about .flag"))
	p.press("Escape")
	h.app.ChangeSession("S2", func(s *agtermtest.Session) { s.Flagged = false })
	p.waitFor("#board .empty")
	assert.Equal(t, "No task under “Flagged” now.", p.text("#board .empty p"))
	p.click("text=Show all tasks")
	assert.Len(t, p.titles(), 4)
	assert.Equal(t, []string{"Needs you2", "In review2"}, p.statusRow())
}

func TestFlag_ShowsATaskOfAHiddenStatusButNoSnoozedOne(t *testing.T) {
	h := newHub(t)
	p, _ := h.byStatus()
	for _, session := range []string{"S1", "S2", "S3"} {
		h.app.ChangeSession(session, func(s *agtermtest.Session) { s.Flagged = true })
	}
	h.app.ChangeSession("S3", func(s *agtermtest.Session) { s.SnoozedUntil = store.Now() + 3600 })
	p.until("document.querySelector('.status.flagged b')?.textContent === '2'")
	p.click(".status.reviewing")
	p.click(".hide-status")
	assert.Equal(t, []string{"two", "four"}, p.titles())
	p.click(".status.flagged")
	assert.Equal(t, []string{"one", "two"}, p.titles())
	p.press("Tab")
	assert.Equal(t, "two", p.title())
	assert.Equal(t, 1, p.count(".status.flagged[aria-pressed=true]"), "it is among them")
	assert.Equal(t, []string{"reviewing"}, p.each(".status.off", "n.dataset.status"))
	p.press("Tab")
	assert.Equal(t, "four", p.title())
	assert.Zero(t, p.count(".status[aria-pressed=true]"))
}

// a status that all tasks had was let go at once, and the key back never got to Flagged.
func TestFlag_IsReachedByKeyWhenAllTasksHaveOneStatus(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.app.ChangeSession("S1", func(s *agtermtest.Session) { s.Flagged = true })
	p.waitFor(".status.flagged")
	for _, step := range []struct{ key, status string }{{"Shift+ArrowLeft", "working"}, {"Shift+ArrowLeft", "flagged"}, {"Shift+ArrowLeft", ""},
		{"Shift+ArrowRight", "flagged"}, {"Shift+ArrowRight", "working"}, {"Shift+ArrowRight", ""}} {
		p.press(step.key)
		assert.Equal(t, step.status, p.str("document.querySelector('.status[aria-pressed=true]')?.dataset.status || ''"), step.key)
	}
}

func TestFlag_IsNotOfferedForATaskWithoutItsSession(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.app.Close("S1")
	p.waitFor(".task.stopped")
	assert.NotContains(t, p.menu(".task >> text=one"), "Flag")
	p.press("Escape")
	assert.Contains(t, p.menu(".task >> text=two"), "Flag")
}

func TestStatus_TheLastOneBesideAHiddenOneCanStillBePressed(t *testing.T) {
	h := newHub(t)
	p, ids := h.byStatus()
	p.click(".status.needs")
	p.click(".hide-status")
	h.sql("UPDATE tasks SET archived = ? WHERE id IN (?, ?)", store.Now(), ids[1], ids[3])
	p.until("document.querySelector('.status.needs b').textContent === '0'")
	p.click(".status.reviewing")
	assert.Equal(t, 1, p.count(".status.reviewing[aria-pressed=true]"))
	p.click(".hide-status")
	assert.Equal(t, "All tasks here are hidden: In review.", p.text("#board .empty p"))
}

func TestStatus_ShowAllTasksShowsTheHiddenOnesToo(t *testing.T) {
	h := newHub(t)
	p, _ := h.byStatus()
	p.click(".status.needs")
	p.click(".hide-status")
	p.click(".status.reviewing")
	for _, session := range []string{"S1", "S3"} {
		h.claude(session).run("need", "Close it?")
	}
	p.waitFor("#board .empty")
	p.click("text=Show all tasks")
	assert.Len(t, p.titles(), 4)
	assert.Zero(t, p.count(".status.off"))
}

func TestStatus_AProjectShownAloneKeepsWhatIsHidden(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").run("stage", "reviewing", "reading it")
	p.waitFor(".status.reviewing")
	p.click(".status.working")
	p.click(".hide-status")
	p.menu("#board h2")
	p.choose("Show only this project")
	assert.Equal(t, []string{"one"}, p.titles())
	assert.Equal(t, 1, p.count(".status.working.off"))
}

func TestStatus_KeepsTheOrderThatTabGoesBy(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	for _, session := range []string{"S2", "S3"} {
		h.claude(session).run("need", "Push it?")
	}
	p.until("document.querySelector('.status.needs')?.textContent.endsWith('2')")
	p.click(".status.needs")
	assert.Equal(t, []string{"three", "two"}, p.titles())
	p.press("Tab")
	assert.Equal(t, "three", p.title())
}

func TestList_AKeyThatChangesItKeepsTheCursorInTheBox(t *testing.T) {
	h := newHub(t)
	h.many()
	p := h.open()
	for _, one := range [][2]string{{"#to-tasks", "Control+s"}, {"#to-tasks", "Control+p"}, {"#to-done", "Control+s"}, {"#to-done", "Control+l"}} {
		p.click(one[0])
		p.press(one[1])
		p.types("a")
		assert.Equal(t, "a", p.box(), slices.Clone(one[:]))
		p.press("Control+u")
	}
}
