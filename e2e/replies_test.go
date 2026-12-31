//go:build e2e

package e2e

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	sentOut  = "document.getElementById('box').value === '' && !document.getElementById('box').readOnly"
	talkEnds = "((talk) => talk.scrollHeight - talk.scrollTop - talk.clientHeight < 2)(document.getElementById('talk'))"
	// the question is on screen from its start to its answers, or with its start on top when it is taller than the panel
	askSeen = `((ask, at, answers) => ask.height > 0 && ask.top >= at.top - 1 && (ask.top <= at.top + 9 || (answers ?? ask.bottom) <= at.bottom + 1))(
  ...['ask', 'talk'].map((id) => document.getElementById(id).getBoundingClientRect()), document.querySelector('#ask :is(.choice, .field, .row)')?.getBoundingClientRect().top)`
)

// sentReply is a text of the user on its way to a task, with the question it answers.
type sentReply struct {
	text       string
	task, need int64
}

// replies are the texts of the user that wait for their sessions.
func (h *hub) replies() []sentReply {
	h.t.Helper()
	h.settles()
	all, err := h.record.Undelivered(h.t.Context(), h.window)
	require.NoError(h.t, err)
	res := []sentReply{}
	for _, one := range all {
		if one.Kind == store.MailUser {
			res = append(res, sentReply{one.Text, *one.Task, one.Need})
		}
	}
	return res
}

// asksFor waits until the open task shows a question.
func (p *page) asksFor(words string) {
	p.t.Helper()
	p.until("document.querySelector('#ask .md')?.textContent.trim() === " + quoted(words))
}

// scrollsUp leaves the end of a conversation, which then follows nothing.
func (p *page) scrollsUp() {
	p.t.Helper()
	p.eval("document.getElementById('talk').scrollTop = 100")
}

func TestPick_IsForTheQuestionItWasPickedAt(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	p.isAsked("S3", "Push it?", "Yes")
	p.press("Alt+Digit1")
	h.claude("S3").run("need", "Delete it?", "No")
	p.asksFor("Delete it?")
	assert.Equal(t, []string{"", ""}, []string{p.box(), p.str(picked)})
	p.press("Alt+Digit1", "Enter")
	p.until(sentOut)
	assert.Equal(t, []sentReply{{"No", three, h.task(three).Asked}}, h.replies())
}

func TestPick_StaysAtItsTaskAndGoesWithItsQuestion(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.claude("S2").run("need", "Delete it?")
	h.claude("S1").run("need", "Push it?", "Yes")
	p.openTask("one")
	p.waitFor("#ask .choice")
	p.press("Alt+Digit1")
	for want, leave := range map[string]func(){"three": func() { p.openTask("three") }, "": func() { p.press("Escape") }} {
		leave()
		assert.Equal(t, []string{want, ""}, []string{p.title(), p.box()})
		assert.Zero(t, p.count(".task .held"), "a pick is no draft")
		p.openTask("one")
		p.waitFor("#ask .choice.on")
		assert.Equal(t, "Yes", p.box())
	}
	p.openTask("three")
	h.claude("S1").run("need", "Remove it?", "Yes")
	p.until("document.getElementById('board').textContent.includes('Remove it?')")
	p.openTask("one")
	assert.Empty(t, p.box())
	p.waitFor("#ask .choice")
	assert.Equal(t, []string{"", ""}, []string{p.box(), p.str(picked)})
	p.press("Alt+Digit1", "Enter")
	p.until(sentOut)
	assert.Equal(t, []sentReply{{"Yes", one, h.task(one).Asked}}, h.replies())
}

func TestPick_IsNotKeptForLater(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.isAsked("S1", "Push it?", "yes", "no")
	p.quiet()
	p.press("Alt+Digit1")
	assert.Equal(t, "yes", p.box())
	p.click("#to-chat")
	p.click("#to-tasks")
	assert.Empty(t, p.box())
	p.quiet()
	all, err := h.record.Drafts(t.Context(), h.window)
	require.NoError(t, err)
	for _, one := range all {
		assert.Empty(t, one.Text)
	}
}

