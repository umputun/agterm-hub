//go:build e2e

package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTasks_TheArrowsOpenATaskAndEscLeavesIt(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	assert.Equal(t, "box", p.str(focused))
	for _, step := range [][2]string{{"ArrowUp", "two"}, {"ArrowUp", "three"}, {"ArrowDown", "two"}, {"ArrowDown", ""}, {"ArrowUp", "two"}, {"Escape", ""}} {
		p.press(step[0])
		assert.Equal(t, step[1], p.title(), step[0])
	}
	p.press("ArrowUp")
	assert.Equal(t, "To · web · two", p.bound())
}
