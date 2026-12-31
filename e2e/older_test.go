//go:build e2e

package e2e

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	allPressed = "document.getElementById('every').getAttribute('aria-pressed')"
	rowCount   = "document.querySelectorAll('.task').length"
	mentions   = "document.querySelectorAll('#lines a[data-task]').length"
)

// olderShown is Completed with the tasks of before the last day too.
func (h *hub) olderShown() (p *page, ids [4]int64) {
	h.t.Helper()
	ids = h.many()
	p = h.open()
	p.click("#to-done")
	p.click("#every")
	p.until(rowCount + " === 3")
	return p, ids
}

func rowOf(task int64) string { return fmt.Sprintf(".task[data-id='%d']", task) }

func TestOlder_CompletedShowsAllTasksOnceAskedFor(t *testing.T) {
	h := newHub(t)
	h.many()
	p := h.open()
	assert.False(t, p.sees("#every"))
	p.click("#to-done")
	assert.Equal(t, []string{"three"}, p.titles())
	assert.True(t, p.sees("header #every svg"))
	assert.Equal(t, "Show 2 older, ⌃L", p.attr("#every", "title"))
	p.click("#every")
	p.until(rowCount + " === 3")
	assert.Equal(t, []string{"one", "two", "three"}, p.titles())
	assert.Equal(t, []string{"true", "box"}, []string{p.str(allPressed), p.str(focused)})
	p.press("Control+l")
	p.until(rowCount + " === 1")
	assert.Equal(t, "false", p.str(allPressed))

	p.fill("#query", "two")
	p.until("document.querySelector('#board .empty')?.textContent === 'No task completed in the last 24 hours has “two”.'")
	p.press("Control+l")
	p.until("document.querySelector('.task h3')?.textContent === 'two'")
	p.press("Control+l")
	p.fill("#query", "")
	p.click("#to-tasks")
	p.press("Control+l")
	assert.Equal(t, []string{"at work"}, p.titles())
	assert.Equal(t, "false", p.str(allPressed))
	p.click("#to-chat")
	assert.False(t, p.sees("#every"))
}

func TestOlder_AnOpenOneClosesWithTheButtonUnlessATextIsBegunForIt(t *testing.T) {
	h := newHub(t)
	p, ids := h.olderShown()
	p.click(rowOf(ids[0]))
	p.until(talkSays + ".includes('done 1')")
	p.types("and the docs")
	p.click("#every")
	p.until(rowCount + " === 2")
	p.rounds()
	assert.Equal(t, []string{"one", "three"}, p.titles())
	assert.Equal(t, []string{"one", "and the docs"}, []string{p.title(), p.box()})
	p.press("Control+u", "Control+l")
	p.until(rowCount + " === 3")
	p.press("Control+l")
	p.until(rowCount + " === 1")
	assert.Empty(t, p.title())
}

func TestOlder_ATextThatIsNotSavedStaysWithIt(t *testing.T) {
	t.Run("over a look at Chat", func(t *testing.T) {
		h := newHub(t)
		p, ids := h.olderShown()
		p.click(rowOf(ids[0]))
		h.front.stand("/api/draft", broken)
		p.types("and the docs")
		p.press("Control+j")
		p.rounds()
		p.press("Control+j")
		assert.Equal(t, []string{"one", "and the docs"}, []string{p.title(), p.box()})
	})
	t.Run("opened while the button goes off", func(t *testing.T) {
		h := newHub(t)
		p, ids := h.olderShown()
		h.front.stand("/api/draft", broken)
		p.eval("(row) => { document.getElementById('every').click(); document.querySelector(row).click(); }", rowOf(ids[0]))
		assert.Equal(t, "one", p.title())
		p.types("and the docs")
		p.rounds()
		assert.Equal(t, []string{"one", "and the docs"}, []string{p.title(), p.box()})
	})
}

// dayOld makes a filed task one of before the last day.
func (h *hub) dayOld(task int64) {
	h.t.Helper()
	h.sql("UPDATE tasks SET archived = ? WHERE id = ?", store.Now()-24*3600-1, task)
}

func TestOlder_WithNothingOfTheLastDayTheButtonStillShowsAll(t *testing.T) {
	h := newHub(t)
	ids := h.many()
	h.dayOld(ids[2])
	for _, own := range []look{{}, phone} {
		p := h.open(own)
		press := p.click
		if own.touch {
			press = func(at string, _ ...string) { p.tap(at) }
		}
		press("#to-done")
		p.until("document.querySelector('#board .empty')?.textContent === 'Nothing completed in the last 24 hours.'")
		if own.touch {
			p.fitsAFinger()
		}
		press("#every")
		p.until(rowCount + " === 3")
		assert.Equal(t, []string{"one", "two", "three"}, p.titles())
	}
}
