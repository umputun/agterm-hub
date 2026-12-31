//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/forge"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	// scrolls to the end of the first answer, which reads it
	readsFirst = `(() => { const at = document.getElementById('events'), n = at.querySelector('.answer');
  at.scrollTop += n.getBoundingClientRect().bottom - at.getBoundingClientRect().bottom + 20; })()`
	newestAnswer = "document.querySelector('.answer:last-child h3')?.textContent"
	leaves       = "document.hasFocus = () => false"
	comesBack    = "delete document.hasFocus; window.dispatchEvent(new Event('focus'))"
	atStart      = 14.0 // where an answer stands that is shown from its start
	itemTitles   = "[...document.querySelectorAll('#item-list .item h3')].map((n) => n.textContent).join()"
)

func answerRows(count int) string {
	return fmt.Sprintf("document.querySelectorAll('.answer').length === %d", count)
}

// answerTop is how far the start of an answer is under the top of the panel, the newest being -1.
func answerTop(n int) string {
	return fmt.Sprintf("((at) => Math.round([...at.querySelectorAll('.answer')].at(%d).getBoundingClientRect().top - at.getBoundingClientRect().top))(document.getElementById('events'))", n)
}

// readsAll has the user see all of these chats, or of every chat.
func (h *hub) readsAll(chats ...int64) {
	h.t.Helper()
	if len(chats) == 0 {
		for _, e := range h.entries(store.Filter{OpenChats: true}) {
			chats = append(chats, e.Chat)
		}
	}
	for _, chat := range chats {
		lines := h.entries(store.Filter{Chats: []int64{chat}})
		h.change(func(ctx context.Context, s *store.Store) error {
			return s.SeeChat(ctx, h.window, chat, lines[len(lines)-1].ID)
		})
	}
}

// atAnswers is the overview of Chat with that many answers, once it has settled.
func (h *hub) atAnswers(count int, l look) *page {
	h.t.Helper()
	p := h.open(l)
	p.press("Control+j")
	p.until(answerRows(count))
	p.quiet()
	return p
}

func (h *hub) twoLong() {
	h.t.Helper()
	h.answered("what runs?", rowsOf("one", 60))
	h.answered("what waits?", rowsOf("two", 60))
}

func TestAnswers_ALongOneIsReadAtItsEndAndOnlyWhileTheUserLooks(t *testing.T) {
	h := newHub(t)
	h.answered("what runs?", rowsOf("one", 60))
	p := h.open()
	p.eval("window.focused = false; document.hasFocus = () => window.focused")
	p.press("Control+j")
	p.until("document.querySelectorAll('.answer li').length === 60")
	for _, one := range []struct {
		looks bool
		top   int
		want  string
	}{{false, 1e6, "1"}, {true, 0, "1"}, {true, 1e6, ""}} {
		p.eval(fmt.Sprintf("window.focused = %t; %s = %d", one.looks, logTop, one.top))
		p.quiet()
		p.until(unreadAre(one.want))
	}
	assert.True(t, p.sees("#overview"))
}

func TestAnswers_OneThatNoFrameShowedStaysNewsAsAFilterGoes(t *testing.T) {
	h := newHub(t)
	h.answered("alpha old", rowsOf("one", 60))
	h.answered("beta", "Unseen.")
	h.answered("alpha new", rowsOf("one", 60))
	p := h.atAnswers(3, look{})
	p.looksFor("alpha")
	p.until(answerRows(2))
	p.rounds()
	p.eval(`() => { const at = document.getElementById('events'), n = at.querySelector('.answer');
  at.scrollTop += n.getBoundingClientRect().bottom - at.getBoundingClientRect().top - 100;
  document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })); }`)
	p.until(answerRows(3))
	p.quiet()
	assert.Zero(t, p.num(logTop))
	assert.Contains(t, p.texts(unreadChats), "beta")
}

func TestAnswers_OneBelowThePlaceTheUserReadsAtStaysNewsAsAFilterComes(t *testing.T) {
	h := newHub(t)
	h.answered("alpha old", rowsOf("one", 60))
	h.answered("alpha new", rowsOf("one", 60))
	p := h.atAnswers(2, look{})
	p.eval(readsFirst)
	p.until(unreadAre("1"))
	h.answered("other", "Unseen.")
	p.until(answerRows(3))
	p.quiet()
	require.Equal(t, "2", p.str(unreadNow))
	p.looksFor("alpha")
	p.until(answerRows(2))
	p.quiet()
	assert.Equal(t, "2", p.str(unreadNow))
}

