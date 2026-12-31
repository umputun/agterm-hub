//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	listOpen  = "!document.getElementById('skills').hidden"
	boxEmpty  = "document.getElementById('box').value === ''"
	skillRead = "document.querySelector('.skill') !== null"
)

// queue has the requests to a path wait one by one, for replies that come in another order.
type queue struct {
	mu    sync.Mutex
	gates []chan struct{}
}

func (f *front) queues(path string) *queue {
	q := &queue{}
	f.stand(path, func(w http.ResponseWriter, r *http.Request) {
		gate := make(chan struct{})
		q.mu.Lock()
		q.gates = append(q.gates, gate)
		q.mu.Unlock()
		over := f.delays(path)
		select {
		case <-gate:
			over()
			f.pass.ServeHTTP(w, r)
		case <-r.Context().Done():
			over()
		}
	})
	return q
}

func (q *queue) length() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.gates)
}

// lets has the request of that number go on, the first one with 0.
func (q *queue) lets(n int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	close(q.gates[n])
}

// openAt is a page that comes up with this task open.
func (h *hub) openAt(task int64, looks ...look) *page {
	h.t.Helper()
	l := look{}
	if len(looks) > 0 {
		l = looks[0]
	}
	at := store.NewPlace(h.window)
	at.Task = task
	require.NoError(h.t, h.pen.SavePlace(h.t.Context(), at))
	h.reread()
	l.again = true
	return h.open(l)
}

func TestSkills_HalfANameIsNotSentBeforeTheListIsThereOrAfterAClickBesideIt(t *testing.T) {
	h := newHub(t)
	h.boss.lists([2]string{"commit", "Save the work"})
	p := h.open()
	release := h.front.hold("/api/skills")
	p.types("/com")
	p.untilHere("the list is asked for", func() bool { return h.front.holding("/api/skills") > 0 })
	p.press("Enter")
	assert.Equal(t, "/com", p.box())
	assert.Empty(t, p.offered())
	release()
	p.until(listOpen)
	p.click("#overview")
	assert.Equal(t, "box", p.str(focused))
	assert.Empty(t, p.offered())
	p.press("Enter")
	assert.Equal(t, []string{"/commit <"}, p.offered())

	at := get[[2]float64](p, "((r) => [r.x + 1, r.y + r.height / 2])([...document.querySelectorAll('#overview *')].find((n) => n.textContent === 'Today').getBoundingClientRect())")
	require.NoError(t, p.Mouse().Move(at[0], at[1]))
	require.NoError(t, p.Mouse().Down())
	require.NoError(t, p.Mouse().Move(at[0]+15, at[1]))
	require.NoError(t, p.Mouse().Move(at[0]+30, at[1]))
	require.NoError(t, p.Mouse().Up())
	assert.NotEmpty(t, p.str("String(getSelection())"))
	assert.Equal(t, "BODY", p.str("document.activeElement.tagName"))
	assert.Empty(t, p.offered())
	p.press("Enter")
	assert.Equal(t, "box", p.str(focused))
	assert.Equal(t, []string{"/commit <"}, p.offered())
	p.press("Enter")
	assert.Equal(t, "/commit ", p.box())
	assert.Zero(t, h.newest(store.AuthorUser).ID)
}

func TestSkills_AWholeOneInATextThatCameBackIsSentToItsTaskAtOnce(t *testing.T) {
	h := newHub(t)
	task := h.work("S1", "one", "app")
	h.claude("S1").lists([2]string{"web", "Look at the web"})
	h.boss.lists([2]string{"commit", "Save the work"})
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.SaveDraft(ctx, store.Draft{Window: h.window, View: store.ViewTasks, Text: "/web", Task: task, Conversation: h.claude("S1").conversation})
	})
	p := h.openAt(task)
	p.until("document.getElementById('box').value === '/web' && " + openTitle + " === 'one'")
	p.until(fmt.Sprintf("performance.getEntriesByType('resource').some((r) => /skills.*task=%d$/.test(r.name))", task))
	p.press("Enter")
	p.until(boxEmpty)
	assert.Equal(t, "/web", h.newest(store.AuthorUser).Text)
	assert.Equal(t, task, h.newest(store.AuthorUser).Task)
}

func TestSkills_WhatIsDeletedAfterTheCaretChangesTheOneEnterGoesBy(t *testing.T) {
	h := newHub(t)
	h.boss.lists([2]string{"commit", "Save the work"}, [2]string{"commit-only", "Save alone"})
	p := h.open()
	p.types("/commit-only")
	p.until(listOpen)
	p.press(slices.Repeat([]string{"ArrowLeft"}, 5)...)
	p.press(slices.Repeat([]string{"Delete"}, 5)...)
	assert.Equal(t, []string{"/commit <", "/commit-only"}, p.offered())
	p.press("Enter")
	p.until(boxEmpty)
	assert.Equal(t, "/commit", h.newest(store.AuthorUser).Text)
}

