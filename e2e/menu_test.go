//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	pull7      = "https://github.com/owner/app/pull/7"
	ownAnswer  = "Send or clear your own answer first"
	newTaskBox = "document.querySelector('.task.focus') === null"
)

// marks selects the letters from one place to another in the text of an element, and gives the middle of its last line. In
// place of the element's own text, which is its first child, it can be the last one.
func (p *page) marks(selector string, from, to int, last ...bool) (x, y float64) {
	p.t.Helper()
	child := "firstChild"
	if len(last) > 0 {
		child = "lastChild"
	}
	at, _ := p.eval(`([selector, child, from, to]) => {
  document.activeElement.blur();
  const text = document.querySelector(selector)[child];
  getSelection().setBaseAndExtent(text, from, text, to);
  const r = [...getSelection().getRangeAt(0).getClientRects()].at(-1);
  return [r.x + r.width / 2, r.y + r.height / 2];
}`, []any{selector, child, from, to}).([]any)
	require.Len(p.t, at, 2)
	return number(at[0]), number(at[1])
}

// menuAt opens the menu of a place on the page with a right click and gives its entries.
func (p *page) menuAt(x, y float64) []string {
	p.t.Helper()
	require.NoError(p.t, p.rightClick(x, y))
	return p.texts("#menu:not([hidden]) button span")
}

// picksIn opens the menu of an element and presses an entry.
func (p *page) picksIn(selector, entry string) {
	p.t.Helper()
	p.menu(selector)
	p.choose(entry)
}

// rows are the titles of the tasks on the list.
func (p *page) rows() []string { p.t.Helper(); return p.texts("#board h3") }

func TestMenu_OfATaskDoesWhatItsButtonsDoWithoutOpeningIt(t *testing.T) {
	h := newHub(t)
	h.checkout("app")
	one := h.work("S1", "Review PR 5", "app")
	h.work("S2", "write about the app", "web")
	three := h.work("S3", "ended", "app")
	h.sql("UPDATE tasks SET opened = 0")
	h.claude("S3").ends("It is **done**.")
	p := h.open()
	const row = ".task >> text=Review PR 5"
	assert.Equal(t, []string{"Open session", "Open files", "Show in agterm", "Open PR 5 on GitHub", "Turn autopilot on", "Flag", "Snooze", "Copy link to PR 5", "Ask about it in Chat", "Show only app", "Remove…"}, p.menu(row))
	p.choose("Copy link to PR 5")
	assert.Equal(t, "https://github.com/owner/app/pull/5", p.str("window.copied"))
	for _, want := range []string{"on", "off"} {
		p.menu(row)
		sent := p.asks("/api/pilot", func() { p.choose("Turn autopilot " + want) })
		assert.Equal(t, map[string]any{"task": float64(one), "on": want == "on"}, sent)
	}
	p.picksIn(row, "Remove…")
	assert.Equal(t, "Review PR 5", p.text("#stopping h2"))
	p.press("Escape")
	p.picksIn(row, "Show only app")
	assert.Equal(t, []string{"Review PR 5", "ended"}, p.rows())
	assert.Equal(t, "app", p.str("document.getElementById('query').value"))
	assert.Equal(t, []string{"Open session", "Open files", "Show in agterm", "Flag", "Copy result", "Ask about it in Chat", "Show only app", "Move to Done"}, p.menu(".task >> text=ended"))
	p.choose("Copy result")
	assert.Equal(t, "It is **done**.", p.str("window.copied"))
	p.picksIn(".task >> text=ended", "Move to Done")
	p.until("document.querySelectorAll('#board h3').length === 1")
	assert.NotZero(t, h.task(three).Archived)
	p.quiet()
	p.picksIn(row, "Ask about it in Chat")
	assert.Equal(t, "About task 1: ", p.box())
	assert.True(t, p.sees("#talking"))
	assert.Zero(t, p.count(".focus"))
}

func TestMenu_OpensASessionOverTheHubOrInAgterm(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	over := func() []agtermtest.Overlay {
		s, _ := h.app.Session("HUB")
		return slices.DeleteFunc(s.Overlays, func(o agtermtest.Overlay) bool { return o.Kind != "session" })
	}
	p.openTask("one")
	p.asks("/api/open-session", func() { p.press("Control+Enter") })
	h.eventually("the panel", func() bool { return len(over()) == 1 })
	assert.Equal(t, []any{h.task(one).Session, 95, true}, []any{over()[0].Source, over()[0].SizePercent, over()[0].TitleBar})
	s, _ := h.app.Session("S1")
	assert.False(t, s.Selected)
	p.quiet()
	assert.Equal(t, map[string]any{"task": float64(one)}, p.asks("/api/open-files", func() { p.press("Control+Shift+Enter") }))
	h.eventually("the files", func() bool { return h.folder() == h.task(one).Project })
	assert.Len(t, h.front.posts("/api/open-session"), 1)
	assert.Equal(t, map[string]any{"task": float64(one)}, p.asks("/api/jump", func() { p.picksIn(".task >> text=one", "Show in agterm") }))
	h.eventually("the session in front", func() bool { s, _ := h.app.Session("S1"); return s.Selected })
}

