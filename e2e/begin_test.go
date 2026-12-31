//go:build e2e

package e2e

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/forge"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	pullLink   = "https://github.com/owner/app/pull/"
	nothingNow = "Nothing is picked any more. Enter now sends your text as new work"
	boxOfList  = "Your text is in the box of the list, which shows once this is closed"
	noPicks    = "document.getElementById('picks').hidden"
)

func atWork(count int) string {
	return fmt.Sprintf("document.querySelectorAll('#item-list .at-work').length === %d", count)
}

// itemOf is an item of the project app, whose number and title are these.
func (h *hub) itemOf(number int, title string, section ...string) int64 {
	h.t.Helper()
	i := item{number: number, title: title, cwd: h.checkout("app")}
	if len(section) > 0 {
		i.section = section[0]
	}
	return h.found(i)
}

// threeItems is the list with the PRs one, two and three, whose numbers are 5, 6 and 7. The newest stands last.
func (h *hub) threeItems() (p *page, one, two, three int64) {
	h.t.Helper()
	one, two, three = h.itemOf(5, "one"), h.itemOf(6, "two"), h.itemOf(7, "three")
	return h.attention(), one, two, three
}

func (p *page) check(title string, keys ...string) {
	p.t.Helper()
	p.click(fmt.Sprintf("#item-list .item:has(h3:text-is(%s)) .check", quoted(title)), keys...)
}

// picks fails unless exactly these items are picked, and the bar for them is there with them.
func (p *page) picks(want ...string) {
	p.t.Helper()
	assert.Equal(p.t, append([]string{}, want...), p.items("#item-list .item.picked"))
	assert.Equal(p.t, len(want) > 0, p.sees("#picks"), "the bar of what is picked")
}

func TestBegin_AReviewStartsATaskAndTheListStaysOpen(t *testing.T) {
	h := newHub(t)
	h.itemOf(5, "one")
	h.itemOf(6, "two")
	p := h.attention()
	assert.Equal(t, "2", p.text("#github-count"))
	p.openItem("one")
	p.press("Control+r")
	p.until("document.querySelector('#item-about .send')?.textContent === 'Open task'")
	assert.Equal(t, []string{"Review app PR 5"}, h.taskTitles())
	task := h.tasks()[0]
	assert.Contains(t, h.lines(task.ID)[0].Text, pullLink+"5")
	assert.Equal(t, []string{"1", "one,two"}, []string{p.text("#github-count"), p.str("[...document.querySelectorAll('#item-list .item h3')].map((n) => n.textContent).join()")})
	assert.Contains(t, p.text("#item-list .dim .at-work"), fmt.Sprintf("#%d", task.ID))
	assert.Equal(t, []string{"At work 1", "Needs you 1"}, p.texts("#item-list .part"))
	assert.False(t, p.sees("#box"))
	p.press("Control+r")
	p.quiet()
	assert.Len(t, h.tasks(), 1)

	h.eventually("a session in the project got the text", func() bool {
		now := h.task(task.ID)
		return now.Conversation != "" && len(h.claude(now.Session).got()) == 1
	})
	assert.Contains(t, h.claude(h.task(task.ID).Session).got()[0], pullLink+"5")
	session, _ := h.app.Session(h.task(task.ID).Session)
	assert.Equal(t, h.checkout("app"), session.Cwd)
}

func TestBegin_AReviewStartsATaskForEachPickedItem(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	p.picks()
	p.check("one")
	p.click("#item-list >> text=three", "Meta")
	p.picks("three", "one")
	assert.Equal(t, "2 picked", p.text("#picks b"))
	assert.False(t, p.sees("#item"))
	p.press("Control+r")
	p.until(atWork(2) + " && !document.querySelector('#item-list .picked')")
	assert.ElementsMatch(t, []string{"Review app PR 5", "Review app PR 7"}, h.taskTitles())
	p.picks()
	assert.True(t, p.sees("#items"))
	assert.Equal(t, 1, p.count("#item-list .check"))
}

