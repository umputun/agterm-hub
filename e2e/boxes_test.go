//go:build e2e

package e2e

import (
	"context"
	"maps"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	boxIs    = "document.getElementById('box').value === "
	boundTo  = "(document.getElementById('bound').hidden ? '' : document.querySelector('#bound b').textContent)"
	pasted   = "[...document.querySelectorAll('.shot img')].filter((n) => n.naturalWidth > 0).length"
	noneOpen = "document.getElementById('inspect').hidden"
)

// file puts a completed task away, as the hub does some minutes after its result.
func (h *hub) file(task int64) {
	h.t.Helper()
	h.sql("UPDATE tasks SET archived = ? WHERE id = ?", store.Now(), task)
}

// off takes a task from every list, as when its row was removed.
func (h *hub) off(task int64) {
	h.t.Helper()
	h.sql("UPDATE tasks SET archived = 1, stage = ? WHERE id = ?", store.StageHalted, task)
}

// joined makes a task one whose session was there before it, so the hub never closes it.
func (h *hub) joined(task int64) {
	h.t.Helper()
	h.sql("UPDATE tasks SET opened = 0 WHERE id = ?", task)
}

// over is a completed task whose session closed.
func (h *hub) over(session string) {
	h.t.Helper()
	h.claude(session).run("finish", "done")
	h.app.Close(session)
}

// taskDrafts are the texts in the boxes of the tasks, 0 for that of new work.
func (h *hub) taskDrafts() map[int64]string {
	h.t.Helper()
	h.settles()
	all, err := h.record.Drafts(h.t.Context(), h.window)
	require.NoError(h.t, err)
	res := map[int64]string{}
	for _, one := range all {
		if one.View == store.ViewTasks && one.Text != "" {
			res[one.Task] = one.Text
		}
	}
	return res
}

func (h *hub) saves(task int64, conversation, text string) {
	h.t.Helper()
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.SaveDraft(ctx, store.Draft{Window: h.window, View: store.ViewTasks, Task: task, Conversation: conversation, Text: text})
	})
}

// comesBack is a reply the session of a task never got, which stands under it as not sent.
func (h *hub) comesBack(task int64, text string) {
	h.t.Helper()
	h.change(func(ctx context.Context, s *store.Store) error {
		id, err := s.Reply(ctx, store.Draft{Window: h.window, View: store.ViewTasks, Text: text, Task: task, Conversation: h.task(task).Conversation}, "")
		if err != nil {
			return err
		}
		return s.FailMessage(ctx, id, "no")
	})
}

// beforeTheRows restarts the server and loads the page, which has no task yet while these steps run.
func (p *page) beforeTheRows(steps func()) {
	p.t.Helper()
	p.quiet()
	p.h.front.edits("/api/state", func(reply map[string]any) {
		reply["ready"], reply["day"] = false, nil
		reply["tasks"], reply["completed"], reply["events"] = []any{}, []any{}, []any{}
	})
	p.h.restart()
	p.load()
	p.until(boxFree)
	steps()
	p.h.front.edits("/api/state", nil)
}

func TestBoxes_ATextForACompletedTaskKeepsItsRowUntilItIsSent(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.joined(one)
	h.claude("S1").run("finish", "done")
	h.sql("UPDATE tasks SET seen = result, archived = ? WHERE id = ?", store.Now(), one)
	p.until(rowCount + " === 2 && " + doneToday + " === '1'")
	p.click("#to-done")
	p.openTask("one")
	p.types("one more thing")
	p.click("#to-tasks")
	assert.Equal(t, []string{"one", "one more thing"}, []string{p.title(), p.box()})
	assert.Equal(t, []string{"two", "three", "one"}, p.titles())
	p.sends("")
	p.until(doneToday + " === ''")
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, []any{"one more thing", one, 0.0}, []any{sent.Text, sent.Task, h.task(one).Archived})
	assert.Equal(t, []string{"Sending", "Sending"}, []string{p.text(".task.focus .phase.works"), p.text("#about .phase.works")})
	assert.Equal(t, []int{1, 0}, []int{p.count(".task.focus .dots"), p.count(".task.complete")})
}

