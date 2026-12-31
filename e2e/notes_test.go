//go:build e2e

package e2e

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	askedTexts = "[...document.querySelectorAll('#asked .md')].map((e) => e.textContent.trim().slice(0, 14)).join()"
	mineTexts  = "[...document.querySelectorAll('.mine')].map((m) => m.textContent).join()"
	oneNeeds   = "document.getElementById('attention').textContent.startsWith('1 needs you')"
	cardText   = "document.querySelector('#ask .md')?.textContent.trim()"
)

func paragraphs(text string, count int) string {
	return strings.TrimSpace(strings.Repeat(text+"\n\n", count))
}

// tells has the supervisor say something about an entry: say, note or answer.
func (h *hub) tells(how string, about store.Entry, text string) {
	h.t.Helper()
	h.boss.run(how, strconv.FormatInt(about.ID, 10), text)
}

// slowTimers has the timers of the page of 20 seconds and more wait for passes, until its next load.
func (p *page) slowTimers() {
	p.t.Helper()
	p.eval(`() => {
  const real = window.setTimeout, waits = [];
  let now = 0;
  window.setTimeout = (run, ms = 0, ...args) => ms < 20000 ? real(run, ms, ...args) : waits.push([now + ms, run]);
  window.passes = (ms) => { now += ms; for (const one of waits.filter(([at]) => at <= now)) { waits.splice(waits.indexOf(one), 1); one[1](); } };
}`)
}

// passes lets so much time go by for the slow timers.
func (p *page) passes(seconds int) {
	p.t.Helper()
	p.rounds() // a note is timed as it is drawn
	p.quiet()
	p.eval("(ms) => passes(ms)", seconds*1000)
	p.quiet()
}

func TestNew_ATaskShowsAtOnceInViewAndReachesTheSupervisor(t *testing.T) {
	h := newHub(t)
	for n := range 15 {
		h.work(fmt.Sprintf("S%d", n+1), fmt.Sprintf("task %d", n+1), "app")
	}
	p := h.open()
	p.types("fix it")
	p.press("Enter")
	const last = "[...document.querySelectorAll('#board .task')].at(-1)"
	p.until(boxEmpty + " && " + last + ".querySelector('h3').textContent === 'fix it' && " + last + ".querySelector('.phase.works')?.textContent === 'Assigning'")
	p.until(last + ".getBoundingClientRect().bottom <= document.getElementById('board').getBoundingClientRect().bottom + 9")
	assert.Equal(t, []string{"fix it", store.StateOpen}, []string{h.newest(store.AuthorUser).Text, h.newest(store.AuthorUser).State})
	p.untilHere("the supervisor has it", func() bool { return strings.Contains(strings.Join(h.boss.got(), "\n"), "fix it") })
}

func TestNotes_AQuestionBackStandsOverTheBoxWithoutPicturesOrHTML(t *testing.T) {
	h := newHub(t)
	p := h.open()
	h.tells("say", h.asked("fix it"), "Which **project** <b id=raw>x</b> [a](http://e.example.com) ![i](http://e.example.com/i.png)?")
	p.until("document.querySelector('#asked strong')?.textContent === 'project'")
	assert.Zero(t, p.count("#asked img, #raw"))
	assert.Equal(t, []string{"a http://e.example.com", "i http://e.example.com/i.png"}, p.each("#asked a", "n.textContent + ' ' + n.title"))
}

func TestNotes_LeaveOnceTheyWereSeenAndAQuestionStays(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.slowTimers()
	p.eval("() => { window.focused = false; document.hasFocus = () => window.focused; }")
	about := h.asked("what runs?")
	h.tells("answer", about, "Nothing.")
	h.tells("note", about, "Started.")
	h.tells("say", about, "Which project?")
	const all = "Nothing.,Started.,Which project?"
	p.until(askedTexts + " === " + quoted(all))
	p.passes(60)
	assert.Equal(t, all, p.str(askedTexts))
	p.eval("() => { window.focused = true; dispatchEvent(new Event('focus')); }")
	p.passes(20)
	assert.Equal(t, all, p.str(askedTexts))
	p.passes(11)
	p.until(askedTexts + " === 'Which project?'")
	p.reload()
	p.until(askedTexts + " === 'Which project?'")
}

func TestNotes_ANoteThatWasNeverOnScreenStays(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.slowTimers()
	p.press("Control+j")
	h.tells("note", h.asked("fix it"), "Started.")
	h.claude("S3").run("need", "Push it?")
	p.until(oneNeeds)
	p.press("Tab")
	p.until(openTitle + " === 'three'")
	p.passes(31)
	assert.Empty(t, h.front.posts("/api/hide-said"))
	p.press("Escape")
	p.until(askedTexts + " === 'Started.'")
}

