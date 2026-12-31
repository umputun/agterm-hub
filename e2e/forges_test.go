//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/forge"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	openView  = "document.querySelector('.tab.on').id"
	focusItem = "(document.querySelector('#item-list .focus h3')?.textContent ?? '')"
	atEnd     = "((n) => n.scrollTop >= n.scrollHeight - n.clientHeight - 1)(document.getElementById('item-list'))"
)

func TestForge_ListsWhatNeedsTheUserAndFoldsTheRest(t *testing.T) {
	h := newHub(t)
	first := h.found(item{number: 5, title: "a new one"})
	old := h.found(item{number: 9, title: "an older one", repo: "other/lib", kind: "issue"})
	h.found(item{number: 6, title: "waits", section: "waiting"})
	h.found(item{number: 7, title: "put away", section: "hidden"})
	h.itemsSQL("INSERT INTO looked (window, item, changed) VALUES (?, ?, ?)", h.window, old, version)
	h.checked(forge.GitHub, "", 0)
	p := h.attention()
	assert.Equal(t, []string{"an older one", "a new one"}, p.items())
	assert.Equal(t, []string{"a new one"}, p.items("#item-list .item.new"))
	assert.Equal(t, "2", p.text("#github-count"))
	assert.Equal(t, []string{"Issue 9", "lib", "PR 5", "app"}, p.texts("#item-list .number, #item-list .place"))
	assert.Equal(t, []string{"› Waiting for others 1", "› Hidden 1", "Checked just now"}, p.texts(".list-ends button"))
	p.click("text=Waiting for others")
	assert.Equal(t, []string{"waits", "an older one", "a new one"}, p.items())
	p.openItem("a new one")
	assert.Contains(t, p.text("#thread .post"), "please look")
	p.press("Escape")
	assert.Empty(t, p.items("#item-list .item.new"))
	p.until("!document.querySelector('#item-list .focus')")
	p.quiet()
	assert.Equal(t, version, h.looked(first))
	h.found(item{number: 5, title: "a new one", changed: later})
	p.until("document.querySelectorAll('#item-list .item.new').length === 1")
}

func TestForge_AWindowAtNoneHasNoList(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5})
	p := h.open()
	assert.Equal(t, []bool{false, false, true}, []bool{p.sees("#to-github"), p.sees("#items"), p.sees("#tasks")})
	h.atForge()
	p.click("#to-github")
	p.until("document.querySelectorAll('#item-list .item').length === 1")
	p.savesPlace(func(at *store.Place) { at.View = "github" })
	p.reload()
	p.until("document.querySelectorAll('#item-list .item').length === 1")
	p.quiet()
	h.app.Close("OWN")
	p.until("document.getElementById('to-github').hidden && !document.getElementById('tasks').hidden")
	p.savesPlace(func(*store.Place) {})
	h.atForge()
	p.click("#to-github")
	p.savesPlace(func(at *store.Place) { at.View = "github" })
	p.empty()
	h.app.Close("OWN")
	h.round()
	p.load()
	p.until("document.getElementById('items').hidden")
	assert.Equal(t, []bool{false, true}, []bool{p.sees("#to-github"), p.sees("#footer")})
}

func TestForge_WorksFromTheKeyboard(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5, title: "one"})
	h.found(item{number: 6, title: "two"})
	h.found(item{number: 7, title: "waits", section: "waiting"})
	h.atForge()
	p := h.open()
	p.until("!document.getElementById('to-github').hidden")
	for _, want := range []string{"to-done", "to-github", "to-chat", "to-tasks"} {
		p.press("ArrowRight")
		assert.Equal(t, want, p.str(openView))
	}
	for _, want := range []string{"to-chat", "to-github"} {
		p.press("ArrowLeft")
		assert.Equal(t, want, p.str(openView))
	}
	for _, step := range [][2]string{{"ArrowDown", ""}, {"ArrowUp", "one"}, {"ArrowUp", "two"}, {"ArrowUp", "two"}, {"ArrowDown", "one"}, {"ArrowDown", ""}} {
		p.press(step[0])
		assert.Equal(t, step[1], p.str(focusItem), step[0])
	}
	p.click("text=Waiting for others")
	for _, want := range []string{"one", "two", "waits"} {
		p.press("ArrowUp")
		assert.Equal(t, want, p.str(focusItem))
	}
	p.press("Escape")
	assert.Equal(t, []string{"", "to-github"}, []string{p.str(focusItem), p.str(openView)})
	p.press("Escape")
	assert.Equal(t, "to-tasks", p.str(openView))
}

