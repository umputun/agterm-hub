package board

import (
	"context"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
)

// Turns reads the turns of the panes for the driver of their dialogs.
type Turns struct{ Agents *agents.Registry }

// Turn is what the agent in a pane does or did last, an empty one while none is known there.
func (t Turns) Turn(_ context.Context, p screen.Pane) (screen.Turn, error) {
	a := t.Agents.Of(p.Agent)
	conversation := a.Conversation(p.ID)
	if conversation == "" {
		return screen.Turn{}, nil
	}
	turn, err := a.Turn(conversation, false)
	if err != nil {
		return screen.Turn{}, err //nolint:wrapcheck // the driver says what it read
	}
	return screenTurn(conversation, turn), nil
}