func TestNotes_AnAnswerThatWasNeverOnScreenStaysNews(t *testing.T) {
	h := newHub(t)
	h.work("S3", "three", "app")
	h.answered("what waits?", "A review.")
	p := h.open()
	p.press("Control+j")
	p.click(".chat-row")
	const news = "document.getElementById('new-count').textContent"
	p.until("!!document.querySelector('.reply') && " + news + " === ''")
	h.tells("answer", h.asked("what runs?"), "Nothing.")
	h.claude("S3").run("need", "Push it?")
	p.until(oneNeeds + " && " + news + " === '1'")
	p.press("Tab")
	p.until(openTitle + " === 'three'")
	p.quiet()
	assert.Equal(t, "1", p.str(news))
	p.press("Escape")
	p.until("document.getElementById('asked').textContent.includes('Nothing.') && " + news + " === ''")
	p.rounds()
	p.reload()
	p.until("document.getElementById('asked').textContent.includes('Nothing.')")
	assert.Empty(t, p.str(news))
}

func TestNotes_ALongOneIsNotSeenWhenTheOneBeforeItLeaves(t *testing.T) {
	h := newHub(t)
	p := h.open(look{height: 420})
	p.slowTimers()
	about := h.asked("fix it")
	h.tells("note", about, paragraphs("first", 12))
	p.until("document.querySelectorAll('#asked .md').length === 1")
	p.eval("document.getElementById('asked').scrollTop = 9999")
	p.quiet()
	h.tells("note", about, paragraphs("other", 12))
	p.until("document.querySelectorAll('#asked .md').length === 2")
	p.passes(31)
	p.until("document.querySelectorAll('#asked .md').length === 1 && document.querySelector('#asked p').textContent === 'other'")
	assert.Zero(t, p.num("document.getElementById('asked').scrollTop"))
	p.passes(31)
	assert.Equal(t, 1, p.count("#asked .md"))
	p.eval("document.getElementById('asked').scrollTop = 9999")
	p.passes(31)
	p.until("document.querySelector('#asked .md') === null")
}

func TestNotes_ALongOneThatTakesThePlaceOfAnotherOpensAtItsStart(t *testing.T) {
	h := newHub(t)
	p := h.open(look{height: 420})
	about := h.asked("fix it")
	h.tells("note", about, paragraphs("first", 20))
	p.until("document.querySelectorAll('#asked p').length === 20")
	p.eval("document.getElementById('asked').scrollTop = 9999")
	p.noNews(func() {
		h.post("/api/hide-said", map[string]any{"entry": h.newest(store.AuthorClaude).ID})
		h.tells("note", about, paragraphs("other", 12))
	})
	p.until("document.querySelectorAll('#asked p').length === 12")
	assert.Zero(t, p.num("document.getElementById('asked').scrollTop"))
}

func TestNotes_AQuestionTypedInTasksIsAnsweredThereAndOpensInChat(t *testing.T) {
	h := newHub(t)
	p := h.open(look{height: 420})
	p.types("what runs?")
	p.press("Enter")
	p.until("document.querySelector('.task h3')?.textContent === 'what runs?'")
	about := h.newest(store.AuthorUser)
	h.tells("answer", about, "**Nothing** runs.")
	h.boss.run("done", strconv.FormatInt(about.ID, 10))
	for n := range 8 {
		h.answered(fmt.Sprintf("and later %d?", n), "Nothing.\n\nStill nothing.")
	}
	p.until("document.querySelector('#asked strong')?.textContent === 'Nothing' && !document.querySelector('.task')")
	assert.Equal(t, "agterm-hub", p.text("#name"))
	p.eval("window.link = document.querySelector('#asked .tool')")
	p.rounds()
	assert.True(t, p.is("window.link.isConnected"))
	p.quiet()
	p.types("half a task")
	p.click("#asked .tool")
	assert.Equal(t, []string{"Chat", ""}, []string{p.text("#name"), p.box()})
	p.until(mineTexts + " === 'what runs?'")
	assert.True(t, p.is("((q, d) => q.top >= d.top - 1 && q.bottom <= d.bottom)(document.querySelector('.mine').getBoundingClientRect(), document.getElementById('dialogue').getBoundingClientRect())"))
	p.press("Control+j")
	assert.Equal(t, []string{"half a task", "Nothing"}, []string{p.box(), p.text("#asked strong")})
}

func TestNotes_EachAnswerOpensItsOwnQuestion(t *testing.T) {
	h := newHub(t)
	p := h.open(look{height: 420})
	first, work, last := h.asked("what runs?"), h.asked("do it"), h.asked("what waits?")
	h.tells("answer", first, "Looking.")
	h.tells("answer", last, "One review.")
	h.tells("say", work, "Which project?")
	h.tells("answer", first, "Nothing runs.")
	p.until("document.querySelectorAll('#asked .md').length === 4")
	assert.Equal(t, []string{"Looking.", "One review.", "Open in Chat", "Which project?", "Nothing runs.", "Open in Chat"}, p.each("#asked .answers > *", "n.textContent.trim()"))
	for n, question := range []string{"what waits?", "what runs?"} {
		p.click(fmt.Sprintf("#asked .tool >> nth=%d", n))
		p.until(mineTexts + " === " + quoted(question))
		p.press("Control+j")
	}
}