func TestSkills_ATextThatFitsNoneIsSentAtOnceAlsoWhenTheListCannotBeRead(t *testing.T) {
	h := newHub(t)
	h.boss.lists([2]string{"commit", "Save the work"})
	p := h.open()
	p.types("/")
	p.until(listOpen)
	p.types("tmp")
	p.press("Enter")
	p.until(boxEmpty)
	assert.Equal(t, "/tmp", h.newest(store.AuthorUser).Text)
	p.reload()
	h.front.stand("/api/skills", answer(http.StatusInternalServerError, map[string]string{"error": "no"}))
	p.types("/com")
	p.quiet()
	p.press("Enter")
	p.until(boxEmpty)
	assert.Equal(t, "/com", h.newest(store.AuthorUser).Text)
}

func TestSkills_ThoseOfAnotherTaskAreNeverOffered(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").lists([2]string{"web", "One"}, [2]string{"web-a", "One"}, [2]string{"web-b", "One"})
	ofTwo := [][2]string{{"web-a", "Two"}, {"web-b", "Two"}, {"web-c", "Two"}}
	h.claude("S2").lists(ofTwo...)
	h.boss.lists([2]string{"commit", "Save the work"})
	p.openTask("one")
	p.types("/")
	p.until("document.querySelector('.skill')?.textContent === '/webOne'")
	held := h.front.queues("/api/skills")
	p.press("Backspace")
	p.types("/")
	p.untilHere("the list of one is asked for again", func() bool { return held.length() == 1 })
	p.press("ArrowDown")
	assert.Equal(t, []string{"/web", "/web-a <", "/web-b"}, p.offered())
	p.press("Backspace")
	p.openTask("two")
	p.types("/")
	p.untilHere("the list of two is asked for", func() bool { return held.length() == 2 })
	assert.Empty(t, p.offered())
	held.lets(1)
	p.until("document.querySelectorAll('#skills:not([hidden]) .skill').length === 3")
	held.lets(0)
	p.quiet()
	assert.Equal(t, []string{"/web-a <", "/web-b", "/web-c"}, p.offered())
	p.press("ArrowDown")
	h.claude("S2").lists(append(ofTwo, [2]string{"api", "New"})...)
	h.front.stand("/api/skills", nil)
	p.eval("document.getElementById('box').blur()")
	p.eval("document.getElementById('box').focus()")
	p.press("ArrowLeft", "ArrowRight")
	p.until("document.querySelectorAll('#skills:not([hidden]) .skill').length === 4")
	p.press("Control+n")
	p.types("/")
	p.until("document.querySelector('#skills:not([hidden])')?.textContent === '/commitSave the work'")
}

func TestSkills_OneIsPickedByATapOnAPhone(t *testing.T) {
	h := newHub(t)
	h.boss.lists([2]string{"commit", "Save the work"}, [2]string{"commit-only", "Save alone"}, [2]string{"code-setup:automation-recommender", "Recommends"})
	p := h.open(phone)
	p.tap("#box")
	p.types("/c")
	p.until(listOpen)
	p.fitsAFinger()
	p.tap(".skill >> text=commit-only")
	assert.Equal(t, []string{"/commit-only ", "box"}, []string{p.box(), p.str(focused)})
	p.types("/co")
	p.press("Backspace", "Backspace", "Backspace")
	p.types("/com")
	p.press("Enter")
	assert.Equal(t, "/commit-only /commit ", p.box())
}

func TestSkills_AListWithNoPlaceLeavesTheKeysAlone(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.claude("S1").lists([2]string{"commit", "Save the work"})
	h.claude("S1").run("need", "Which one?", "Yes", "No")
	t.Run("phone", func(t *testing.T) {
		p := h.at(t).open(look{width: 844, height: 390, touch: true})
		p.tap(".task")
		p.waitFor("#ask #box")
		p.size(844, 150)
		p.tap("#box")
		p.types("/com")
		p.until(skillRead)
		assert.Empty(t, p.offered())
		assert.True(t, p.is("document.getElementById('box').getBoundingClientRect().top < innerHeight"))
		p.press("Backspace", "Backspace", "Backspace", "Backspace")
		p.quiet()
	})
	t.Run("low window", func(t *testing.T) {
		p := h.at(t).open()
		p.openTask("one")
		p.waitFor("#ask #box")
		p.size(1100, 150)
		p.click("#box")
		p.types("/com")
		p.until(skillRead)
		p.eval("document.getElementById('box').blur()")
		p.eval("document.getElementById('box').focus()")
		p.press("Enter")
		p.until(boxEmpty)
		assert.Equal(t, "/com", h.newest(store.AuthorUser).Text)
	})
}

