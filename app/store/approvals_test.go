package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_AnApprovedDraftStaysApproved(t *testing.T) {
	e := newEnv(t)
	ask := func(by string) func() error { return func() error { return e.AskApproval(e.ctx(), "R1", by) } }
	end := func(at int64) func() error { return func() error { return e.EndApproval(e.ctx(), "R1", at) } }
	drop := func() error { return e.DropApproval(e.ctx(), "R1") }
	lose := func() error { return e.LoseApproval(e.ctx(), "R1") }

	_, err := e.Approval(e.ctx(), "R1")
	require.ErrorIs(t, err, ErrNotFound)
	steps := []struct {
		name string
		do   func() error
		want Approval
	}{
		{"asked", ask(ByAutopilot), Approval{State: ApprovalAsked, By: ByAutopilot}},
		{"refused", drop, Approval{}},
		{"asked again", ask(ByAutopilot), Approval{State: ApprovalAsked, By: ByAutopilot}},
		{"nobody knows", lose, Approval{State: ApprovalUnknown, By: ByAutopilot}},
		{"no late end", end(3), Approval{State: ApprovalUnknown, By: ByAutopilot}},
		{"asked by the user", ask(AuthorUser), Approval{State: ApprovalAsked, By: AuthorUser}},
		{"approved", end(4), Approval{State: ApprovalApproved, By: AuthorUser, Revision: 4}},
		{"not asked over it", ask(ByAutopilot), Approval{State: ApprovalApproved, By: AuthorUser, Revision: 4}},
		{"not dropped", drop, Approval{State: ApprovalApproved, By: AuthorUser, Revision: 4}},
		{"not lost", lose, Approval{State: ApprovalApproved, By: AuthorUser, Revision: 4}},
	}
	for _, tt := range steps {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, tt.do())
			got, err := e.Approval(e.ctx(), "R1")
			if tt.want.State == "" {
				require.ErrorIs(t, err, ErrNotFound)
				return
			}
			require.NoError(t, err)
			assert.Positive(t, got.At)
			got.Review, got.At = "", 0
			assert.Equal(t, tt.want, got)
		})
	}
}