func TestBoxes_ATaskFiledWhileItIsOpenKeepsItsDetailsAndTheText(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.claude("S1").run("finish", "All fixed.")
	p.openTask("one")
	p.until("document.querySelector('.turn.result') !== null")
	p.types("one more thing")
	p.untilHere("the text is saved", func() bool { return h.draft(store.ViewTasks, 0, one) == "one more thing" })
	h.file(one)
	for _, again := range []bool{false, true} {
		if again {
			p.reload()
		}
		p.until("document.querySelector('.task.focus') === [...document.querySelectorAll('.task')].at(-1) && document.querySelector('.turn.result') !== null && " + doneToday + " === '1'")
		assert.Equal(t, []string{"one", "To · app · one", "one more thing"}, []string{p.title(), p.bound(), p.box()}, "reloaded %t", again)
	}
	p.sends("")
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, []any{"one more thing", one, 0.0}, []any{sent.Text, sent.Task, h.task(one).Archived})
}

func TestBoxes_AResultFiledUnreadIsBoldInCompleted(t *testing.T) {
	h := newHub(t)
	p, one, two, _ := h.three()
	h.claude("S1").run("finish", "done")
	h.claude("S2").run("finish", "done")
	h.sql("UPDATE tasks SET seen = result WHERE id = ?", two)
	h.file(one)
	h.file(two)
	p.until(rowCount + " === 1 && " + doneToday + " === '2'")
	assert.Equal(t, []string{"three"}, p.titles())
	p.click("#to-done")
	assert.Equal(t, []string{"one 700", "two 400"}, p.each(".task h3", "n.textContent + ' ' + getComputedStyle(n).fontWeight"))
}

func TestBoxes_ATextAtACompletedTaskLeftOpenIsTheSupervisorsToPlace(t *testing.T) {
	// a new request went into a task that was completed 17 hours before and still open
	h := newHub(t)
	p, one, _, _ := h.three()
	p.openTask("one")
	h.session(agtermtest.Session{ID: "S0", Name: "app", Cwd: h.project("app")})
	h.over("S1")
	h.file(one)
	p.until(boundTo + " === 'Continue · app · one'")
	var entry store.Entry
	for _, text := range []string{"pull both and restart", "and the footer"} {
		p.sends(text)
		p.until(boundTo + " === 'New task' && " + noneOpen)
		entry = h.newest(store.AuthorUser)
		assert.Equal(t, []any{text, int64(0), store.StateOpen}, []any{entry.Text, entry.Task, entry.State})
		assert.Positive(t, h.task(one).Archived)
		assert.Contains(t, entry.Context, "with task "+strconv.FormatInt(one, 10)+", one")
		p.click("#to-done")
		p.openTask("one")
		p.until(boundTo + " === 'Continue · app · one'")
	}
	h.boss.run("forward", strconv.FormatInt(entry.ID, 10), strconv.FormatInt(one, 10))
	p.until("[...document.querySelectorAll('#lines .you')].at(-1).textContent.startsWith('and the footer')")
}

func TestBoxes_OnlyANewTaskBegunAtACompletedOneIsSeparateWork(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.over("S1")
	h.file(one)
	p.until(rowCount + " === 2 && " + doneToday + " === '1'")
	last := func() []any {
		e := h.newest(store.AuthorUser)
		return []any{e.Text, e.Task, e.Context}
	}
	p.openTask("two")
	p.press("Control+n")
	p.sends("begun at one at work")
	assert.Equal(t, []any{"begun at one at work", int64(0), ""}, last())

	p.click("#to-done")
	p.openTask("one")
	p.until(boundTo + " === 'Continue · app · one'")
	p.types("one more thing")
	p.press("Control+n")
	p.until(boundTo + " === 'New task' && " + boxIs + "''")
	p.sends("something else")
	assert.Equal(t, []any{"something else", int64(0), store.ContextSeparate}, last())
	p.sends("and the footer")
	assert.Equal(t, []any{"and the footer", int64(0), ""}, last(), "the mark goes with one text")

	p.click("#to-done")
	p.openTask("one")
	p.press("Control+u", "Control+n")
	p.openTask("two")
	p.press("Escape")
	p.sends("after a look at another one")
	assert.Equal(t, []any{"after a look at another one", int64(0), ""}, last())
}

