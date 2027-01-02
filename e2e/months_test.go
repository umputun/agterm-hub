//go:build e2e

package e2e

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge"
)

const (
	resting = "!!document.querySelector('.resting')"
	stands  = "document.getElementById('item-list').scrollTop"
)

func TestMonth_AListWithNothingForTheUserTellsTheMonthAndWhatWaits(t *testing.T) {
	h := newHub(t)
	waits := func(n int, title string) inbox.ID {
		return h.found(item{number: n, title: title, section: "waiting", at: float64(time.Now().Unix() - int64(n)*86400)})
	}
	ids := map[int]inbox.ID{}
	for n := 1; n < 21; n++ {
		ids[n] = waits(n, fmt.Sprintf("waits %d", n))
	}
	h.found(item{number: 30, title: "put away", section: "hidden"})
	h.checked(forge.GitHub, "", 0)
	month := inbox.Month{Closed: 1, Opened: 12, Merged: append(slices.Repeat([][]int{{0, 0, 0}}, 28), []int{4, 2, 1}, []int{3, 0, 0}),
		GitHubMonth: &inbox.GitHubMonth{People: 3, Failed: []inbox.Failed{{Repo: "owner/lib", URL: "https://github.com/owner/lib/actions"}}}}
	for n := range 6 {
		month.Releases = append(month.Releases, inbox.Release{Repo: fmt.Sprintf("owner/app%d", n), Commits: 40 - n, Tag: "v1.2.0",
			At: float64(time.Now().Add(-40 * 24 * time.Hour).Unix()), URL: fmt.Sprintf("https://github.com/owner/app%d/compare/v1.2.0...master", n)})
	}
	h.month(forge.GitHub, month)
	p := h.attention(look{width: 1400, height: 900})
	shown := func(what string) []string {
		return get[[]string](p, "[...document.querySelectorAll("+quoted("#item-list "+what)+")].filter((n) => n.checkVisibility()).map((n) => n.textContent)")
	}
	assert.Equal(t, []string{"10merged in 30 days", "1issue closed", "12issues opened", "3people took part"}, shown(".figures div"))
	assert.Equal(t, []string{"Yours7", "From others2", "Dependency updates1"}, shown(".split span"))
	assert.Equal(t, []string{"app040 commits5w since v1.2.0", "lib"}, []string{shown(".measure")[0], shown(".failed b")[0]})
	assert.Len(t, shown(".measure"), 6)
	assert.Equal(t, []string{"app #20", "2w"}, []string{shown(".near b")[0], shown(".near time")[0]})
	p.click("#item-list .failed")
	p.quiet()
	p.click("#item-list .measure >> text=app1")
	p.quiet()
	assert.Equal(t, []string{"https://github.com/owner/lib/actions", "https://github.com/owner/app1/compare/v1.2.0...master"}, h.shownOver())

	// what has no room is hidden, and an arrow goes to no row that is
	p.size(1400, 640)
	p.until("document.querySelectorAll('#item-list .near .offer:not([hidden])').length === 2")
	p.focus("#box")
	p.press("ArrowUp")
	p.until("document.querySelector('#item-list .offer.focus b')?.textContent === 'app #19'")
	assert.Zero(t, p.num(stands))
	p.click("#item-list >> text=waits 20")
	p.until(fmt.Sprintf("document.querySelector('#item-list .offer.focus')?.dataset.id === '%s' && !document.getElementById('item').hidden", ids[20]))
	p.press("Escape")
	p.until("document.getElementById('item').hidden")
	p.click("#item-list >> text=waits 19", "Meta")
	p.until("document.querySelector('#item-list .offer.picked b')?.textContent === 'app #19' && document.getElementById('item').hidden")
	p.click("#item-list >> text=waits 20", "Meta")
	assert.Contains(t, p.menu("#item-list >> text=waits 20"), "Start 2 reviews")
	p.choose("Clear the picks")
	p.until("!document.querySelector('#item-list .picked')")

	// its end is no end to follow, and a new draw leaves the user where he reads
	p.size(1400, 420)
	p.until("document.querySelectorAll('#item-list .measure:not([hidden])').length === 3")
	p.eval(stands + " = 9999")
	top := p.num(stands)
	assert.Greater(t, top, 20.0)
	waits(20, "waits 20 days")
	p.waitFor("#item-list .near >> text=waits 20 days")
	assert.InDelta(t, top, p.num(stands), 0)
	p.size(1400, 640)

	// out of sight the list still knows which rows were on it
	p.click("#item-list >> text=waits 19")
	p.until("!document.getElementById('item').hidden")
	p.size(900, 640)
	p.until("!document.getElementById('item-list').clientHeight")
	waits(20, "waits 20 days more")
	p.until("document.querySelector('#item-list .near p').textContent === 'waits 20 days more'")
	p.focus("#box")
	p.press("ArrowDown")
	p.until("document.getElementById('item').hidden")
	p.size(1400, 640)

	// a fold the user opens is a list again, and so is what could not be read, and one new item
	p.click("#folds [title^=Waiting]")
	p.until("!document.querySelector('.resting') && document.querySelectorAll('#item-list .item').length === 20")
	p.click("#folds [title^=Waiting]")
	p.until(resting)
	h.itemsSQL("INSERT INTO reports (forge, repo, cwd, error) VALUES ('github', 'owner/web', '/web', 'no access')")
	p.click("#item-list >> text=Not read 1")
	p.until("!document.querySelector('.resting') && !!document.querySelector('#item-list .unread')")
	h.itemsSQL("DELETE FROM reports WHERE repo = 'owner/web'")
	p.until(resting)
	h.found(item{number: 31, title: "look at this"})
	p.until("!document.querySelector('.resting') && document.querySelectorAll('#item-list .item').length === 1")

	// the page that comes while the list is out of sight begins at its start too
	p.click("#item-list >> text=look at this")
	p.until("!document.getElementById('item').hidden")
	p.size(900, 420)
	p.until("!document.getElementById('item-list').clientHeight")
	h.found(item{number: 31, title: "look at this", section: "waiting"})
	p.until(resting)
	p.size(1200, 420)
	p.until("document.querySelectorAll('#item-list .measure:not([hidden])').length === 3")
	assert.Zero(t, p.num(stands))
}