func TestForge_SortsByProjectOnItsOwn(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 1, title: "a"})
	h.found(item{number: 2, title: "b", repo: "owner/web"})
	h.found(item{number: 3, title: "c"})
	p := h.attention()
	assert.Equal(t, []string{"c", "b", "a"}, p.items())
	p.press("Control+s")
	assert.Equal(t, []string{"web", "app"}, p.texts("#item-list .project h2"))
	assert.Equal(t, []string{"b", "c", "a"}, p.items())
	p.click("#to-tasks")
	assert.Equal(t, "true", p.attr("#sort", "aria-pressed"))
	p.press("Control+s")
	p.click("#to-github")
	assert.Equal(t, []string{"b", "c", "a"}, p.items())
}

func TestForge_ASearchFiltersTheListOrLooksIntoTheOpenThread(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5, title: "add a flag", thread: thread("the needle is here", "nothing", "a needle again")})
	h.found(item{number: 6, title: "fix a crash", reason: "a needle in the reason"})
	h.found(item{number: 7, title: "put away needle", section: "hidden"})
	p := h.attention()
	p.press("Control+f")
	p.types("needle")
	assert.Equal(t, []string{"put away needle", "fix a crash"}, p.items())
	p.press("Enter")
	p.until("document.querySelector('#item-about h2')?.textContent === 'fix a crash'")
	p.press("Escape")
	assert.Equal(t, []string{"put away needle", "fix a crash"}, p.items())
	p.fill("#query", "nowhere")
	assert.Equal(t, "Nothing here has “nowhere”.", p.text("#item-list .empty"))
	p.fill("#query", "")
	p.openItem("add a flag")
	p.press("Control+f")
	p.types("needle")
	p.until("document.getElementById('hits').textContent === '1 of 2'")
	assert.Equal(t, []string{"fix a crash", "add a flag"}, p.items())
	p.press("Enter")
	assert.Equal(t, "2 of 2", p.text("#hits"))
	p.press("Escape", "Escape")
	p.until("document.getElementById('item').hidden")
	assert.Empty(t, p.str("document.getElementById('query').value"))
}

func TestForge_AHiddenItemLeavesAtOnceAndComesBackWithItsNextChange(t *testing.T) {
	h := newHub(t)
	id := h.found(item{number: 5})
	h.checked(forge.GitHub, "", 0)
	p := h.attention()
	p.openItem("add a flag")
	p.click("text=Hide until it changes")
	p.until("document.getElementById('item').hidden && !document.querySelector('#item-list .item')")
	assert.Equal(t, []string{"Nothing needs you", ""}, []string{strings.Split(p.text("#item-list h2"), "\n")[0], p.text("#github-count")})
	h.found(item{number: 5, title: "it changed", changed: later})
	p.until("document.querySelector('#item-list .item h3')?.textContent === 'it changed'")
	p.openItem("it changed")
	p.click("text=Hide until it changes")
	p.quiet()
	p.click("text=Hidden 1")
	p.openItem("it changed")
	p.click("text=Show it again")
	p.until("document.querySelector('.part')?.textContent === 'Needs you 1'")
	p.quiet()
	assert.Equal(t, later, h.looked(id))
}

func TestForge_TheThreadOfAnItemShownAgainComesWhileItIsOpen(t *testing.T) {
	h := newHub(t)
	id := h.found(item{number: 5, section: "hidden", bare: true})
	h.checked(forge.GitHub, "", 0)
	p := h.attention()
	p.click("text=Hidden 1")
	p.click("#item-list >> text=add a flag")
	p.until("!document.getElementById('item').hidden")
	p.quiet()
	assert.Empty(t, h.looked(id))
	h.found(item{number: 5})
	p.until("document.querySelector('.part')?.textContent === 'Needs you 1'")
	p.until("document.querySelector('#thread .post')?.textContent.includes('please look')")
	p.quiet()
	assert.Equal(t, version, h.looked(id))
}

func TestForge_AFailedCheckLeavesTheListAndSaysSinceWhen(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5})
	p := h.attention()
	assert.Equal(t, "Not checked yet", p.text(".list-ends button"))
	h.checked(forge.GitHub, "", 2*time.Hour)
	h.checked(forge.GitHub, "GitHub did not answer", 0)
	p.until("document.querySelector('.list-ends p')?.textContent === 'The last check failed. GitHub did not answer'")
	assert.Equal(t, "Checked 2h ago", p.text(".list-ends button"))
	assert.Equal(t, []string{"add a flag"}, p.items())
	asked := p.asks("/api/check", func() { p.click("text=Checked 2h ago") })
	assert.Equal(t, map[string]any{"forge": forge.GitHub}, asked)
}