func TestPick_IsNotSentOnceItsQuestionWentOrChanged(t *testing.T) {
	for name, change := range map[string]func(c *claude, need int64) (refused string){
		"it went": func(c *claude, need int64) string {
			c.run("answered", strconv.FormatInt(need, 10))
			return "Not sent. The question went away"
		},
		"it changed": func(c *claude, _ int64) string {
			c.run("need", "Delete it?", "yes", "no")
			return "Not sent. The task has a new question"
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			p, one, _, _ := h.three()
			p.isAsked("S1", "Push it?", "yes", "no")
			p.press("Alt+Digit1")
			p.noNews(func() {
				refused := change(h.claude("S1"), h.task(one).Need)
				p.press("Enter")
				p.until("document.getElementById('said').innerText.startsWith('Not sent')")
				assert.Equal(t, refused, p.said())
			})
			p.until(sentOut)
			p.press("Enter")
			p.quiet()
			assert.Empty(t, p.box())
			assert.Empty(t, h.replies())
		})
	}
}

func TestReply_WordsTheUserTypedStayWhenTheirQuestionGoesAndAPickDoesNot(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	for _, own := range []bool{false, true} {
		for _, review := range []bool{false, true} {
			p.isAsked("S1", "Push it?", "yes", "no")
			p.quiet()
			left, said := "", "The question went away. Your pick was not sent"
			if own {
				left, said = "no", "The question went away. Your text stays in the box"
				p.types(left)
			}
			// over words of the user's own it picks nothing, also when they are the same as a likely answer
			p.press("Alt+Digit1")
			id := ""
			if review {
				id = h.review("S1", agtermtest.Review{Title: "Look at this"})
			} else {
				h.claude("S1").run("answered", strconv.FormatInt(h.task(one).Need, 10))
			}
			p.until("document.querySelectorAll('button.choice').length === 0")
			assert.Equal(t, []string{left, said}, []string{p.box(), p.said()})
			if review {
				h.app.EndReview(id, false)
				h.claude("S1").run("answered", strconv.FormatInt(h.task(one).Need, 10))
			}
			p.until("document.getElementById('attention').hidden && document.querySelector('footer #box').checkVisibility()")
			assert.Equal(t, left, p.box())
			p.press("Control+u", "Escape")
		}
	}
}

func TestReply_NeverAnswersTheQuestionThatReplacedItsOwn(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.isAsked("S3", "Push it?", "Yes")
	p.types("Yes")
	h.claude("S3").run("need", "Delete it?", "Yes")
	p.asksFor("Delete it?")
	p.openTask("three")
	require.NoError(t, p.Keyboard().Down("Enter"))
	p.until("document.getElementById('said').innerText.includes('new question') && !document.getElementById('box').readOnly")
	require.NoError(t, p.Keyboard().Down("Enter"))
	p.quiet()
	assert.Equal(t, "Yes", p.box(), "a held Enter is one press")
	assert.Empty(t, h.replies())
	require.NoError(t, p.Keyboard().Up("Enter"))
}

func TestReply_StaysAtItsTaskUnderAReview(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	p.isAsked("S3", "Push it?", "Yes")
	p.types("Yes")
	id := h.review("S3", agtermtest.Review{Title: "Look at this"})
	p.until("document.getElementById('ask').textContent.includes('Open review')")
	p.openTask("one")
	assert.Empty(t, p.box())
	p.openTask("three")
	assert.Equal(t, "Yes", p.box())
	p.press("Enter")
	p.until("document.getElementById('said').innerText.includes('A review page waits for you there')")
	assert.Equal(t, "Yes", p.box())
	assert.Empty(t, h.replies())
	h.app.EndReview(id, false)
	p.asksFor("Push it?")
	p.press("Enter")
	p.until(sentOut)
	assert.Equal(t, []sentReply{{"Yes", three, h.task(three).Asked}}, h.replies())
}