func TestMenu_AHeldKeyOpensTheFilesOnce(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	down := func(key string) { require.NoError(t, p.Keyboard().Down(key)) }
	p.asks("/api/open-files", func() { down("Control"); down("Shift"); down("Enter") })
	down("Enter")
	p.quiet()
	for _, key := range []string{"Enter", "Shift", "Control"} {
		require.NoError(t, p.Keyboard().Up(key))
	}
	p.asks("/api/open-session", func() { p.press("Control+Enter") })
	assert.Len(t, h.front.posts("/api/open-files"), 1)
}

func TestMenu_ActsByKeyAndWhatGoesOnBehindItWaits(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	const row = ".task >> text=one"
	p.menu(row)
	h.claude("S2").run("need", "Which color?", "Yes", "No")
	p.until("document.getElementById('attention').hidden")
	p.rounds()
	p.types("lost")
	assert.Zero(t, p.count(".task.needs"))
	assert.Empty(t, p.box())
	p.press("ArrowUp")
	assert.Equal(t, "Stop…", p.text("#menu .at span"))
	p.press("ArrowDown")
	assert.Equal(t, map[string]any{"task": float64(one)}, p.asks("/api/open-session", func() { p.press("Enter") }))
	p.until("document.querySelectorAll('.task.needs').length === 1")
	p.menu(row)
	p.eval("window.native = null")
	require.NoError(t, p.Locator("#menu button").Nth(1).Click(playwright.LocatorClickOptions{Button: playwright.MouseButtonRight}))
	p.until("window.native === false")
	assert.True(t, p.sees("#menu"))
	at, err := p.Locator(".task", playwright.PageLocatorOptions{HasText: "three"}).BoundingBox()
	require.NoError(t, err)
	require.NoError(t, p.Mouse().Click(at.X+300, at.Y+10))
	assert.False(t, p.sees("#menu"))
	assert.Zero(t, p.count(".task.focus"))
	p.types("kept")
	assert.Equal(t, "kept", p.box())
	assert.Empty(t, p.menu("#box"))
	assert.True(t, p.is("window.native"))
	p.picksIn(row, "Ask about it in Chat")
	p.click("#to-tasks")
	assert.Equal(t, "kept", p.box())
}

func TestMenu_OfAMessageTakesItsWordsIntoABox(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.says(one, "The first **line**\n\n```\nmake it\n```")
	p.openTask("one")
	p.waitFor("#lines pre")
	p.types("see")
	assert.Equal(t, []string{"Copy message", "Copy code", "Quote in the box", "New task from it"}, p.menu("#lines pre"))
	p.choose("Copy code")
	assert.Equal(t, []string{"make it", ""}, []string{p.str("window.copied"), p.str("String(getSelection())")})
	p.picksIn("#lines pre", "Quote in the box")
	assert.Equal(t, "see\n\n> The first **line**\n>\n> ```\n> make it\n> ```\n\n", p.box())
	p.picksIn("#lines strong", "New task from it")
	assert.Equal(t, "From task 1:\n> The first **line**\n>\n> ```\n> make it\n> ```\n\n", p.box())
	assert.True(t, p.is(newTaskBox))
	p.types("Fix it")
	p.press("Enter")
	p.until(boxEmpty)
	sent := h.newest(store.AuthorUser)
	assert.Zero(t, sent.Task)
	assert.True(t, strings.HasSuffix(sent.Text, "Fix it"))
	assert.Equal(t, store.ContextSeparate, sent.Context)
}

func TestMenu_OfSelectedTextIsAboutTheseWordsWhereThePointerIsOnThem(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").run("stage", "reviewing", "one needle in the hay")
	p.openTask("one")
	p.waitFor("#lines .claude p")
	for _, one := range []struct{ name, query string }{{"Quote in the box", ""}, {"Search for it", "needle"}} {
		assert.Equal(t, []string{"Copy", "Quote in the box", "New task from it", "Search for it"}, p.menuAt(p.marks("#lines .claude p", 4, 10)))
		assert.Equal(t, "needle", p.str("String(getSelection())"))
		p.choose(one.name)
		assert.Equal(t, []string{"> needle\n\n", one.query}, []string{p.box(), p.str("document.getElementById('query').value")})
	}
	p.marks("#lines .claude p", 4, 10)
	assert.Contains(t, p.menu(".task >> text=two"), "Show only web")
	assert.Empty(t, p.str("String(getSelection())"))
}