func TestBegin_WordsStartATaskForEachPickedItem(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.threeItems()
	p.types("close it as stale")
	p.check("one")
	assert.Equal(t, []string{"close it as stale", "Start"}, []string{p.box(), p.text("#send-name")})
	p.check("two")
	assert.Equal(t, "Start 2 tasks", p.text("#send-name"))
	p.press("Control+r")
	assert.Equal(t, "Send or clear the text in the box first", p.said())
	assert.Empty(t, h.tasks())
	p.openItem("three")
	assert.Equal(t, "close it as stale", p.box())
	p.press("Enter")
	p.until(atWork(2))
	p.quiet()
	var words []string
	for _, one := range h.tasks() {
		words = append(words, h.lines(one.ID)[0].Text)
	}
	assert.ElementsMatch(t, []string{"close it as stale\n" + pullLink + "5", "close it as stale\n" + pullLink + "6"}, words)
	assert.Equal(t, []string{"", "three"}, []string{p.box(), p.text("#item-about h2")})
	p.picks()
	assert.Empty(t, h.drafts(store.ViewAttention))
	p.types("and this one")
	p.quiet()
	assert.Equal(t, map[int64]string{three: "and this one"}, h.drafts(store.ViewAttention))
}

func TestPicks_TheBoxAtAProjectPicksAllOfIt(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 1, title: "other", repo: "owner/web"})
	p, _, _, _ := h.threeItems()
	p.press("Control+s")
	const whole = ".project:has(h2:text-is('app')) h2 .check"
	p.check("two")
	assert.Equal(t, "mixed", p.attr(whole, "aria-checked"))
	p.click(whole)
	assert.ElementsMatch(t, []string{"one", "two", "three"}, p.items("#item-list .item.picked"))
	assert.Equal(t, "true", p.attr(whole, "aria-checked"))
	p.click(whole)
	p.picks()
	assert.Equal(t, "false", p.attr(whole, "aria-checked"))
}

func TestPicks_WorkFromTheKeyboard(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	p.press("ArrowUp", "Space", "ArrowUp", "ArrowUp", "Space")
	p.picks("three", "one")
	assert.Empty(t, p.box())
	p.press("Space")
	p.picks("one")
	p.press("Escape")
	p.picks("one")
	assert.False(t, p.sees("#item"))
	p.press("Escape")
	p.picks()
	assert.True(t, p.sees("#items"))
	p.press("Escape")
	assert.False(t, p.sees("#items"))
}

func TestPicks_AShiftClickPicksAllUpToThatRow(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	rows := p.items()
	p.check(rows[0])
	p.click("#item-list >> text="+rows[2], "Shift")
	p.picks(rows...)
	assert.Empty(t, p.str("String(getSelection())"))
	p.check(rows[1], "Shift")
	p.picks(rows[:2]...)
	assert.False(t, p.sees("#item"))
}

func TestPicks_AnItemWithATextInItsOwnBoxIsNotPicked(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.threeItems()
	p.openItem("one")
	p.types("look at the tests")
	p.check("one")
	p.picks()
	assert.Equal(t, []string{"look at the tests", "Not picked: PR 5. Send or clear the text in its box first"}, []string{p.box(), p.said()})
	p.check("two")
	p.picks("two")
	assert.Empty(t, p.box())
	p.check("two")
	assert.Equal(t, "look at the tests", p.box())
	p.quiet()
	assert.Equal(t, map[int64]string{one: "look at the tests"}, h.drafts(store.ViewAttention))
	p.press("Control+s")
	for _, want := range [][]string{{"three", "two"}, {}} {
		p.click(".project h2 .check")
		assert.ElementsMatch(t, want, p.items("#item-list .item.picked"))
	}
	assert.Equal(t, "look at the tests", p.box())
}

func TestPicks_AnItemThatLeftOrGotATaskIsPickedNoMore(t *testing.T) {
	h := newHub(t)
	p, _, two, _ := h.threeItems()
	p.openItem("one")
	for _, title := range []string{"one", "two", "three"} {
		p.check(title)
	}
	p.types("close it")
	h.post("/api/begin", map[string]any{"item": two})
	p.until("document.querySelector('#picks b').textContent === '2 picked'")
	h.itemOf(5, "one", "gone")
	p.until("document.querySelector('#picks b').textContent === '1 picked'")
	p.picks("three")
	assert.Equal(t, "close it", p.box())
	assert.False(t, p.sees("#item"))
	h.itemOf(7, "three", "gone")
	p.until(noPicks)
	assert.Equal(t, []string{"close it", nothingNow}, []string{p.box(), p.said()})
}