func TestReply_BegunBeforeTheQuestionCameAnswersItOnlyOnceThatWasSeen(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.claude("S2").run("need", "Delete it?")
	p.openTask("three")
	p.types("yes")
	h.claude("S3").run("need", "Push it?", "Yes", "No")
	p.waitFor("#ask #box")
	p.openTask("two")
	assert.Empty(t, p.box())
	p.openTask("three")
	p.asksFor("Push it?")
	assert.Equal(t, "yes", p.box())
	p.press("Enter")
	p.until("document.getElementById('said').innerText.includes('new question') && !document.getElementById('box').readOnly")
	assert.Equal(t, "yes", p.box())
	assert.Empty(t, h.replies())
	p.press("Enter")
	p.until(sentOut)
	assert.Equal(t, []sentReply{{"yes", three, h.task(three).Asked}}, h.replies())
}

func TestReply_AnEnterBeforeTheQuestionWasDrawnOnlyShowsIt(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.claude("S3").run("need", "Push it?", "Yes", "No")
	p.until("!document.getElementById('attention').hidden")
	release := h.front.hold("/api/task")
	p.openTask("three")
	p.types("yes")
	p.press("Enter")
	p.untilHere("the question is asked for", func() bool { return h.front.holding("/api/task") > 0 })
	release()
	p.until("document.getElementById('said').innerText.includes('new question') && !document.getElementById('box').readOnly")
	assert.Equal(t, "yes", p.box())
	assert.Empty(t, h.replies())
	p.waitFor("#ask #box")
	p.press("Enter")
	p.until(sentOut)
	assert.Equal(t, []sentReply{{"yes", three, h.task(three).Asked}}, h.replies())
}

func TestReply_UnderADialogStaysAtItsTask(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S2").run("need", "Delete it?")
	h.claude("S3").run("need", "Push it?", "Yes", "No")
	c := h.claude("S3")
	c.shows("Which file?\n> \n", true)
	p.openTask("three")
	p.waitFor(".task.focus .answer-there")
	p.types("yes")
	c.shows(idleScreen, false)
	p.waitFor("#ask #box")
	p.openTask("two")
	assert.Empty(t, p.box())
	p.openTask("three")
	assert.Equal(t, "yes", p.box())
}

func TestQuestion_ThatCameWhileTheUserReadAboveIsBroughtIntoView(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.size(1291, 520)
	p.fillsTalk("one")
	p.scrollsUp()
	h.claude("S1").permits("touch made.txt", "Create an empty file")
	p.until(formOn + " && document.getElementById('jump-to').textContent === 'Needs your input ↓'")
	p.press("Alt+Digit1")
	assert.True(t, p.is(askSeen))
	assert.Empty(t, get[[]string](p, ticked), "the press only shows it")
	for _, bring := range []func(){func() { p.press("Tab") }, func() { p.click("#jump-to") }} {
		p.scrollsUp()
		p.until("!document.getElementById('jump-to').hidden")
		bring()
		p.until(askSeen + " && document.getElementById('jump-to').hidden")
	}
	assert.Empty(t, h.typed("S1"))
}

func TestPick_NotInAQuestionOutOfSight(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.fillsTalk("one")
	p.scrollsUp()
	h.claude("S1").run("need", "Push it?", "Yes", "No")
	p.until("document.querySelector('#ask .choice') !== null && !document.getElementById('jump-to').hidden")
	p.press("Alt+Digit1")
	assert.Empty(t, p.box())
	assert.True(t, p.is(askSeen))
	p.press("Alt+Digit1")
	assert.Equal(t, "Yes", p.box())
}

func TestQuestion_ThatIsReplacedStaysInSightWithItsBox(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.fillsTalk("one")
	p.isAsked("S1", "Commit it?", "Yes", "No")
	p.eval("document.getElementById('talk').scrollTop = 1e6")
	p.types("ye")
	h.claude("S1").run("need", "Push to master?", "Yes", "No")
	p.asksFor("Push to master?")
	p.quiet()
	assert.True(t, p.is(askSeen))
	assert.True(t, p.sees("#ask #box"))
	p.openTask("two")
	assert.Empty(t, p.box())
	p.openTask("one")
	assert.Equal(t, "ye", p.box())
}