func TestAnswers_OneThatIsReadHidesNoOlderUnreadOne(t *testing.T) {
	h := newHub(t)
	chat := h.answered("what runs?", "Nothing.")
	h.answered("and now?", "Two tasks.", chat)
	h.answered("what waits?", "A review.")
	p := h.atAnswers(2, look{})
	p.until(unreadAre("1") + " && document.querySelectorAll('.answer.new').length === 2")
	p.quiet()
	assert.Equal(t, []string{"what runs?"}, p.texts(unreadChats))
	assert.Equal(t, []string{"and now?", "what waits?"}, p.texts(".answer h3"))
	p.click(".answer >> text=Two tasks.")
	p.until(repliesNow(2) + " && " + unreadAre(""))
}

func TestAnswers_OneTheUserReadsOnInIsNotTakenBackToItsStart(t *testing.T) {
	h := newHub(t)
	h.answered("what runs?", "Nothing.")
	h.answered("what waits?", rowsOf("two", 60))
	p := h.atAnswers(2, look{height: 500})
	p.eval(logTop + " += 200")
	p.quiet()
	was := p.num(logTop)
	h.answered("what failed?", "Nothing did.")
	p.until(answerRows(3))
	p.quiet()
	assert.InDelta(t, was, p.num(logTop), 0)
}

func TestAnswers_AnOlderOneThatAClearedChatMakesRoomForShowsFromItsStart(t *testing.T) {
	h := newHub(t)
	h.answered("the oldest?", rowsOf("one", 60))
	chats := []int64{}
	for n := range 10 {
		chats = append(chats, h.answered(fmt.Sprintf("question %d?", n), "No."))
	}
	h.readsAll(chats...)
	p := h.atAnswers(10, look{height: 900})
	assert.Equal(t, "1", p.str(unreadNow))
	h.change(func(ctx context.Context, s *store.Store) error { return s.ClearChat(ctx, h.window, chats[4]) })
	p.until("document.querySelector('.answer h3').textContent === 'the oldest?'")
	p.quiet()
	assert.Zero(t, p.num(logTop))
	assert.Equal(t, "1", p.str(unreadNow))
}

func TestAnswers_ThoseThatCameWhileTheUserWasAwayShowFromTheStartOfTheFirst(t *testing.T) {
	h := newHub(t)
	h.answered("the oldest?", "No.")
	p := h.atAnswers(1, look{height: 700})
	p.until(unreadAre(""))
	p.eval(leaves)
	for n, question := range []string{"what runs?", "what waits?"} {
		h.answered(question, rowsOf("one", 18-10*n))
		p.until(answerRows(n + 2))
		p.quiet()
	}
	p.eval(comesBack)
	p.quiet()
	assert.GreaterOrEqual(t, p.num(answerTop(1)), 0.0)
}

func TestAnswers_ALongNewOneStaysNewsAsTheOneTheUserReadsLeavesTheList(t *testing.T) {
	h := newHub(t)
	h.answered("the oldest?", rowsOf("one", 150))
	for n := range 9 {
		h.answered(fmt.Sprintf("question %d?", n), "No.")
	}
	p := h.atAnswers(10, look{height: 500})
	p.eval(logTop + " = 2500")
	p.quiet()
	h.answered("what failed?", rowsOf("two", 60))
	p.until(newestAnswer + " === 'what failed?'")
	p.quiet()
	assert.Contains(t, p.texts(unreadChats), "what failed?")
}

func TestAnswers_RunDownAndFollowTheNewestOne(t *testing.T) {
	h := newHub(t)
	for n := range 10 {
		h.answered(fmt.Sprintf("question %d?", n), "No.")
	}
	h.readsAll()
	p := h.atAnswers(10, look{height: 420})
	p.until(ends("events"))
	assert.Equal(t, "question 9?", p.str(newestAnswer))
	h.answered("question 10?", "No.")
	p.until(newestAnswer + " === 'question 10?' && " + ends("events"))
}

func TestAnswers_OpenAtTheStartOfTheFirstUnreadOneOrOfTheNewest(t *testing.T) {
	h := newHub(t)
	h.twoLong()
	h.manyAtWork(14)
	p := h.open(look{height: 500})
	p.until(ends("events"))
	p.press("Control+j")
	p.until(newestAnswer + " === 'what waits?'")
	p.quiet()
	assert.Zero(t, p.num(logTop))
	assert.Equal(t, "2", p.str(unreadNow))
	h.readsAll()
	p.savesPlace(func(s *store.Place) { s.View = store.ViewChat })
	p.reload()
	p.until(answerRows(2) + " && " + unreadAre(""))
	p.quiet()
	assert.InDelta(t, atStart, p.num(answerTop(-1)), 0)
}

