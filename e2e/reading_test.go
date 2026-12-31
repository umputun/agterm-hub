//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

// expressions about the conversation of the open task
const (
	talkTop  = "document.getElementById('talk').scrollTop"
	talkEnd  = "((t) => t.scrollHeight - t.scrollTop - t.clientHeight < 2)(document.getElementById('talk'))"
	talkSays = "document.getElementById('lines').textContent"
	boxFree  = "!document.getElementById('box').readOnly"
	boxSent  = "document.getElementById('box').value === '' && " + boxFree
	asking   = "document.querySelector('#ask .md') !== null"
	// from its start to its answers, or with its start on top when that is taller than the panel
	askInView = `((ask, at, answers) => ask.height > 0 && ask.top >= at.top - 1 && (ask.top <= at.top + 9 || (answers ?? ask.bottom) <= at.bottom + 1))(
  ...['ask', 'talk'].map((id) => document.getElementById(id).getBoundingClientRect()), document.querySelector('#ask :is(.choice, .field, .row)')?.getBoundingClientRect().top)`
	limitsOpen = "document.getElementById('limits').matches(':popover-open')"
	turnTexts  = "[...document.querySelectorAll('#lines > .turn')].map((n) => n.textContent.trim())"
)

// tall is a text that is higher than the panel.
func tall(start string) string { return start + strings.Repeat("\n\nand more", 40) }

// longTalk opens a task whose session has reported more than the panel can show.
func (p *page) longTalk(title, session string) {
	p.t.Helper()
	c := p.h.claude(session)
	for i := range 18 {
		c.run("stage", "planning", fmt.Sprintf("step %d %s", i, strings.Repeat("long ", 56)))
	}
	p.openTask(title)
	p.until("((t) => t.scrollHeight - t.clientHeight > 400)(document.getElementById('talk'))")
}

// scrolls puts the conversation to a place, 1e6 for its end, and waits until the page has noticed.
func (p *page) scrolls(top int) {
	p.t.Helper()
	p.eval("(top) => { document.getElementById('talk').scrollTop = top; }", top)
	p.quiet()
}

// topOf is how far the first of these elements stands under the top of the panel.
func (p *page) topOf(selector string) float64 {
	p.t.Helper()
	return p.num(fmt.Sprintf("document.querySelector(%s).getBoundingClientRect().top - document.getElementById('talk').getBoundingClientRect().top", quoted(selector)))
}

// oldNews has the page draw the state of now at each of its rounds, whatever happens at the server meanwhile.
func (p *page) oldNews(steps func()) {
	p.t.Helper()
	const state = "/api/state"
	var mu sync.Mutex
	was := map[string]any{}
	p.h.front.edits(state, func(reply map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		if len(was) == 0 {
			maps.Copy(was, reply)
			return
		}
		clear(reply)
		maps.Copy(reply, was)
	})
	defer p.h.front.edits(state, nil)
	p.rounds()
	steps()
}

// sends types a text and sends it.
func (p *page) sends(text string) {
	p.t.Helper()
	p.types(text)
	p.press("Enter")
	p.until(boxSent)
}

// rests ends the turn after a result, so that the hub can close the session.
func (c *claude) rests() {
	c.h.t.Helper()
	c.adds(ended(-1))
	c.listen()
}

// waiting is the mail that a session has not read.
func (h *hub) waiting() (texts []string) {
	h.t.Helper()
	h.settles()
	all, err := h.record.Undelivered(h.t.Context(), h.window)
	require.NoError(h.t, err)
	for _, one := range all {
		texts = append(texts, one.Text)
	}
	return texts
}

// readsAll waits until the record has a line of a task as read.
func (p *page) readsAll(task, line int64) {
	p.t.Helper()
	p.untilHere("the line is read", func() bool { return p.h.task(task).Seen >= line })
}

func TestReading_ATextThatWasTakenRunsTheCommandOfTheUser(t *testing.T) {
	told := filepath.Join(t.TempDir(), "told")
	command := `echo "$AGTERM_HUB_SESSION $AGTERM_HUB_PANE $AGTERM_HUB_CONVERSATION $AGTERM_HUB_TASK" >> '` + told + `'`
	h := newHub(t, setup{settings: map[string]string{"delivered-command": command}})
	p, one, _, _ := h.three()
	c := h.claude("S1")
	p.openTask("one")
	p.sends("go on")
	assert.Contains(t, c.takes(), "go on")
	var got []byte
	h.eventually("the command ran", func() (done bool) {
		got, _ = os.ReadFile(told) // not there before
		return len(got) > 0
	})
	assert.Equal(t, fmt.Sprintf("%s %s %s %d\n", c.session, c.pane, c.conversation, one), string(got))
}

