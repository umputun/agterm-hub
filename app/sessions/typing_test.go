package sessions

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

func TestSessions_Trust(t *testing.T) {
	r := newRig(t)
	id := r.app.AddSession(agtermtest.Session{Left: agtermtest.Pane{Screen: trustScreen}})
	got, err := r.Trust(t.Context(), r.at(), "claude", id)
	require.NoError(t, err)
	assert.True(t, got)
	assert.Empty(t, r.app.Requests("surface.cursor"))
	r.app.ChangeSession(id, func(s *agtermtest.Session) { s.Left.Screen = box })
	got, err = r.Trust(t.Context(), r.at(), "claude", id)
	require.NoError(t, err)
	assert.False(t, got, "an empty input box")
	r.app.Fail(agtermtest.Fault{Cmd: "surface.cursor", Times: -1, Refuse: "busy"})
	got, err = r.Trust(t.Context(), r.at(), "claude", id)
	require.NoError(t, err, "the text has answered it")
	assert.False(t, got)
	_, err = r.Trust(t.Context(), r.at(), "robot", id)
	require.ErrorIs(t, err, agents.ErrUnknown)
	_, err = r.Trust(t.Context(), r.at(), "claude", "gone")
	require.Error(t, err)
	require.Error(t, terminal{}.Type(t.Context(), screen.Pane{}, "x"))
}