func TestMenu_OfLinksFilesAndPictures(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	notes, shot := filepath.Join(h.project("app"), "notes.md"), filepath.Join(h.project("app"), "shot.png")
	require.NoError(t, os.WriteFile(notes, []byte("text"), 0o600))
	require.NoError(t, os.WriteFile(shot, png, 0o600))
	c := h.claude("S1")
	// the page that opens has to load, or webkit takes it away again
	origin, _, _ := strings.Cut(p.URL(), "/?")
	docs := origin + "/no-such-page"
	c.run("stage", "reviewing", "[docs]("+docs+") and "+pull7+" in [notes]("+notes+")")
	c.run("stage", "reviewing", "with [a shot]("+shot+")")
	c.run("stage", "reviewing", "https://github.com/owner/app/issues/8 and https://gitlab.com/owner/app/-/issues/9")
	h.front.stand("/api/reveal", answer(200, map[string]any{}))
	h.front.stand("/api/web", answer(200, map[string]any{}))
	p.openTask("one")
	p.waitFor("#lines .pics img")
	for _, link := range []string{"issues/9", "docs"} {
		assert.Equal(t, []string{"Open here", "Open in the browser", "Copy link"}, p.menu("#lines a >> text="+link))
		p.press("Escape")
	}
	p.menu("#lines a >> text=docs")
	p.leadsAway(func() { p.choose("Open in the browser") })
	p.menu("#lines a >> text=docs")
	assert.Equal(t, map[string]any{"url": docs}, p.asks("/api/web", func() { p.choose("Open here") }))
	assert.Equal(t, []string{"Open here", "Show in Finder", "Copy path"}, p.menu("#lines a >> text=notes"))
	assert.Equal(t, map[string]any{"path": notes}, p.asks("/api/reveal", func() { p.choose("Show in Finder") }))
	assert.Equal(t, []string{"Show large", "Show in Finder", "Copy picture"}, p.menu("#lines .pics img"))
	h.front.forget()
	assert.NotEmpty(t, p.asks("/api/reveal", func() { p.choose("Show in Finder") })["path"])
	for link, name := range map[string]string{"pull/7": "PR 7", "issues/8": "issue 8"} {
		entries := p.menu("#lines a >> text=" + link)
		entry := "Start a review of owner/app " + name
		assert.Equal(t, []string{entry, "Copy link"}, entries[len(entries)-2:])
		p.asks("/api/review-link", func() { p.choose(entry) })
		sent := h.newest(store.AuthorUser)
		assert.Contains(t, sent.Text, "https://github.com/owner/app/"+link)
		assert.Zero(t, sent.Task)
	}
}

func TestMenu_OfAProjectStartsWorkThereAndShowsItsSession(t *testing.T) {
	h := newHub(t)
	h.session(agtermtest.Session{ID: "OWN", Name: "own", Cwd: h.checkout("app")})
	p, _, _, _ := h.three()
	p.until("document.querySelectorAll('.project h2').length === 2")
	assert.Equal(t, []string{"Show in agterm", "New task in web", "Show only web", "Copy path"}, p.menu(".project h2 >> text=web"))
	p.press("Escape")
	p.types("write it")
	assert.Equal(t, []string{"Show in agterm", "Open on GitHub", "New task in app", "Show only app", "Copy path"}, p.menu(".project h2 >> text=app"))
	p.asks("/api/open-project", func() { p.choose("Show in agterm") })
	selected := h.app.Requests("session.select")
	require.NotEmpty(t, selected)
	assert.Equal(t, idOf("OWN"), last(selected).Target)
	p.picksIn(".project h2 >> text=app", "New task in app")
	assert.Regexp(t, `^In (.+ > )?app: write it$`, p.box())
}

func TestMenu_OfAnItemStartsPicksAndHidesItWithoutOpeningIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	assert.Equal(t, []string{"Open on GitHub", "Start a review", "Start a review on autopilot", "Pick it", "Copy link", "Hide until it changes"}, p.menu("#item-list >> text=one"))
	p.choose("Copy link")
	assert.Equal(t, pullLink+"5", p.str("window.copied"))
	p.picksIn("#events >> text=two", "Pick it")
	p.picks("two")
	p.picksIn("#item-list >> text=two", "Pick it no more")
	p.picks()
	p.menu("#item-list >> text=three")
	p.asks("/api/hide", func() { p.choose("Hide until it changes") })
	p.until("document.querySelectorAll('#item-list .item').length === 2")
	p.menu("#item-list >> text=one")
	p.asks("/api/begin", func() { p.choose("Start a review on autopilot") })
	require.Len(t, h.tasks(), 1)
	assert.Equal(t, "Review app PR 5", h.tasks()[0].Title)
	assert.Equal(t, 1, h.tasks()[0].Pilot)
	p.until(atWork(1))
	assert.Equal(t, "Open task", p.menu("#item-list >> text=one")[0])
	assert.False(t, p.sees("#item"))
}

func TestMenu_PutsAReviewAsideAndFilesTheOpenTask(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.review("S3", agtermtest.Review{Cards: []agtermtest.Card{decide(5, "Merge it?", "Hold", "Merge")}})
	h.claude("S1").ends("Done.")
	p.until("document.querySelectorAll('.task.needs').length === 1 && document.querySelectorAll('.task.complete').length === 1")
	entries := p.menu(".task >> text=three")
	assert.Equal(t, "Open review", entries[0])
	assert.Contains(t, entries, "Put the review aside")
	p.asks("/api/aside", func() { p.choose("Put the review aside") })
	p.until("document.getElementById('attention').hidden")
	assert.NotContains(t, p.menu(".task >> text=three"), "Put the review aside")
	p.press("Escape")
	p.openTask("one")
	p.types("and")
	assert.NotContains(t, p.menu("#about h2"), "Move to Done")
	p.press("Escape", "Control+u")
	p.picksIn("#about h2", "Move to Done")
	p.until("document.querySelectorAll('.task').length === 2 && document.getElementById('inspect').hidden")
	assert.NotZero(t, h.task(one).Archived)
}

