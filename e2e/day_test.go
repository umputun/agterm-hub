//go:build e2e

package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/forge"
	"github.com/umputun/agterm-hub/app/forge/program"
	"github.com/umputun/agterm-hub/app/store"
)

// expressions about the page of an empty list
const (
	boardTop   = "document.getElementById('board').scrollTop"
	dayParts   = "[...document.querySelectorAll('.calm h3')].map((n) => n.firstChild.textContent)"
	itemTold   = "document.getElementById('item-about').textContent"
	taskOpened = "document.querySelector('#inspect:not([hidden]) h2')?.textContent"
)

// dayHub counts at once what changed in the code, for which an empty list waits.
func dayHub(t *testing.T) *hub {
	t.Helper()
	return newHub(t, setup{looks: 10 * time.Millisecond})
}

// zoneAt is a zone in which it is that hour now.
func zoneAt(hour int) string {
	return fmt.Sprintf("Etc/GMT%+d", (time.Now().UTC().Hour()-hour+11+24)%24-11)
}

// commits has git tell what changed in the projects: commits, added and removed lines. No other one has a main branch.
func (h *hub) commits(projects map[string][3]int) {
	h.programs.answer("git ", func(c program.Command) ([]byte, error) {
		own, there := projects[filepath.Base(c.Args[2])]
		if !there {
			return nil, nil
		}
		if c.Args[3] == "for-each-ref" {
			return []byte("refs/heads/master\n"), nil
		}
		return []byte(strings.Repeat("commit\n", own[0]) + fmt.Sprintf("%d\t%d\tmain.go\n", own[1], own[2])), nil
	})
}

// stood takes a part out of the time a task ran, in hours before now.
func (h *hub) stood(task int64, from, to float64) {
	h.t.Helper()
	now := store.Now()
	h.sql("INSERT INTO pauses (task, since, until) VALUES (?, ?, ?)", task, now-from*3600, now-to*3600)
}

// dayPage is the page of an empty list with these tasks of the day, where it is that hour now.
func (h *hub) dayPage(hour int, l look, tasks ...ran) *page {
	h.t.Helper()
	h.commits(nil)
	h.calm(tasks...)
	l.zone = zoneAt(hour)
	p := h.open(l)
	p.waitFor(".calm")
	return p
}

func building(title, project string, from, to float64) ran {
	return ran{title, project, []spent{{from, to, "implementing"}}}
}

