//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	// how full each bar on the screen is, in parts
	barsNow = `[...document.querySelectorAll('.track')].filter((n) => n.checkVisibility()).map((n) =>
  [...n.children].reduce((sum, i) => sum + parseFloat(i.style.getPropertyValue('--full')) / 100, 0))`
	firstLine = "document.querySelector('.task p')?.textContent"
	newLine   = "document.querySelector('.task.new p')?.textContent"
	heads     = "[...document.querySelectorAll('.project h2')].map((n) => n.textContent).join()"
)

// pace is the bar of a task as the record keeps it: in what work, how full, with the seconds left then and those worked.
func (h *hub) pace(task int64, began int, at, left, spent float64, moves bool) {
	h.t.Helper()
	since := 0.
	if moves {
		since = store.Now()
	}
	data, err := json.Marshal(store.Pace{Began: float64(began), At: at, Left: left, Spent: spent, Since: since})
	require.NoError(h.t, err)
	h.sql("UPDATE tasks SET pace = ? WHERE id = ?", string(data), task)
}

func (h *hub) bar(session string) int64 {
	h.t.Helper()
	id := h.work(session, "bar "+session, "app")
	h.claude(session).run("stage", "implementing", "on it")
	return id
}

func TestProgress_ATaskThatFinalizesSaysWhatFor(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").run("plan", "2", "read", "write")
	h.claude("S1").run("stage", "finalizing", "merged, its checks run")
	p.until(newLine + " === 'merged, its checks run'")
	assert.Equal(t, "Finalizing", p.text(".task.new .phase.works"))
	assert.Zero(t, p.count(".task.complete"))
}

func TestProgress_ATaskThatWaitsShowsForWhatInPlaceOfItsStep(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	c := h.claude("S1")
	c.run("plan", "2", "read", "write", "time it")
	c.run("stage", "implementing", "writing")
	c.run("stage", "waiting", "For the nightly run at 03:17")
	p.until(newLine + " === 'For the nightly run at 03:17'")
	assert.Equal(t, "Waiting", p.text(".task.new .phase"))
	assert.Zero(t, p.count(".task.new :is(.works, .asks), .task.needs"))
	assert.Equal(t, 1, p.count(".task.new .glyph circle"))
	assert.Equal(t, 1, p.count(".task.new .track.long"))
	assert.Equal(t, "2 at work · 1 waiting", p.text("#overview .state"))
	p.openTask("one")
	p.until("document.querySelector('#about .phase')?.textContent === 'Waiting'")
	assert.Contains(t, p.text("#about"), "Step 3 of 3 · time it")
}

func TestProgress_AResultWhoseSessionIsStillOpenIsNotCompleted(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.app.Select("S1")
	c := h.claude("S1")
	c.run("finish", "fixed")
	c.adds(said("fixed", 0), ended(0))
	p.openTask("one")
	p.until("document.querySelector('#about .state')?.textContent.includes('is open on screen')")
	assert.Equal(t, "Finalizing", p.text("#about .phase.works"))
	p.until("document.querySelector('.turn.result') !== null")
	p.quiet()
	p.press("Escape")
	p.until("document.querySelector('.event.result i')?.textContent === 'Finalizing'")
	p.quiet()
	assert.Len(t, p.titles(), 3)
	assert.Empty(t, p.text("#done-count"))
	h.app.Select("HUB")
	p.until("document.querySelectorAll('.task').length === 2 && document.getElementById('done-count').textContent === '1'")
	assert.Equal(t, []bool{false}, h.areOpen("S1"))
}

