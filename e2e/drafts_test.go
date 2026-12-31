//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"testing"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	draftAt  = "/api/draft"
	readable = "!document.getElementById('box').readOnly"
	sayings  = "document.getElementById('said').textContent"
)

func ofChat(chat int64) func(url.Values) bool {
	return func(q url.Values) bool { return q.Get("chat") == strconv.FormatInt(chat, 10) }
}

func anyQuery(url.Values) bool { return true }

func (h *hub) twoChats() (first, second int64) {
	h.t.Helper()
	return h.answered("what runs?", "Nothing."), h.answered("what waits?", "Two reviews.")
}

// keeps puts texts into boxes, as the page saved them before.
func (h *hub) keeps(drafts ...store.Draft) {
	h.t.Helper()
	h.change(func(ctx context.Context, s *store.Store) error {
		for _, d := range drafts {
			d.Window = h.window
			if err := s.SaveDraft(ctx, d); err != nil {
				return err
			}
		}
		return nil
	})
}

// loads has the server look as if it had only just begun: without its rows when bare, until the returned call.
func (h *hub) loads(bare bool) (ready func()) {
	h.front.edits(stateAt, func(reply map[string]any) {
		reply["ready"] = false
		if bare {
			for _, list := range []string{"tasks", "completed", "events"} {
				reply[list] = []any{}
			}
		}
	})
	return func() { h.front.edits(stateAt, nil) }
}

func TestLate_ALookAtTheChatBeforeLeavesTheOpenOneAlone(t *testing.T) {
	h := newHub(t)
	first, second := h.twoChats()
	p := h.open()
	p.readsChat(second)
	p.until("document.querySelector('.reply')?.textContent.trim() === 'Two reviews.'")
	late := h.late(stateAt, func(q url.Values) bool { return ofChat(first)(q) || ofChat(second)(q) }, true)
	p.click(".chat-row >> text=what runs?")
	p.untilHere("the first chat is asked for", func() bool { return late.of(first) != nil })
	p.click(".chat-row >> text=what waits?")
	h.answered("what failed?", "One.")
	late.of(first).goes()
	p.until(rowsOfChats(3))
	assert.False(t, p.is("document.getElementById('chat').inert"))
	assert.Equal(t, "Two reviews.", p.text(".reply"))
}

// of is a held look at a chat, nil for none.
func (l *lateReplies) of(chat int64) *lateReply {
	for _, one := range l.held() {
		if ofChat(chat)(one.query) {
			return one
		}
	}
	return nil
}

func TestLate_ALookAtATaskNeverReplacesANewerOne(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	p.quiet()
	late := h.late("/api/task", anyQuery)
	for _, text := range []string{"First report", "Second report"} {
		before := len(late.held())
		h.claude("S1").run("stage", "implementing", text)
		assert.Contains(t, p.gets(late, before+1).body, text)
	}
	held := late.held()
	require.NotContains(t, held[0].body, "Second report")
	for _, one := range []*lateReply{held[len(held)-1], held[0]} {
		one.goes()
		<-one.gone
		p.rounds()
		assert.Contains(t, p.str("document.getElementById('lines').textContent"), "Second report")
	}
}

func TestLate_ARoundNeverBringsBackWhatANewerOneTookAway(t *testing.T) {
	h := newHub(t)
	first, _ := h.twoChats()
	p := h.atChats(2)
	one := false
	late := h.late(stateAt, func(url.Values) bool { was := one; one = true; return !was })
	held := p.gets(late, 1)
	h.change(func(ctx context.Context, s *store.Store) error { return s.ClearChat(ctx, h.window, first) })
	// any press that asks for a round of its own
	p.press("Control+f", "w", "Backspace")
	p.until(rowsOfChats(1))
	h.late(stateAt, anyQuery)
	p.getsLate(held)
	assert.Equal(t, "what waits?", p.str(chatsNow))
}

