//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	hitsNow   = "document.getElementById('hits').textContent"
	hitWords  = "[...CSS.highlights.get('now')][0].startContainer.data"
	chatsNow  = "[...document.querySelectorAll('.chat-row h3')].map((n) => n.textContent).join()"
	sentNow   = "document.getElementById('box').value === '' && !document.getElementById('box').readOnly"
	waitsNow  = "!document.getElementById('attention').hidden"
	queryText = "document.getElementById('query').value"
)

func rowsOfChats(count int) string {
	return fmt.Sprintf("document.querySelectorAll('.chat-row').length === %d", count)
}

// looksFor types words into the search.
func (p *page) looksFor(words string) {
	p.t.Helper()
	p.press("Control+f")
	p.types(words)
	p.until(queryText + " === " + quoted(words))
}

// readsChat opens a chat of the list.
func (p *page) readsChat(chat int64) {
	p.t.Helper()
	p.press("Control+j")
	p.until("document.querySelector('.chat-row') !== null")
	if !p.sees("#chat") {
		p.click(fmt.Sprintf(".chat-row[data-id='%d']", chat))
	}
	p.until(dialogueAt + ".firstElementChild?.offsetHeight > 0")
}

// atChats is the page with that many chats in the list.
func (h *hub) atChats(count int, looks ...look) *page {
	h.t.Helper()
	p := h.open(looks...)
	p.press("Control+j")
	p.until(rowsOfChats(count))
	return p
}

// answersInVain has the user answer a question of S3 which its session then never gets.
func (p *page) answersInVain() {
	p.t.Helper()
	p.h.claude("S3").run("need", "Push it?", "Yes", "No")
	p.until(waitsNow)
	p.press("Tab")
	p.until("document.querySelector('#ask #box') !== null")
	p.types("yes")
	p.press("Enter")
	p.until(sentNow)
	p.h.change(func(ctx context.Context, s *store.Store) error {
		mail, err := s.Undelivered(ctx, p.h.window)
		if err != nil || len(mail) != 1 {
			return fmt.Errorf("%d texts wait: %w", len(mail), err)
		}
		return s.FailMessage(ctx, mail[0].ID, "It was not delivered")
	})
}

func TestSearch_AFilterGivesWayToWhatItWouldHide(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").run("need", "Push it?")
	p.until("document.getElementById('attention').textContent.startsWith('1 needs you')")
	for _, one := range [][2]string{{"one", ""}, {"three", "three"}} {
		p.looksFor(one[0])
		p.press("Tab", "Tab")
		assert.Equal(t, []string{"three", one[1]}, []string{p.title(), p.str(queryText)}, one[0])
		p.press("Escape")
	}
	p.looksFor("one")
	p.press("Tab")
	p.types("fix it")
	p.press("Enter")
	p.until("[...document.querySelectorAll('.task h3')].at(-1).textContent === 'fix it'")
	assert.Empty(t, p.str(queryText))
	assert.Len(t, p.titles(), 4)
}

func TestSearch_WithATaskOpenItIsInsideAndEndsWithIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	for n := range 12 {
		h.claude("S1").run("stage", "planning", fmt.Sprintf("look %d at **the** hook", n))
	}
	p.openTask("one")
	p.until("document.querySelector('#lines .earlier') !== null || document.querySelectorAll('#lines .turn').length > 12")
	p.looksFor("at the hook")
	p.until(hitsNow + " === '1 of 12'")
	assert.Equal(t, []string{"one", "three", "two"}, p.titles())
	const shown = `((r, t) => r.top >= t.top && r.bottom <= t.bottom && String([...CSS.highlights.get('now')][0]))(
  [...CSS.highlights.get('now')][0].getBoundingClientRect(), document.getElementById('talk').getBoundingClientRect())`
	for _, step := range []struct {
		key  string
		want int
	}{{"Enter", 2}, {"ArrowDown", 3}, {"Shift+Enter", 2}, {"ArrowUp", 1}, {"ArrowUp", 12}} {
		p.press(step.key)
		assert.Equal(t, []any{fmt.Sprintf("%d of 12", step.want), "at the hook"}, []any{p.str(hitsNow), get[any](p, shown)}, step.key)
	}
	h.claude("S1").run("stage", "planning", "again at the hook")
	p.until(hitsNow + " === '12 of 13'")
	p.types(" nowhere")
	assert.Equal(t, "none", p.str(hitsNow))
	p.press("Tab", "Escape")
	assert.Equal(t, []string{"", "", ""}, []string{p.title(), p.str(queryText), p.str(hitsNow)})
}

