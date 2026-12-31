//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	unreadNow   = "document.getElementById('new-count').textContent"
	refusedNow  = "document.querySelector('#stopping .err')?.textContent"
	firstReply  = "document.querySelector('.reply')?.textContent.trim()"
	unreadChats = ".chat-row.new h3"
	oneText     = "document.querySelectorAll('.mine').length === 1"
)

func repliesNow(count int) string {
	return fmt.Sprintf("document.querySelectorAll('.reply').length === %d", count)
}

func unreadAre(count string) string { return unreadNow + " === " + quoted(count) }

// ends tells whether what scrolls stands at its end.
func ends(id string) string {
	return fmt.Sprintf("((n) => n.scrollTop > 0 && n.scrollHeight - n.scrollTop - n.clientHeight < 2)(document.getElementById('%s'))", id)
}

// rowInView tells whether all of the open row of a list is on screen.
func rowInView(list string) string {
	return fmt.Sprintf(`((r, c) => r.height > 0 && r.top >= c.top - 1 && r.bottom <= c.bottom + 1)(
  document.querySelector('#%[1]s .focus').getBoundingClientRect(), document.getElementById('%[1]s').getBoundingClientRect())`, list)
}

// rowsOf is an answer of that many lines.
func rowsOf(word string, count int) string { return strings.Repeat("- "+word+"\n", count) }

// answers has the supervisor answer an entry in the chat or over the box, which ends it.
func (h *hub) answers(e store.Entry, text string) {
	h.t.Helper()
	h.boss.run("answer", strconv.FormatInt(e.ID, 10), text)
	h.boss.run("done", strconv.FormatInt(e.ID, 10))
}

func TestChats_ANewAnswerIsBoldUntilItsEndWasOnScreen(t *testing.T) {
	h := newHub(t)
	p := h.open()
	first := h.answered("what runs?", rowsOf("one", 60))
	h.answered("what waits?", "Two reviews.")
	p.until(unreadAre("2"))
	p.press("Control+j")
	p.quiet()
	assert.Equal(t, []string{"what runs?", "what waits?"}, p.texts(unreadChats))
	p.click(".chat-row >> text=what waits?")
	p.until(firstReply + " === 'Two reviews.' && " + unreadAre("1"))
	p.click(".chat-row >> text=what runs?")
	p.until("document.querySelectorAll('.reply li').length === 60 && " + unreadAre(""))
	p.eval(dialogueAt + ".scrollTop = 0")
	h.answered("and now?", "Still that.", first)
	p.until(repliesNow(2) + " && document.querySelector('.chat-row.new.focus h3')?.textContent === 'what runs?'")
	p.eval(dialogueAt + ".scrollTop = 1e6")
	p.until(unreadAre("") + " && !document.querySelector('.chat-row.new')")
}

func TestChats_OneOpensAtItsEndAfterATaskWithAQuestion(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").run("need", "Push it?", "Yes", "No")
	h.answered("what runs?", rowsOf("one", 60))
	p := h.atChats(1)
	p.click(".chat-row")
	const read = "document.querySelectorAll('.reply li').length === 60"
	p.until(read)
	p.press("Tab")
	p.until("document.querySelector('#ask #field') !== null")
	p.press("Control+j")
	p.until(read + " && document.querySelector('#ask #field') === null")
	p.quiet()
	assert.True(t, p.is("((n) => n.scrollHeight - n.scrollTop - n.clientHeight < 2)("+dialogueAt+")"))
}

func TestChats_TheListOpensAtTheNewestAndFollowsItUntilTheUserScrollsUp(t *testing.T) {
	h := newHub(t)
	first := h.answered("question 0?", "No.")
	for n := range 11 {
		h.answered(fmt.Sprintf("question %d?", n+1), "No.")
	}
	const top = "document.getElementById('chats').scrollTop"
	p := h.atChats(12, look{height: 420})
	p.until(ends("chats"))
	titles := p.texts(".chat-row h3")
	assert.Equal(t, "question 11?", titles[len(titles)-1])
	h.answered("question 12?", "No.")
	p.until(rowsOfChats(13) + " && " + ends("chats"))
	// a redraw before the scroll event took it back to its end
	p.eval("() => { " + top + " -= 120; document.getElementById('full').click(); }")
	p.until("!(" + ends("chats") + ")")
	p.quiet()
	was := p.num(top)
	h.answered("question 13?", "No.")
	p.until(rowsOfChats(14))
	p.quiet()
	assert.InDelta(t, was, p.num(top), 0)
	p.press("Control+j", "Control+j")
	p.until(ends("chats"))
	p.click(fmt.Sprintf(".chat-row[data-id='%d']", first))
	p.types("and now?")
	p.press("Enter")
	p.until("[...document.querySelectorAll('.chat-row h3')].at(-1).textContent === 'question 0?' && " + ends("chats"))
}