// continues has a completed task go on with a text in that session, which has no Claude yet.
func (h *hub) continues(task int64, text, session string) {
	h.t.Helper()
	entry := h.asked(text).ID
	h.change(func(ctx context.Context, s *store.Store) error {
		if err := s.Forward(ctx, store.Forwarding{Window: h.window, Entry: entry, Task: task, Brief: "go on"}); err != nil {
			return err
		}
		return s.BindSession(ctx, task, store.Opened{Session: idOf(session), Pane: "P-" + session, Parent: h.task(task).Parent})
	})
}

func TestBoxes_ATextBegunBeforeTheSessionWasReadyWaitsForIt(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.over("S1")
	h.session(agtermtest.Session{ID: "S9", Name: "one", Cwd: h.project("app")})
	h.continues(one, "now the docs", "S9")
	p.openTask("one")
	p.until("document.getElementById('about').textContent.includes('Assigning')")
	p.sends("and the footer")
	p.until("[...document.querySelectorAll('#lines .you')].some((n) => n.textContent.includes('and the footer') && n.querySelector('.wait')?.textContent === 'Waiting for the session')")
	p.types("and the header")
	c := h.claude("S9")
	c.listen()
	p.untilHere("the task has its conversation", func() bool { return h.task(one).Conversation != "" })
	p.press("Enter")
	p.until(boxSent)
	want := []string{"now the docs", "and the footer", "and the header"}
	p.untilHere("the session has all three", func() bool {
		all, at := strings.Join(c.got(), "\n")+c.takes(), 0
		for _, one := range want {
			next := strings.Index(all[at:], one)
			if next < 0 {
				return false
			}
			at += next
		}
		return true
	})
}

func TestBoxes_AContinuedTaskWhoseClaudeDidNotStartIsStartedAgain(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.over("S1")
	h.continues(one, "now the docs", "GONE")
	p.until("[...document.querySelectorAll('.task')].some((n) => n.textContent.includes('Its Claude did not start'))")
	p.openTask("one")
	p.click("#about button:text-is('Start again')")
	p.untilHere("a new session has the text", func() bool {
		id := h.task(one).Session
		h.mu.Lock()
		c := h.claudes[id]
		h.mu.Unlock()
		return c != nil && strings.Contains(strings.Join(c.got(), "\n"), "now the docs")
	})
	p.until("document.querySelector('.task .phase.works') !== null && !document.getElementById('about').textContent.includes('did not start')")
}

func TestBoxes_ATaskIsNotTakenOffTheListWhileItsBoxHasAText(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.types("a new one")
	p.openTask("one")
	p.types("continue with it")
	h.app.Close("S1")
	const off = "#about button:text-is('Take off the list')"
	p.click(off)
	assert.Equal(t, []string{"Send or clear the text in the box first", "continue with it"}, []string{p.said(), p.box()})
	p.press("Control+u")
	p.quiet()
	p.eval("() => { window.boxes = []; const at = document.getElementById('bound'), look = () => { window.boxes.push(at.textContent); requestAnimationFrame(look); }; look(); }")
	gone, answered := make(chan struct{}), make(chan struct{})
	h.front.stand("/api/drop", func(w http.ResponseWriter, r *http.Request) {
		h.off(one)
		over := h.front.delays("/api/drop")
		close(answered)
		<-gone
		over()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{}"))
	})
	p.click(off)
	<-answered
	p.until(rowCount + " === 2")
	p.rounds()
	close(gone)
	p.until(openTitle + " === '' && " + boxIs + "'a new one' && " + boundTo + " === 'New task' && " + boxFree)
	assert.NotContains(t, p.str("window.boxes.join(' ')"), "still loading")
}