func TestProgress_ABarMovesByItselfAndStandsWhileTheTaskWaitsForTheUser(t *testing.T) {
	h := newHub(t)
	id := h.bar("S1")
	h.pace(id, 1, .25, 100, 0, true)
	one, err := pages.take(kind{})
	require.NoError(t, err)
	require.NoError(t, one.SetViewportSize(1100, 760))
	p := &page{tab: one, t: t, h: h}
	t.Cleanup(func() {
		if t.Failed() {
			p.picture()
		}
		assert.Empty(t, p.wrong(), "errors in the page")
		// its clock would stay in the page
		pages.drop(one)
	})
	// far from the end of a minute, at which all rows are drawn again
	start := time.Now().Truncate(time.Minute).Add(65 * time.Second)
	h.round()
	require.NoError(t, p.Clock().Install(playwright.ClockInstallOptions{Time: start}))
	p.load()
	p.until("document.querySelector('.track.long') !== null")
	p.eval("document.querySelector('.track.long').id = 'same'")
	full := func() float64 { t.Helper(); return get[[]float64](p, barsNow)[0] }
	stood := full()
	require.NoError(t, p.Clock().RunFor(10000))
	assert.Equal(t, 1, p.count("#same"))
	assert.Greater(t, full(), stood+1)
	h.claude("S1").run("need", "Which one?")
	p.until(firstLine + " === 'Which one?'")
	stood = full()
	require.NoError(t, p.Clock().RunFor(20000))
	assert.InDelta(t, stood, full(), 0)
	pace, _ := h.task(id).Bar()
	assert.Zero(t, pace.Since)
}

func TestProgress_ABarStandsWhereTheRecordHasIt(t *testing.T) {
	const left, full, at = 1e6, 47. / 48, .2
	h := newHub(t)
	// all of the way but the last part, of which a tenth is kept for work that takes longer than was said
	want := []float64{at, at + (full-at)*.45, at + (full-at)*.9, 0, full}
	spent := []float64{0, .5, 1, 1.1, 3}
	for n, part := range spent {
		h.pace(h.bar(fmt.Sprintf("S%d", n+1)), 1, at, left, part*left, false)
	}
	got := get[[]float64](h.open(), barsNow)
	require.Len(t, got, len(want))
	for n, share := range want {
		if share > 0 {
			assert.InDelta(t, 48*share, got[n], .06, "%.1f of the time said", spent[n])
		}
	}
	assert.Greater(t, got[3], got[2])
	assert.Less(t, got[3], got[4])
}

func TestProgress_ABarTheUserSawGoesBackOnlyWithANewStart(t *testing.T) {
	h := newHub(t)
	id := h.bar("S1")
	h.pace(id, 1, .5, 1e9, 0, true)
	p := h.open()
	assert.InDelta(t, 24, get[[]float64](p, barsNow)[0], .06)
	for _, one := range []struct {
		began    int
		at, want float64
		line     string
	}{{1, .4, 24, "a new number"}, {1, .6, 28.8, "further"}, {2, .1, 4.8, "new work"}, {3, .05, 2.4, "far more work"}} {
		h.pace(id, one.began, one.at, 1e9, 0, true)
		h.sql("UPDATE tasks SET line = ? WHERE id = ?", one.line, id)
		p.until(firstLine + " === " + quoted(one.line))
		assert.InDelta(t, one.want, get[[]float64](p, barsNow)[0], .06, one.line)
	}
}

func TestProgress_ATaskHasABarFromItsFirstReportAndAQuestionComesBeforeTheSteps(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	assert.Empty(t, get[[]float64](p, barsNow))
	h.claude("S1").run("plan", "2", "read", "write")
	p.until(firstLine + " === '2 of 2 steps done'")
	assert.Len(t, get[[]float64](p, barsNow), 1)
	h.claude("S1").run("need", "Push it?")
	p.until(newLine + " === 'Push it?'")
}

func TestCompleted_NeverShowsWorkThatGoesOn(t *testing.T) {
	h := newHub(t)
	h.guest("S1", "one", "app")
	h.work("S2", "two", "web")
	h.work("S3", "three", "app")
	h.claude("S1").run("finish", "done")
	p := h.open()
	assert.Equal(t, "1", p.text("#done-count"))
	p.click("#to-done")
	assert.Equal(t, []string{"one"}, p.titles())
	p.openTask("one")
	p.until("document.querySelector('.turn.result') !== null")
	h.claude("S1").run("stage", "analyzing", "the next wish")
	p.until("document.querySelector('#board .empty')?.textContent === 'Nothing completed yet.'")
	assert.Equal(t, "one", p.text("#inspect h2"))
	assert.Empty(t, p.text("#done-count"))
	assert.Equal(t, "to-done", p.str(openView))
	h.claude("S2").run("need", "Push it?")
	p.until(waitsNow)
	assert.Empty(t, p.titles())
	p.press("Tab")
	p.until(openTitle + " === 'two'")
	assert.Equal(t, []string{"one", "three", "two"}, p.titles())
	assert.Equal(t, "to-tasks", p.str(openView))
}

