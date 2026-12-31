//go:build e2e

package e2e

import (
	"encoding/json"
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