func TestReading_WhatIsBehindTheOpenLimitsWasNotOnScreen(t *testing.T) {
	limits := setup{settings: map[string]string{"limits-command": `echo '{"accounts":[{"name":"one","used":18}]}'`}}
	t.Run("answer", func(t *testing.T) {
		h := newHub(t, limits)
		id := h.work("S1", "one", "app")
		p := h.open(look{width: 1300})
		p.openTask("one")
		p.click("#to-limits")
		p.until(limitsOpen)
		h.claude("S1").run("finish", "All done.")
		p.until(talkSays + ".includes('All done.')")
		p.quiet()
		assert.Less(t, h.task(id).Seen, h.task(id).Result)
		p.press("Escape")
		p.readsAll(id, h.task(id).Result)
	})
	t.Run("question", func(t *testing.T) {
		h := newHub(t, limits)
		h.work("S1", "one", "app")
		p := h.open(look{width: 1300})
		p.openTask("one")
		p.click("#to-limits")
		p.until(limitsOpen)
		h.claude("S1").run("need", "Red?")
		p.until("document.getElementById('ask').textContent.includes('Red?')")
		p.quiet()
		p.types("yes")
		p.press("Enter")
		p.quiet()
		assert.Equal(t, "yes", p.box())
		p.press("Escape")
		p.until("!" + limitsOpen)
		p.press("Enter")
		p.until("document.getElementById('box').value === ''")
	})
}

func TestReading_TheJumpToAReplyTallerThanThePanelLeadsToItsStart(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.longTalk("one", "S1")
	p.scrolls(200)
	h.claude("S1").run("finish", tall("a tall one"))
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.KeepFacts(ctx, store.Facts{Result: h.task(one).Result, Task: one, Data: `{"origin":"","added":false,"began":1,"flew":0,"auto":0,"work":60,"waited":0}`})
	})
	p.until("document.querySelector('.facts') !== null && !document.getElementById('jump-to').hidden")
	p.size(760, 330)
	p.click("#jump-to")
	p.rounds()
	assert.InDelta(t, 8, p.topOf("#lines .result"), 3)
	assert.True(t, p.is("document.querySelector('#lines .result').offsetHeight > document.getElementById('talk').clientHeight"))
	assert.False(t, p.sees("#jump-to"))
}

func TestReading_APictureHasItsPlaceBeforeItIsLoaded(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	p.pastes(1, "")
	p.until("document.querySelectorAll('.shot').length === 1 && " + boxFree)
	release := h.front.hold("/api/image")
	p.sends("look")
	p.reload()
	p.until("document.querySelector('#lines img') !== null")
	size := "((r) => [r.width, r.height])(document.querySelector('#lines img').getBoundingClientRect())"
	before := get[[]float64](p, size)
	assert.Greater(t, before[1], 50.0)
	assert.Zero(t, p.num("document.querySelector('#lines img').naturalWidth"))
	release()
	p.until("document.querySelector('#lines img').naturalWidth > 0")
	assert.Equal(t, before, get[[]float64](p, size))
}

func TestReading_PicturesASessionNamesShowUnderItsWords(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	drawn := func(name string) string {
		path := filepath.Join(h.project("app"), name)
		require.NoError(t, os.WriteFile(path, png, 0o600))
		return path
	}
	h.claude("S1").run("stage", "reviewing", "The bar is new: [the bar]("+drawn("bar.png")+")")
	p.until("[...document.querySelectorAll('#lines .claude:last-child .pics img')].filter((i) => i.naturalWidth).length === 1")
	h.claude("S1").run("need", "Which one? `"+drawn("a.png")+"` "+drawn("b.png"))
	p.until("[...document.querySelectorAll('#ask .pics img')].filter((i) => i.naturalWidth).length === 2")
	p.click("#ask .pics img")
	p.until("document.getElementById('large').open && document.getElementById('large-image').naturalWidth > 0")
}

