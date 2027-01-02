package screen

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPattern_SpaceIsAnyWhiteSpace(t *testing.T) {
	assert.Equal(t, []string{"a\u00a0b", "b"}, pattern(`a\s([^\s]+)`).FindStringSubmatch("a\u00a0b c"))
}

func TestRowsOf(t *testing.T) {
	assert.Empty(t, rowsOf(""))
	assert.Equal(t, []string{"", "a", ""}, rowsOf("\na\r\n\n"))
}

func TestIsRule(t *testing.T) {
	line := strings.Repeat("─", 11)
	assert.True(t, isRule("  "+line+" ", "─"))
	assert.False(t, isRule(line[:len("─")*10], "─"), "too short")
	assert.False(t, isRule(line+"x", "─"))
	assert.False(t, isEdge("  "+line, "─"))
	assert.Equal(t, []int{1}, edges([]string{" " + line, line, "x"}, "─"))
}

func TestDedent(t *testing.T) {
	assert.Equal(t, "a\n\n  b", dedent("  a\n \n    b"))
	assert.Equal(t, "\n", dedent("  \n "))
}

func TestClip(t *testing.T) {
	assert.Equal(t, "año", clip(" año ", 3))
	assert.Equal(t, "añ…", clip("años", 3))
	assert.Equal(t, "ños", tailOf("años", 3))
	assert.Equal(t, "años", tailOf("años", 9))
}

func TestWrappedRows(t *testing.T) {
	for name, tt := range map[string]struct {
		line string
		want int
	}{
		"empty": {"", 1}, "fits": {"aaaa bbbbb", 1}, "between words": {"aaaaaa bbbbb", 2}, "long word": {strings.Repeat("x", 21), 3},
		"long word after a short one": {"ab " + strings.Repeat("x", 18), 3}, "runes": {strings.Repeat("é", 10), 1},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, tt.want, wrappedRows(tt.line, 10)) })
	}
}

func TestExpandTabs(t *testing.T) {
	assert.Equal(t, "a       b", expandTabs("a\tb"))
	assert.Equal(t, "12345678        x", expandTabs("12345678\tx"))
}
