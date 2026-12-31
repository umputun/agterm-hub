//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/forge"
)

const (
	foldsNow  = "[...document.querySelectorAll('#folds button')].filter((n) => n.checkVisibility()).map((n) => n.textContent + ' ' + (n.getAttribute('aria-expanded') ?? '-')).join()"
	overList  = "[...document.querySelectorAll('#item-list .list-ends button')].map((n) => n.textContent).join()"
	firstPart = `((at) => [...at.querySelectorAll('h2')].find((n) => n.getBoundingClientRect().bottom > at.getBoundingClientRect().top + 1).textContent)(
  document.getElementById('item-list'))`
	aboutItems = "document.getElementById('overview-about').textContent"
	inBar      = 1337 // the narrowest window whose bar has room for the folds
)

// foundMany are items of one part of the list, "item 1", which came last, and so on.
func (h *hub) foundMany(count, from int, name, section string) {
	h.t.Helper()
	for n := range count {
		h.found(item{number: from + n, title: fmt.Sprintf("%s %d", name, n+1), section: section})
	}
}

// topOf is how far a row of the items stands under the top of its list.
func topOf(title string) string {
	return fmt.Sprintf(`((at) => [...at.querySelectorAll('.item')].find((n) => n.querySelector('h3').textContent === %s).getBoundingClientRect().top - at.getBoundingClientRect().top)(
  document.getElementById('item-list'))`, quoted(title))
}

func TestFolds_AListOpensAtTheNewestAndAFoldUnderItsButton(t *testing.T) {
	h := newHub(t)
	h.foundMany(20, 1, "item", "needs")
	h.foundMany(6, 40, "waits", "waiting")
	p := h.attention(look{height: 420})
	p.until(ends("item-list"))
	rows := p.items()
	assert.Equal(t, "item 1", rows[len(rows)-1])
	p.eval(stands + " = 0")
	p.click("#item-list >> text=Waiting for others")
	p.quiet()
	assert.Zero(t, p.num(stands))
	assert.Equal(t, []string{"waits 6", "waits 5"}, p.items()[:2])
	p.press("ArrowUp")
	p.until(focusItem + " === 'item 1'")
	assert.True(t, p.is(rowInView("item-list")))
}

func TestFolds_AWideBarHasThemAndTheCheck(t *testing.T) {
	h := newHub(t)
	h.foundMany(20, 1, "item", "needs")
	h.foundMany(6, 40, "waits", "waiting")
	h.foundMany(13, 60, "hid", "hidden")
	h.checked(forge.GitHub, "", 0)
	p := h.attention(look{width: inBar, height: 420})
	p.until(ends("item-list"))
	assert.Equal(t, "Checked now -,Waiting6 false,Hidden13 false", p.str(foldsNow))
	assert.Zero(t, p.count("#item-list .list-ends"))
	press := func(fold string) { t.Helper(); p.click("#folds >> text=" + fold) }
	press("Waiting")
	assert.Equal(t, "Waiting for others 6", p.str(firstPart))
	assert.Contains(t, p.str(foldsNow), "Waiting6 true")
	press("Hidden")
	assert.Equal(t, "Hidden 13", p.str(firstPart))
	press("Hidden")
	assert.True(t, p.is(ends("item-list")))
	press("Waiting")
	assert.True(t, p.is(ends("item-list")))
	assert.Len(t, p.items(), 20)
	press("Hidden")
	press("Waiting")
	assert.Equal(t, "Waiting for others 6", p.str(firstPart))
	press("Waiting")
	assert.True(t, p.is(ends("item-list")))
	press("Hidden")
	assert.Equal(t, "box", p.str(focused))
	assert.Equal(t, forge.GitHub, p.asks("/api/check", func() { press("Checked now") })["forge"])
	p.fill("#query", "waits")
	p.until("document.querySelectorAll('#item-list .item').length === 6")
	assert.Equal(t, "Checked now -", p.str(foldsNow))
}

func TestFolds_OneClosedFromTheBarLeavesTheUserWhereSomethingElseIsRead(t *testing.T) {
	h := newHub(t)
	h.foundMany(20, 1, "item", "needs")
	h.foundMany(20, 60, "hid", "hidden")
	h.foundMany(3, 40, "waits", "waiting")
	p := h.attention(look{width: inBar, height: 420})
	p.click("#folds >> text=Waiting")
	p.click("#folds >> text=Hidden")
	for _, one := range [][2]string{{"hid 4", "Waiting"}, {"item 13", "Hidden"}} {
		p.eval(stands + " += " + topOf(one[0]))
		p.quiet()
		was := p.num(topOf(one[0]))
		p.click("#folds >> text=" + one[1])
		assert.InDelta(t, was, p.num(topOf(one[0])), 1, one[1])
	}
}

func TestFolds_APressInTheBarOutlastsWhatComesInMeanwhile(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5})
	h.found(item{number: 6, title: "waits", section: "waiting"})
	p := h.attention(look{width: inBar})
	require.NoError(t, p.Locator("#folds >> text=Waiting").Hover())
	require.NoError(t, p.Mouse().Down())
	h.found(item{number: 4, title: "waits too", section: "waiting"})
	p.until(aboutItems + ".includes('2 waiting')")
	p.quiet()
	require.NoError(t, p.Mouse().Up())
	p.until(foldsNow + ".includes('Waiting2 true')")
	assert.Equal(t, []string{"waits", "waits too", "add a flag"}, p.items())
}

func TestFolds_APressOnOneWhoseLastItemLeftMeanwhileDoesNoHarm(t *testing.T) {
	h := newHub(t)
	h.foundMany(20, 1, "item", "needs")
	id := h.found(item{number: 30, title: "waits", section: "waiting"})
	p := h.attention(look{width: inBar, height: 420})
	require.NoError(t, p.Locator("#folds >> text=Waiting").Hover())
	require.NoError(t, p.Mouse().Down())
	h.itemsSQL("DELETE FROM items WHERE id = ?", id)
	p.until("!" + aboutItems + ".includes('waiting')")
	p.quiet()
	require.NoError(t, p.Mouse().Up())
	p.until("!" + foldsNow + ".includes('Waiting')")
	assert.True(t, p.is(ends("item-list")))
	assert.Equal(t, "box", p.str(focused))
}

func TestFolds_AFailedCheckStaysOverTheListOfAWideWindow(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5})
	h.itemsSQL("UPDATE reports SET error = 'no access'")
	h.checked(forge.GitHub, "no network", 0)
	p := h.attention(look{width: inBar})
	assert.Equal(t, []string{"› Not read 1", "The last check failed. no network"}, p.texts("#item-list .list-ends > *"))
	p.click("text=Not read 1")
	assert.Equal(t, "owner/app: no access", strings.TrimSpace(p.text(".unread")))
}
