//go:build e2e

package e2e

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var switchTasks = setup{settings: map[string]string{"switch-tasks": "true"}}

// holds presses keys while ⌃ is held, and calls what follows before it lets go.
func (p *page) holds(keys []string, then func()) {
	p.t.Helper()
	p.eval("() => { addEventListener('keydown', (e) => { if (e.key === 'Tab') window.tab = e; }, true); }")
	require.NoError(p.t, p.Keyboard().Down("Control"))
	p.press(keys...)
	then()
	require.NoError(p.t, p.Keyboard().Up("Control"))
}

// switches is the list of tasks that ⌃⇥ goes through, and the one it stands at.
func (p *page) switches() (all []string, at string) {
	p.t.Helper()
	if !p.sees("#switch") {
		return nil, ""
	}
	return p.texts("#switch button > :nth-child(2)"), p.text("#switch .at > :nth-child(2)")
}

func (p *page) switchesNothing() {
	p.t.Helper()
	all, _ := p.switches()
	assert.Empty(p.t, all)
}

func TestSwitch_GoesThroughTheTasksSeenLastAndOpensOneAsControlIsLetGo(t *testing.T) {
	h := newHub(t, switchTasks)
	p, _, _, _ := h.three()
	h.work("S4", "four", "web")
	p.waitFor(rowTitled("four"))
	p.openTask("three")
	p.openTask("one")
	tests := []struct {
		name string
		keys []string
		at   string
		all  []string
	}{
		{"the one before", []string{"Tab"}, "three", []string{"one", "three", "two", "four"}},
		{"and back", []string{"Tab"}, "one", []string{"three", "one", "two", "four"}},
		{"one he never saw", []string{"Tab", "Tab", "Tab"}, "four", []string{"one", "three", "two", "four"}},
		{"back a step", []string{"Tab", "Tab", "Shift+Tab"}, "one", []string{"four", "one", "three", "two"}},
		{"round the start", []string{"Tab", "Shift+Tab", "Shift+Tab"}, "two", []string{"one", "four", "three", "two"}},
		{"back at once", []string{"Shift+Tab"}, "three", []string{"two", "one", "four", "three"}},
	}
	for _, tt := range tests {
		before := p.title()
		p.holds(tt.keys, func() {
			all, at := p.switches()
			assert.Equal(t, tt.all, all, tt.name)
			assert.Equal(t, tt.at, at, tt.name)
			assert.Equal(t, before, p.title(), "nothing opens before")
		})
		p.until(openTitle + " === " + quoted(tt.at))
		p.switchesNothing()
		assert.True(t, p.is("tab.defaultPrevented && document.activeElement.id === 'box'"))
	}
}

func TestSwitch_StaysWhereItWas(t *testing.T) {
	tests := []struct {
		name string
		then func(h *hub, p *page, one int64)
	}{
		{"esc", func(_ *hub, p *page, _ int64) { p.press("Escape") }},
		{"another key", func(_ *hub, p *page, _ int64) { p.press("c") }},
		{"away from the page", func(_ *hub, p *page, _ int64) { p.eval("() => { dispatchEvent(new Event('blur')); }") }},
		{"snoozed meanwhile", func(h *hub, p *page, one int64) {
			h.post("/api/snooze", map[string]any{"tasks": []int64{one}, "length": "1h"})
			p.until("document.querySelectorAll('.task').length === 2")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHub(t, switchTasks)
			p, one, _, _ := h.three()
			p.openTask("one")
			p.openTask("two")
			p.holds([]string{"Tab"}, func() {
				_, at := p.switches()
				assert.Equal(t, "one", at)
				tt.then(h, p, one)
			})
			p.quiet()
			p.switchesNothing()
			assert.Equal(t, "two", p.title())
			assert.False(t, p.sees("#stopping"))
		})
	}
}

func TestSwitch_ComesFromAnyPlaceAndKeepsTheTextThere(t *testing.T) {
	h := newHub(t, switchTasks)
	p, _, _, _ := h.three()
	p.searchesFor("one")
	p.until("document.querySelectorAll('.task').length === 1")
	p.holds([]string{"Tab", "Tab"}, func() {})
	p.until(openTitle + " === 'three' && document.querySelectorAll('.task').length === 3")
	p.types("and the docs")
	p.press("Control+j")
	p.waitFor("#chats")
	p.types("what is new")
	p.holds([]string{"Tab"}, func() {
		_, at := p.switches()
		assert.Equal(t, "three", at)
	})
	p.until(openTitle + " === 'three'")
	assert.Equal(t, "and the docs", p.box())
	p.press("Control+j")
	p.until("document.getElementById('box').value === 'what is new'")
}

