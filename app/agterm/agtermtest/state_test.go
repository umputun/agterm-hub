package agtermtest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSession_PanesByPlaceAndID(t *testing.T) {
	s := Session{Left: Pane{ID: "P1"}, Right: &Pane{ID: "P2"}, Scratch: &Pane{ID: "P3", Settles: 1}}
	assert.Equal(t, "P2", s.at(right).ID)
	assert.Equal(t, "P3", s.at(scratch).ID)
	assert.Nil(t, s.at("top"))
	assert.Equal(t, left, s.byID("p1"))
	assert.Empty(t, s.byID("P3"), "its terminal is not there yet")
}

func TestReply_Answers(t *testing.T) {
	assert.False(t, Reply{Text: " "}.answers())
	assert.True(t, Reply{None: true}.answers() && Reply{Text: "no"}.answers() && Reply{Picks: []string{"No"}}.answers())
}