func TestReading_AResultWaitsForTheUserWhoReadsOlderText(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.longTalk("one", "S1")
	p.scrolls(200)
	h.claude("S1").run("finish", tall("merged as [PR 7](http://example.com/7)"))
	h.claude("S1").rests()
	p.until(talkSays + ".includes('merged as PR 7')")
	p.until("document.querySelector('.task.focus p').textContent.startsWith('merged as PR 7')")
	assert.Equal(t, "New reply ↓", p.text("#jump-to"))
	assert.InDelta(t, 200, p.num(talkTop), 3)
	p.press("Escape")
	p.quiet()
	assert.Contains(t, p.titles(), "one")

	p.openTask("one")
	p.until("document.querySelector('.turn.result') !== null")
	p.quiet()
	assert.Less(t, h.task(one).Seen, h.task(one).Result)
	assert.InDelta(t, 8, p.topOf(".turn.result"), 3)
	p.scrolls(1e6)
	p.readsAll(one, h.task(one).Result)
	p.press("Escape")
	p.until("![...document.querySelectorAll('.task h3')].some((n) => n.textContent === 'one')")
}

func TestReading_NewLinesAreFollowedOnlyFromTheEnd(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.longTalk("one", "S1")
	p.scrolls(1e6)
	c := h.claude("S1")
	c.run("stage", "planning", "the next one")
	p.until(talkSays + ".includes('the next one') && " + talkEnd)
	assert.False(t, p.sees("#jump-to"))
	c.talk(prompt("go", 0), said(strings.Repeat("A long line of words. ", 30), -60))
	p.until("document.querySelector('#lines > :last-child').textContent.startsWith('A long') && " + talkEnd)
	at := int(p.num(talkTop)) - 300
	p.scrolls(at)
	c.run("stage", "planning", "and one more")
	p.until(talkSays + ".includes('and one more')")
	p.rounds()
	assert.InDelta(t, at, p.num(talkTop), 0.5)
	p.click("#jump-to")
	p.until(talkEnd + " && document.getElementById('jump-to').hidden")
}

func TestReading_TypingLeavesTheConversationInPlace(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.longTalk("one", "S1")
	for _, back := range []int{0, 20} {
		p.scrolls(1e6)
		p.scrolls(int(p.num(talkTop)) - back)
		at := p.num(talkTop)
		for _, text := range []string{"a", "b"} {
			p.types(text)
			assert.InDelta(t, at, p.num(talkTop), 0.5, "%d from the end", back)
		}
	}
	p.scrolls(1e6)
	p.press("Shift+Enter", "Shift+Enter", "Shift+Enter")
	p.until(talkEnd)
}

func TestReading_AConversationOpensWithWordsOfTheUser(t *testing.T) {
	h := newHub(t)
	one, _, _ := h.trio()
	c := h.claude("S1")
	for i := range 6 {
		h.change(func(ctx context.Context, s *store.Store) error {
			_, err := s.Add(ctx, store.Entry{Window: h.window, View: store.ViewTasks, Author: store.AuthorUser, Kind: store.KindText,
				Text: fmt.Sprintf("ask %d", i), Task: one}, nil)
			return err
		})
		for _, part := range []string{"a", "b"} {
			c.run("stage", "planning", fmt.Sprintf("reply %d%s", i, part))
		}
	}
	h.sql("UPDATE tasks SET seen = 1000000 WHERE id = ?", one)
	p := h.open()
	p.openTask("one")
	p.until("document.querySelector('.earlier') !== null")
	assert.Equal(t, "ask 3", get[[]string](p, turnTexts)[0])
	for i := range 3 {
		c.run("stage", "planning", "later "+strconv.Itoa(i))
	}
	p.until(turnTexts + ".at(-1) === 'later 2'")
	assert.Equal(t, "ask 3", get[[]string](p, turnTexts)[0])
	assert.Zero(t, p.count(".divider"))
	p.click(".earlier")
	p.until(turnTexts + "[1] === 'ask 0'")
}

