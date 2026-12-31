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
	openPhase = "document.querySelector('.task.focus .phase').textContent"
	refusal   = "(document.querySelector('#stopping .below p')?.innerText ?? '')"
)

// stopping opens a task and the dialog with the ways to end it.
func (p *page) stopping(title string) {
	p.t.Helper()
	p.click(fmt.Sprintf(".task h3:text-is(%s)", quoted(title)))
	p.until(openTitle + " === " + quoted(title))
	p.waitFor("#about .stop")
	p.press("Control+c")
	require.True(p.t, p.is(stopAsks))
}

// offered has the supervisor put a text of the user under a task, unsent.
func (h *hub) offered(task int64, text string) {
	h.t.Helper()
	h.boss.run("offer", strconv.FormatInt(h.asked(text).ID, 10), strconv.FormatInt(task, 10))
}

func (h *hub) isOpen(session string) bool { _, open := h.app.Session(session); return open }

func TestStopping_ATaskIsStoppedByADigitTheArrowsOrAClick(t *testing.T) {
	h := newHub(t)
	p := h.open()
	for n, tt := range []struct {
		name, click string
		keys        []string
	}{{"a digit", "", []string{"2"}}, {"the arrows", "", []string{"ArrowUp", "ArrowDown", "ArrowDown", "Enter"}}, {"a click", "Stop it", nil}} {
		session := fmt.Sprintf("S%d", n+1)
		id := h.work(session, tt.name, "app")
		p.rounds()
		p.stopping(tt.name)
		assert.Equal(t, tt.name, p.text("#stopping h2"))
		assert.Equal(t, []string{"Pause it", "Stop it", "Stop it and remove the task", "Remove the task, let it work on"}, p.texts("#stopping .pick b"))
		p.press(tt.keys...)
		if tt.click != "" {
			p.click(fmt.Sprintf("#stopping b:text-is(%s)", quoted(tt.click)))
		}
		p.until(openPhase + " === 'Stopped' && !" + stopAsks)
		assert.Equal(t, []string{"You stopped it", "You stopped it"}, []string{p.text(".task.focus p"), p.text("#about .answer-here")})
		assert.Equal(t, []string{"Start again", "Take off the list"}, p.texts("#about .tool:not(.close)"))
		assert.False(t, p.sees("#attention"))
		assert.Equal(t, store.StageHalted, h.task(id).Stage)
		assert.False(t, h.isOpen(session))
	}
}

func TestStopping_NothingIsPickedThatWasNotMeant(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open()
	p.stopping("one")
	assert.Equal(t, "stopping", p.str(focused))
	p.press("Enter", "Space", "Alt+Digit1", "Control+c")
	down := func(key string) { require.NoError(t, p.Keyboard().Down(key)) }
	up := func(key string) { require.NoError(t, p.Keyboard().Up(key)) }
	down("Enter")
	p.press("ArrowDown")
	down("Enter")
	up("Enter")
	down("5")
	p.types("yes")
	assert.True(t, p.is(stopAsks))
	p.press("Escape")
	assert.False(t, p.is(stopAsks))
	assert.Equal(t, []string{"", "box", "one"}, []string{p.box(), p.str(focused), p.title()})
	up("5")
	p.stopping("one")
	p.click("#stopping >> text=Cancel")
	assert.False(t, p.is(stopAsks))
	p.quiet()
	assert.Empty(t, h.front.posts("/api/stop"))
}

func TestStopping_ARemovedTaskLeavesAndItsSessionAsPicked(t *testing.T) {
	h := newHub(t)
	p := h.open()
	for n, tt := range []struct {
		key, title string
		open       bool
	}{{"3", "closed", false}, {"4", "works on", true}} {
		session := fmt.Sprintf("S%d", n+1)
		h.work(session, tt.title, "app")
		p.rounds()
		p.stopping(tt.title)
		p.press(tt.key)
		p.until("!document.querySelector('.task') && document.getElementById('inspect').hidden")
		assert.Equal(t, tt.open, h.isOpen(session))
		assert.Empty(t, p.text("#done-count"))
	}
}