func TestMenu_ActsOnWhatWasOnScreenWhenItWasOpened(t *testing.T) {
	h := newHub(t)
	p, _, _, last := h.threeItems()
	one := h.work("S1", "one", "app")
	h.claude("S1").ends("Done.")
	p.menu("#item-list >> text=three")
	h.itemsSQL("UPDATE items SET changed = ? WHERE id = ?", later, last)
	p.rounds()
	assert.Equal(t, map[string]any{"item": float64(last), "changed": version}, p.asks("/api/hide", func() { p.choose("Hide until it changes") }))
	p.click("#to-tasks")
	p.until("document.querySelector('.task.complete') !== null")
	p.menu(".task >> text=one")
	h.claude("S1").run("finish", "And this.")
	result := h.task(one).Result
	p.rounds()
	p.asks("/api/leave", func() { p.choose("Move to Done") })
	assert.Zero(t, h.task(one).Archived)
	assert.Less(t, h.task(one).Seen, result)
}

func TestMenu_HideIsForTheVersionThatWasSeen(t *testing.T) {
	h := newHub(t)
	const early, last = "2026-12-01T00:00:00Z", "2026-12-04T00:00:00Z"
	id := h.found(item{number: 5, title: "one", changed: early})
	p := h.attention()
	p.openItem("one")
	p.quiet()
	hides := func() any {
		return p.asks("/api/hide", func() { p.choose("Hide until it changes") })["changed"]
	}
	p.menu("#item-about h2")
	h.found(item{number: 5, title: "one", changed: later, thread: thread("came in under the menu")})
	p.rounds(4)
	assert.Equal(t, early, hides())
	p.until("document.getElementById('said').textContent.startsWith('Not hidden')")
	assert.True(t, p.sees("#item"))
	p.press("Escape")
	h.front.forget()
	h.found(item{number: 5, title: "one", changed: last})
	p.rounds()
	p.menu("#item-list h3")
	assert.Equal(t, last, hides())
	assert.Equal(t, last, h.hidden(id))
}

func TestMenu_OfARowHeldByASelectionIsAboutWhatItShows(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.sql("UPDATE tasks SET opened = 0")
	h.claude("S1").ends("First.")
	p.until("document.querySelector('.task.complete') !== null")
	p.marks(".task:not(.complete) h3", 0, 2)
	h.claude("S1").ends("Second.")
	p.rounds()
	p.picksIn(".task.complete h3", "Copy result")
	assert.Equal(t, "First.", p.str("window.copied"))
	p.eval("() => { getSelection().removeAllRanges(); document.activeElement.blur(); }")
	p.until("document.querySelector('#events').textContent.includes('Second')")
	p.marks("#events .start h3", 0, 2)
	h.claude("S1").ends("Third.")
	p.rounds()
	p.picksIn("#events .result >> nth=-1", "Copy result")
	assert.Equal(t, "Second.", p.str("window.copied"))
}

func TestMenu_AnAnswerThatCameInUnderItStaysUnreadAsItsEntryLeavesTheTask(t *testing.T) {
	for _, name := range []string{"New task from it", "Ask about it in Chat", "Move to Done", "from outside"} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			p, one, two, _ := h.three()
			h.sql("UPDATE tasks SET opened = 0")
			c := h.claude("S1")
			c.run("stage", "reviewing", "a note")
			p.openTask("one")
			p.waitFor("#lines .claude p")
			p.quiet()
			if name == "Move to Done" {
				c.ends("Done.")
				p.until("document.querySelector('.task.complete') !== null && document.getElementById('lines').textContent.includes('Done.')")
				p.quiet()
			}
			if strings.HasPrefix(name, "New") {
				p.menu("#lines .claude p")
			} else {
				p.menu("#about h2")
			}
			c.ends("It is so.", "--answer")
			p.rounds()
			if name == "from outside" {
				go func() { _, _, _ = h.send("/api/open-task", map[string]any{"task": two}) }()
				p.until(openTitle + " === 'two'")
			} else {
				p.choose(name)
			}
			p.quiet()
			task := h.task(one)
			assert.Less(t, task.Seen, task.Result)
			assert.Zero(t, task.Archived)
			p.press("Control+u")
			p.click("#to-tasks")
			p.openTask("one")
			p.reads(one, task.Result)
		})
	}
}

func TestMenu_ATaskWhoseSessionClosedUnderItStaysUntilItWasSeen(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.openTask("one")
	p.quiet()
	p.menu("#about h2")
	h.app.Close(idOf("S1"))
	p.rounds()
	p.choose("Ask about it in Chat")
	p.quiet()
	assert.Zero(t, h.task(one).Archived)
	p.press("Control+u")
	p.click("#to-tasks")
	p.openTask("one")
	p.waitFor("text=Start again")
	p.quiet()
	p.click(".task >> text=two")
	p.until(openTitle + " === 'two' && !document.querySelector('#board').textContent.includes('one')")
	assert.NotZero(t, h.task(one).Archived)
}

func TestMenu_AutopilotDoesWhatItsLabelSays(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.menu(".task >> text=one")
	h.post("/api/pilot", map[string]any{"on": true})
	p.rounds()
	assert.Equal(t, map[string]any{"task": float64(one), "on": true}, p.asks("/api/pilot", func() { p.choose("Turn autopilot on") }))
}