func TestReading_AFirstVisitStartsAtTheFirstWordsNotSeen(t *testing.T) {
	t.Run("of the session", func(t *testing.T) {
		h := newHub(t)
		p, _, _, _ := h.three()
		p.longTalk("one", "S1")
		assert.InDelta(t, 8, p.topOf("#lines .turn:nth-child(2)"), 3)
		assert.Zero(t, p.count(".divider"))
	})
	t.Run("of a task with no words of the user", func(t *testing.T) {
		h := newHub(t)
		p, one, _, _ := h.three()
		h.sql("DELETE FROM log WHERE task = ?", one)
		p.longTalk("one", "S1")
		assert.Zero(t, p.count(".turn.you"))
		assert.Less(t, p.num(talkTop), 20.0)
		all := h.lines(one)
		assert.Less(t, h.task(one).Seen, all[len(all)-1].ID)
	})
}

func TestReading_AQuestionLeavesWhatTheUserReadsInPlace(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.longTalk("three", "S3")
	p.scrolls(600)
	before := p.topOf("#lines .turn:nth-child(7)")
	h.claude("S3").run("need", "Push it?\n- one\n- two", "Yes", "No")
	p.until("document.querySelector('#ask .choice') !== null")
	p.quiet()
	assert.InDelta(t, before, p.topOf("#lines .turn:nth-child(7)"), 2)
	assert.Equal(t, "Needs your input ↓", p.text("#jump-to"))
}

func TestReading_TheEndComesBackOnceAQuestionWent(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.longTalk("one", "S1")
	c := h.claude("S1")
	for n, way := range []struct {
		name  string
		leave func()
	}{
		{"in the session", func() { c.run("answered", strconv.FormatInt(h.task(one).Asked, 10)) }},
		{"with a likely answer", func() { p.press("Alt+1", "Enter") }},
		{"in words", func() { p.types("not yet"); p.press("Enter") }},
	} {
		p.scrolls(1e6)
		c.run("need", "Push it?", "Yes", "No")
		p.until(asking + " && " + talkEnd)
		way.leave()
		p.until("!(" + asking + ") && " + boxFree)
		p.quiet()
		assert.True(t, p.is(talkEnd), way.name)
		c.takes()
		c.run("stage", "planning", "after it "+strings.Repeat("long ", 50))
		p.until(fmt.Sprintf("%s.filter((text) => text.includes('after it')).length === %d", turnTexts, n+1))
		assert.True(t, p.is(talkEnd), way.name)
	}
}

func TestReading_ATallQuestionShowsItsStart(t *testing.T) {
	start := func(t *testing.T) (*page, *claude, int64) {
		h := newHub(t)
		p, one, _, _ := h.three()
		p.longTalk("one", "S1")
		p.scrolls(1e6)
		return p, h.claude("S1"), one
	}
	t.Run("and leaves the end", func(t *testing.T) {
		p, c, one := start(t)
		c.run("need", tall("Push it?"), "Yes", "No")
		p.until(asking + " && " + askInView)
		assert.False(t, p.is(talkEnd))
		c.run("answered", strconv.FormatInt(p.h.task(one).Asked, 10))
		p.until("!(" + asking + ") && " + talkEnd)
	})
	t.Run("in place of another tall one", func(t *testing.T) {
		p, c, _ := start(t)
		for _, name := range []string{"Commit it?", "Push it?"} {
			c.run("need", tall(name), "Yes", "No")
			p.until("document.querySelector('#ask .md')?.textContent.startsWith('" + name + "') && " + askInView)
			p.scrolls(int(p.num(talkTop)) + 200)
		}
	})
	t.Run("read before its row shows it", func(t *testing.T) {
		p, c, _ := start(t)
		release := p.h.front.hold("/api/task")
		c.run("stage", "planning", "one more")
		p.untilHere("the task is read", func() bool { return p.h.front.holding("/api/task") > 0 })
		p.oldNews(func() {
			c.run("need", tall("Push it?"), "Yes", "No")
			release()
			p.until(talkSays + ".includes('one more')")
			assert.False(t, p.is(talkSays+".includes('Push it?') || "+asking))
		})
		p.until(asking + " && " + askInView)
	})
}

func TestReading_TheEndComesBackOnceADialogWasAnswered(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.longTalk("one", "S1")
	p.scrolls(1e6)
	h.claude("S1").permits("make build", "Build it")
	p.until("document.querySelector('#ask form') !== null && " + askInView)
	p.press("Alt+Digit1", "Enter")
	p.until("document.querySelector('#ask form') === null && " + boxFree + " && " + talkEnd)
}