func TestPicks_ATextForThemNeverGoesElsewhereInSilence(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	p.openItem("one")
	p.check("one")
	p.types("close it")
	h.itemOf(5, "one", "gone")
	p.until(noPicks)
	assert.Equal(t, []string{"close it", nothingNow}, []string{p.box(), p.said()})
	assert.False(t, p.sees("#item"))
	p.openItem("three")
	p.check("two")
	assert.Equal(t, "close it", p.box())
	h.itemOf(6, "two", "gone")
	p.until(noPicks)
	assert.Equal(t, []string{"", "three", "Nothing is picked any more. " + boxOfList}, []string{p.box(), p.text("#item-about h2"), p.said()})
	p.press("Escape")
	assert.Equal(t, "close it", p.box())
}

func TestPicks_AReviewOfTheOpenItemLooksAtItsOwnText(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.threeItems()
	p.openItem("one")
	p.types("look at the tests")
	p.check("two")
	p.click("#item-about .send")
	assert.Equal(t, "Send or clear the text in the box of PR 5 first", p.said())
	assert.Empty(t, h.tasks())
	p.types("close it")
	p.openItem("three")
	p.click("#item-about .send")
	p.until(atWork(1))
	p.quiet()
	assert.Equal(t, []string{"Review app PR 7"}, h.taskTitles())
	assert.Equal(t, "close it", p.box())
	p.picks("two")
	assert.Equal(t, "look at the tests", h.draft(store.ViewAttention, one, 0))
}

func TestPicks_AHiddenItemIsNotPicked(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	p.openItem("one")
	p.check("one")
	p.check("two")
	p.click("text=Hide until it changes")
	p.until("document.querySelector('#picks b').textContent === '1 picked'")
	p.picks("two")
	p.click("text=› Hidden")
	p.until("document.querySelectorAll('#item-list .item').length === 3")
	assert.Zero(t, p.count("#item-list .item:has(h3:text-is('one')) .check"))
}

func TestBegin_ARefusedItemIsNamedAndTheOthersStart(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.threeItems()
	p.check("one")
	p.check("two")
	p.noNews(func() {
		h.itemsSQL("DELETE FROM items WHERE id = ?", one)
		p.click("#picks .send")
		p.quiet()
	})
	p.until(atWork(1))
	p.until("document.getElementById('said').textContent === 'owner/app PR 5 was not started. It is not in the list any more'")
	assert.Equal(t, []string{"Review app PR 6"}, h.taskTitles())
}

func TestBegin_EachItemIsNamedAndTheTextStaysWhenAllAreRefused(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.threeItems()
	p.check("one")
	p.check("two")
	p.types("close it")
	p.noNews(func() {
		h.itemsSQL("DELETE FROM items WHERE id = ?", one)
		h.sql("UPDATE tasks SET prs = ? WHERE id = ?", pullLink+"6", h.work("S1", "Review PR 6", "app"))
		p.press("Enter")
		p.quiet()
	})
	p.until("document.getElementById('said').textContent.includes('Nothing is picked')")
	assert.Equal(t, "owner/app PR 5 was not started. It is not in the list any more. owner/app PR 6 was not started. A task works on it already. Open it to send this there. "+nothingNow, p.said())
	assert.Equal(t, "close it", p.box())
	assert.Equal(t, []string{"Review PR 6"}, h.taskTitles())
}

func TestPicks_ATextSaysWhereItIsOnceNothingIsPickedBesideAnOpenItem(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	p.openItem("three")
	p.check("one")
	p.types("close it")
	p.check("one")
	assert.Equal(t, []string{"", boxOfList}, []string{p.box(), p.said()})
	p.check("one")
	assert.Equal(t, []string{"close it", ""}, []string{p.box(), p.said()})
	p.press("Control+n")
	p.picks()
	assert.Equal(t, []bool{true, false}, []bool{p.sees("#items"), p.sees("#item")})
	assert.Equal(t, []string{"close it", ""}, []string{p.box(), p.said()})
}

func TestPicks_ATextTypedAsAnItemIsHiddenBesideThemStays(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	p.openItem("one")
	p.check("two")
	p.eval(`() => {
  const box = document.getElementById('box');
  box.value = 'close it';
  box.dispatchEvent(new Event('input', { bubbles: true }));
  [...document.querySelectorAll('#item-about button')].find((b) => b.textContent === 'Hide until it changes').click();
}`)
	p.until("document.getElementById('item').hidden")
	assert.Equal(t, "close it", p.box())
	p.picks("two")
}