func TestStopping_OnlyWhatCanBeDoneIsOffered(t *testing.T) {
	h := newHub(t)
	own, handed := h.work("S1", "his own", "app"), h.work("S2", "handed over", "app")
	h.work("S3", "page", "app")
	h.sql("UPDATE tasks SET opened = 0 WHERE id = ?", own)
	h.sql("UPDATE tasks SET source = 'a session' WHERE id = ?", handed)
	p := h.open()
	four := []string{"Pause it", "Stop it", "Stop it and remove the task", "Remove the task, let it work on"}
	for _, tt := range []struct {
		title, what string
		picks       []string
		undone      bool
	}{
		{"his own", "Its session goes on, and this page no longer follows it.", four[3:], false},
		{"handed over", "Its companion closes at once. The task stays in the list as Stopped.", four, true},
		{"page", "Its companion closes at once. The task stays in the list as Stopped, with a Start again button.", four, true},
	} {
		p.openTask(tt.title)
		p.click("#about .stop")
		assert.Equal(t, tt.picks, p.texts("#stopping .pick b"), tt.title)
		assert.Equal(t, tt.what, p.text(fmt.Sprintf("#stopping .pick span >> nth=%d", min(len(tt.picks)-1, 1))))
		assert.Equal(t, tt.undone, p.is("document.getElementById('stopping').innerText.includes('cannot be undone')"), tt.title)
		p.press("Escape")
	}
	h.claude("S3").run("finish", "done")
	p.until("!document.querySelector('#about .stop')")
	p.press("Control+c")
	assert.False(t, p.is(stopAsks))
}

func TestStopping_APausedTaskGoesOnInItsConversation(t *testing.T) {
	for name, text := range map[string]string{"with a press": "", "with a text": "and the footer"} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			id := h.work("S1", "one", "app")
			talk := h.claude("S1").conversation
			p := h.open()
			p.stopping("one")
			p.press("1")
			p.until(openPhase + " === 'Paused'")
			assert.False(t, h.isOpen("S1"))
			assert.False(t, p.sees("#attention"))
			assert.Equal(t, "Paused", p.text(".step.break b"))
			assert.Equal(t, []string{"Continue", "Take off the list"}, p.texts("#about .tool:not(.close)"))
			if text == "" {
				p.click("#about >> text=Continue")
			} else {
				p.click("#box")
				p.types(text)
				p.press("Enter")
				p.until(boxSent)
			}
			p.untilHere("it has a session again", func() bool { s := h.task(id).Session; return s != "" && s != idOf("S1") })
			again := h.claude(h.task(id).Session)
			p.untilHere("its Claude has mail", func() bool { return len(again.got()) > 0 })
			// a text can come with the first mail or right after it
			p.untilHere("its Claude has the text", func() bool { return strings.Contains(strings.Join(again.got(), "\n")+again.takes(), text) })
			assert.Equal(t, talk, again.conversation)
			p.until(openPhase + " !== 'Paused'")
		})
	}
}

func TestStopping_ThePickedTasksPauseAndGoOnTogether(t *testing.T) {
	h := newHub(t)
	one, two, three := h.trio()
	h.sql("UPDATE tasks SET opened = 0 WHERE id = ?", three)
	stages := func() []string { return []string{h.task(one).Stage, h.task(two).Stage, h.task(three).Stage} }
	p := h.open()
	pick := func() {
		for _, title := range []string{"one", "two", "three"} {
			p.click("#board >> text="+title, "Meta")
		}
	}
	pick()
	p.press("Control+c")
	assert.Equal(t, "Pause 2 of them", p.text("#stopping .pick b >> nth=0"))
	p.press("1")
	p.until("!" + stopAsks + " && [...document.querySelectorAll('#board .task .phase')].filter((n) => n.textContent === 'Paused').length === 2")
	assert.Equal(t, []string{store.StagePaused, store.StagePaused, ""}, stages())
	p.press("Escape")
	pick()
	assert.Equal(t, []string{"Clear Esc", "Continue 2", "Stop 1… ⌃C", "Snooze 1… ⌃Z", "Autopilot on for 1 ⌃O"}, p.texts("#chosen button"))
	p.click("#chosen >> text=Continue 2")
	p.until("document.getElementById('chosen').hidden")
	assert.NotContains(t, stages(), store.StagePaused)
	_, reply := h.post("/api/again", map[string]any{"tasks": []int64{99}})
	assert.Len(t, reply["refused"], 1)
}

func TestStopping_ATextInTheBoxIsNotLost(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open()
	p.openTask("one")
	p.types("and the footer")
	for _, key := range []string{"3", "4"} {
		p.stopping("one")
		p.press(key, "Enter")
		assert.True(t, p.is(stopAsks))
		assert.Equal(t, "Send or clear the text in the box first", p.str(refusal))
		p.press("Escape")
	}
	p.quiet()
	assert.Equal(t, "and the footer", p.box())
	assert.Empty(t, append(h.front.posts("/api/stop"), h.front.posts("/api/send")...))
	p.press("Meta+a", "Backspace")
	p.stopping("one")
	p.press("4")
	p.until("!document.querySelector('.task')")
}

