//go:build e2e

package e2e

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

// gives types a text for new work, and tells its entry.
func (p *page) gives(text string) int64 {
	p.t.Helper()
	p.types(text)
	p.press("Enter")
	p.quiet()
	return p.h.newest(store.AuthorUser).ID
}

// becomes has the supervisor make a task of a text, and waits until that is in the list with its session.
func (p *page) becomes(entry int64, title string) {
	p.t.Helper()
	p.h.boss.run("start", strconv.FormatInt(entry, 10), "1", p.h.project("app"), title, "the brief")
	p.h.eventually("the task has a session", func() bool { return last(p.h.tasks()).Session != "" })
	p.rounds()
	p.quiet()
}

func TestOpening_ATextThatBecameATaskOpensIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	entry := p.gives("fix the footer")
	assert.Empty(t, p.title())
	p.becomes(entry, "footer")
	assert.Equal(t, "footer", p.title())
	assert.True(t, p.is("document.activeElement.id === 'box'"))
	p.press("Escape")
	p.rounds()
	assert.Empty(t, p.title(), "it opens once")
}

func TestOpening_OnlyTheLastTextOpensItsTask(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	first, second := p.gives("fix the footer"), p.gives("fix the header")
	p.becomes(first, "footer")
	assert.Empty(t, p.title())
	p.becomes(second, "header")
	assert.Equal(t, "header", p.title())
}

func TestOpening_StaysWhereTheUserIs(t *testing.T) {
	tests := []struct {
		name  string
		goes  func(p *page)
		title string
		box   string
	}{
		{name: "another task", goes: func(p *page) { p.openTask("one") }, title: "one"},
		{name: "another text", goes: func(p *page) { p.types("and the") }, box: "and the"},
		{name: "a search", goes: func(p *page) { p.searchesFor("o") }},
		{name: "a search to come", goes: func(p *page) { p.press("Control+f") }},
		{name: "picked tasks", goes: func(p *page) { p.pick("one", "Meta") }},
		{name: "done", goes: func(p *page) { p.click("#to-done") }},
		{name: "chat", goes: func(p *page) { p.click("#to-chat") }},
		{name: "turned off", goes: func(p *page) {
			p.settings("Tasks")
			p.click("#set-open-new-task")
			p.until("document.getElementById('set-open-new-task').getAttribute('aria-checked') === 'false'")
			p.press("Escape")
			p.until("!document.getElementById('prefs').open")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHub(t)
			p, _, _, _ := h.three()
			entry := p.gives("fix the footer")
			tt.goes(p)
			p.becomes(entry, "footer")
			assert.Equal(t, []string{tt.title, tt.box}, []string{p.title(), p.box()})
			p.press("Escape")
			p.rounds()
			assert.NotEqual(t, "footer", p.title())
		})
	}
}

func TestOpening_WaitsForADialogToClose(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	entry := p.gives("fix the footer")
	p.settings("Tasks")
	p.becomes(entry, "footer")
	assert.Empty(t, p.title())
	p.press("Escape")
	p.until(openTitle + " === 'footer'")
}

func TestOpening_WhatWasTypedOverTheListOfGitHubDoesNotOpenItsTask(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.itemOf(5, "two")
	p := h.attention()
	entry := p.gives("fix the footer")
	p.until("!document.getElementById('tasks').hidden")
	p.becomes(entry, "footer")
	assert.Contains(t, p.titles(), "footer")
	assert.Empty(t, p.title())
}

func TestOpening_ATaskOfATextFromElsewhereStaysClosed(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.becomes(h.asked("fix the footer").ID, "footer")
	assert.Contains(t, p.titles(), "footer")
	assert.Empty(t, p.title())
}

func TestOpening_ShowsTheRowThatAStatusHides(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").run("need", "Which one?")
	p.until("document.querySelector('.task.needs-words') !== null")
	entry := p.gives("fix the footer")
	p.click("#statuses [data-status=needs]")
	p.until("document.querySelectorAll('.task').length === 1")
	p.becomes(entry, "footer")
	assert.Equal(t, "footer", p.title())
	assert.Contains(t, p.titles(), "footer")
}

func TestOpening_LeavesTheKeyboardToATerminal(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	entry := p.gives("fix the footer")
	p.eval("() => { document.hasFocus = () => false; }")
	p.becomes(entry, "footer")
	assert.Equal(t, "footer", p.title())
	assert.False(t, p.is("document.activeElement.id === 'box'"))
	p.eval("() => { delete document.hasFocus; dispatchEvent(new Event('focus')); }")
	p.until("document.activeElement.id === 'box'")
}

func TestOpening_ATextAtAFinishedTaskThatBecameNewWorkOpensIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	h.over("S1")
	p.rounds()
	entry := p.gives("fix the footer too")
	assert.Empty(t, p.title())
	p.becomes(entry, "footer")
	assert.Equal(t, "footer", p.title())
}

func TestOpening_AnOfferedTextStartedAsNewWorkOpensItsTask(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	h.offers("fix the footer", one)
	p.click(".task .unsent button:text-is('Start new task')")
	p.until(offerGone)
	p.becomes(h.newest(store.AuthorUser).ID, "footer")
	assert.Equal(t, "footer", p.title())
}

func TestOpening_OneTheUserOpenedAndLeftBeforeItsSessionStaysClosed(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	entry := p.gives("fix the footer")
	h.front.edits("/api/state", func(reply map[string]any) {
		for _, one := range reply["tasks"].([]any) {
			one.(map[string]any)["there"] = false
		}
	})
	p.becomes(entry, "footer")
	assert.Empty(t, p.title())
	p.openTask("footer")
	p.press("Escape")
	h.front.edits("/api/state", nil)
	p.rounds()
	assert.Empty(t, p.title())
}
