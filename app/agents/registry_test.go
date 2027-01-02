package agents_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/mocks"
)

func named(name, pane string) *mocks.AgentMock {
	return &mocks.AgentMock{
		NameFunc: func() string { return name },
		RunsFunc: func(args []string) bool { return args[0] == name || args[0] == "wrapper" },
		ConversationFunc: func(id string) string {
			if id == pane {
				return "of " + name
			}
			return ""
		}}
}

func TestRegistry_FindsAnAgent(t *testing.T) {
	one, two := named("one", "P1"), named("two", "P2")
	r := agents.NewRegistry(one, two)
	got, err := r.Get("two")
	require.NoError(t, err)
	assert.Same(t, two, got)
	_, err = r.Get("three")
	require.ErrorIs(t, err, agents.ErrUnknown)
	require.EqualError(t, err, `no such agent: "three"`)

	assert.Same(t, two, r.Running([]string{"two", "x"}))
	assert.Same(t, one, r.Running([]string{"wrapper"}), "the first one counts")
	assert.Nil(t, r.Running([]string{"three"}))
	assert.Nil(t, r.Running(nil))

	in, conversation := r.In("P2")
	assert.Same(t, two, in)
	assert.Equal(t, "of two", conversation)
	in, conversation = r.In("P3")
	assert.Nil(t, in)
	assert.Empty(t, conversation)
}

func TestRegistry_AnAgentThatIsGoneHoldsUpNothing(t *testing.T) {
	for _, r := range []*agents.Registry{nil, agents.NewRegistry(named("one", "P1"))} {
		a := r.Of("three")
		assert.Equal(t, "three", a.Name())
		assert.False(t, a.Runs([]string{"three"}))
		assert.False(t, a.AsksTrust("Trust it?"))
		assert.Empty(t, a.Conversation("P1"))
		assert.False(t, a.Takes("P1", agents.Turn{}))
		_, err := a.Turn("C1", false)
		require.ErrorIs(t, err, agents.ErrUnknown)
		_, err = a.Launcher(t.Context(), nil, nil)
		require.ErrorIs(t, err, agents.ErrUnknown)
		skills, err := a.Skills("C1")
		require.NoError(t, err)
		assert.NotNil(t, skills)
		require.ErrorIs(t, a.Answer("Q1", nil), agents.ErrNotHeld)
	}
}