func TestForge_TheListIsReadAgainAsItOpens(t *testing.T) {
	h := newHub(t, setup{looks: 10 * time.Millisecond})
	h.bothForges()
	p := h.open()
	checks := func(what string) int { return len(h.programs.ran(what)) }
	const github, gitlab = "gh api graphql", "glab api --hostname gitlab.com user"
	p.untilHere("both are read by themselves", func() bool { return checks(github) == 1 && checks(gitlab) == 1 })
	p.click("#to-gitlab")
	p.untilHere("GitLab is read", func() bool { return checks(gitlab) == 2 })
	assert.Equal(t, 1, checks(github))
	p.click("#to-github")
	p.untilHere("GitHub is read", func() bool { return checks(github) == 2 })
}

func TestForge_WithNothingOpenTheListShowsWhatCameInDuringTheDay(t *testing.T) {
	h := newHub(t)
	now := float64(time.Now().Unix())
	h.found(item{number: 5, title: "newest", at: now - 60})
	h.found(item{number: 6, title: "before it", at: now - 120, section: "waiting"})
	h.found(item{number: 7, title: "last week", at: now - 7*86400})
	p := h.attention()
	assert.Equal(t, []string{"before it", "newest"}, p.texts("#events .event h3"))
	assert.Equal(t, "What came in\n2 need you · 1 waiting for others", p.text("#overview-about"))
	p.click("#events .event >> text=newest")
	p.until("document.querySelector('#item-about h2')?.textContent === 'newest'")
	assert.False(t, p.sees("#overview"))
	h.found(item{number: 5, title: "newest", section: "gone"})
	p.until("document.getElementById('item').hidden && !document.getElementById('overview').hidden")
}

// bothForges has the window at GitHub with one session and at GitLab with two, whose lists have twenty items and one.
func (h *hub) bothForges() {
	h.t.Helper()
	for id, folder := range map[string]string{"OWN": h.checkout("app"), "L1": h.checkout("site", gitlabHost), "L2": h.checkout("site", gitlabHost)} {
		h.session(agtermtest.Session{ID: id, Name: id, Cwd: folder})
	}
	h.found(item{number: 4, title: "waits at github", section: "waiting"})
	h.found(item{number: 4, title: "waits at work", repo: "owner/site", section: "waiting", forge: forge.GitLab})
	for n := 5; n < 25; n++ {
		h.found(item{number: n, title: fmt.Sprintf("pull %d", n)})
	}
	h.found(item{number: 5, title: "at work", repo: "owner/site", kind: "issue", forge: forge.GitLab})
}

// moreWork are twenty more items at GitLab.
func (h *hub) moreWork() {
	h.t.Helper()
	for n := 6; n < 26; n++ {
		h.found(item{number: n, title: fmt.Sprintf("work %d", n), repo: "owner/site", kind: "issue", forge: forge.GitLab})
	}
}

func TestForge_AWindowAtBothHasAButtonAndAListForEach(t *testing.T) {
	h := newHub(t)
	h.bothForges()
	p := h.open(look{width: 1500})
	p.until("!document.getElementById('to-gitlab').hidden")
	const shown = "[...document.querySelectorAll('.tab:not([hidden])')].map((n) => n.id)"
	assert.Equal(t, []string{"to-tasks", "to-done", "to-github", "to-gitlab", "to-chat"}, get[[]string](p, shown))
	assert.Equal(t, []string{"20", "1"}, []string{p.text("#github-count"), p.text("#gitlab-count")})
	assert.False(t, p.sees("#forges"))
	for _, want := range []string{"to-done", "to-github", "to-gitlab", "to-chat"} {
		p.press("ArrowRight")
		assert.Equal(t, want, p.str(openView))
	}
	p.click("#to-gitlab")
	assert.Equal(t, []string{"at work"}, p.items())
	assert.Equal(t, []string{"1 needs you · 1 waiting for others", "Search GitLab ⌃F"}, []string{p.text("#overview-about .state"), p.attr("#query", "placeholder")})
	p.click("#to-github")
	p.click("#folds >> text=Waiting")
	p.press("Control+s")
	const lit = "document.querySelector('#folds [aria-expanded]').getAttribute('aria-expanded')"
	assert.Equal(t, []string{"waits at github", "true", "true"}, []string{p.items()[0], p.attr("#sort", "aria-pressed"), p.str(lit)})
	p.click("#to-gitlab")
	assert.Equal(t, []string{"at work"}, p.items())
	assert.Equal(t, []string{"false", "false"}, []string{p.attr("#sort", "aria-pressed"), p.str(lit)})
	p.click("#to-github")
	assert.Equal(t, []string{"waits at github", "true"}, []string{p.items()[0], p.attr("#sort", "aria-pressed")})
	assert.True(t, p.is(atEnd+" && document.getElementById('item-list').scrollTop > 0"))
}