func TestSwitch_LeavesTheKeysToAgtermUntilItIsTurnedOn(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.openTask("one")
	p.openTask("two")
	leaves := func(where string) {
		for _, key := range []string{"Tab", "Shift+Tab"} {
			p.holds([]string{key}, p.switchesNothing)
			assert.False(t, p.is("tab.defaultPrevented"), where)
		}
	}
	leaves("box")
	p.press("Control+f")
	leaves("search")
	assert.True(t, p.is("document.activeElement.id === 'query'"))
	p.press("Escape")
	p.menu(rowTitled("three"))
	leaves("menu")
	p.press("Escape")
	assert.Equal(t, "two", p.title())

	p.settings("Tasks")
	p.click("#set-switch-tasks")
	p.waitFor("#set-switch-tasks[aria-checked=true]")
	p.holds([]string{"Tab"}, p.switchesNothing)
	assert.True(t, p.is("tab.defaultPrevented"), "not to another session with the settings open")
	p.press("Escape")
	p.until("!document.getElementById('prefs').open")
	p.menu(rowTitled("three"))
	p.holds([]string{"Tab"}, p.switchesNothing)
	assert.True(t, p.is("tab.defaultPrevented"))
	p.press("Escape")
	p.holds([]string{"Tab"}, func() {})
	p.until(openTitle + " === 'one'")
}

func TestSwitch_IsNotCoveredByAnOpenPanel(t *testing.T) {
	h := accounts(t, switchTasks.settings, account{"full", 99, 3, 0})
	p, _, _, _ := h.three()
	p.openTask("one")
	p.press("Control+g")
	p.waitFor("#limits .limit")
	p.holds([]string{"Tab"}, func() {
		assert.False(t, p.sees("#limits"))
		assert.True(t, p.sees("#switch"))
		p.press("Escape")
	})
	assert.Equal(t, "one", p.title())
}

func TestSwitch_AnAnswerThatCameInUnderTheListWasNotOnScreen(t *testing.T) {
	tests := []struct {
		name string
		then func(t *testing.T, h *hub, p *page, one int64)
	}{
		{"he stays", func(_ *testing.T, h *hub, p *page, one int64) {
			p.press("Escape")
			p.readsAll(one, h.task(one).Result)
		}},
		{"he goes on", func(t *testing.T, h *hub, p *page, one int64) {
			require.NoError(t, p.Keyboard().Up("Control"))
			p.until(openTitle + " === 'two'")
			p.quiet()
			assert.Less(t, h.task(one).Seen, h.task(one).Result)
			assert.Zero(t, h.task(one).Archived)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHub(t, switchTasks)
			p, one, _, _ := h.three()
			p.openTask("two")
			p.openTask("one")
			p.holds([]string{"Tab"}, func() {
				h.claude("S1").run("finish", "All done.")
				p.until(talkSays + ".includes('All done.')")
				p.quiet()
				assert.Less(t, h.task(one).Seen, h.task(one).Result)
				tt.then(t, h, p, one)
			})
		})
	}
}

func TestSwitch_EndsAsAnotherProgramOpensATask(t *testing.T) {
	h := newHub(t, switchTasks)
	p, _, _, three := h.three()
	p.openTask("one")
	p.openTask("two")
	p.holds([]string{"Tab"}, func() {
		assert.Equal(t, http.StatusOK, p.wished(three, false))
		p.switchesNothing()
	})
	p.quiet()
	assert.Equal(t, "three", p.title())
}

func TestSwitch_HasNoListForTheOpenTaskAlone(t *testing.T) {
	h := newHub(t, switchTasks)
	h.work("S1", "one", "app")
	p := h.open(look{width: 1300})
	p.openTask("one")
	for _, key := range []string{"Tab", "Shift+Tab"} {
		p.holds([]string{key}, p.switchesNothing)
		assert.True(t, p.is("tab.defaultPrevented"), key)
	}
	assert.Equal(t, "one", p.title())
}