func TestChats_TheOpenOneIsInViewAsTheUserComesBackToTheList(t *testing.T) {
	h := newHub(t)
	first := h.answered("the oldest?", "Yes.")
	for n := range 12 {
		h.answered(fmt.Sprintf("question %d?", n), "No.")
	}
	p := h.open(look{height: 420})
	p.readsChat(first)
	p.click("#to-tasks")
	p.press("Control+j")
	p.quiet()
	assert.True(t, p.is(rowInView("chats")))
}

func TestChats_AnAnswerNotOnScreenStaysNews(t *testing.T) {
	h := newHub(t)
	chat := h.answered("what runs?", "Nothing.")
	p := h.open()
	p.readsChat(chat)
	p.until(unreadAre(""))
	// selected text holds the new answer back
	p.eval("() => { document.activeElement.blur(); getSelection().selectAllChildren(document.querySelector('.reply')); }")
	h.answered("and now?", "One.", chat)
	p.until(unreadAre("1"))
	p.quiet()
	assert.Equal(t, "1", p.str(unreadNow))
	p.eval("getSelection().removeAllRanges()")
	p.until(unreadAre(""))
	p.press("Control+j")
	h.answered("since when?", "Monday.", chat)
	h.answers(h.asked("what waits?"), "Two reviews.")
	p.click("#asked .tool")
	p.until(firstReply + " === 'Two reviews.'")
	p.quiet()
	assert.Equal(t, []string{"what runs?"}, p.texts(unreadChats))
}

func TestChats_OneIsClearedByAKeyOrAClickAfterAQuestion(t *testing.T) {
	h := newHub(t)
	p := h.open()
	cleared := func(chat int64) {
		t.Helper()
		p.until("!" + dialogOpen + " && document.getElementById('chat').hidden && !document.querySelector('.chat-row')")
		assert.Equal(t, []string{"New chat", ""}, []string{p.bound(), p.said()})
		assert.Contains(t, p.text("#chats"), "Ask what is running")
		assert.Len(t, h.entries(store.Filter{Chats: []int64{chat}}), 2)
	}
	first := h.answered("what runs?", "Nothing.")
	p.readsChat(first)
	p.press("Control+c", "Escape")
	assert.False(t, p.is(dialogOpen))
	assert.Equal(t, "what runs?", p.str(chatsNow))
	p.press("Control+c", "Enter")
	assert.True(t, p.is(dialogOpen))
	p.press("1")
	cleared(first)
	second := h.answered("what waits?", "Nothing.")
	p.click(".chat-row >> text=what waits?")
	p.until("document.querySelector('#chat h2')?.textContent === 'what waits?'")
	p.click("#chat-about .tool:has-text('Clear')")
	assert.Contains(t, p.text("#stopping"), "no way back")
	p.click("#stopping .pick")
	cleared(second)
}

func TestChats_OneThatHoldsATextOfTheUserIsNotCleared(t *testing.T) {
	h := newHub(t)
	chat := h.answered("what runs?", "Nothing.")
	p := h.open()
	p.readsChat(chat)
	refuses := func(what, reason string) {
		t.Helper()
		p.press("Control+c", "1")
		p.until(refusedNow + " === " + quoted(reason) + " && " + readable)
		p.press("Escape")
		assert.Equal(t, "what runs?", p.str(chatsNow), what)
	}
	const inBox = "Send or clear the text in the box first"
	h.front.stand(draftAt, broken)
	p.types("and now?")
	refuses("a text that is not saved", inBox)
	h.front.stand(draftAt, nil)
	p.press("Control+u")
	p.types("and now?")
	refuses("a text", inBox)
	p.press("Control+u")
	p.pastes(1, "")
	p.until("document.querySelectorAll('.shot').length === 1 && " + readable)
	refuses("a picture", inBox)
	p.click(".shot .tool")
	h.failed("lost", chat)
	p.until("document.querySelector('.why')?.textContent.startsWith('no')")
	assert.Equal(t, "no", p.text(".chat-row .held"))
	refuses("a text that was not sent", "A text of yours in it was not sent. Put it in the box first, then send or clear it")
	p.click(".why .tool")
	p.until("document.getElementById('box').value === 'lost' && " + readable)
	assert.Equal(t, "what runs?", p.title())
	assert.Equal(t, 1, p.count(".mine"))
}

func TestChats_OneThatIsAnUnsentTextAloneGoesBackToTheBoxForANewOne(t *testing.T) {
	h := newHub(t)
	e := h.asked("what runs?", -1)
	h.change(func(ctx context.Context, s *store.Store) error {
		_, err := s.FailEntry(ctx, h.window, e.ID, "no")
		return err
	})
	p := h.open()
	p.readsChat(e.Chat)
	p.click(".why .tool")
	p.until("document.getElementById('box').value === 'what runs?' && " + readable + " && !document.querySelector('.chat-row')")
	assert.Equal(t, "New chat", p.bound())
	assert.False(t, p.sees("#chat"))
	p.press("Enter")
	p.until(sentNow + " && " + oneText)
}