func TestCompleted_StandByTimeAndByProjectOnceTheUserSortsThemSo(t *testing.T) {
	h := newHub(t)
	for n, one := range []struct {
		title, project string
		minutes        float64
	}{{"one", "app", 30}, {"two", "web", 10}, {"three", "app", 20}, {"four", "web", 40}} {
		session := fmt.Sprintf("S%d", n+1)
		id := h.guest(session, one.title, one.project)
		h.claude(session).run("finish", "done")
		h.sql("UPDATE tasks SET reported = ? WHERE id = ?", store.Now()-60*one.minutes, id)
	}
	h.sql("UPDATE tasks SET archived = ? WHERE title = 'two'", store.Now())
	p := h.open()
	assert.Equal(t, []string{"one", "three", "four"}, p.titles())
	assert.True(t, p.sees("#sort"))
	p.click("#to-done")
	assert.Equal(t, []string{"four", "one", "three", "two"}, p.titles())
	assert.Zero(t, p.count(".project"))
	assert.Equal(t, []string{"web", "app", "app", "web"}, p.texts(".task .title b"))
	p.click("#sort")
	assert.Equal(t, []string{"one", "three", "four", "two"}, p.titles())
	assert.Equal(t, "true", p.attr("#sort", "aria-pressed"))
	assert.Equal(t, "app,web", p.str(heads))
	assert.Zero(t, p.count(".task .title b"))
	assert.Equal(t, "box", p.str(focused))
	p.press("Control+s")
	assert.Equal(t, []string{"four", "one", "three", "two"}, p.titles())
	assert.Equal(t, "false", p.attr("#sort", "aria-pressed"))
}

// inWorkspaces are the tasks one and two in two projects of one name, those of the workspaces shop and bank, and three.
func (h *hub) inWorkspaces() (one, two, three int64) {
	h.t.Helper()
	one, two, three = h.work("S1", "one", "shop/general"), h.work("S2", "two", "bank/general"), h.work("S3", "three", "app")
	h.moves("S1", "shop")
	h.moves("S2", "bank")
	return one, two, three
}

// moves puts a session into a workspace.
func (h *hub) moves(session, workspace string) {
	h.app.ChangeWindow(h.window, func(w *agtermtest.Window) {
		w.Workspaces = append(w.Workspaces, agtermtest.Workspace{ID: "WS-" + session + workspace[:4], Name: workspace})
	})
	h.app.ChangeSession(session, func(s *agtermtest.Session) { s.Workspace = workspace })
}

func (h *hub) files(task int64) {
	h.t.Helper()
	h.sql("UPDATE tasks SET archived = ? WHERE id = ?", store.Now(), task)
}

const allNames, shortNames = "shop > general,bank > general,app", "general,general,app"

func namesAt(selector string) string {
	return "[...document.querySelectorAll('" + selector + "')].map((n) => n.textContent).join()"
}

func TestWorkspaces_TellProjectsOfOneNameApart(t *testing.T) {
	h := newHub(t)
	one, _, _ := h.inWorkspaces()
	p := h.open()
	assert.Equal(t, allNames, p.str(heads))
	assert.Equal(t, 3, get[int](p, "new Set([...document.querySelectorAll('.project h2')].map((n) => getComputedStyle(n).color)).size"))
	assert.Equal(t, allNames, p.str(namesAt(".event .line b")))
	p.fill("#query", "shop")
	p.until(heads + " === 'shop > general'")
	p.fill("#query", "")
	p.openTask("two")
	assert.Equal(t, "bank > general", p.text("#about .state b"))
	assert.Equal(t, "To · bank > general · two", p.str("document.getElementById('to').textContent"))
	h.claude("S1").run("finish", "done")
	h.files(one)
	p.click("#to-done")
	p.until(namesAt(".task .title b") + " === 'shop > general'")
	h.moves("S1", strings.Repeat("services of the shop ", 3))
	p.until("[...document.querySelectorAll('.task .title b span')].map((n) => n.scrollWidth > n.clientWidth).join() === 'true,false'")
}