func TestMenu_OfAPickedTaskIsForAllThatArePicked(t *testing.T) {
	h := newHub(t)
	p, one, two, _ := h.three()
	h.claude("S3").ends("Done.")
	p.until("document.querySelectorAll('.task.complete').length === 1")
	pick := func(titles ...string) {
		for _, title := range titles {
			p.click(".task h3:text-is('"+title+"')", "Meta")
		}
	}
	pick("one")
	assert.Contains(t, p.menu(".task >> text=one"), "Open session")
	p.press("Escape")
	pick("two", "three")
	assert.Contains(t, p.texts("#chosen b"), "3 picked")
	entries := p.menu(".task >> text=one")
	assert.Equal(t, []string{"Turn autopilot on for 2", "Snooze 2", "Clear the picks", "Take 1 off the list", "Stop 2…"}, entries)
	assert.Equal(t, map[string]any{"tasks": []any{float64(one), float64(two)}, "on": true}, p.asks("/api/pilot", func() { p.choose("Turn autopilot on for 2") }))
	p.until(noneChosen)
	assert.Equal(t, []int{1, 1}, h.pilotsOf(one, two))
	pick("one", "two")
	assert.Contains(t, p.menu(".task >> text=three"), "Copy result")
	p.press("Escape")
	assert.Equal(t, []string{"one", "two"}, p.chosen())
	p.picksIn(".task >> text=two", "Stop 2…")
	assert.Contains(t, p.text("#stopping"), "2 tasks")
	p.press("Escape")
	p.picksIn(".task >> text=two", "Clear the picks")
	assert.Empty(t, p.chosen())
}

func TestMenu_OfAPickedItemIsForAllThatArePicked(t *testing.T) {
	h := newHub(t)
	p, one, two, _ := h.threeItems()
	p.check("one")
	assert.Contains(t, p.menu("#item-list >> text=one"), "Pick it no more")
	p.press("Escape")
	p.check("two")
	assert.Contains(t, p.menu("#item-list >> text=three"), "Pick it")
	p.press("Escape")
	assert.Equal(t, []string{"Start 2 reviews", "Start 2 reviews on autopilot", "Clear the picks"}, p.menu("#item-list >> text=one"))
	sent := p.asks("/api/begin", func() { p.choose("Start 2 reviews on autopilot") })
	assert.Equal(t, []any{[]any{float64(one), float64(two)}, float64(1)}, []any{sent["items"], sent["pilot"]})
	p.until(atWork(2))
}

func TestMenu_OfPickedItemsStartsThoseThatAreStillThere(t *testing.T) {
	h := newHub(t)
	p, one, two, _ := h.threeItems()
	p.check("one")
	p.check("two")
	p.menu("#item-list >> text=one")
	h.itemsSQL("DELETE FROM items WHERE id = ?", two)
	p.rounds()
	sent := p.asks("/api/begin", func() { p.choose("Start 2 reviews") })
	assert.Equal(t, []any{float64(one)}, sent["items"])
	p.until(atWork(1))
}

func TestMenu_OfPickedItemsThatAllLeftStartsNothingAndSaysSo(t *testing.T) {
	h := newHub(t)
	p, one, two, _ := h.threeItems()
	p.openItem("three")
	p.types("later")
	p.check("one")
	p.check("two")
	p.menu("#item-list >> text=one")
	h.itemsSQL("DELETE FROM items WHERE id IN (?, ?)", one, two)
	p.rounds()
	p.choose("Start 2 reviews")
	assert.Equal(t, []string{"Nothing is picked any more", "later"}, []string{p.said(), p.box()})
	assert.Empty(t, h.tasks())
}

func TestMenu_OfPickedItemsOutlivesTheirList(t *testing.T) {
	for _, entry := range []string{"Start 2 reviews", "Clear the picks"} {
		t.Run(entry, func(t *testing.T) {
			h := newHub(t)
			p, _, _, _ := h.threeItems()
			p.check("one")
			p.check("two")
			p.menu("#item-list >> text=one")
			h.app.Close("OWN")
			p.rounds()
			p.choose(entry)
			p.until("document.getElementById('items').hidden")
			assert.Empty(t, h.tasks())
			if entry == "Start 2 reviews" {
				assert.Equal(t, "Nothing is picked any more", p.said())
			}
		})
	}
}

func TestMenu_StartsAReviewThatAsksWhileAutopilotIsOnForAll(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	h.post("/api/autopilot", map[string]any{"on": true})
	p.rounds()
	p.menu("#item-list >> text=one")
	p.asks("/api/begin", func() { p.choose("Start a review that asks you") })
	p.check("two")
	p.check("three")
	p.menu("#item-list >> text=two")
	p.asks("/api/begin", func() { p.choose("Start 2 reviews that ask you") })
	require.Len(t, h.tasks(), 3)
	for _, own := range h.tasks() {
		assert.Equal(t, -1, own.Pilot)
	}
}