func TestDay_TellsWhatWasDone(t *testing.T) {
	h := dayHub(t)
	h.commits(map[string][3]int{"docs": {1, 30, 0}, "old": {9, 900, 900}, "app": {12, 1200, 300}})
	ids := h.calm(ran{"Fix the hook", "app", []spent{{6, 5, "analyzing"}, {5, 2, "implementing"}}}, ran{"Read the docs", "docs", []spent{{2.5, 2, "reviewing"}, {2, 1.5, "waiting"}}},
		building("Draw it", "app", 2.75, 1), ran{"From yesterday", "old", []spent{{20, 19, "planning"}}})
	h.stood(ids[0], 4, 3)
	p := h.open(look{})
	p.waitFor("div.code")
	assert.Equal(t, []string{"3done today", "5h 45mof work", "3h 0mthe longest task", "3at once at most"}, p.texts(".figures div"))
	assert.Equal(t, "the last task ended 1h ago", p.text(".calm > h2 span"))
	assert.Equal(t, []string{"Today", "Where the time went", "What changed in the code", "Tasks by day"}, get[[]string](p, dayParts))
	assert.Equal(t, []string{"app 3 on 1 line", "docs 1 on 1 line"}, p.each(".hours .own",
		"n.querySelector('.place').textContent + ' ' + n.querySelectorAll('.runs i').length + ' on ' + new Set([...n.querySelectorAll('.runs i')].map((i) => i.getBoundingClientRect().top)).size + ' line'"))
	assert.Equal(t, []string{"Analyzing19 %", "Implementing71 %", "In review10 %"}, p.texts(".split.words > span"))
	assert.Equal(t, []string{"app", "12 commits", "added,removed", "+1,200 −300", "docs", "1 commit", "added", "+30 −0"},
		p.each("div.code > *", "n.textContent || [...n.children].map((i) => i.className).join()"))
	const inside = `(() => { const box = document.querySelector('.scale').getBoundingClientRect();
  return [...document.querySelectorAll('.runs i, .scale .now')].every((n) => { const r = n.getBoundingClientRect(); return r.left >= box.left - 1 && r.right <= box.right + 1; }); })()`
	assert.True(t, p.is(inside))

	// the shorter of two that ran at once can be pressed too
	p.click(".runs:last-child i[title^='Fix the hook']:last-of-type, .runs i[title^='Fix the hook']")
	p.until(taskOpened + " === 'Fix the hook'")
	assert.True(t, p.sees(".calm"))
	p.press("Escape")
	p.until("document.getElementById('inspect').hidden")
	p.press("Control+f")
	p.types("nowhere")
	p.until("document.querySelector('#board .empty')?.textContent === 'No task has “nowhere”.'")
	p.press("Escape", "Escape")
	p.waitFor(".calm")

	// the mark of now left the chart in the last seconds of an hour
	p.standsAt(time.Now().Truncate(time.Hour).Add(time.Hour - time.Second))
	p.click("#full")
	p.until("document.querySelector('.scale .now') !== null")
	assert.True(t, p.is(inside))
}

func TestDay_ATaskFiledLongAgoOpensAndLeavesNoRowInCompleted(t *testing.T) {
	h := dayHub(t)
	p := h.dayPage(15, look{}, building("Fix the hook", "app", 50, 49))
	assert.Equal(t, "1", p.text(".figures b"))
	p.click(".runs i")
	p.until(taskOpened + " === 'Fix the hook'")
	p.rounds()
	assert.True(t, p.sees("#inspect"))
	p.press("Escape")
	p.until("document.getElementById('inspect').hidden")
	p.eval(`() => { document.querySelector('.runs i').click(); document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })); }`)
	p.until("document.getElementById('inspect').hidden")
	p.quiet()
	p.click("#to-done")
	p.until("document.querySelector('#board .empty')?.textContent === 'Nothing completed in the last 24 hours.'")
}

func TestDay_OffersTheNewestItemsOfBothForges(t *testing.T) {
	h := dayHub(t)
	h.session(agtermtest.Session{ID: "W", Name: "web", Cwd: h.checkout("web", gitlabHost)})
	h.session(agtermtest.Session{ID: "G", Name: "app", Cwd: h.checkout("app")})
	for number := 1; number <= 4; number++ {
		h.found(item{number: number, title: fmt.Sprintf("a pull %d", number), at: store.Now() - float64(3600*(20-2*number))})
		h.found(item{number: number, title: fmt.Sprintf("an issue %d", number), forge: forge.GitLab, repo: "owner/web", kind: "issue", at: store.Now() - float64(3600*(21-2*number))})
	}
	h.found(item{number: 9, title: "for others", section: "waiting"})
	p := h.open()
	p.until("document.querySelectorAll('.offer').length === 6")
	assert.Equal(t, []string{"an issue 2", "a pull 2", "an issue 3", "a pull 3", "an issue 4", "a pull 4"}, p.texts(".offer p"))
	assert.Equal(t, "newest from GitHub and GitLab", p.text(".offers h3 span"))
	p.click(".offer:nth-child(6)")
	p.until(itemTold + ".includes('an issue 4')")
	assert.Contains(t, p.attr("#to-gitlab", "class"), "on")
	p.press("Escape", "Escape")
	p.until("document.querySelector('.calm') !== null && !document.getElementById('tasks').hidden")
	p.press("ArrowUp")
	p.until(itemTold + ".includes('a pull 4')")
}