func TestList_TheFirstItemsStayAsSomethingComesInOverThem(t *testing.T) {
	h := newHub(t)
	h.foundMany(30, 1, "item", "needs")
	p := h.attention(look{height: 420})
	p.until(ends("item-list"))
	p.eval(stands + " = 0")
	p.quiet()
	const top = "document.querySelector('#item-list .item').getBoundingClientRect().top"
	was := p.num(top)
	h.checked(forge.GitHub, "no network", 0)
	p.until("document.querySelector('#item-list .list-ends').textContent.includes('no network')")
	p.quiet()
	assert.InDelta(t, was, p.num(top), 1)
}

func TestList_WhatTheUserReadsStaysAsOtherItemsAndProjectsMove(t *testing.T) {
	h := newHub(t)
	now := float64(time.Now().Unix())
	h.found(item{number: 1})
	p := h.attention(look{height: 370})
	p.press("Control+s")
	p.until("document.querySelectorAll('#item-list .project').length === 1")
	for _, one := range []struct {
		sizes []int
		top   string         // the row at the top
		moves map[string]int // the items that change, with their new times
		stays string
	}{
		{[]int{5, 5, 5, 5}, "b1", map[string]int{"b0": 4000}, "c0"},
		{[]int{3, 6, 6}, "b4", map[string]int{"b0": 4000}, "c0"},
		{[]int{3, 7, 5}, "b6", map[string]int{"b0": 4000}, "c0"},
		{[]int{8, 5, 8}, "b0", map[string]int{"a7": 1500}, "b0"},
		{[]int{3, 3, 9}, "c1", map[string]int{"c1": 4000}, "c2"},
		{[]int{3, 3, 9}, "c1", map[string]int{"a0": 4000}, "c1"},
		{[]int{5, 5, 5, 8}, "c3", map[string]int{"b0": 4000, "c0": 5000}, "d0"},
		{[]int{3, 5, 8}, "b1", map[string]int{"b1": 1500}, "b2"},
		{[]int{5, 5, 8}, "b3", map[string]int{"a0": 1500, "b0": 1300}, "c0"},
		{[]int{3, 5, 5, 8}, "b3", map[string]int{"b0": 4000, "c0": 2500}, "c1"},
	} {
		name := fmt.Sprint(one.sizes, one.top, one.moves)
		h.itemsSQL("DELETE FROM items")
		want := []string{}
		for project, size := range one.sizes {
			letter, cwd := string("abcd"[project]), ""
			if letter == "a" || letter == "c" {
				// two repos without a checkout have one folder
				cwd = "/dev/one"
			}
			for n := range size {
				title := fmt.Sprintf("%s%d", letter, n)
				h.found(item{number: 20*project + n + 1, title: title, repo: "owner/" + letter, cwd: cwd, at: now - 6000 + float64(1000*project+n), bare: true})
				want = append(want, title)
			}
		}
		p.until(itemTitles + " === " + quoted(strings.Join(want, ",")))
		p.eval(stands + " += " + topOf(one.top))
		p.quiet()
		require.False(t, p.is(ends("item-list")), name)
		was := p.num(topOf(one.stays))
		order := p.str(itemTitles)
		for title, at := range one.moves {
			_, err := h.items.ExecContext(t.Context(), "UPDATE items SET at = ? WHERE title = ?", now-6000+float64(at), title)
			require.NoError(t, err)
		}
		h.itemsSQL("UPDATE items SET at = at")
		p.until(itemTitles + " !== " + quoted(order))
		p.quiet()
		assert.InDelta(t, was, p.num(topOf(one.stays)), 1, name)
		assert.Equal(t, len(one.sizes), p.count("#item-list .project"), name)
	}
}

func TestList_InANarrowWindow(t *testing.T) {
	h := newHub(t)
	h.atForge()
	for n := range 15 {
		h.answered(fmt.Sprintf("question %d?", n), "No.")
	}
	h.foundMany(15, 1, "item", "needs")
	p := h.open(look{width: 700, height: 500})
	for _, one := range [][2]string{{"#to-chat", "chats"}, {"#to-github", "item-list"}} {
		p.size(700, 500)
		p.click(one[0])
		p.until(ends(one[1]))
		p.press("a", "Shift+Enter", "b", "Shift+Enter", "c", "Shift+Enter", "d")
		p.quiet()
		assert.True(t, p.is(ends(one[1])), "%s stays at its end as the box grows", one[1])
		p.press("Control+u")
		for range 15 {
			p.press("ArrowUp")
		}
		p.quiet()
		p.size(1100, 500)
		p.quiet()
		assert.True(t, p.is(rowInView(one[1])), "%s shows the row that was opened, once the window is wider", one[1])
	}
}