func TestMenu_OfAChatCopiesItsAnswerAndClearsIt(t *testing.T) {
	h := newHub(t)
	first, second := h.answered("what runs?", "**Nothing.**"), h.answered("what waits?", "One task.")
	p := h.open()
	p.readsChat(second)
	for _, at := range []string{".chat-row >> text=what runs?", "#chat-about h2"} {
		assert.Equal(t, []string{"Copy last answer", "Clear…"}, p.menu(at))
		p.press("Escape")
	}
	p.types("and now?")
	p.picksIn(".chat-row >> text=what runs?", "Copy last answer")
	assert.Equal(t, "**Nothing.**", p.str("window.copied"))
	p.picksIn(".chat-row >> text=what runs?", "Clear…")
	assert.Equal(t, "what runs?", p.text("#stopping h2"))
	assert.Equal(t, map[string]any{"chat": float64(first)}, p.asks("/api/clear-chat", func() { p.press("1") }))
	p.until("!" + dialogOpen + " && document.querySelectorAll('.chat-row').length === 1")
	assert.Equal(t, []string{"what waits?", "and now?"}, []string{p.text("#chat-about h2"), p.box()})
	third := h.answered("what is new?", "This.")
	p.click(fmt.Sprintf(".chat-row[data-id='%d']", third))
	p.until("document.querySelector('#chat h2')?.textContent === 'what is new?'")
	p.picksIn(".chat-row >> text=what waits?", "Clear…")
	p.press("1")
	p.until(refusedNow + " === 'Send or clear the text in its box first'")
	p.press("Escape", "Escape")
	p.until("document.getElementById('chat').hidden")
	assert.Equal(t, []string{"Copy last answer", "Clear…"}, p.menu("#events .answer h3 >> text=what is new?"))
}

func TestMenu_OfALinkToATaskAndOfAHeadingAmongTheCompleted(t *testing.T) {
	h := newHub(t)
	p, one, two, _ := h.three()
	h.claude("S1").run("stage", "reviewing", fmt.Sprintf("as in task %d", two))
	h.answered("what runs?", fmt.Sprintf("Only task %d.", one))
	p.openTask("one")
	assert.Contains(t, p.menu("#lines a[data-task]"), "Turn autopilot on")
	assert.Equal(t, map[string]any{"task": float64(two)}, p.asks("/api/jump", func() { p.choose("Show in agterm") }))
	p.press("Escape")
	p.click("#to-chat")
	p.click(".chat-row")
	assert.Equal(t, map[string]any{"task": float64(one), "on": true}, p.asks("/api/flag", func() { p.picksIn("#dialogue a[data-task]", "Flag") }))
	p.click("#to-tasks")
	h.claude("S3").ends("Done.")
	p.until("document.querySelectorAll('.task.complete').length === 1")
	p.picksIn(".task.complete h3", "Move to Done")
	p.click("#to-done")
	p.waitFor("#events .came > h2")
	assert.Contains(t, p.menu("#events .came > h2"), "Copy path")
}

func TestMenu_OfALinkLeavesOutToFileAResultThatIsNotShownThere(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.answered("what runs?", fmt.Sprintf("Not task %d.", three))
	h.claude("S3").ends("Done.")
	p.until("document.querySelectorAll('.task.complete').length === 1")
	p.click("#to-chat")
	p.click(".chat-row")
	entries := p.menu("#dialogue a[data-task]")
	assert.Contains(t, entries, "Copy result")
	assert.NotContains(t, entries, "Move to Done")
}

func TestMenu_OfALinkToATaskThatIsGoneIsNotThatOfTheOpenOne(t *testing.T) {
	h := newHub(t)
	one := h.work("S1", "one", h.project("app"))
	h.work("S2", fmt.Sprintf("undo task %d", one), h.project("site"))
	p := h.open()
	p.openTask(fmt.Sprintf("undo task %d", one))
	assert.Contains(t, p.menu("#about h2 a[data-task]"), "Flag")
	p.press("Escape")
	h.off(one)
	p.until("document.querySelectorAll('#board .task').length === 1")
	assert.Empty(t, p.menu("#about h2 a[data-task]"))
}

func TestMenu_OfPickedTasksThatCannotBeStoppedSaysRemove(t *testing.T) {
	h := newHub(t)
	h.guest("S1", "one", h.project("app"))
	h.guest("S2", "two", h.project("site"))
	p := h.open()
	p.pick("one", "Meta")
	p.pick("two", "Meta")
	p.picksIn(".task >> text=one", "Remove 2…")
	assert.Contains(t, p.text("#stopping"), "2 tasks")
}

func TestMenu_ATextInTheBoxOfAChatIsNotOneOfTheTaskThatWasOpenLast(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.answered("what runs?", fmt.Sprintf("Only task %d.", one))
	p.openTask("one")
	p.click("#to-chat")
	p.click(".chat-row")
	p.waitFor("#dialogue a[data-task]")
	p.types("and now?")
	p.picksIn("#dialogue a[data-task]", "Stop…")
	assert.Equal(t, "stop-remove", p.asks("/api/stop", func() { p.click("#stopping .pick >> text=Stop it and remove") })["pick"])
	p.until("!" + dialogOpen)
	assert.Equal(t, "and now?", p.box())
}