func TestReading_AQuestionThatBecameALineIsNoNewReply(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.longTalk("one", "S1")
	p.scrolls(100)
	h.claude("S1").run("need", "Push it?")
	p.until("document.getElementById('jump-to').checkVisibility() && document.getElementById('jump-to').textContent === 'Needs your input ↓'")
	h.claude("S1").run("answered", strconv.FormatInt(h.task(one).Asked, 10))
	p.until(talkSays + ".includes('Push it?')")
	assert.False(t, p.sees("#jump-to"))
}

func TestReading_AQuestionStaysInPlaceWhileLinesComeInAndTheFooterGrows(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.longTalk("one", "S1")
	p.scrolls(1e6)
	h.claude("S1").run("need", "Push it?", "Yes", "No")
	p.until(asking + " && " + askInView)
	for _, text := range []string{"a short one", tall("a tall one")} {
		h.change(func(ctx context.Context, s *store.Store) error {
			_, err := s.Add(ctx, store.Entry{Window: h.window, View: store.ViewTasks, Author: store.AuthorSession, Kind: store.KindSaid, Text: text, Task: one}, nil)
			return err
		})
		p.until(talkSays + ".includes(" + quoted(text[:10]) + ")")
		p.quiet()
		assert.True(t, p.is(askInView+" && "+talkEnd), text[:10])
	}
	p.eval("() => { document.getElementById('footer').style.paddingTop = '60px'; }")
	p.until(askInView + " && " + talkEnd)
}

func TestReading_WhatASessionSaysAtWorkIsALineOfTheConversation(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	c := h.claude("S1")
	p.openTask("one")
	p.until("document.querySelectorAll('#lines .turn').length === 1")
	c.talk(prompt("go", 0), said("**All tests** pass <b id=raw>x</b>", -1))
	p.until("document.querySelector('#lines > :last-child').textContent.startsWith('All tests pass <b')")
	assert.Zero(t, p.count("#raw"))
	p.until("document.querySelector('.task.focus p').innerText.startsWith('All tests pass')")
	assert.NotContains(t, p.text("#about"), "All tests pass")
}

func TestReading_AReplyKeepsItsPlaceAndItsLookWhateverComesAfterIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	c := h.claude("S1")
	p.openTask("one")
	c.talk(prompt("go", 0), said("Preparing the merge", -1))
	p.until(turnTexts + ".at(-1) === 'Preparing the merge'")
	const own = "((n, css) => [n.dataset.id, n.dataset.time, n.className, css.color, css.marginTop, n.offsetHeight])(...[[...document.querySelectorAll('#lines > .turn')][1]].flatMap((n) => [n, getComputedStyle(n)]))"
	before := get[[]any](p, own)

	p.sends("stop")
	p.until(turnTexts + ".at(-1).startsWith('stop')")
	assert.Equal(t, before, get[[]any](p, own), "after a text of the user")
	c.adds(said("Stopped", -2))
	p.until(turnTexts + ".at(-1) === 'Stopped'")
	c.run("stage", "implementing", "fixing it")
	p.until(turnTexts + ".at(-1) === 'fixing it'")
	assert.Equal(t, before, get[[]any](p, own), "after a report")
	texts := get[[]string](p, turnTexts)
	require.Len(t, texts, 5)
	assert.Equal(t, []string{"Preparing the merge", "Stopped", "fixing it"}, []string{texts[1], texts[3], texts[4]})
}

func TestReading_ANewReplyMovesNothingBeforeIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	c := h.claude("S1")
	c.run("stage", "implementing", "on it")
	p.openTask("one")
	p.until(turnTexts + ".length === 2")
	const places = "[document.getElementById('about').offsetHeight, document.querySelector('.turn.claude').getBoundingClientRect().top]"
	const notes = "[...document.querySelectorAll('#lines > .turn.claude')].slice(1).map((n) => n.classList.contains('note'))"
	before, want := get[[]float64](p, places), []bool{}
	c.talk(prompt("go", 0))
	for n, text := range []string{"Short.", strings.Repeat("Words for a second row. ", 4), "- a list", "```\na command\n```"} {
		c.adds(said(text, float64(-1-n)))
		p.until(fmt.Sprintf("document.querySelectorAll('#lines > .turn').length === %d", n+3))
		want = append(want, n > 0)
		assert.Equal(t, want, get[[]bool](p, notes), "only the first one can be an answer")
		assert.Equal(t, before, get[[]float64](p, places), text)
	}
	c.adds(said(strings.Repeat("Many words. ", 60)+"\n\nThe last sentence.", -9))
	p.until(turnTexts + ".at(-1).includes('The last sentence.')")
	assert.True(t, p.is("[...document.querySelectorAll('#lines > .turn, #lines .md')].every((n) => n.scrollHeight <= n.clientHeight + 1)"), "nothing is cut off")
}

