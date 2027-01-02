package live

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/agents"
)

func TestScreenTurn_KnowsWhichCallsHaveTheirResult(t *testing.T) {
	got := ScreenTurn("C1", agents.Turn{State: agents.Running, Results: map[string]bool{"q1": true}})
	assert.True(t, got.Answered("q1"))
	assert.False(t, got.Answered("q2"))
}