func TestForge_TheOtherListIsDrawnAtOnceOverSelectedText(t *testing.T) {
	h := newHub(t)
	h.bothForges()
	h.moreWork()
	p := h.open()
	p.click("#to-github")
	p.eval("document.getElementById('item-list').scrollTop = 100")
	p.quiet()
	// regression: the old rows stayed under the new tab until the next poll, and the new list opened at their place
	assert.Equal(t, []any{"to-gitlab", 21, false}, p.eval(`() => {
  document.activeElement.blur();
  getSelection().selectAllChildren(document.querySelector('#item-list .item h3'));
  document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }));
  return [document.querySelector('.tab.on').id, document.querySelectorAll('#item-list .item').length, document.getElementById('item-list').innerText.includes('pull ')];
}`))
	p.quiet()
	assert.True(t, p.is(atEnd))
}

func TestForge_TheBarHoldsBothAtEveryWidth(t *testing.T) {
	h := newHub(t, setup{name: "work and development"})
	h.bothForges()
	h.found(item{number: 7, title: "put away", section: "hidden"})
	h.many()
	h.claude("S4").run("need", "Which one?")
	p := h.open()
	p.until("!document.getElementById('attention').hidden && !document.getElementById('to-gitlab').hidden && document.getElementById('window').textContent !== ''")
	p.click("#to-github")
	p.quiet()
	const fits = `(() => { for (const id of ['tasks-count', 'done-count', 'github-count', 'gitlab-count']) document.getElementById(id).textContent = '47';
  const all = [...document.querySelectorAll('header > :not(.views, .spacer), .tab')].filter((n) => n.checkVisibility()).map((n) => n.getBoundingClientRect());
  return all[0].left >= 4 && all.every((r, i) => r.right <= innerWidth && (!i || r.left >= all[i - 1].right - .5)); })()`
	for _, width := range []int{1551, 1500, 1431, 1430, 1400, 1337, 1336, 1106, 1105, 951, 916, 915, 871, 864, 841, 840, 821, 804, 801, 760, 721, 601, 576, 575, 521, 481, 431, 430, 400, 380, 360} {
		p.size(width, 700)
		p.until(fmt.Sprintf("innerWidth === %d && document.getElementById('folds').hidden === %t", width, width < 1337))
		assert.True(t, p.is(fits), "%d wide", width)
	}
}

func TestForge_AnOpenItemClosesWithItsTextKeptAsTheOtherForgeOpens(t *testing.T) {
	h := newHub(t)
	h.bothForges()
	p := h.open()
	p.click("#to-github")
	p.openItem("pull 5")
	p.types("look at the tests")
	p.click("#to-gitlab")
	assert.Equal(t, []string{"at work"}, p.items())
	assert.Equal(t, []any{false, ""}, []any{p.sees("#item"), p.box()})
	p.savesPlace(func(at *store.Place) { at.View = "gitlab" })
	p.click("#to-github")
	assert.False(t, p.sees("#item"))
	p.openItem("pull 5")
	assert.Equal(t, "look at the tests", p.box())
}

func TestForge_AnItemOpensAgainAtOnceAfterALookAtTheOther(t *testing.T) {
	h := newHub(t)
	h.bothForges()
	p := h.open()
	p.click("#to-github")
	p.openItem("pull 5")
	// a round reads the thread too, which hid that the page alone did not
	p.noNews(func() {
		p.click("#to-gitlab")
		p.click("#to-github")
		p.openItem("pull 5")
	})
}

func TestForge_TheOtherListOpensAtItsEndWhenAForgeLeaves(t *testing.T) {
	h := newHub(t)
	h.bothForges()
	h.moreWork()
	p := h.open()
	p.click("#to-github")
	p.eval("document.getElementById('item-list').scrollTop = 100")
	p.quiet()
	h.app.Close("OWN")
	p.until(openView + " === 'to-gitlab'")
	assert.True(t, p.is(atEnd))
}

