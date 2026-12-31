//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

// largeOpen has the page show a dialog over all of it.
const largeOpen = "() => document.getElementById('large').showModal()"

// wished asks for a task as another program does, and gives the status of the answer.
func (p *page) wished(task int64, front bool) (code int) {
	p.t.Helper()
	got := make(chan int, 1)
	go func() {
		status, _, _ := p.h.send("/api/open-task", map[string]any{"task": task, "front": front})
		got <- status
	}()
	p.untilHere("the request is answered", func() bool {
		select {
		case code = <-got:
			return true
		default:
			return false
		}
	})
	return code
}

// wishedInVain asks for a task that the page never opens. The steps begin once the page knows of the request, which ends
// with them or as they give up, and not after the seconds the server waits.
func (p *page) wishedInVain(task int64, steps func(giveUp func())) {
	p.t.Helper()
	const state = "/api/state"
	var told atomic.Value
	p.h.front.edits(state, func(reply map[string]any) {
		// the page can still be told of the request before, and repeat that it opened that one
		if wish, ok := reply["wish"].(map[string]any); ok && wish["task"] == float64(task) {
			told.Store(wish["id"])
		}
	})
	defer p.h.front.edits(state, nil)
	data, err := json.Marshal(map[string]any{"task": task})
	require.NoError(p.t, err)
	ctx, cancel := context.WithCancel(p.t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.Replace(p.h.server, "/?", "/api/open-task?", 1), bytes.NewReader(data))
	require.NoError(p.t, err)
	over := make(chan struct{})
	go func() {
		defer close(over)
		if res, err := p.h.front.conns.RoundTrip(req); err == nil {
			_ = res.Body.Close()
		}
	}()
	giveUp := func() { cancel(); <-over }
	defer giveUp()
	p.untilHere("the page knows of the request", func() bool { return told.Load() != nil })
	steps(giveUp)
	assert.NotContains(p.t, p.h.front.posts("/api/opened"), map[string]any{"wish": told.Load()})
}

func TestOutside_ATaskOpensFromEverywhereWithItsBoxReady(t *testing.T) {
	h := newHub(t)
	p, one, two, _ := h.three()
	for _, step := range []struct {
		where string
		goes  func()
	}{
		{"nothing open", func() {}},
		{"another task with a text", func() { p.openTask("two"); p.types("for two") }},
		{"a filter", func() { p.press("Escape"); p.fill("#query", "two") }},
		{"chat", func() { p.click("#to-chat"); p.types("for chat") }},
		{"completed", func() { p.click("#to-done") }},
		{"the same task", func() {}},
	} {
		step.goes()
		assert.Equal(t, http.StatusOK, p.wished(one, true), step.where)
		p.typesAtOnce("x")
		assert.Equal(t, []string{"x", "one", ""}, []string{p.box(), p.title(), p.str("document.getElementById('query').value")}, step.where)
		p.press("Backspace")
	}
	p.quiet()
	assert.Equal(t, "for chat", h.draft(store.ViewChat, 0, 0))
	assert.Equal(t, map[int64]string{two: "for two"}, h.taskDrafts())
}

func TestOutside_ATaskTakesATextOnlyWhereThereIsABox(t *testing.T) {
	h := newHub(t)
	p, one, _, three := h.three()
	h.review("S3", agtermtest.Review{Title: "Plan"})
	p.openTask("one")
	p.wishedInVain(three, func(func()) {
		p.until(openTitle + " === 'three' && " + formOpen)
		p.quiet()
		p.rounds()
	})
	assert.Equal(t, http.StatusOK, p.wished(one, true))

	p.eval(`() => { new MutationObserver((_, watch) => {
  if (document.querySelector('#inspect h2')?.textContent.trim() !== 'three') return;
  watch.disconnect();
  setTimeout(() => [...document.querySelectorAll('.task h3')].find((h) => h.textContent === 'two').click());
}).observe(document.getElementById('inspect'), { childList: true, subtree: true, characterData: true }); }`)
	p.wishedInVain(three, func(func()) {
		p.until(openTitle + " === 'two'")
		p.quiet()
		p.rounds()
	})
	assert.Equal(t, "two", p.title())
}

func TestOutside_ATaskWaitsForADialogAndNotForTheLimitsOrSelectedText(t *testing.T) {
	h := newHub(t, setup{settings: map[string]string{"limits-command": `echo '{"accounts":[{"name":"one","used":18}]}'`}})
	p, one, two, _ := h.three()
	p.openTask("two")
	p.press("Control+g")
	p.until(limitsOpen)
	assert.Equal(t, http.StatusOK, p.wished(one, true))
	assert.False(t, p.is(limitsOpen))
	p.eval("() => getSelection().selectAllChildren(document.getElementById('lines'))")
	assert.Equal(t, http.StatusOK, p.wished(two, true))
	assert.Equal(t, "two", p.title())
	p.eval(largeOpen)
	p.wishedInVain(one, func(func()) { p.rounds() })
	assert.Equal(t, "two", p.title())
	p.eval("() => { setTimeout(() => document.getElementById('large').close(), 60); }")
	assert.Equal(t, http.StatusOK, p.wished(one, true))
	assert.Equal(t, "one", p.title())
}

func TestOutside_ATaskDoesNotOpenAfterTheRequestIsOver(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.openTask("two")
	p.eval(largeOpen)
	p.wishedInVain(one, func(giveUp func()) {
		p.rounds()
		p.noNews(func() {
			giveUp()
			p.eval("() => document.getElementById('large').close()")
			p.openTask("three")
			p.quiet()
			assert.Equal(t, "three", p.title())
		})
	})
	p.rounds()
	assert.Equal(t, "three", p.title())
}

func TestOutside_ATaskWithAQuestionOpensWhileTheUserIsInAnotherApp(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.claude("S1").run("need", "Which color?", "Red (Recommended)", "Blue")
	p.until("document.querySelector('.task.needs') !== null")
	p.openTask("two")
	p.eval("() => { document.hasFocus = () => false; }")
	h.app.Select("HUB")
	assert.Equal(t, http.StatusOK, p.wished(one, false))
	p.typesAtOnce("green")
	assert.Equal(t, "green", p.box())
	assert.True(t, p.is("document.activeElement.closest('#ask') !== null"))
}

func TestOutside_ATaskOpensOnceAndNotAfterAReload(t *testing.T) {
	h := newHub(t)
	p, one, two, _ := h.three()
	assert.Equal(t, http.StatusOK, p.wished(one, true))
	p.openTask("two")
	p.savesPlace(func(at *store.Place) { at.Task = two })
	p.reload()
	p.until(openTitle + " === 'two'")
	p.rounds()
	assert.Equal(t, "two", p.title())
	assert.Equal(t, http.StatusOK, p.wished(one, true))
}

func TestOutside_AnOlderCompletedTaskOpens(t *testing.T) {
	h := newHub(t)
	ids := h.many()
	p := h.open()
	assert.Equal(t, http.StatusOK, p.wished(ids[0], true))
	p.rounds()
	assert.Equal(t, "one", p.title())
}
