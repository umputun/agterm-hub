//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCode_TheButtonOfABlockCopiesAllOfIt(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	const code = "for f in *.go; do\n    gofmt -l \"$f\"\n\ndone"
	words := make([]string, 80)
	for n := range words {
		words[n] = fmt.Sprintf("w%03d", n)
	}
	h.says(one, "Run `ls`, then:\n\n```sh\n"+code+"\n```\n\n- or\n  ```\n  "+strings.Join(words, " ")+"\n  ```")
	p.openTask("one")
	p.waitFor("#lines pre")
	p.types("draft")
	assert.Equal(t, 2, p.count("#lines .snippet button"))
	p.click("#lines .snippet button >> nth=0")
	p.until("document.querySelectorAll('#lines .copied').length === 1")
	assert.Equal(t, code, p.str("window.copied"))
	h.says(one, "One more line")
	p.until("document.getElementById('lines').textContent.includes('One more line')")
	assert.Equal(t, []string{"true", "false"}, p.each("#lines .snippet button", "String(n.matches('.copied'))"))
	p.click("#lines .snippet button >> nth=1")
	p.until("window.copied.endsWith(' w079')")
	p.types("ed")
	assert.Equal(t, "drafted", p.box())
	under := p.str(`(() => {
  const text = document.querySelectorAll('#lines pre')[1].querySelector('code').firstChild, by = document.querySelectorAll('#lines .snippet button')[1].getBoundingClientRect(), r = document.createRange();
  for (let at = 0; ; at += 5) { r.setStart(text, at); r.setEnd(text, at + 4); if (r.getBoundingClientRect().right > by.left + 4) return String(r); }
})()`)
	p.press("Control+f")
	p.types(under)
	p.until("CSS.highlights.get('now')?.size === 1")
	assert.True(t, p.is("[...CSS.highlights.get('now')][0].getBoundingClientRect().right <= document.querySelectorAll('#lines .snippet button')[1].getBoundingClientRect().left"))
	p.eval("() => { navigator.clipboard.writeText = async () => { throw new Error('No access.'); }; }")
	p.click("#lines .snippet button >> nth=0")
	p.until("document.getElementById('said').textContent === 'Not copied. No access.'")
}