func TestMonth_WithNoTicketForTheUserTheListTellsWhoHasTheNextStep(t *testing.T) {
	h := newHub(t)
	h.atForge(gitlabHost)
	for n, one := range []item{{action: "waiting", owes: "bob, carol"}, {action: "waiting", owes: "bob"}, {action: "waiting", owes: "ACME (external)"}, {action: "done"}} {
		one.number, one.title, one.forge, one.kind, one.section = n+1, fmt.Sprintf("ticket %d", n+1), forge.GitLab, "issue", "waiting"
		h.found(one)
	}
	h.checked(forge.GitLab, "", 0)
	p := h.open()
	p.click("#to-gitlab")
	p.until(resting)
	assert.Equal(t, []string{"Who has the next steptickets that wait for others", "Nobody owes anything, you can close these1", "Waiting longest for others3 in all"}, p.texts(".resting h3"))
	assert.Equal(t, []string{"bob2 tickets", "ACME1 ticket", "carol1 ticket"}, p.texts(".resting .measure"))
	assert.Equal(t, []string{"ticket 4", "ticket 3,ticket 2,ticket 1"}, p.each(".resting .near", "n.textContent.match(/ticket \\d/g).join()"))
	h.month(forge.GitLab, inbox.Month{Closed: 1, Opened: 12, Merged: append(slices.Repeat([][]int{{0}}, 29), []int{5}), GitLabMonth: &inbox.GitLabMonth{Open: 2},
		Year: &inbox.Year{First: "2026-03-01", Done: []int{0, 1, 5}}})
	p.until("document.querySelector('.resting .figures')?.textContent === '5merged in 30 days1ticket closed12new tickets2open merge requests'")
	assert.Equal(t, []string{"Merged6 in the last year", "Sun, Mar 1: 0 merged", "Mon, Mar 2: 1 merged", "Tue, Mar 3: 5 merged"},
		p.each(".resting .days, .resting .year i", "n.title || n.textContent"))
	// where the year has no room it goes, and the lists keep theirs
	for _, one := range []struct {
		height int
		year   bool
	}{{1000, true}, {650, false}, {1000, true}} {
		p.size(1400, one.height)
		p.until(fmt.Sprintf("document.querySelector('.resting .year').checkVisibility() === %t && document.querySelectorAll('.resting .near .offer:not([hidden])').length === 4 && "+
			"((b) => b.scrollHeight === b.clientHeight)(document.getElementById('item-list'))", one.year))
	}
}

// shownOver are the addresses that were opened over the page.
func (h *hub) shownOver() []string {
	h.t.Helper()
	res := []string{}
	for _, one := range h.app.Requests("session.overlay.open") {
		if url, _ := one.Args["url"].(string); url != h.server {
			res = append(res, url)
		}
	}
	return res
}