func TestWorkspaces_AButtonHidesThemOnTheWholePage(t *testing.T) {
	h := newHub(t)
	one, _, _ := h.inWorkspaces()
	p := h.open()
	const log, colors = ".event .line b", "[...document.querySelectorAll('.project h2')].map((n) => getComputedStyle(n).color).join()"
	const struck = "document.querySelector('#full .strike').checkVisibility()"
	shown := func(names, pressed string) {
		t.Helper()
		assert.Equal(t, []string{names, names, pressed}, []string{p.str(heads), p.str(namesAt(log)), p.attr("#full", "aria-pressed")})
		assert.Equal(t, pressed == "false", p.is(struck))
	}
	shown(allNames, "true")
	was := p.str(colors)
	p.click("#full")
	shown(shortNames, "false")
	assert.Equal(t, []string{was, "box"}, []string{p.str(colors), p.str(focused)})
	p.press("Control+s")
	assert.Equal(t, shortNames, p.str(namesAt(".task .title b")))
	p.fill("#query", "shop")
	p.until("document.querySelectorAll('.task').length === 1")
	p.fill("#query", "")
	p.openTask("two")
	names := func() []string {
		return []string{p.text("#about .state b"), p.str("document.getElementById('to').textContent")}
	}
	assert.Equal(t, []string{"general", "To · general · two"}, names())
	p.press("Control+p")
	assert.Equal(t, []string{"bank > general", "To · bank > general · two"}, names())
	p.press("Control+p", "Escape")
	h.claude("S1").run("finish", "done")
	h.files(one)
	p.click("#to-done")
	p.until("document.querySelector('.came h2')?.firstChild.textContent === 'general'")
	assert.Equal(t, "general", p.str(namesAt(".task .title b")))
	// also while only the log names a project
	p.click("#to-tasks")
	h.sql("UPDATE tasks SET archived = ?", store.Now())
	p.until("document.querySelectorAll('.task').length === 0")
	assert.Equal(t, "general,general", p.str(namesAt(log)))
	p.press("Control+p")
	assert.Equal(t, "shop > general,shop > general", p.str(namesAt(log)))
}

func TestWorkspaces_StayHiddenAfterARestartAndOnThePhone(t *testing.T) {
	h := newHub(t)
	h.inWorkspaces()
	p := h.open()
	require.Equal(t, allNames, p.str(heads))
	p.click("#full")
	p.savesPlace(func(s *store.Place) { s.FullNames = false })
	h.restart()
	p.reload()
	p.until(heads + " === " + quoted(shortNames))
	assert.Equal(t, "false", p.attr("#full", "aria-pressed"))
	held := h.open(look{width: phone.width, height: phone.height, touch: true, again: true})
	held.until(heads + " === " + quoted(shortNames))
	assert.False(t, held.sees("#full"))
}

func TestWorkspaces_TheirButtonKeepsItsRoomWhereItIsNotUsed(t *testing.T) {
	h := newHub(t)
	h.atForge()
	h.found(item{number: 5, title: "a new one"})
	h.work("S1", "one", "app")
	p := h.open()
	const left = "document.getElementById('full').getBoundingClientRect().left"
	was := p.num(left)
	p.click("#to-github")
	p.until("document.querySelectorAll('#item-list .item').length > 0")
	p.press("Control+p")
	assert.False(t, p.sees("#full"))
	assert.InDelta(t, was, p.num(left), 0)
	assert.Equal(t, "true", p.attr("#full", "aria-pressed"))
	p.click("#to-chat")
	assert.False(t, p.sees("#full"))
}
