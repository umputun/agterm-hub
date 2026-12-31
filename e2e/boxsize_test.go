//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const chatAtEnd = "((n) => n.scrollHeight - n.scrollTop - n.clientHeight < 2)(document.getElementById('dialogue'))"

func TestBox_AnOpenChatStaysAtItsEndAsTheBoxGrowsOrTheWindowGetsShorter(t *testing.T) {
	h := newHub(t)
	h.answered("what runs?", strings.Repeat("- one\n", 60))
	p := h.open()
	p.press("Control+j")
	p.click(".chat-row")
	p.until("document.querySelectorAll('.reply li').length === 60")
	p.quiet()
	h.front.stand("/api/state", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	p.until("document.getElementById('said').textContent.startsWith('Cannot refresh') && " + chatAtEnd)
	h.front.stand("/api/state", nil)
	for _, word := range []string{"one", "two", "three"} {
		p.types(word)
		p.press("Shift+Enter")
	}
	p.quiet()
	require.True(t, p.is(chatAtEnd))
	for less := 10; less < 60; less += 10 {
		p.size(1100, 760-less)
	}
	p.until(chatAtEnd)
}

func TestPage_FitsANarrowWindow(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	for _, width := range []int{420, 620, 900, 1400} {
		p.size(width, 700)
		for step, keys := range [][]string{{}, {"ArrowUp"}, {"Escape", "Control+j"}, {"Escape"}} {
			p.press(keys...)
			p.frames()
			if step == 0 {
				assert.Equal(t, width > 930, p.sees("#overview"), width)
			}
			assert.True(t, p.is("document.documentElement.scrollWidth <= innerWidth && document.querySelector('footer').getBoundingClientRect().bottom <= innerHeight"), "%d %v", width, keys)
		}
	}
}