func TestStopping_NothingGoesOutWhileATaskIsBeingStopped(t *testing.T) {
	const stopped = openPhase + " === 'Stopped'"
	t.Run("a text", func(t *testing.T) {
		h := newHub(t)
		h.work("S1", "one", "app")
		p := h.open()
		p.openTask("one")
		p.types("yes")
		p.stopping("one")
		release := h.front.hold("/api/draft")
		p.press("2", "Enter")
		release()
		p.until(stopped)
		p.quiet()
		assert.Equal(t, "yes", p.box())
		assert.Empty(t, h.front.posts("/api/send"))
		p.press("Enter")
		p.until("document.getElementById('said').innerText.startsWith('Not sent. ')")
		assert.Equal(t, "yes", p.box(), "it stays for a task that has no session")
	})
	t.Run("a picked permission", func(t *testing.T) {
		h := newHub(t)
		h.work("S1", "one", "app")
		h.claude("S1").permits("touch made.txt", "Create an empty file")
		p := h.open()
		p.openTask("one")
		p.click("#ask label >> nth=0")
		p.stopping("one")
		release := h.front.hold("/api/draft")
		p.press("2", "Enter")
		release()
		p.until(stopped)
		p.quiet()
		assert.Empty(t, h.front.posts("/api/answer"))
	})
}

func TestStopping_AChoiceOnItsWayIsNeitherCancelledNorMadeTwice(t *testing.T) {
	h := newHub(t)
	id := h.work("S1", "one", "app")
	p := h.open()
	p.stopping("one")
	release := h.front.hold("/api/stop")
	p.press("3")
	p.untilHere("the choice is on its way", func() bool { return h.front.holding("/api/stop") == 1 })
	p.press("Escape", "Enter", "1")
	p.eval("document.querySelector('#stopping .below .tool').click()")
	assert.True(t, p.is(stopAsks))
	release()
	p.until("!document.querySelector('.task') && !" + stopAsks)
	assert.Len(t, h.front.posts("/api/stop"), 1)
	assert.Equal(t, store.StageHalted, h.task(id).Stage)
}

func TestStopping_APickedPermissionStaysWhenARemovalIsRefused(t *testing.T) {
	const refused = "document.querySelector('#stopping .err')?.textContent.includes('the text under it')"
	h := newHub(t)
	h.offered(h.work("S1", "one", "app"), "yes, push")
	h.claude("S1").permits("touch made.txt", "Create an empty file")
	p := h.open()
	p.openTask("one")
	p.click("#ask label >> nth=0")
	p.stopping("one")
	for _, opens := range []func(){func() {}, func() {
		p.press("Escape")
		p.click(".task >> text=one", "Meta")
		p.press("Control+c")
	}} {
		opens()
		p.press("3")
		p.until(refused)
		p.quiet()
		p.press("Enter")
		p.quiet()
		assert.True(t, p.is(stopAsks))
	}
	assert.Empty(t, h.front.posts("/api/answer"))
	assert.Empty(t, h.typed("S1"))
}

func TestStopping_AnOwnAnswerBegunInADialogIsNotLost(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").asks("", choice("Which size?", "Medium", "Large"), choice("Which color?", "Red", "Blue"))
	p := h.open()
	p.openTask("one")
	p.click("text=Something else >> visible=true")
	p.types("size 42")
	for _, key := range []string{"1", "2", "3", "4"} {
		p.click("#about .stop")
		p.press(key, "Enter")
		assert.True(t, p.is(stopAsks))
		assert.Equal(t, "Send or clear your own answer first", p.str(refusal))
		p.press("Escape")
	}
	assert.Empty(t, append(h.front.posts("/api/stop"), h.front.posts("/api/answer")...))
	assert.Equal(t, "size 42", p.str("document.querySelector('#ask input[type=text]').value"))
	assert.True(t, h.isOpen("S1"))
	p.fill("#ask input[type=text]", "")
	p.click("#about .stop")
	assert.Equal(t, "stopping", p.str(focused))
	p.press("ArrowDown", "ArrowDown", "Control+Enter")
	assert.True(t, p.is(stopAsks))
	p.press("Enter")
	p.until(openPhase + " === 'Stopped'")
}

func TestStopping_AStoppedTaskTakesNoOfferedText(t *testing.T) {
	h := newHub(t)
	h.offered(h.work("S1", "one", "app"), "yes, push")
	p := h.open()
	p.until("document.querySelector('.unsent .acts').textContent.includes('Send to this task')")
	p.stopping("one")
	p.press("2")
	p.until(openPhase + " === 'Stopped'")
	assert.Equal(t, []string{"Start new task", "Start new task"}, p.texts(".unsent .tool:not(.close)"))
}