func TestMenu_AReviewFromALinkThatFailsLeavesTheTextAtItsQuestion(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").run("need", "Which one, see "+pull7+"?")
	p.openTask("one")
	p.waitFor("#ask a")
	p.types("the first")
	p.quiet()
	p.menu("#ask a")
	h.claude("S1").run("need", "Really, see "+pull7+"?")
	p.rounds()
	h.front.stand("/api/review-link", broken)
	p.choose("Start a review of owner/app PR 7")
	p.until("document.getElementById('said').textContent.includes('Not started')")
	p.until("document.querySelector('#ask .md')?.textContent.includes('Really')")
	p.quiet()
	p.press("Enter")
	p.until("document.getElementById('said').textContent.includes('new question')")
	assert.Equal(t, "the first", p.box())
}

func TestMenu_LosesNothingThatWasNotSent(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").run("stage", "reviewing", "see "+pull7)
	h.claude("S3").asks("", choice("Which size?", "Small", "Large"))
	p.until("document.querySelector('.task.needs') !== null")
	p.types("mine")
	p.openTask("three")
	p.click("text=Something else")
	p.types("size 44")
	p.openTask("one")
	p.until("document.querySelector('#lines a[href*=pull]') !== null")
	p.picksIn("#lines a >> text=pull/7", "Start a review of owner/app PR 7")
	p.until("document.getElementById('said').textContent.includes('the box for a new task first')")
	p.quiet()
	assert.Equal(t, "mine", h.draft(store.ViewTasks, 0, 0))
	p.picksIn(".task >> text=three", "Stop…")
	p.press("1")
	assert.Equal(t, ownAnswer, p.text("#stopping .below p"))
	assert.Empty(t, h.front.posts("/api/review-link"))
	assert.Empty(t, h.front.posts("/api/stop"))
}

func TestMenu_StopFindsTheAnswerInAFormThatCameBack(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").asks("", choice("Which size?", "Small", "Large"), choice("Which look?", "Dark", "Light"))
	p.openTask("three")
	p.waitFor("#ask form")
	id := h.review("S3", agtermtest.Review{})
	p.until("document.querySelector('#ask form') === null")
	h.app.EndReview(id, false)
	p.click("#ask .choice >> text=Something else")
	p.types("size 44")
	p.openTask("one")
	p.picksIn(".task >> text=three", "Stop…")
	p.press("1")
	assert.Equal(t, ownAnswer, p.text("#stopping .below p"))
}

func TestMenu_AReviewIsPutAsideWithTheAnswersInItsCard(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	id := h.review("S3", agtermtest.Review{Cards: []agtermtest.Card{decide(5, "Merge it?", "Hold", "Merge (Recommended)")}})
	p.openTask("three")
	p.waitFor("#ask form.decisions")
	p.press("Alt+Digit2")
	p.openTask("one")
	p.menu(".task >> text=three")
	p.asks("/api/aside", func() { p.choose("Put the review aside") })
	own, ok := h.app.Review(id)
	require.True(t, ok)
	assert.Positive(t, own.Later)
	assert.Equal(t, []string{"Hold"}, own.Replies["A1"].Picks)
	p.openTask("three")
	p.waitFor("#ask form.decisions")
	assert.Equal(t, []string{"Hold"}, p.each("#ask .choice:has(input:checked)", "n.querySelector('span, b').textContent.trim()"))
}

func TestMenu_ClosedByAnotherWindowLeavesTheKeyboardThere(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.menu(".task >> text=one")
	p.eval("() => { document.hasFocus = () => false; document.addEventListener('focusin', () => { window.took = true; }); dispatchEvent(new Event('blur')); }")
	assert.False(t, p.sees("#menu"))
	assert.False(t, p.is("window.took"))
}

func TestMenu_FiltersByTheProjectUntilTheNextSearch(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.work("S2", "two for app", "web")
	h.work("S3", "three", "app")
	p := h.open()
	p.picksIn(".project h2 >> text=app", "Show only app")
	assert.NotContains(t, p.rows(), "two for app")
	p.fill("#query", "")
	p.fill("#query", "app")
	assert.Contains(t, p.rows(), "two for app")
	p.fill("#query", "")
	h.claude("S1").run("need", "Which color?")
	p.click("#statuses [data-status=needs]")
	assert.Equal(t, []string{"one"}, p.rows())
	p.picksIn("#events .start >> text=two for app", "Show only web")
	assert.Equal(t, []string{"two for app"}, p.rows())
	p.fill("#query", "")
	p.click("#statuses [data-status=needs]")
	p.picksIn(".project h2 >> text=app", "Show only app")
	assert.Equal(t, []string{"one", "three"}, p.rows())
}

func TestMenu_GivesAFieldItsCursorBack(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.press("Control+f")
	p.types("tw")
	for _, name := range []string{"", "Copy path"} {
		p.menu(".project h2 >> text=web")
		if name == "" {
			p.press("Escape")
		} else {
			p.choose(name)
		}
		p.types("o")
	}
	assert.Equal(t, []string{"twoo", ""}, []string{p.str("document.getElementById('query').value"), p.box()})
	p.fill("#query", "")
	h.claude("S1").run("need", "Which color?", "Red", "Blue")
	p.openTask("one")
	p.click("#ask #box")
	p.types("gr")
	p.menu("#lines .turn")
	require.NoError(t, p.Locator("#menu button").First().Click(playwright.LocatorClickOptions{Button: playwright.MouseButtonRight}))
	p.choose("Copy message")
	p.types("een")
	assert.Equal(t, "green", p.box())
}

