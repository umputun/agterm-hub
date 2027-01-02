package claude

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/config"
)

func TestAgent_WithoutAServerNothingRuns(t *testing.T) {
	a := New(Params{Home: t.TempDir(), Settings: func() config.Settings { return config.Settings{Claude: []string{"claude"}} }})
	assert.Empty(t, a.Conversation("P1"))
	assert.False(t, a.Listens("P1"))
	assert.False(t, a.Takes("P1", agents.Turn{}))
	assert.False(t, a.CutOff("P1", agents.Turn{}, 1))
	assert.Empty(t, a.Permissions("C1"))
	assert.Empty(t, a.Status("S1"))
	_, held := a.Pending("C1")
	assert.False(t, held)
	require.ErrorIs(t, a.Answer("Q1", nil), agents.ErrNotHeld)
	a.Notify("P1", true)
	a.Drop("Q1")
}
