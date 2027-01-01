//go:build e2e

package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

func TestPanel_OneOpenInASessionNeedsTheUserAndAPressGoesThere(t *testing.T) {
	h := newHub(t)
	h.trio()
	h.app.ChangeSession("S2", func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{ID: "O1"}} })
	h.restart()
	p := h.open()
	p.until("document.querySelector('.task .answer-there') !== null")
	assert.Equal(t, 1, p.count(".task .answer-there"))
	p.openTask("two")
	assert.Equal(t, "A panel open in its session waits for you", p.text("#about .answer-here"))
	p.types("is it stuck?")
	p.press("Enter")
	p.until("document.getElementById('box').value === ''")
	assert.Contains(t, h.claude("S2").takes(), "is it stuck?")
	p.click("#about .answer-there")
	h.eventually("the session with its panel is in front", func() bool { s, _ := h.app.Session("S2"); return s.Selected })
	assert.Empty(t, h.panel())
}
