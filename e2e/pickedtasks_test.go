//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	dialogOpen  = "!!document.getElementById('stopping')?.open"
	noneChosen  = "document.getElementById('chosen').hidden"
	inTheList   = "[...document.querySelectorAll('.task h3')].map((n) => n.textContent).join()"
	pressTakeIt = "document.querySelector('#chosen button:nth-of-type(2)').click()"
)

func chosenAre(count int) string {
	return fmt.Sprintf("document.querySelector('#chosen b').textContent === '%d picked'", count)
}

// guest is a task at work in a session that the hub did not open, so it is completed as soon as it has its result.
func (h *hub) guest(session, title, project string) int64 {
	h.t.Helper()
	id := h.work(session, title, project)
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.ChangeTask(ctx, id, store.Change{Opened: new(false)})
	})
	return id
}

func (h *hub) pilotsOf(ids ...int64) []int {
	h.t.Helper()
	res := []int{}
	for _, id := range ids {
		res = append(res, h.task(id).Pilot)
	}
	return res
}

func (h *hub) areFiled(ids ...int64) []bool {
	h.t.Helper()
	res := []bool{}
	for _, id := range ids {
		res = append(res, h.task(id).Archived > 0)
	}
	return res
}

func (h *hub) areOpen(sessions ...string) []bool {
	res := []bool{}
	for _, one := range sessions {
		_, open := h.app.Session(one)
		res = append(res, open)
	}
	return res
}

// pick presses a row of the tasks with a key held, Meta for one and Shift for all up to it.
func (p *page) pick(title, key string) {
	p.t.Helper()
	p.click(fmt.Sprintf("#board .task h3:text-is(%s)", quoted(title)), key)
}

func (p *page) chosen() []string { p.t.Helper(); return p.texts("#board .task.picked h3") }

func TestPicked_AutopilotGoesToThoseOnScreenAlone(t *testing.T) {
	h := newHub(t)
	p, one, two, three := h.three()
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.ChangeTask(ctx, one, store.Change{Pilot: new(1)})
	})
	p.press("Control+s")
	p.pick("one", "Meta")
	p.pick("three", "Shift")
	// a start that a search hides takes none of the picks away
	p.fill("#query", "two")
	p.until(chosenAre(1))
	p.pick("two", "Shift")
	p.fill("#query", "")
	p.until(chosenAre(3))
	p.click("#chosen >> text=Clear")
	p.pick("one", "Meta")
	p.pick("three", "Shift")
	// nor does one between two others that is out of sight
	p.fill("#query", "app")
	p.until(chosenAre(2))
	p.pick("three", "Shift")
	p.fill("#query", "none of them")
	p.until(noneChosen)
	p.press("Control+o")
	assert.Contains(t, p.said(), "hidden by the search")
	p.fill("#query", "")
	p.until(chosenAre(3))
	p.fill("#query", "app")
	p.until(chosenAre(2))
	p.openTask("one")
	p.press("Control+o")
	p.until(noneChosen)
	p.quiet()
	assert.Equal(t, []int{1, 0, 1}, h.pilotsOf(one, two, three))
	p.fill("#query", "")
	p.until(chosenAre(1))
	assert.Equal(t, []string{"two"}, p.chosen())
	p.click("#chosen >> text=Clear")
	p.pick("one", "Meta")
	p.pick("three", "Meta")
	p.click("#chosen .send:has-text('Autopilot off')")
	p.until(noneChosen)
	assert.Equal(t, []int{-1, 0, -1}, h.pilotsOf(one, two, three))
}

func TestPicked_AreStoppedAndOneWithATextStaysPicked(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	two := h.work("S2", "two", "app")
	h.guest("S3", "three", "app")
	p := h.open()
	p.openTask("two")
	p.types("and the docs")
	p.press("Escape")
	p.pick("one", "Meta")
	p.pick("two", "Meta")
	p.press("Control+c")
	assert.Equal(t, "Stop or remove 2 tasks", p.text("#stopping h2"))
	assert.Equal(t, 2, p.count("#stopping li"))
	p.press("3")
	p.until("document.querySelector('#stopping .err') !== null")
	assert.Equal(t, fmt.Sprintf("#%d: Send or clear the text in its box first", two), p.text("#stopping .err"))
	assert.Equal(t, 1, p.count("#stopping li"))
	assert.Equal(t, []string{"two"}, p.chosen())
	p.press("Escape")
	assert.Equal(t, []string{"two", "three"}, p.titles())
	assert.Equal(t, []bool{false, true, true}, h.areOpen("S1", "S2", "S3"))
	p.press("Control+c", "2")
	p.until("!" + dialogOpen)
	assert.Equal(t, store.StageHalted, h.task(two).Stage)
	assert.Equal(t, []bool{false, true}, h.areOpen("S2", "S3"))
	assert.Empty(t, p.chosen())
	p.pick("two", "Meta")
	p.pick("three", "Meta")
	assert.Equal(t, []string{"Clear Esc", "Take 1 off the list", "Stop 1… ⌃C", "Snooze 1… ⌃Z", "Autopilot on for 1 ⌃O"}, p.texts("#chosen button"))
	p.press("Control+c")
	assert.Equal(t, []string{"Remove the tasks, let them work on"}, p.texts("#stopping .pick b"))
}

