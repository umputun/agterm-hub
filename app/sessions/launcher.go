package sessions

import (
	"context"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
)

// peer is the command that starts the agent of the right pane again, "" when none runs there. That can be another one
// than works in the left pane.
func (s *Sessions) peer(node agterm.Session) string {
	set, args := s.p.Settings(), node.Program(agterm.Right)
	switch set.Beside(args) {
	case "codex":
		return set.Codex
	case "agy":
		return set.Agy
	}
	if a := s.p.Agents.Running(args); a != nil {
		return a.Again(node.PaneID(agterm.Right), args)
	}
	return ""
}

// limits reads the limits for the choice of an account, nil when the settings do not want that.
func (s *Sessions) limits() func(ctx context.Context) (agents.Limits, error) {
	set := s.p.Settings()
	if set.AccountFull == 0 || set.LimitsCommand == "" {
		return nil
	}
	return func(ctx context.Context) (agents.Limits, error) {
		rows, err := s.readLimits(ctx, set.LimitsCommand)
		if err != nil {
			return agents.Limits{}, err
		}
		return agents.Limits{Used: usedNow(rows), Full: float64(set.AccountFull)}, nil
	}
}