func TestPicks_EndWithTheListAndTheirTextComesBackWithIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.threeItems()
	p.check("one")
	p.click("#to-tasks")
	assert.False(t, p.sees("#picks"))
	p.click("#to-github")
	p.picks()
	p.check("one")
	p.types("close it")
	h.app.Close("OWN")
	p.until("document.getElementById('items').hidden")
	assert.Equal(t, []string{"", "Nothing is picked any more. Your text comes back with the list"}, []string{p.box(), p.said()})
	h.atForge()
	p.click("#to-github")
	assert.Equal(t, "close it", p.box())
}

func TestBegin_WordsStartTheTaskOfTheOpenItem(t *testing.T) {
	h := newHub(t)
	one := h.itemOf(5, "one")
	h.itemOf(6, "two")
	p := h.attention()
	const starts = "document.getElementById('field').classList.contains('starts')"
	p.types("over the list")
	assert.True(t, p.is(starts))
	p.openItem("one")
	assert.Empty(t, p.box())
	assert.False(t, p.is(starts))
	p.types("look at the tests")
	assert.Equal(t, "Start on PR 5", p.text("#send-name"))
	p.press("Control+r")
	assert.Equal(t, "Send or clear the text in the box first", p.said())
	p.openItem("two")
	p.types("close it as stale")
	p.openItem("one")
	assert.Equal(t, "look at the tests", p.box())
	p.quiet()
	p.savesPlace(func(at *store.Place) { at.View = "github" })
	p.reload()
	p.openItem("two")
	assert.Equal(t, "close it as stale", p.box())
	p.press("Enter")
	p.until("document.querySelector('#item-about .send')?.textContent === 'Open task'")
	assert.Equal(t, []string{"app PR 6"}, h.taskTitles())
	assert.Equal(t, "close it as stale\n"+pullLink+"6", h.lines(h.tasks()[0].ID)[0].Text)
	assert.Equal(t, map[int64]string{0: "over the list", one: "look at the tests"}, h.drafts(store.ViewAttention))
	p.quiet()
	p.press("Escape")
	assert.Equal(t, "over the list", p.box())
}

func TestForge_ATextTypedOverTheListGoesToTasksAndLeavesTheReplyThere(t *testing.T) {
	h := newHub(t)
	task := h.work("S1", "one", "app")
	h.found(item{number: 5})
	h.atForge()
	p := h.open()
	p.openTask("one")
	p.types("and check the docs")
	p.click("#to-github")
	assert.Empty(t, p.box())
	p.types("what runs?")
	p.press("Enter")
	p.until("document.getElementById('items').hidden")
	p.until(openTitle + " === 'one'")
	assert.Equal(t, "and check the docs", p.box())
	assert.Equal(t, []string{"what runs?", store.StateOpen}, []string{h.newest(store.AuthorUser).Text, h.newest(store.AuthorUser).State})
	assert.Equal(t, "and check the docs", h.draft(store.ViewTasks, 0, task))
}

func TestForge_AnItemThatLeftStaysWithTheTextInItsBox(t *testing.T) {
	h := newHub(t)
	one := h.itemOf(5, "one")
	h.itemOf(6, "two")
	p := h.attention()
	p.openItem("one")
	p.types("what came of it?")
	h.itemOf(5, "one", "gone")
	const left = "[...document.querySelectorAll('#item-list .part')].some((n) => n.textContent === 'Not in the list any more 1')"
	p.until(left)
	assert.Equal(t, []string{"what came of it?", "one", "1"}, []string{p.box(), p.text("#item-about h2"), p.text("#github-count")})
	p.quiet()
	p.savesPlace(func(at *store.Place) { at.View = "github" })
	p.reload()
	p.until(left)
	assert.Equal(t, "Not sent: what came of it?", p.text("#item-list .dim p"))
	p.openItem("one")
	assert.Equal(t, "what came of it?", p.box())
	p.press("Control+u")
	p.until("document.getElementById('item').hidden")
	assert.Equal(t, []string{"two"}, p.items())
	assert.Empty(t, h.draft(store.ViewAttention, one, 0))
}

func TestBegin_ATextSentFromAnItemThatLeftDoesNotBringItBack(t *testing.T) {
	h := newHub(t)
	one := h.itemOf(5, "one")
	p := h.attention()
	p.types("over the list")
	p.openItem("one")
	p.types("what came of it?")
	h.itemOf(5, "one", "gone")
	p.until("document.querySelector('#item-list .dim') !== null")
	p.press("Enter")
	p.until("document.getElementById('item').hidden")
	p.quiet()
	assert.Equal(t, "over the list", p.box())
	assert.Empty(t, p.items())
	assert.Empty(t, h.draft(store.ViewAttention, one, 0))
	assert.Equal(t, []string{"app PR 5"}, h.taskTitles())
}