func TestPicked_ADialogThatStaysForAnOpenTaskThatFinishedOffersNothingMore(t *testing.T) {
	h := newHub(t)
	one := h.work("S1", "one", "app")
	h.work("S2", "two", "app")
	p := h.open()
	p.openTask("one")
	p.pick("two", "Shift")
	p.press("Control+c")
	h.claude("S1").run("finish", "done")
	p.press("3")
	p.until("document.querySelector('#stopping .err') !== null")
	assert.Equal(t, "Not stopped", p.text("#stopping h2"))
	assert.Zero(t, p.count("#stopping .pick"))
	assert.Contains(t, p.text("#stopping .err"), fmt.Sprintf("#%d: ", one))
	assert.Equal(t, []bool{false}, h.areOpen("S2"))
	p.press("ArrowDown", "ArrowUp", "Escape")
	p.until("!" + dialogOpen)
}

func TestPicked_FinishedAndClosedOnesLeaveTheListTogether(t *testing.T) {
	h := newHub(t)
	one, two, three := h.guest("S1", "one", "app"), h.guest("S2", "two", "app"), h.guest("S3", "three", "app")
	h.claude("S1").run("finish", "all done")
	h.app.Close("S2")
	p := h.open()
	p.pick("one", "Meta")
	p.pick("three", "Shift")
	p.click("#chosen >> text=Take 2 off the list")
	p.until(inTheList + " === 'three' && " + noneChosen)
	assert.Equal(t, []bool{true, true, false}, h.areFiled(one, two, three))
	assert.Equal(t, "1", p.text("#done-count"))
}

func TestPicked_AnOpenTaskThatCoversTheListHasTheKeys(t *testing.T) {
	h := newHub(t)
	p, one, two, three := h.three()
	p.size(900, 700)
	p.pick("two", "Meta")
	p.openTask("one")
	p.until("!document.getElementById('board').checkVisibility()")
	p.press("Space", "Control+u", "Control+o")
	p.quiet()
	assert.Equal(t, []int{1, 0, 0}, h.pilotsOf(one, two, three))
	p.press("Escape")
	p.until("document.getElementById('board').checkVisibility()")
	assert.Equal(t, []string{"two"}, p.chosen())
}

func TestPicked_AResultTheUserHasNotSeenIsNotTakenOff(t *testing.T) {
	h := newHub(t)
	one, two, three := h.guest("S1", "one", "app"), h.guest("S2", "two", "web"), h.guest("S3", "three", "app")
	p := h.open()
	// selected text keeps the rows from being drawn anew
	holds := func(selector string) {
		p.eval(`(at) => { document.activeElement.blur(); const text = document.querySelector(at).firstChild; getSelection().setBaseAndExtent(text, 0, text, 2); }`, selector)
	}
	h.claude("S1").run("finish", "First.")
	p.until("document.querySelector('.task.complete') !== null")
	p.pick("one", "Meta")
	holds(".task:not(.complete) h3")
	h.claude("S1").run("finish", "Second.")
	p.rounds()
	p.eval(pressTakeIt)
	p.until("document.getElementById('said').textContent !== ''")
	assert.Equal(t, fmt.Sprintf("#%d: It went on meanwhile", one), p.said())
	assert.Equal(t, []string{"one"}, p.chosen())
	assert.Equal(t, []bool{false}, h.areFiled(one))
	p.until("document.querySelector('.task.complete').textContent.includes('Second.')")
	// nor that of one whose row is not drawn yet
	p.pick("three", "Meta")
	p.fill("#query", "Second.")
	p.until(chosenAre(1))
	holds(".task h3")
	h.claude("S3").run("finish", "Second. And more")
	p.rounds()
	p.eval(pressTakeIt)
	p.until("document.querySelector('.task.complete h3').textContent === 'three'")
	assert.Equal(t, []bool{true, false, false}, h.areFiled(one, two, three))
}

func (p *page) statuses() []string {
	p.t.Helper()
	return get[[]string](p, "[...document.querySelectorAll('.status')].filter((n) => n.checkVisibility()).map((n) => n.textContent)")
}

func TestStatus_ThoseThatComeDoNotMoveAPressedRowAway(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open()
	require.NoError(t, p.Locator(".task h3").Hover())
	require.NoError(t, p.Mouse().Down())
	h.work("S2", "two", "app")
	h.claude("S2").run("stage", "reviewing", "reading it")
	p.rounds(3)
	assert.Empty(t, p.statuses())
	require.NoError(t, p.Mouse().Up())
	p.until(openTitle + " === 'one' && document.querySelectorAll('.status').length === 2")
	assert.Equal(t, []string{"Working1", "In review1"}, p.statuses())
}