func TestLate_AnAnswerThatCameWhileTheUserLookedElsewhereIsThereAsHeReturns(t *testing.T) {
	h := newHub(t)
	first, second := h.twoChats()
	p := h.open()
	p.readsChat(first)
	held := p.gets(h.late(stateAt, ofChat(first), true), 1)
	h.answered("and now?", "One session.", first)
	h.late(stateAt, ofChat(second))
	p.click(".chat-row >> text=what waits?")
	p.getsLate(held)
	asked := 0
	h.late(stateAt, func(q url.Values) bool {
		if ofChat(first)(q) {
			asked++
		}
		return asked != 1
	})
	p.click(".chat-row >> text=what runs?")
	p.until(dialogueAt + ".textContent.includes('One session.')")
}

func TestDraft_EachChatKeepsItsOwn(t *testing.T) {
	h := newHub(t)
	first, _ := h.twoChats()
	p := h.atChats(2)
	p.types("a new one")
	p.click(".chat-row >> text=what runs?")
	p.types("and tests?")
	p.click(".chat-row >> text=what waits?")
	assert.Equal(t, []string{"", "Draft: and tests?"}, []string{p.box(), p.text(".chat-row .held")})
	p.press("Escape")
	assert.Equal(t, "a new one", p.box())
	p.savesPlace(func(at *store.Place) { at.View = store.ViewChat })
	p.reload()
	p.until(rowsOfChats(2) + " && document.getElementById('box').value === 'a new one'")
	p.quiet()
	p.click(".chat-row >> text=what runs?")
	assert.Equal(t, "and tests?", p.box())
	p.press("Enter")
	p.until(sentNow)
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, []any{"and tests?", first}, []any{sent.Text, sent.Chat})
	p.press("Escape")
	assert.Equal(t, "a new one", p.box())
}

func TestDraft_NothingIsSavedOverTextsThatAreNotLoadedYet(t *testing.T) {
	h := newHub(t)
	first, second := h.twoChats()
	h.keeps(store.Draft{View: store.ViewTasks, Text: "a task"}, store.Draft{View: store.ViewChat, Text: "a new one"},
		store.Draft{View: store.ViewChat, Chat: first, Text: "and tests?"}, store.Draft{View: store.ViewChat, Chat: second, Text: "since when?"})
	ready := h.loads(false)
	p := h.atChats(2)
	p.press("ArrowUp", "ArrowUp", "ArrowDown")
	p.until("document.querySelector('#chat h2')?.textContent === 'what waits?' && " + readable)
	assert.Equal(t, []string{"since when?", "Draft: and tests?"}, []string{p.box(), p.text(".chat-row .held")})
	p.types(" and why?")
	p.press("Control+c", "1")
	p.until("document.querySelector('#stopping .err')?.textContent === 'Send or clear the text in the box first' && " + readable)
	p.press("Escape", "Escape")
	assert.Equal(t, "a new one", p.box())
	p.press("Control+j")
	assert.Equal(t, "a task", p.box())
	p.types(" or two")
	p.press("Control+j", "Control+j")
	assert.Equal(t, "a task or two", p.box())
	ready()
	p.quiet()
	assert.Equal(t, map[int64]string{0: "a new one", first: "and tests?", second: "since when? and why?"}, h.drafts(store.ViewChat))
	assert.Equal(t, "a task or two", h.draft(store.ViewTasks, 0, 0))
}

// loading is a page whose task S1 is open, with a text in its box, while the server has no rows yet.
func (h *hub) loading() (p *page, task int64, ready func()) {
	h.t.Helper()
	task = h.work("S1", "Colors of the list", "app")
	h.keeps(store.Draft{View: store.ViewTasks, Text: "use blue", Task: task, Conversation: h.task(task).Conversation}, store.Draft{View: store.ViewTasks, Text: "a new one"})
	h.change(func(ctx context.Context, s *store.Store) error {
		at := store.NewPlace(h.window)
		at.Task = task
		return s.SavePlace(ctx, at)
	})
	ready = h.loads(true)
	p = h.open()
	p.until("document.getElementById('box').value === 'use blue'")
	return p, task, ready
}