func TestQuestion_ThatWasReadIsNoNewsTheNextTime(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	p.isAsked("S3", "Push it?", "Yes", "No")
	p.untilHere("it is read", func() bool { return h.task(three).Seen >= h.task(three).Asked })
	p.press("Escape")
	p.until("document.querySelectorAll('.task.needs').length === 1 && document.querySelectorAll('.task.new').length === 0")
}

func TestQuestion_ThePlanOpensOverOneThatStaysInView(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	steps := []string{"1"}
	for i := range 8 {
		steps = append(steps, fmt.Sprintf("step %d", i))
	}
	h.claude("S3").run("plan", steps...)
	p.isAsked("S3", "Push it?", "Yes", "No")
	p.until(talkEnds)
	p.click(".plan-name")
	p.quiet()
	const over = "document.getElementById('talk').scrollHeight - document.getElementById('talk').clientHeight"
	for height := 740; p.num(over) <= 5 && height > 380; height -= 20 {
		p.click(".plan-name")
		p.size(1291, height)
		p.until(talkEnds)
		p.click(".plan-name")
		p.rounds(1)
	}
	assert.Greater(t, p.num(over), 5.)
	assert.True(t, p.is(askSeen))
	assert.Equal(t, 8, p.count(".plan li"))
}

func TestOffer_StandsOnceAndWholeBesideANewQuestion(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	h.boss.run("offer", strconv.FormatInt(h.asked("and push it\nonly after "+strings.Repeat("the long checks ", 20)).ID, 10), strconv.FormatInt(three, 10))
	p.openTask("three")
	p.waitFor("#lines .unsent")
	h.claude("S3").run("need", "Merge it?")
	p.waitFor("#ask .unsent")
	assert.Equal(t, 1, p.count("#inspect .unsent"))
	assert.True(t, p.is("((s) => s.scrollWidth <= s.clientWidth + 1 && s.offsetHeight > 30)(document.querySelector('#ask .unsent span'))"))
}

func TestPick_StaysOverARedrawAndTheProgressOfItsTask(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.isAsked("S1", "Push it?", "yes", "no")
	p.press("Alt+Digit1")
	p.eval("window.was = document.querySelector('#ask .choice')")
	h.claude("S1").run("stage", "reviewing", "fixing the findings")
	h.claude("S1").run("plan", "1", "build it", "review it")
	p.until("document.getElementById('lines').textContent.includes('fixing the findings')")
	assert.True(t, p.is("window.was === document.querySelector('#ask .choice')"))
	assert.Equal(t, []string{"yes", "yes", ""}, []string{p.box(), p.str(picked), p.said()})
	assert.Contains(t, p.text(".task.focus"), "Push it?")
	p.press("Enter")
	p.until(sentOut)
	assert.Equal(t, []sentReply{{"yes", one, h.task(one).Asked}}, h.replies())
}

func TestPick_WithTheArrowsAndSpace(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.isAsked("S1", "Push it?", "yes", "no", "after `make test`")
	assert.Equal(t, []string{"make test"}, p.texts(".choice code"))
	p.quiet()
	const at = "document.activeElement.dataset.text || document.activeElement.id"
	for _, step := range [][2]string{{"ArrowDown", "yes"}, {"ArrowDown", "no"}, {"ArrowUp", "yes"}, {"ArrowUp", "box"}, {"ArrowUp", "after `make test`"}, {"ArrowUp", "no"}} {
		p.press(step[0])
		assert.Equal(t, []string{step[1], ""}, []string{p.str(at), p.box()}, "an arrow only moves")
	}
	p.press("Space")
	assert.Equal(t, []string{"box", "no", "no"}, []string{p.str(at), p.box(), p.str(picked)})
	p.press("ArrowDown", "Enter")
	assert.Equal(t, []string{"box", "yes"}, []string{p.str(at), p.box()})
	p.quiet()
	assert.Empty(t, h.replies(), "Enter on an answer only picks it")
	p.press("ArrowDown", "x")
	assert.Equal(t, []string{"box", "yesx"}, []string{p.str(at), p.box()})
	p.press("Backspace", "Enter")
	p.until(sentOut)
	assert.Equal(t, []sentReply{{"yes", one, h.task(one).Asked}}, h.replies())
}