func TestReading_AReplyInTheWordsOfTheQuestionOrTheResultShowsOnce(t *testing.T) {
	t.Run("question", func(t *testing.T) {
		h := newHub(t)
		p, _, _, three := h.three()
		c := h.claude("S3")
		c.run("stage", "implementing", "on it")
		c.talk(prompt("go", 0), said("It is ready.", -1))
		h.round()
		c.adds(said("Merge it?", -2))
		h.round()
		require.Len(t, h.entries(store.Filter{Tasks: []int64{three}, Kinds: []string{store.KindSaid}}), 2)
		h.boss.run("offer", strconv.FormatInt(h.asked("and push it").ID, 10), strconv.FormatInt(three, 10))
		c.run("need", "Merge it?")
		p.openTask("three")
		p.until(asking)
		const same = "[...document.querySelectorAll('#ask .md, #lines > .turn')].filter((n) => n.textContent.trim() === 'Merge it?').map((n) => n.closest('#ask') ? 0 : Number(n.dataset.id))"
		assert.Equal(t, []int64{0}, get[[]int64](p, same))
		p.sends("no")
		p.until("document.getElementById('ask').children.length === 0 && [...document.querySelectorAll('#lines > .you')].at(-1).textContent.startsWith('no')")
		for range 2 {
			p.until(turnTexts + ".includes('Merge it?')")
			assert.Equal(t, []int64{h.task(three).Asked}, get[[]int64](p, same))
			assert.Equal(t, 1, p.count("#lines .unsent"))
			assert.Equal(t, []string{"false"}, p.each("#lines .turn.claude:not(:has(.stage)):nth-child(3)", "n.classList.contains('note')"))
			p.reload()
			p.until("document.querySelector('#lines .turn') !== null")
		}
	})
	t.Run("result", func(t *testing.T) {
		h := newHub(t)
		p, one, _, _ := h.three()
		c := h.claude("S1")
		c.talk(prompt("go", 0), said("All done.", -1))
		h.round()
		require.Len(t, h.entries(store.Filter{Tasks: []int64{one}, Kinds: []string{store.KindSaid}}), 1)
		c.run("finish", "All done.")
		p.openTask("one")
		p.until("document.querySelector('#lines .result') !== null")
		assert.Equal(t, []string{"true All done."}, p.each("#lines .claude", "n.classList.contains('result') + ' ' + n.querySelector('.md').textContent.trim()"))
	})
}

func TestReading_TheRecommendedAnswerIsMarkedAndItsMarkIsNotSent(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").run("need", "Push it?\n**Risk**: none\nIt takes a minute.\n- one\n- two", "Yes (Recommended)", "No")
	p.openTask("three")
	p.until("document.querySelectorAll('#ask .choice').length === 2")
	assert.Equal(t, []string{"Yesrecommended", "No"}, p.texts("#ask .choice > span"))
	assert.Equal(t, []string{"P", "P", "UL"}, p.each("#ask .md > *", "n.tagName"))
	p.press("Alt+Digit1")
	assert.Equal(t, "Yes", p.box())
	assert.Equal(t, 1, p.count(".choice.on"))
}

func TestReading_TwoTasksThatLookAlikeLeadToTheirOwnSessions(t *testing.T) {
	h := newHub(t)
	ids := []int64{h.work("S1", "Fix tests", "app"), h.work("S2", "Fix tests", "web")}
	h.front.stand("/api/open-session", answer(http.StatusOK, map[string]any{}))
	p := h.open()
	for i, name := range []string{"app", "web"} {
		p.click(fmt.Sprintf(".project:nth-child(%d) .task", i+1))
		p.until("document.querySelector('.state b')?.textContent === '" + name + "'")
		p.asks("/api/open-session", func() { p.click("#about .jump") })
		p.quiet()
	}
	sent := []int64{}
	for _, one := range h.front.posts("/api/open-session") {
		id, _ := one["task"].(float64)
		sent = append(sent, int64(id))
	}
	assert.Equal(t, ids, sent)
}
