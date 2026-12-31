//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	pastedPictures = "[...document.querySelectorAll('.shot img')].filter((i) => i.naturalWidth > 0).length"
	largeIsOpen    = "document.getElementById('large').open"
	takeAway       = ".shot [aria-label='Remove the picture']"
)

// pastesPictures puts pictures into the box and waits until they are saved.
func (p *page) pastesPictures(count int) {
	p.t.Helper()
	p.pastes(count, "")
	p.until(fmt.Sprintf("%s === %d && %s", pastedPictures, count, boxFree))
}

func TestImages_OneOpensLargeAndNothingIsPressedOrReadBehindIt(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	p.openTask("one")
	p.pastesPictures(1)
	p.types("like this")
	p.press("Enter")
	p.until("document.querySelector('#lines .pics img')?.naturalWidth > 0 && " + boxSent)
	c := h.claude("S1")
	require.Contains(t, c.takes(), "like this")
	for _, way := range []string{"click", "Escape"} {
		p.quiet()
		read, before := h.task(one).Seen, len(h.front.posts("/api/send"))
		p.click("#lines .pics img")
		assert.True(t, p.is(largeIsOpen+" && document.getElementById('large-image').naturalWidth > 0"))
		p.types("yes")
		p.press("Enter", "Control+j")
		c.run("finish", "Done, "+way+".")
		p.until("document.querySelector('#lines').textContent.includes('Done, " + way + ".')")
		p.quiet()
		assert.Len(t, h.front.posts("/api/send"), before)
		assert.Equal(t, read, h.task(one).Seen)
		if way == "click" {
			require.NoError(t, p.Mouse().Click(5, 5))
		} else {
			p.press("Escape")
		}
		p.until("!" + largeIsOpen)
		p.untilHere("the result is read", func() bool { now := h.task(one); return now.Seen == now.Result })
		assert.Equal(t, []string{"one", ""}, []string{p.title(), p.box()})
		p.types("no")
		assert.Equal(t, "no", p.box())
		p.fill("#box", "")
	}
}

func TestImages_PastedOnesGoOutAsPathsAfterTheText(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.types("make it look like this")
	p.pastesPictures(2)
	p.press("Enter")
	p.until(boxSent + " && !document.querySelector('.shot') && !!document.querySelector('.task')")
	text, paths, _ := strings.Cut(h.newest(store.AuthorUser).Text, "\n")
	assert.Equal(t, "make it look like this", text)
	assert.ElementsMatch(t, h.pictures(), strings.Split(paths, "\n"))
	assert.Equal(t, "make it look like this [2 images]", p.text(".task h3"))
	p.until(sentSign)
	p.pastesPictures(1)
	assert.Empty(t, p.said(), "the next one was not sent")
}

func TestImages_OneShowsInChatAndInAllPlacesOfAnAnswer(t *testing.T) {
	const drawn = "document.querySelector('%s .pics img')?.naturalWidth > 0"
	h := newHub(t)
	p := h.open()
	named := filepath.Join(h.root, "cat.png")
	require.NoError(t, os.WriteFile(named, png, 0o600))
	entry := strconv.FormatInt(h.asked("draw a cat").ID, 10)
	h.boss.run("answer", entry, "A cat:\n"+named)
	h.boss.run("done", entry)
	p.until(fmt.Sprintf(drawn, "#asked"))
	p.press("Control+j")
	p.until(fmt.Sprintf(drawn, "#events .answer"))
	p.click("#events .answer .pics img")
	assert.True(t, p.is(largeIsOpen+" && document.getElementById('chat').hidden"))
	p.press("Escape")
	p.click("#events .answer h3")
	p.until(fmt.Sprintf(drawn, "#chat"))
	p.press("Control+n")
	p.pastesPictures(1)
	p.types("look")
	p.press("Enter")
	p.until(fmt.Sprintf(drawn, "#chat") + " && document.querySelector('#chat .words').innerText.trim() === 'look'")
}

func TestImages_OneStaysOverAReloadUntilItsCrossTakesIt(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.types("like this ")
	p.pastesPictures(2)
	p.reload()
	p.until("document.getElementById('box').value === 'like this ' && " + pastedPictures + " === 2")
	first := p.str("document.querySelector('.shot img').src")
	p.click(takeAway)
	p.until(pastedPictures + " === 1")
	assert.NotContains(t, p.each(".shot img", "n.src"), first)
	assert.False(t, p.is(largeIsOpen))
	assert.Equal(t, []string{"like this ", "box"}, []string{p.box(), p.str(focused)})
	p.click(".shot img")
	assert.True(t, p.is(largeIsOpen))
	p.press("Escape")
	p.click(takeAway)
	p.until("!document.querySelector('.shot') && " + boxFree)
	p.quiet()
	assert.Empty(t, h.pictures())
	assert.Equal(t, "like this ", h.draft(store.ViewTasks, 0, 0))
}

func TestImages_APathInsideALineAndATextWithAPictureStayText(t *testing.T) {
	h := newHub(t)
	p := h.open()
	p.pastes(1, "42")
	p.pastes(0, "words")
	p.quiet()
	assert.Empty(t, h.front.posts("/api/image"))
	assert.Zero(t, p.count(".shot"))
	p.fill("#box", "")
	p.pastesPictures(1)
	note := "do not delete " + h.pictures()[0]
	p.types(note)
	p.reload()
	p.until("document.getElementById('box').value !== ''")
	assert.Equal(t, note, p.box())
	p.click(takeAway)
	p.reload()
	p.until("document.getElementById('box').value !== ''")
	assert.Equal(t, note, p.box())
	assert.Zero(t, p.count(".shot"))
}

func TestTasks_MovedWorkSaysSoAndATextForItIsNewWork(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").run("moved", "The page session has it.")
	h.claude("S1").adds(ended(-.01))
	p.until("document.querySelector('.task .phase')?.textContent === 'Moved'")
	p.openTask("one")
	p.until("document.querySelector('#lines .result .end')?.textContent === 'Moved'")
	assert.Contains(t, p.bound(), "New task")
	p.types("and the footer")
	p.press("Enter")
	p.until(boxSent)
	sent := h.newest(store.AuthorUser)
	assert.Equal(t, "and the footer", sent.Text)
	assert.Zero(t, sent.Task)
	assert.Contains(t, sent.Context, "took it over")
	assert.Contains(t, sent.Context, "> The page session has it.")
	p.until("![...document.querySelectorAll('.task h3')].some((n) => n.textContent === 'one')")
	p.click("#to-done")
	assert.False(t, slices.Contains(p.titles(), "one"))
}