func TestBoxes_ATextOfATaskOnNoListJoinsTheOneForNewWork(t *testing.T) {
	t.Run("while it is open", func(t *testing.T) {
		h := newHub(t)
		p, one, _, _ := h.three()
		p.types("a new one")
		p.openTask("one")
		p.types("continue with it")
		p.quiet()
		h.off(one)
		p.until(openTitle + " === '' && " + boxIs + "'a new one\\ncontinue with it' && " + boundTo + " === 'New task' && " + boxFree)
		p.untilHere("the joined text is saved", func() bool { return len(h.taskDrafts()) == 1 })
		assert.Equal(t, map[int64]string{0: "a new one\ncontinue with it"}, h.taskDrafts())
	})
	t.Run("before the page opens", func(t *testing.T) {
		h := newHub(t)
		one := h.work("S1", "one", "app")
		h.work("S2", "two", "web")
		h.saves(one, "C-P-S1", "use blue")
		h.saves(0, "", "a new one")
		h.off(one)
		p := h.open()
		p.until(boxIs + "'a new one\\nuse blue'")
		p.untilHere("the joined text is saved", func() bool { return len(h.taskDrafts()) == 1 })
		assert.Equal(t, map[int64]string{0: "a new one\nuse blue"}, h.taskDrafts())
	})
	t.Run("during a look at Chat", func(t *testing.T) {
		h := newHub(t)
		p, one, _, _ := h.three()
		p.openTask("one")
		p.types("use blue")
		p.click("#to-chat")
		p.quiet()
		h.off(one)
		p.rounds()
		assert.Equal(t, []string{"use blue", "New task"}, get[[]string](p, "(document.getElementById('to-tasks').click(), [document.getElementById('box').value, document.querySelector('#bound b').textContent])"))
	})
	t.Run("with a picture", func(t *testing.T) {
		h := newHub(t)
		p, one, _, _ := h.three()
		p.openTask("one")
		p.pastes(1, "")
		p.until(pasted + " === 1 && " + boxFree)
		p.quiet()
		h.off(one)
		p.until(openTitle + " === '' && " + pasted + " === 1 && " + boxFree)
		p.quiet()
		_, err := os.Stat(h.taskDrafts()[0])
		assert.NoError(t, err)
	})
	t.Run("unless it was just cleared", func(t *testing.T) {
		h := newHub(t)
		p, one, _, _ := h.three()
		p.openTask("one")
		p.types("use blue")
		p.untilHere("the text is saved", func() bool { return h.draft(store.ViewTasks, 0, one) == "use blue" })
		p.eval("() => { const later = window.setTimeout; window.setTimeout = (f, ms, ...a) => later(f, ms === 20 ? 4000 : ms, ...a); }")
		p.press("Control+u")
		h.off(one)
		p.until(openTitle + " === '' && " + boundTo + " === 'New task'")
		p.quiet()
		assert.Empty(t, h.taskDrafts())
	})
	t.Run("and stays saved there when its new place cannot be saved", func(t *testing.T) {
		h := newHub(t)
		p, one, _, _ := h.three()
		p.openTask("one")
		p.types("use blue")
		p.untilHere("the text is saved", func() bool { return h.draft(store.ViewTasks, 0, one) == "use blue" })
		h.front.stand("/api/draft", answer(http.StatusConflict, map[string]string{"error": "The record is busy"}))
		h.off(one)
		p.until(openTitle + " === '' && " + boxIs + "'use blue' && document.getElementById('said').textContent.includes('The record is busy')")
		p.quiet()
		assert.Equal(t, "use blue", h.draft(store.ViewTasks, 0, one))
		all := h.front.posts("/api/draft")
		assert.NotEqual(t, []any{float64(one), ""}, []any{all[len(all)-1]["task"], all[len(all)-1]["text"]}, "the old place is not emptied")
	})
}

func TestBoxes_ATextPutBackNeverTakesThePlaceOfAnotherOne(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.openTask("one")
	p.types("and the docs")
	p.openTask("two")
	p.types("later")
	p.quiet()
	h.comesBack(one, "use blue")
	h.saves(one, "C-P-S1", "and the docs")
	h.change(func(ctx context.Context, s *store.Store) error {
		_, err := s.Add(ctx, store.Entry{Window: h.window, View: store.ViewTasks, Author: store.AuthorUser, Kind: store.KindText, Text: "a new one", State: store.StateFailed, Reason: "no"}, nil)
		return err
	})
	p.until("document.querySelectorAll('#board .unsent button').length === 2")
	p.click(rowOf(one) + " .unsent button")
	assert.Equal(t, []string{"two", "later", "Send or clear the text in its box first"}, []string{p.title(), p.box(), p.said()})
	p.click("#board .project > .unsent button")
	p.until(boxIs + "'a new one' && " + boundTo + " === 'New task' && " + boxFree)
	p.openTask("two")
	assert.Equal(t, "later", p.box())
}