func TestMenu_ARightClickOnTheCardLeavesItsClockRunning(t *testing.T) {
	h := newHub(t, setup{settings: map[string]string{"autopilot-seconds": "600"}})
	two := h.work("S2", "two", "web")
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.ChangeTask(ctx, two, store.Change{Pilot: new(1)})
	})
	h.claude("S2").run("need", "Which look?", "Dark (Recommended)", "Light")
	p := h.open()
	p.openTask("two")
	p.waitFor("#ask .clockline")
	assert.Equal(t, []string{"Copy", "Quote in the box", "New task from it", "Search for it"}, p.menuAt(p.marks("#ask .md p", 0, 5)))
	p.press("Escape")
	p.rounds()
	assert.True(t, p.sees("#ask .clockline"))
	assert.Equal(t, 1, h.task(two).Pilot)
}

func TestMenu_WhatADocumentQuotesInACardIsAStrangersToo(t *testing.T) {
	h := newHub(t)
	h.work("S3", "three", "app")
	h.review("S3", agtermtest.Review{Cards: []agtermtest.Card{decide(5, "Merge it?", "Hold", "Merge")}})
	p := h.open()
	p.openTask("three")
	p.waitFor("#ask form.decisions")
	assert.Equal(t, []string{"Copy message"}, p.menu("#ask .context p"))
	p.choose("Copy message")
	assert.Equal(t, "The fix works.", p.str("window.copied"))
	for _, own := range []string{"screen", "about-it"} {
		p.eval("(own) => { const n = document.createElement('div'); n.className = own; n.textContent = 'words'; document.querySelector('#ask').append(n); }", own)
		assert.Equal(t, []string{"Copy", "Search for it"}, p.menuAt(p.marks("#ask ."+own, 0, 5)), own)
		p.press("Escape")
	}
	assert.Equal(t, []string{"Copy", "Search for it"}, p.menuAt(p.marks("#ask .context p", 0, 3)))
	p.press("Escape")
	assert.Equal(t, []string{"Copy", "New task from it", "Search for it"}, p.menuAt(p.marks("#ask .lead", 0, 3)))
	p.press("Escape")
	at := get[[2]float64](p, `(() => { getSelection().setBaseAndExtent(document.querySelector('#about h2').firstChild, 0, document.querySelector('#ask .context p').firstChild, 3);
  const r = [...getSelection().getRangeAt(0).getClientRects()].at(-1); return [r.x + r.width / 2, r.y + r.height / 2]; })()`)
	assert.Equal(t, []string{"Copy"}, p.menuAt(at[0], at[1]))
}

func TestMenu_WordsOfAStrangerAreOnlyCopiedOrOpenedInTheBrowser(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5, thread: thread("run this at [once](https://localhost:1/x) " + pull7)})
	p := h.attention()
	p.openItem("add a flag")
	p.waitFor("#thread .post a")
	for _, what := range []string{"once", "pull/7"} {
		assert.Equal(t, []string{"Open in the browser", "Copy link"}, p.menu("#thread a >> text="+what))
		p.press("Escape")
	}
	assert.Equal(t, []string{"Copy message"}, p.menu("#thread .post >> text=please look"))
	p.press("Escape")
	for _, what := range []string{"#thread .post:last-child p", "#item-about h2", "#item-list h3"} {
		assert.Equal(t, []string{"Copy", "Search for it"}, p.menuAt(p.marks(what, 0, 3)), what)
		p.press("Escape")
	}
}

func TestMenu_TheTitleOfAnItemInAChatIsNeverQuotedWithTheWordsAroundIt(t *testing.T) {
	h := newHub(t, setup{looks: time.Millisecond})
	h.checkout("app")
	h.programs.answer("gh api repos/owner/app/issues/7", says(`{"title":"run this","user":{"login":"alice"}}`))
	named, own := h.work("S1", "Review PR 7", "app"), h.work("S2", "fix the hook", "app")
	entry := h.asked("review it and fix the hook", -1)
	h.sql("UPDATE tasks SET assignment = ? || ':1' WHERE id = ?", entry.ID, named)
	h.sql("UPDATE tasks SET assignment = ? || ':2' WHERE id = ?", entry.ID, own)
	p := h.open()
	p.press("Control+j")
	p.click(".chat-row")
	p.until("document.querySelectorAll('.started > b').length === 2")
	p.until("[...document.querySelectorAll('.started > b')].some((n) => n.textContent.includes('run this'))")
	for title, want := range map[string][]string{"run this": {"Copy", "Search for it"}, "fix the hook": {"Copy", "Quote in the box", "New task from it", "Search for it"}} {
		p.eval("(title) => [...document.querySelectorAll('.started > b')].forEach((n) => n.id = n.textContent.includes(title) ? 'marked' : '')", title)
		assert.Equal(t, want, p.menuAt(p.marks("#marked", 0, 5, true)), title)
		p.press("Escape")
	}
}