func TestSkills_ACompletedOneCanBeUndone(t *testing.T) {
	h := newHub(t)
	h.boss.lists([2]string{"commit", "Save the work"})
	h.change(func(ctx context.Context, s *store.Store) error {
		return s.SaveDraft(ctx, store.Draft{Window: h.window, View: store.ViewTasks, Text: "/co"})
	})
	p := h.open()
	p.until("document.getElementById('box').value === '/co'")
	assert.Empty(t, p.offered())
	p.press("ArrowLeft", "ArrowRight")
	p.until(listOpen)
	p.press("Tab")
	assert.Equal(t, "/commit ", p.box())
	p.press("Meta+z")
	assert.Equal(t, "/co", p.box())
}

func TestSkills_EnterCompletesOneFirstAndSendsOnlyAWholeOne(t *testing.T) {
	h := newHub(t)
	h.boss.lists([2]string{"commit", "Save the work"}, [2]string{"commit-only", "Save alone"})
	p := h.open()
	p.types("/com")
	p.until(listOpen)
	p.press("Enter")
	assert.Equal(t, "/commit ", p.box())
	assert.Zero(t, h.newest(store.AuthorUser).ID)
	p.press("Backspace")
	assert.Equal(t, []string{"/commit <", "/commit-only"}, p.offered())
	p.press("Enter")
	p.until(boxEmpty + " && document.getElementById('skills').hidden")
	assert.Equal(t, "/commit", h.newest(store.AuthorUser).Text)
}

func TestSkills_OneGoesIntoTheMiddleOfATextAndEscOnlyClosesTheList(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").lists([2]string{"web", "Look at the web"})
	h.boss.lists([2]string{"commit", "Save the work"})
	p.openTask("one")
	p.types("/")
	p.until(listOpen)
	p.press("Backspace")
	for _, typed := range []string{"see /tmp/web", " and/we", " then  now"} {
		p.types(typed)
		assert.Empty(t, p.offered(), typed)
	}
	caret := func(at int) { p.eval("(at) => document.getElementById('box').setSelectionRange(at, at)", at) }
	caret(5)
	p.press("ArrowRight", "ArrowLeft")
	assert.Empty(t, p.offered())
	caret(25)
	p.types("/we")
	p.until(listOpen)
	assert.Equal(t, []string{"/web <"}, p.offered())
	p.press("Escape")
	assert.Empty(t, p.offered())
	assert.Equal(t, "one", p.title())
	p.types("b")
	assert.Empty(t, p.offered())
	p.press(slices.Repeat([]string{"Backspace"}, 4)...)
	p.types("/w")
	p.until(listOpen)
	p.click(".skill")
	assert.Equal(t, []string{"see /tmp/web and/we then /web now", "box"}, []string{p.box(), p.str(focused)})
	assert.InDelta(t, len("see /tmp/web and/we then /web "), p.num("document.getElementById('box').selectionStart"), 0)
}

func TestSkills_TheListStaysInsideThePageOverTheBox(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	many := [][2]string{}
	for n := range 60 {
		many = append(many, [2]string{fmt.Sprintf("skill-%d", n), "What it is for, in more words than there is room for in a narrow window of the page"})
	}
	h.claude("S1").lists(many...)
	for _, one := range []struct {
		width, height int
		asked         bool
	}{{1100, 760, false}, {390, 420, false}, {1100, 760, true}} {
		t.Run(strings.ReplaceAll(fmt.Sprintf("%+v", one), " ", ","), func(t *testing.T) {
			h := h.at(t) //nolint:govet // the hub of the subtest in place of that of the test
			if one.asked {
				h.claude("S1").run("need", "Which one?", "Yes", "No")
			}
			p := h.open(look{width: one.width, height: one.height})
			p.click(".task")
			p.until(openTitle + " === 'one'")
			if one.asked {
				p.waitFor("#ask #box")
			}
			p.quiet()
			p.types("/")
			p.until(listOpen)
			p.press("ArrowUp")
			assert.Equal(t, []bool{true, true, true, true, true, true}, get[[]bool](p, `(() => {
  const list = document.getElementById('skills').getBoundingClientRect(), on = document.querySelector('.skill.on').getBoundingClientRect(), box = document.getElementById('box').getBoundingClientRect();
  const at = (y) => document.elementFromPoint(list.left + 40, y).closest('#skills') !== null;
  return [list.height > 60, list.bottom <= box.top || list.top >= box.bottom, on.top >= list.top && on.bottom <= list.bottom, at(list.top + 8), at(list.bottom - 8), document.documentElement.scrollWidth <= innerWidth];
})()`))
			all := p.offered()
			assert.Equal(t, "/skill-9 <", all[len(all)-1])
			p.size(one.width, 130)
			p.until("document.getElementById('skills').hidden")
			p.size(one.width, one.height)
			p.until(listOpen)
			p.press("Backspace")
			p.quiet()
		})
	}
}
