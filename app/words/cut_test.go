package words

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClip(t *testing.T) {
	assert.Equal(t, "ab", Clip(" ab ", 2))
	assert.Equal(t, "ä…", Clip("ä bc", 3))
	assert.Equal(t, "éb", LastRunes("aéb", 2))
	assert.Len(t, []rune(Clip(strings.Repeat("é", 50), 20)), 20)
}

func TestShorten(t *testing.T) {
	assert.Equal(t, "one two", Shorten(" one\n two ", 7))
	assert.Equal(t, "one ...", Shorten("one two three", 10))
	assert.Equal(t, "...", Shorten("https://example.com/a/long/address and more", 20))
	assert.Empty(t, Shorten("", 5))
}