func TestAnswer_TabGoesToTheQuestionAndTheAnswerToItsSession(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").run("need", "Push it?")
	p.until(oneNeeds)
	p.press("Tab")
	assert.Equal(t, []string{"three", "To · app · three"}, []string{p.title(), p.bound()})
	p.until(cardText + " === 'Push it?'")
	p.types("yes")
	p.press("Enter")
	p.until(boxEmpty)
	assert.Contains(t, h.claude("S3").takes(), "yes")
	assert.NotContains(t, h.claude("S1").takes()+h.claude("S2").takes(), "yes")
}

func TestAnswer_NeverGoesToAQuestionTheUserDidNotSee(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S3").run("need", "Commit it?")
	p.until("!document.getElementById('attention').hidden")
	p.press("Tab")
	p.until(cardText + " === 'Commit it?'")
	p.quiet()
	p.types("yes")
	p.noNews(func() {
		h.claude("S3").run("need", "Push to master?")
		p.press("Enter")
		p.until("document.getElementById('said').textContent.includes('new question')")
		assert.Equal(t, "yes", p.box())
	})
	assert.NotContains(t, h.claude("S3").takes(), "yes")
	p.until(cardText + " === 'Push to master?'")
	p.quiet()
	p.press("Enter")
	p.until(boxEmpty)
	assert.Contains(t, h.claude("S3").takes(), "yes")
}

func TestAnswer_NeverGoesToAQuestionHeldBackBySelectedText(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.size(560, 700)
	h.claude("S3").run("need", "Commit it?")
	p.until("!document.getElementById('attention').hidden")
	p.press("Tab")
	p.until(cardText + " === 'Commit it?'")
	at := get[[2]float64](p, "((r) => [r.x + 8, r.y + 8])(document.querySelector('#ask .md p').getBoundingClientRect())")
	require.NoError(t, p.Mouse().Dblclick(at[0], at[1]))
	assert.NotEmpty(t, p.str("String(getSelection())"))
	h.claude("S3").run("need", "Push to master?")
	p.rounds()
	assert.Equal(t, "Commit it?", p.str(cardText))
	p.noNews(func() {
		p.types("yes")
		p.press("Enter")
		p.until("document.getElementById('said').textContent.includes('new question')")
	})
	assert.Equal(t, "yes", p.box())
	assert.NotContains(t, h.claude("S3").takes(), "yes")
}

func TestAnswer_ABegunOneIsNotMovedToTheNextQuestion(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	for _, session := range []string{"S1", "S3"} {
		h.claude(session).run("need", "Push it?")
	}
	p.until("document.getElementById('attention').textContent.startsWith('2 need you')")
	p.openTask("one")
	p.quiet()
	p.types("not yet")
	for _, way := range []func(){func() { p.press("Tab") }, func() { p.click("#attention") }} {
		p.press("Control+j")
		way()
		assert.Equal(t, []string{"", "three"}, []string{p.box(), p.title()})
		p.openTask("one")
		assert.Equal(t, "not yet", p.box())
	}
	p.quiet()
	p.press("Enter")
	p.until(boxEmpty)
	assert.Contains(t, h.claude("S1").takes(), "not yet")
	assert.NotContains(t, h.claude("S3").takes(), "not yet")
}

func TestBox_APressWhileATaskLoadsSendsNothingTheUserTurnedToSince(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.press("Control+j")
	p.types("a question not sent")
	p.press("Control+j")
	p.openTask("one")
	p.types("go on")
	for _, chat := range []bool{true, false} {
		p.press("Control+j")
		p.quiet()
		release := h.front.hold("/api/task")
		p.press("Control+j", "Enter")
		p.untilHere("the task is asked for", func() bool { return h.front.holding("/api/task") > 0 })
		if chat {
			p.press("Control+j")
		} else {
			p.click(".task >> text=three")
		}
		release()
		p.quiet()
		assert.Empty(t, h.front.posts("/api/send"))
		if chat {
			assert.Equal(t, "a question not sent", p.box())
			p.press("Control+j")
			p.quiet()
		}
	}
	assert.Equal(t, []string{"three", ""}, []string{p.title(), p.box()})
	p.openTask("one")
	p.quiet()
	p.press("Enter")
	p.until(boxEmpty)
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, "go on", sent.Text)
	assert.Equal(t, one, sent.Task)
	assert.Len(t, h.front.posts("/api/send"), 1)
}

func TestBox_ARefusedTextSurvivesAReload(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	p.noNews(func() {
		p.types("y")
		h.claude("S1").run("need", "Push it?")
		p.types("es")
		p.press("Enter")
		p.until("document.getElementById('said').textContent.includes('new question')")
	})
	p.reload()
	p.until("document.getElementById('box').value === 'yes'")
}