func TestBoxes_APickLeftAtATaskNeverKeepsAnUnsentTextFromItsBox(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.comesBack(one, "use blue")
	h.claude("S1").run("need", "Push it?", "Yes")
	p.openTask("one")
	p.until("document.querySelector('#ask .choice') !== null")
	p.press("Alt+Digit1")
	assert.Equal(t, "Yes", p.box())
	p.openTask("three")
	p.click(rowOf(one) + " .unsent button")
	p.until(openTitle + " === 'one' && " + boxIs + "'use blue' && " + boxFree)
}

func TestBoxes_ATextSentFromMovedWorkIsNotUnsentAgain(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.types("a new one")
	h.claude("S1").run("moved", "The page session has it.")
	p.until("document.querySelector('.task .phase')?.textContent === 'Moved'")
	p.openTask("one")
	p.until("document.querySelector('.turn.result')?.checkVisibility()")
	p.readsAll(one, h.task(one).Result)
	p.types("also the docs")
	p.openTask("two")
	p.openTask("one")
	p.until(boxIs + "'also the docs' && document.querySelector('.turn.result')?.checkVisibility()")
	p.press("Enter")
	p.until(openTitle + " === '' && " + boxFree)
	p.rounds()
	assert.Equal(t, "a new one", p.box())
	assert.Equal(t, map[int64]string{0: "a new one"}, h.taskDrafts())
	assert.Equal(t, "also the docs", h.newest(store.AuthorUser).Text)
}

func TestBoxes_BeforeTheRowsAreHere(t *testing.T) {
	start := func(t *testing.T, text string) (*page, int64) {
		h := newHub(t)
		p, one, _, _ := h.three()
		p.types("a new one")
		p.openTask("one")
		p.types(text)
		p.savesPlace(func(at *store.Place) { at.Task = one })
		return p, one
	}
	t.Run("a task that is gone is not waited for", func(t *testing.T) {
		p, one := start(t, "use blue")
		p.quiet()
		p.h.off(one)
		p.h.saves(0, "", "")
		p.beforeTheRows(func() { p.until(boxIs + "'use blue'") })
		p.until(boundTo + " === 'New task' && " + boxIs + "'use blue'")
		assert.True(t, p.sees("#overview"))
		p.savesPlace(func(*store.Place) {})
		p.untilHere("its old place is empty", func() bool { return maps.Equal(map[int64]string{0: "use blue"}, p.h.taskDrafts()) })
	})
	t.Run("Control n leaves the task closed", func(t *testing.T) {
		p, _ := start(t, "")
		p.beforeTheRows(func() { p.press("Control+n") })
		p.until(rowCount + " === 3")
		p.rounds()
		assert.Empty(t, p.title())
	})
	t.Run("a cleared text leaves the one for new work", func(t *testing.T) {
		p, _ := start(t, "use blue")
		p.beforeTheRows(func() {
			p.until(boxIs + "'use blue'")
			p.press("Control+u")
			p.rounds()
		})
		p.until(openTitle + " === 'one'")
		p.quiet()
		assert.Empty(t, p.box())
		assert.Equal(t, map[int64]string{0: "a new one"}, p.h.taskDrafts())
		p.press("Escape")
		assert.Equal(t, "a new one", p.box())
	})
	t.Run("a new text that is sent leaves the task closed", func(t *testing.T) {
		p, _ := start(t, "")
		p.beforeTheRows(func() {
			p.until(boxIs + "'a new one'")
			p.press("Enter")
			p.until(boxSent)
		})
		p.until(rowCount + " >= 3")
		p.rounds()
		assert.Empty(t, p.title())
		assert.Equal(t, "a new one", p.h.newest(store.AuthorUser).Text)
	})
}

