//go:build e2e

package e2e

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// lists has the transcript of a Claude name these skills, each with what it is for.
func (c *claude) lists(skills ...[2]string) {
	c.h.t.Helper()
	var names, lines []string
	for _, one := range skills {
		names, lines = append(names, one[0]), append(lines, "- "+one[0]+": "+one[1])
	}
	c.talk(timed("attachment", 1, row{"attachment": row{"type": "skill_listing", "content": strings.Join(lines, "\n"), "names": names, "isInitial": true}}), prompt("go"))
}

// offered are the skills in the open list, the marked one with a sign.
func (p *page) offered() []string {
	p.t.Helper()
	return p.each("#skills:not([hidden]) b", "n.textContent + (n.parentNode.classList.contains('on') ? ' <' : '')")
}

func TestSkills_ASlashOffersThemAndCompletesThePickedOne(t *testing.T) {
	h := newHub(t)
	p := h.open()
	h.boss.lists([2]string{"commit", "Save the work"}, [2]string{"commit-only", "Save alone"}, [2]string{"tools:mm-copy", "Copy it"}, [2]string{"review-pr", "Look at a PR"})
	p.types("/")
	p.until("document.querySelectorAll('#skills:not([hidden]) .skill').length === 4")
	all := p.offered()
	assert.ElementsMatch(t, []string{"/commit <", "/commit-only", "/review-pr", "/tools:mm-copy"}, all)
	assert.True(t, slices.IsSorted(all))
	assert.Equal(t, "Save the work", p.text(".skill.on span"))
	for _, step := range []struct {
		typed string
		want  []string
	}{{"co", []string{"/commit <", "/commit-only", "/tools:mm-copy"}}, {"mmit-", []string{"/commit-only <"}}, {"x", []string{}}} {
		p.types(step.typed)
		assert.Equal(t, step.want, p.offered(), step.typed)
	}
	p.press(slices.Repeat([]string{"Backspace"}, 6)...)
	p.press("ArrowDown")
	assert.Equal(t, []string{"/commit", "/commit-only <", "/tools:mm-copy"}, p.offered())
	p.press("ArrowUp", "ArrowUp")
	assert.Equal(t, []string{"/commit", "/commit-only", "/tools:mm-copy <"}, p.offered())
	p.press("Tab")
	assert.Equal(t, "/tools:mm-copy ", p.box())
	assert.Empty(t, p.offered())
}