func TestSearch_InChatItFiltersTheChatsAndOpensThemAtThePlace(t *testing.T) {
	h := newHub(t)
	first := h.answered("what runs?", "Nothing on beta.")
	h.answered("what waits?", "Two reviews.")
	for n := range 12 {
		h.asked(fmt.Sprintf("and later %d?\n\nplease", n), first)
	}
	p := h.atChats(2)
	p.looksFor("BETA nothing")
	p.until(chatsNow + " === 'what runs?'")
	assert.Equal(t, "Nothing on beta.", p.text(".chat-row p"))
	p.press("Enter")
	p.until("document.querySelector('.reply') !== null")
	assert.True(t, p.is("((r, d) => r.top >= d.top && r.bottom <= d.bottom)(document.querySelector('.reply').getBoundingClientRect(), document.getElementById('dialogue').getBoundingClientRect())"))
	assert.Equal(t, []string{"BETA nothing", "box"}, []string{p.str(queryText), p.str(focused)})
	p.looksFor("later 1")
	p.until(hitsNow + " === '1 of 3' && " + rowsOfChats(2))
	p.press("Tab", "Escape")
	assert.Equal(t, []string{"", ""}, []string{p.title(), p.str(queryText)})
	p.looksFor("no such words")
	p.until("document.getElementById('chats').textContent === 'No chat has “no such words”.'")
	p.press("Tab")
	p.types("what failed?")
	p.press("Enter")
	p.until(rowsOfChats(3) + " && " + queryText + " === ''")
}

func TestSearch_KeepsTheKeyboardAsATextGoesOutOrComesBack(t *testing.T) {
	const send = "/api/send"
	sends := func(p *page, text string) (release func()) {
		release = p.h.front.hold(send)
		p.types(text)
		p.press("Enter")
		p.untilHere("the text is on its way", func() bool { return p.h.front.holding(send) == 1 })
		return release
	}
	t.Run("a text for a task", func(t *testing.T) {
		h := newHub(t)
		p, _, _, _ := h.three()
		p.openTask("one")
		release := sends(p, "go on")
		p.looksFor("ho")
		release()
		p.until(sentNow)
		p.types("ok")
		assert.Equal(t, []string{"hook", ""}, []string{p.str(queryText), p.box()})
	})
	t.Run("a new task", func(t *testing.T) {
		h := newHub(t)
		p, _, _, _ := h.three()
		release := sends(p, "deploy web")
		p.looksFor("on")
		// nothing opens while the text is on its way, so the keyboard stays too
		p.press("Enter")
		assert.Equal(t, []string{"", "query"}, []string{p.title(), p.str(focused)})
		release()
		p.until(sentNow)
		p.types("e")
		assert.Equal(t, "one", p.str(queryText))
		assert.Equal(t, []string{"one"}, p.titles())
	})
	t.Run("an answer that was not delivered", func(t *testing.T) {
		h := newHub(t)
		p, _, _, _ := h.three()
		p.answersInVain()
		p.looksFor("pu")
		p.until("document.getElementById('box').value === 'yes' && !document.getElementById('box').readOnly")
		p.types("sh")
		assert.Equal(t, []string{"push", "yes"}, []string{p.str(queryText), p.box()})
	})
}

func TestSearch_FindsWhatIsFoldedInATask(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	for n := range 3 {
		h.claude("S1").run("stage", "planning", fmt.Sprintf("kernel %d", n))
	}
	for n := range 4 {
		h.adds(store.Entry{View: store.ViewTasks, Task: one, Text: fmt.Sprintf("ask %d", n)})
		h.claude("S1").run("stage", "planning", fmt.Sprintf("later %d", n))
	}
	h.change(func(ctx context.Context, s *store.Store) error { return s.See(ctx, h.window, one, 1e6) })
	p.openTask("one")
	p.until("document.querySelector('#lines .earlier') !== null")
	p.looksFor("kernel")
	assert.Equal(t, "1 of 3", p.str(hitsNow))
}

// adds puts lines of the user into the record that no session is told of.
func (h *hub) adds(entries ...store.Entry) {
	h.t.Helper()
	h.change(func(ctx context.Context, s *store.Store) error {
		for _, e := range entries {
			e.Window, e.Author, e.Kind = h.window, store.AuthorUser, store.KindText
			if _, err := s.Add(ctx, e, nil); err != nil {
				return err
			}
		}
		return nil
	})
}

func TestSearch_LeavesAQuestionDialogAlone(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").permits("touch made.txt", "Create a file")
	p.until(waitsNow)
	p.press("Tab")
	p.until("document.querySelector('#ask form') !== null")
	p.looksFor("1 y")
	p.press("Enter", "ArrowDown", " ")
	assert.Equal(t, []string{"query", "1 y "}, []string{p.str(focused), p.str(queryText)})
	assert.Zero(t, p.count("#ask input:checked"))
	p.rounds()
	assert.Equal(t, "query", p.str(focused))
}

func TestKeys_TheArrowsSwitchTheViewsFromATaskWithoutABox(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").permits("touch made.txt", "Create a file")
	h.review("S2", agtermtest.Review{Cards: []agtermtest.Card{decide(5, "Merge it?", "Yes", "No")}})
	p.until("document.getElementById('attention').textContent.includes('2')")
	for presses, title := range []string{"three", "two"} {
		for _, way := range [][2]string{{"ArrowRight", "to-done"}, {"ArrowLeft", "to-chat"}} {
			for range presses + 1 {
				p.press("Tab")
			}
			p.until(openTitle + " === " + quoted(title) + " && document.getElementById('box').offsetParent === null")
			p.press(way[0])
			p.until(openView + " === " + quoted(way[1]))
			p.click("#to-tasks")
			p.press("Escape")
		}
	}
}