func TestForge_AnItemThatLeftDuringALookAtTasksIsClosed(t *testing.T) {
	h := newHub(t)
	h.itemOf(5, "one")
	h.itemOf(6, "two")
	p := h.attention()
	p.types("over the list")
	p.openItem("one")
	p.click("#to-tasks")
	p.types("a new task")
	h.itemOf(5, "one", "gone")
	p.until("document.getElementById('github-count').textContent === '1'")
	p.click("#to-github")
	assert.Equal(t, "over the list", p.box())
	assert.False(t, p.sees("#fresh"))
}

func TestForge_AWaitingItemWithATaskIsAtWork(t *testing.T) {
	h := newHub(t)
	id := h.itemOf(5, "waits", "waiting")
	p := h.attention()
	p.click("text=Waiting for others 1")
	p.openItem("waits")
	p.click("#item-about >> text=Review")
	p.until(fmt.Sprintf("document.querySelector('#item-list [data-id=\"%d\"]').matches('.dim')", id))
	assert.Equal(t, 1, p.count("#item-list h2:has-text('At work')"))
}

func TestForge_AnItemStaysAtWorkUntilItIsReadAfterItsTaskFinished(t *testing.T) {
	h := newHub(t)
	id := h.itemOf(5, "one")
	h.checked(forge.GitHub, "", time.Minute)
	p := h.attention()
	h.session(agtermtest.Session{ID: "S9", Name: "review", Cwd: h.checkout("app")})
	by := h.claude("S9")
	by.run("add", "PR #5")
	h.sql("UPDATE tasks SET prs = ?", pullLink+"5")
	dim := fmt.Sprintf("document.querySelector('#item-list [data-id=\"%d\"]').matches('.dim')", id)
	p.until(dim)
	by.run("finish", "approved")
	h.sql("UPDATE tasks SET archived = reported")
	p.until(dim + " && document.querySelector('#item-list .at-work').innerText.includes('Completed')")
	p.openItem("one")
	p.click("#item-about >> text=Open task")
	p.until(openTitle + " === 'PR #5'")
	p.click("#to-github")
	h.checked(forge.GitHub, "", -5*time.Second)
	p.until("!(" + dim + ")")
}

func TestForge_AQuietTaskThatIsDeletedAsItFinishesKeepsItsItemAtWork(t *testing.T) {
	h := newHub(t)
	id := h.itemOf(5, "one")
	h.checked(forge.GitHub, "", time.Minute)
	p := h.attention()
	h.session(agtermtest.Session{ID: "S9", Name: "nightly", Cwd: h.checkout("app")})
	by := h.claude("S9")
	by.run("add", "PR #5", "--from", "nightly")
	dim := fmt.Sprintf("document.querySelector('#item-list [data-id=\"%d\"]').matches('.dim')", id)
	p.until(dim)
	by.run("finish", "approved")
	p.untilHere("the task is deleted", func() bool { return len(h.tasks()) == 0 })
	p.openItem("one")
	p.until(dim + " && !document.getElementById('item').innerText.includes('Open task')")
	assert.NotContains(t, p.text("#item-about"), "Review")
	h.checked(forge.GitHub, "", -5*time.Second)
	p.until("!(" + dim + ")")
}

func TestForge_OpenTaskLeadsToTheTaskAlsoToAQuietOne(t *testing.T) {
	h := newHub(t)
	h.itemOf(5, "one")
	h.checkout("app")
	task := h.work("S1", "Review PR 5", "app")
	h.sql("UPDATE tasks SET prs = ? WHERE id = ?", pullLink+"5", task)
	p := h.attention()
	p.until("document.querySelector('#item-list .dim') !== null")
	for shown, quiet := range []bool{true, false} {
		h.sql("UPDATE tasks SET quiet = ? WHERE id = ?", quiet, task)
		p.click("#to-tasks")
		p.until(fmt.Sprintf("document.querySelectorAll('#board .task').length === %d", shown))
		p.click("#to-github")
		if !p.sees("#item") {
			p.openItem("one")
		}
		p.click("text=Open task")
		p.until(openTitle + " === 'Review PR 5'")
		p.untilHere("it is no quiet one any more", func() bool { return !h.task(task).Quiet })
	}
}