func TestReply_TheArrowsAndAPastedTextStayInTheBox(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.isAsked("S1", "Push it?", "yes", "no")
	p.quiet()
	h.front.forget()
	p.press("ArrowDown")
	assert.Equal(t, "choice", p.str("document.activeElement.className"))
	taken := p.eval(`() => {
  const data = new DataTransfer();
  data.setData('text/plain', 'only the docs');
  return !document.activeElement.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
}`)
	p.quiet()
	assert.Equal(t, true, taken)
	assert.Equal(t, []string{"only the docs", "box"}, []string{p.box(), p.str(focused)})
	assert.Len(t, h.front.posts("/api/draft"), 1)
	p.press("Shift+Enter")
	p.types("later")
	p.press("ArrowUp")
	p.types("!")
	assert.Equal(t, "box", p.str(focused))
	assert.Equal(t, "only! the docs\nlater", p.box())
}

func TestTabs_LeftAndRightSwitchThemWhileTheBoxIsEmpty(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	const tab = "document.querySelector('.tab.on').id"
	for _, step := range [][2]string{{"ArrowRight", "to-done"}, {"ArrowRight", "to-chat"}, {"ArrowRight", "to-tasks"}, {"ArrowLeft", "to-chat"}, {"ArrowLeft", "to-done"}, {"ArrowLeft", "to-tasks"}} {
		p.press(step[0])
		assert.Equal(t, step[1], p.str(tab))
	}
	p.types("go")
	p.press("ArrowLeft")
	p.types("x")
	assert.Equal(t, []string{"to-tasks", "gxo"}, []string{p.str(tab), p.box()})
}

func TestDetails_NothingOfTheTaskThatWasLeftCanBePressed(t *testing.T) {
	h := newHub(t)
	p, one, _, three := h.three()
	h.boss.run("offer", strconv.FormatInt(h.asked("yes").ID, 10), strconv.FormatInt(one, 10))
	p.openTask("one")
	p.waitFor("#lines .unsent button")
	at := get[[2]float64](p, "((r) => [r.x + 5, r.y + 5])(document.querySelector('#lines .unsent button').getBoundingClientRect())")
	p.quiet()
	release := h.front.hold("/api/task")
	p.press("ArrowDown")
	p.until(openTitle + " === 'three'")
	assert.True(t, p.sees("#lines .unsent button"))
	require.NoError(t, p.Mouse().Click(at[0], at[1]))
	p.types("for three")
	p.untilHere("the text is kept", func() bool { return h.draft(store.ViewTasks, 0, three) == "for three" })
	assert.Empty(t, h.replies())
	assert.Equal(t, []string{"for three", "three"}, []string{p.box(), p.title()})
	release()
	p.until("document.querySelector('#about h2')?.textContent === 'three' && !document.getElementById('about').inert && !document.getElementById('talk').inert")
}

func TestDetails_ATaskThatCannotBeReadShowsThoseOfNoOther(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	p.until("document.querySelector('#about h2')?.textContent === 'one'")
	h.front.stand("/api/task", broken)
	p.press("ArrowDown")
	p.until("document.getElementById('inspect').hidden")
	h.front.stand("/api/task", nil)
	p.until("document.querySelector('#about h2')?.textContent === 'three' && !document.getElementById('inspect').hidden")
}

func TestReply_IsBroughtIntoViewWhenARoundReadsItBeforeTheAnswerToTheSend(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.fillsTalk("one")
	p.scrollsUp()
	gate := make(chan struct{})
	h.front.edits("/api/send", func(map[string]any) { defer h.front.delays("/api/send")(); <-gate })
	p.types("use blue")
	p.press("Enter")
	p.until("[...document.querySelectorAll('.turn.you .words')].at(-1)?.textContent === 'use blue' && document.getElementById('box').readOnly")
	close(gate)
	p.until("!document.getElementById('box').readOnly && " + talkEnds)
}