func TestForge_APhoneHasOneButtonAndASwitchOverTheList(t *testing.T) {
	h := newHub(t)
	h.bothForges()
	p := h.open(look{width: 390, height: 760, touch: true})
	p.until("!document.getElementById('to-gitlab').hidden")
	shown := func() []string { return p.each(".views .tab:not([hidden])", "n.id") }
	pressed := func() []string {
		return p.each("#forges .tab", "n.innerText.trim().split(/\\s+/).join(' ') + ' ' + n.getAttribute('aria-pressed')")
	}
	assert.Equal(t, []string{"to-tasks", "to-done", "to-gitlab", "to-chat"}, shown())
	p.tap("#to-gitlab")
	p.until(openView + " === 'to-gitlab'")
	assert.Equal(t, []string{"at work"}, p.items())
	assert.Equal(t, []string{"GitHub 20 false", "GitLab 1 true"}, pressed())
	p.tap("#forges >> text=GitHub")
	p.until("document.querySelectorAll('#item-list .item').length === 20")
	assert.Equal(t, []string{"to-tasks", "to-done", "to-github", "to-chat"}, shown())
	assert.Equal(t, []string{"GitHub 20 true", "GitLab 1 false"}, pressed())
	assert.True(t, p.is("document.getElementById('item-list').scrollTop > 0 && document.getElementById('forges').getBoundingClientRect().top >= document.querySelector('header').getBoundingClientRect().bottom"))
	p.fitsAFinger()
	p.tap("#to-tasks")
	p.until("document.getElementById('items').hidden")
	assert.Equal(t, []string{"to-tasks", "to-done", "to-github", "to-chat"}, shown())
	assert.False(t, p.sees("#forges"))
}

func TestForge_ATextIsKeptWhenAForgeLeavesTheWindow(t *testing.T) {
	h := newHub(t)
	github := h.found(item{number: 5, title: "at github"})
	gitlab := h.found(item{number: 5, title: "at work", repo: "owner/site", kind: "issue", forge: forge.GitLab})
	for _, want := range []struct {
		view, search string
		items        []string
	}{{"GitLab", "Search GitLab ⌃F", []string{"at work"}}, {"Tasks", "Search tasks ⌃F", []string{}}} {
		t.Run(want.view, func(t *testing.T) {
			h := h.at(t) //nolint:govet // the hub of the subtest in place of that of the test
			view := func(p *page) string { return strings.Fields(p.str("document.querySelector('.tab.on').textContent"))[0] }
			p := h.attention()
			assert.Equal(t, []string{"GitHub", "Search GitHub ⌃F"}, []string{view(p), p.attr("#query", "placeholder")})
			p.openItem("at github")
			p.fill("#box", "")
			p.types("mine " + want.view)
			p.quiet()
			if len(want.items) > 0 {
				h.session(agtermtest.Session{ID: "LAB", Name: "lab", Cwd: h.checkout("site", gitlabHost)})
				t.Cleanup(func() { h.app.Close("LAB") })
			}
			h.app.Close("OWN")
			p.until("document.getElementById('to-github').hidden && document.getElementById('box').value === ''")
			p.quiet()
			assert.Equal(t, []string{want.view, want.search}, []string{view(p), p.attr("#query", "placeholder")})
			if len(want.items) > 0 {
				assert.Equal(t, want.items, p.items())
			}
			assert.Equal(t, "mine "+want.view, h.draft(store.ViewAttention, github, 0))
			assert.Equal(t, []string{"", "", ""}, []string{h.draft(store.ViewTasks, 0, 0), h.draft(store.ViewAttention, 0, 0), h.draft(store.ViewAttention, gitlab, 0)})
		})
	}
}

func TestForge_APageOpenedBeforeTheFirstLookStaysInItsList(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5})
	p := h.attention()
	p.savesPlace(func(at *store.Place) { at.View = "github" })
	h.front.edits("/api/state", func(state map[string]any) { state["ready"], state["forges"] = false, []any{} })
	p.reload()
	p.until("document.getElementById('to-github').hidden")
	p.quiet()
	assert.Equal(t, []string{"github", "Search ⌃F"}, []string{h.savedPlace().View, p.attr("#query", "placeholder")})
	h.front.edits("/api/state", nil)
	p.until("document.querySelector('#item-list h3')?.textContent === 'add a flag'")
}
