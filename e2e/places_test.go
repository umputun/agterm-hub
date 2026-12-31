//go:build e2e

package e2e

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

const eventCount = "document.querySelectorAll('.event').length"

// placed puts another place into the record, once the page has saved its own.
func (p *page) placed(change func(at *store.Place)) {
	p.t.Helper()
	p.savesPlace(func(*store.Place) {})
	p.quiet()
	at := p.h.savedPlace()
	change(&at)
	p.h.change(func(ctx context.Context, s *store.Store) error { return s.SavePlace(ctx, at) })
}

func TestPlaces_TheOpenTaskIsOpenAgainAndATextOfAnotherStaysThere(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	p.openTask("one")
	p.types("use blue")
	p.quiet()
	p.openTask("three")
	p.savesPlace(func(at *store.Place) { at.Task = three })
	h.restart()
	p.load()
	p.until(openTitle + " === 'three' && " + boxIs + "'' && " + boundTo + " === 'To · app · three' && !" + noneOpen)
	p.until("document.querySelector('.task .held')?.textContent === 'Draft: use blue'")
	p.openTask("one")
	assert.Equal(t, []string{"use blue", "To · app · one"}, []string{p.box(), p.bound()})
	p.press("Escape")
	p.savesPlace(func(*store.Place) {})
	h.restart()
	p.load()
	p.until(rowCount + " === 3")
	p.quiet()
	assert.Empty(t, p.title())
}

func TestPlaces_TheOpenTaskWaitsForItsRow(t *testing.T) {
	for _, one := range []struct{ name, typed, want string }{{"with a new text", "fix it", ""}, {"with none", "", "three"}} {
		t.Run(one.name, func(t *testing.T) {
			h := newHub(t)
			p, _, _, three := h.three()
			p.openTask("three")
			p.savesPlace(func(at *store.Place) { at.Task = three })
			p.beforeTheRows(func() {
				p.rounds()
				assert.Empty(t, p.title())
				assert.Equal(t, three, h.savedPlace().Task)
				p.types(one.typed)
			})
			p.until(rowCount + " === 3 && " + openTitle + " === " + quoted(one.want))
			p.savesPlace(func(at *store.Place) {
				if one.want != "" {
					at.Task = three
				}
			})
			assert.Equal(t, []string{one.want, one.typed}, []string{p.title(), p.box()})
		})
	}
}

func TestPlaces_TheOverviewShowsOnceTheUserTypesBeforeTheRowIsHere(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	p.placed(func(at *store.Place) { at.Task = 99 })
	h.front.edits("/api/state", func(reply map[string]any) { reply["ready"] = false })
	p.load()
	p.until(rowCount + " === 3")
	p.rounds()
	assert.Zero(t, p.num(eventCount))
	p.types("fix it")
	p.until(eventCount + " === 3")
}

func TestPlaces_AnotherTabPickedBeforeTheRowIsHereLeavesTheTaskClosed(t *testing.T) {
	for _, one := range [][3]string{{"tasks", "#to-done", "completed"}, {"completed", "#to-tasks", "tasks"}} {
		t.Run(one[0], func(t *testing.T) {
			h := newHub(t)
			p, _, _, three := h.three()
			p.placed(func(at *store.Place) { at.View, at.Task = one[0], three })
			p.beforeTheRows(func() { p.click(one[1]) })
			p.savesPlace(func(at *store.Place) { at.View = one[2] })
			p.rounds()
			assert.Empty(t, p.title())
			assert.Zero(t, h.savedPlace().Task)
		})
	}
}

func TestPlaces_APicturePastedBeforeTheRowIsHereIsNotForTheTaskThatWasOpen(t *testing.T) {
	h := newHub(t)
	p, _, _, three := h.three()
	p.openTask("three")
	p.savesPlace(func(at *store.Place) { at.Task = three })
	var release func()
	p.beforeTheRows(func() {
		release = h.front.hold("/api/image")
		p.pastes(1, "")
		p.until("!(" + boxFree + ")")
	})
	p.until(rowCount + " === 3")
	p.rounds()
	release()
	p.until(pasted + " === 1 && " + boxFree)
	assert.Equal(t, []string{"", "New task"}, []string{p.title(), p.bound()})
}

func TestPlaces_AnAnswerOverTheBoxStaysUnseenWhileTheOpenTaskWaitsForItsRow(t *testing.T) {
	for name, text := range map[string]string{"with no text": "", "with a text": "use blue"} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			p, _, _, three := h.three()
			p.openTask("three")
			p.types(text)
			p.savesPlace(func(at *store.Place) { at.Task = three })
			p.empty()
			h.boss.run("answer", strconv.FormatInt(h.asked("what runs?").ID, 10), "Nothing.")
			p.beforeTheRows(func() {
				p.until(boxIs + quoted(text) + " && document.getElementById('new-count').textContent === '1'")
				p.quiet()
				assert.Empty(t, p.text("#asked"))
				assert.Equal(t, "1", p.text("#new-count"))
				assert.Equal(t, three, h.savedPlace().Task)
			})
		})
	}
}