func TestBoxes_EachTaskAndTheOneForNewWorkKeepTheirOwnText(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	const held = ".task .held"
	p.types("a new one")
	p.openTask("one")
	assert.Empty(t, p.box())
	p.types("make it blue")
	p.openTask("two")
	p.pastes(1, "")
	p.until(pasted + " === 1 && " + boxFree)
	p.openTask("three")
	assert.Empty(t, p.box())
	assert.Zero(t, p.num(pasted))
	assert.Equal(t, []string{"Draft: make it blue", "Draft: [image]"}, p.texts(held))
	p.press("Escape")
	for _, again := range []bool{false, true} {
		if again {
			p.savesPlace(func(*store.Place) {})
			p.reload()
			p.until(rowCount + " === 3")
		}
		p.openTask("one")
		assert.Equal(t, "make it blue", p.box())
		p.openTask("two")
		p.until(pasted + " === 1 && " + boxIs + "''")
		p.press("Escape")
		p.until(pasted + " === 0 && " + boxIs + "'a new one'")
	}

	p.press("Control+f")
	p.types("blue")
	p.until(rowCount + " === 1")
	p.openTask("one")
	assert.Equal(t, []string{"one"}, p.titles())
	p.click("#to-chat")
	p.press("Escape")
	assert.Equal(t, []string{"make it blue", "To · app · one"}, []string{p.box(), p.bound()})
	p.sends("")
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, []any{"make it blue", one}, []any{sent.Text, sent.Task})
	p.press("Control+n")
	assert.Equal(t, "a new one", p.box())
	assert.Equal(t, []string{"Draft: [image]"}, p.texts(held))
}

func TestBoxes_ANewTaskIsOnePressAwayAndLeavesATextAtItsTask(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	for name, leave := range map[string]func(){"cross": func() { p.click("#about .close") }, "key": func() { p.press("Control+n") }, "escape": func() { p.press("Escape") }} {
		p.openTask("one")
		p.press("Control+u")
		p.click("#fresh")
		assert.Equal(t, []string{"", "New task"}, []string{p.title(), p.bound()})
		assert.False(t, p.sees("#fresh"))
		p.openTask("one")
		p.types("search is slow")
		leave()
		assert.Equal(t, []string{"", "", "New task"}, []string{p.title(), p.box(), p.bound()}, name)
	}
	p.sends("a new one")
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, []any{"a new one", int64(0)}, []any{sent.Text, sent.Task})
	p.openTask("one")
	assert.Equal(t, "search is slow", p.box())
	h.claude("S3").permits("make build", "Build it")
	p.openTask("three")
	p.until("document.querySelector('#ask form') !== null")
	p.click("#fresh")
	assert.Empty(t, p.title())
	assert.True(t, p.sees("#box"))
}

func TestBoxes_UnderTheCompletedFilterWorkThatGoesOnIsSeen(t *testing.T) {
	t.Run("a text begun before it", func(t *testing.T) {
		h := newHub(t)
		p, _, two, _ := h.three()
		p.openTask("two")
		p.types("make it blue")
		p.click("#to-done")
		assert.Equal(t, []string{"two", "make it blue"}, []string{p.text("#inspect h2"), p.box()})
		assert.Empty(t, p.titles())
		p.sends("")
		sent := h.newest(store.AuthorUser)
		assert.Equal(t, []any{"make it blue", two}, []any{sent.Text, sent.Task})
		assert.Equal(t, []string{"one", "three", "two"}, p.titles())
		assert.Equal(t, "to-tasks", p.str(openTab))
		p.press("Escape")
		p.click("#to-done")
		p.sends("a fourth thing")
		assert.Equal(t, []string{"one", "three", "two", "a fourth thing"}, p.titles())
	})
	t.Run("an answered dialog", func(t *testing.T) {
		h := newHub(t)
		p, _, _, three := h.three()
		h.joined(three)
		h.claude("S3").run("finish", "done")
		p.until(doneToday + " === '1'")
		p.click("#to-done")
		p.openTask("three")
		p.until("document.querySelector('.turn.result') !== null")
		h.claude("S3").run("stage", "analyzing", "the next wish")
		h.claude("S3").permits("make build", "Build it")
		p.until("document.querySelector('#ask form') !== null")
		assert.Empty(t, p.titles())
		p.click("#ask label")
		p.click("#ask .send")
		p.until(rowCount + " === 3")
		assert.Equal(t, []string{"1"}, h.typed("S3"))
		assert.Equal(t, "to-tasks", p.str(openTab))
	})
	t.Run("a task started again", func(t *testing.T) {
		h := newHub(t)
		h.work("S1", "one", "app")
		h.app.Close("S1")
		p := h.open()
		p.press("ArrowUp")
		const again = "#about button:text-is('Start again')"
		p.waitFor(again)
		p.types("and one more")
		p.click("#to-done")
		assert.Empty(t, p.titles())
		p.click(again)
		p.until("document.querySelector('.task .phase.works') !== null")
	})
}