func TestStatus_WorkThatGoesOnFromCompletedIsNotHidden(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.ChangeTask(ctx, three, store.Change{Opened: new(false)})
	})
	h.claude("S1").run("stage", "reviewing", "reading it")
	h.claude("S3").run("finish", "done")
	p.until("document.getElementById('done-count').textContent === '1'")
	p.click(".status.reviewing")
	p.click("#to-done")
	p.openTask("three")
	p.until("document.querySelector('.turn.result') !== null")
	p.types("and the docs")
	p.press("Enter")
	p.until("document.getElementById('box').value === '' && " + openView + " === 'to-tasks'")
	assert.Equal(t, "three", p.title())
	assert.Contains(t, p.titles(), "three")
}

func TestStatus_ThoseOfAPhoneStandInOneRowWithThePickedOneInView(t *testing.T) {
	h := newHub(t)
	h.eachStage()
	for _, width := range []int{320, 390} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			own := h.at(t)
			p := own.open(look{width: width, height: phone.height, touch: true})
			p.until("document.querySelectorAll('.task').length === 6")
			p.statusesFit()
			p.tap(".more-statuses")
			p.fitsAFinger()
			p.tap("#menu button:has(span:text-is('Waiting'))")
			assert.False(t, p.sees("#menu"))
			assert.Equal(t, []string{"waiting"}, p.titles())
			const inView = "[...document.querySelectorAll('.status[aria-pressed=true], .hide-status')].filter((n) => n.checkVisibility()).length"
			assert.InDelta(t, 2, p.num(inView), 0)
			p.fitsAFinger()
			for range p.count(".status") - 1 {
				p.press("Shift+ArrowLeft")
				assert.InDelta(t, 2, p.num(inView), 0, p.titles())
				p.statusesFit()
			}
			p.press("Shift+ArrowLeft")
			assert.Len(t, p.titles(), 6)
			p.tap(".more-statuses")
			require.NoError(t, p.Touchscreen().Tap(20, 300))
			p.until("document.getElementById('menu').hidden")
			assert.True(t, p.is("document.getElementById('inspect').hidden"), "the tap beside the menu only closes it")
			// the keyboard leaves no room for them
			p.size(390, 400)
			p.until("!document.getElementById('statuses').checkVisibility()")
		})
	}
}

// eachStage are six tasks, one in each stage of the work and one that waits, with the stage for a title.
func (h *hub) eachStage() {
	h.t.Helper()
	for n, stage := range append(append([]string{}, store.Stages...), store.StageWaiting) {
		session := fmt.Sprintf("S%d", n+1)
		h.work(session, stage, "app")
		h.claude(session).run("stage", stage, "on it")
	}
}

// statusesFit fails when the buttons over the list take a second line or one is cut off.
func (p *page) statusesFit() {
	p.t.Helper()
	assert.Empty(p.t, p.eval(`() => { const at = document.getElementById('statuses'), edge = at.getBoundingClientRect().right - 8;
  const all = [...at.querySelectorAll('button')].filter((n) => n.checkVisibility()), top = all[0].getBoundingClientRect().top;
  return all.filter((n) => ((r) => r.right > edge + .5 || Math.abs(r.top - top) > 1)(n.getBoundingClientRect())).map((n) => n.textContent); }`))
}

func TestStatus_ThoseWithoutRoomAreBehindTheLastButton(t *testing.T) {
	h := newHub(t)
	h.eachStage()
	p := h.open(look{width: 1300})
	p.until("document.querySelectorAll('.task').length === 6")
	all := p.statuses()
	require.Len(t, all, 6)
	assert.False(t, p.sees(".more-statuses"))
	p.size(1000, 760)
	p.waitFor(".more-statuses")
	p.statusesFit()
	shown := p.statuses()
	assert.Equal(t, all[:len(shown)], shown)
	assert.Equal(t, strconv.Itoa(6-len(shown))+" more", p.text(".more-statuses"))
	p.click(".more-statuses")
	assert.Equal(t, all[len(shown):], p.texts("#menu button"))
	p.press("ArrowUp", "Enter")
	assert.Equal(t, []string{"waiting"}, p.titles())
	assert.Contains(t, p.statuses(), "Waiting1")
	p.statusesFit()

	p.click(".hide-status")
	assert.Len(t, p.titles(), 5)
	assert.NotContains(t, p.statuses(), "Waiting1")
	assert.True(t, p.sees(".more-statuses .hides"), "it says that one is hidden")
	p.click(".more-statuses")
	assert.Equal(t, 1, p.count("#menu hr"))
	p.choose("Waiting")
	assert.Len(t, p.titles(), 6)
	assert.False(t, p.sees(".more-statuses .hides"))

	p.size(1300, 760)
	p.until("!document.querySelector('.more-statuses').checkVisibility()")
	assert.Equal(t, all, p.statuses())
}