func TestDraft_ATextForATaskWaitsForTheRowOfThatTask(t *testing.T) {
	h := newHub(t)
	p, task, ready := h.loading()
	assert.Equal(t, "To · its task is still loading", p.text("#to"))
	p.press("End")
	p.types(" or green")
	p.press("Enter")
	p.until(sayings + " === 'The task of this text is still loading' && " + readable)
	p.press("Control+j", "Control+j")
	assert.Equal(t, "use blue or green", p.box())
	ready()
	p.until("document.querySelector('#to').textContent.endsWith('Colors of the list') && " + readable)
	assert.Equal(t, "use blue or green", p.box())
	p.press("Enter")
	p.until(sentNow)
	assert.Contains(t, h.claude("S1").takes(), "use blue or green")
	assert.Equal(t, task, h.newest(store.AuthorUser).Task)
}

func TestDraft_ControlNLeavesATextAtATaskThatIsNotLoadedYet(t *testing.T) {
	h := newHub(t)
	p, _, ready := h.loading()
	p.press("Control+n")
	assert.Equal(t, "a new one", p.box())
	assert.Contains(t, p.attr("#send", "title"), "Start new task")
	ready()
	p.until("document.querySelector('.task .held')?.textContent === 'Draft: use blue' && " + readable)
	p.quiet()
	assert.Equal(t, []string{"", "a new one"}, []string{p.title(), p.box()})
	p.openTask("Colors of the list")
	assert.Equal(t, "use blue", p.box())
}

func TestDraft_NothingIsTypedOverATextBeforeThePageHasIt(t *testing.T) {
	h := newHub(t)
	h.keeps(store.Draft{View: store.ViewTasks, Text: "a task"})
	release := h.front.hold(stateAt)
	one, err := pages.take(kind{})
	require.NoError(t, err)
	require.NoError(t, one.SetViewportSize(1100, 760))
	p := &page{tab: one, t: t, h: h}
	t.Cleanup(p.back)
	_, err = p.Goto(h.address(), playwright.PageGotoOptions{WaitUntil: playwright.WaitUntilStateCommit})
	require.NoError(t, err)
	h.eventually("the page asks for its texts", func() bool { return h.front.holding(stateAt) > 0 })
	p.types("x")
	release()
	p.until("document.getElementById('box').value === 'a task' && " + readable)
	p.press("End")
	p.types("!")
	assert.Equal(t, "a task!", p.box())
}

func TestDraft_ATextTakenBackLeavesTheOneKeptForAnotherChat(t *testing.T) {
	h := newHub(t)
	first, second := h.twoChats()
	h.failed("lost", second)
	p := h.open()
	p.readsChat(first)
	h.front.stand(draftAt, broken)
	p.types("and tests?")
	p.click(".chat-row >> text=what waits?")
	h.front.stand(draftAt, nil)
	p.click(".why .tool")
	p.until("document.getElementById('box').value === 'lost' && " + readable)
	p.click(".chat-row >> text=what runs?")
	assert.Equal(t, "and tests?", p.box())
}

// failed is a text in a chat that did not go out.
func (h *hub) failed(text string, chat int64) {
	h.t.Helper()
	h.change(func(ctx context.Context, s *store.Store) error {
		_, err := s.Add(ctx, store.Entry{Window: h.window, View: store.ViewChat, Author: store.AuthorUser, Kind: store.KindText, Text: text,
			State: store.StateFailed, Reason: "no", Chat: chat}, nil)
		if err != nil {
			return fmt.Errorf("keep a text that failed: %w", err)
		}
		return nil
	})
}

func TestDraft_TheErrorOfOneThatWasNotSavedOutlastsAFailedRound(t *testing.T) {
	h := newHub(t)
	p := h.open()
	h.front.stand(draftAt, broken)
	p.types("a")
	p.until(sayings + ".startsWith('Draft not saved')")
	h.front.stand(stateAt, broken)
	p.rounds()
	h.front.stand(stateAt, nil)
	p.rounds()
	assert.Contains(t, p.said(), "Draft not saved")
	h.front.stand(draftAt, nil)
}

func TestKeys_WorkWhileTheFirstStateIsNotHere(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open()
	h.front.stand(stateAt, broken)
	p.reload()
	p.until(sayings + ".startsWith('Cannot refresh')")
	p.press("ArrowUp", "Escape", "Control+f", "o", "Escape")
	p.click("#to-done")
	p.click("#to-tasks")
	h.front.stand(stateAt, nil)
	p.until("document.querySelectorAll('.event').length === 1 && " + sayings + " === ''")
}
