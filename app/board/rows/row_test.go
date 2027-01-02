package rows

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

func TestPausedLine(t *testing.T) {
	paused := func(reason string) []store.Entry {
		return []store.Entry{{Kind: store.KindPaused, Reason: "an old one"}, {Kind: store.KindPaused, Reason: reason}}
	}
	assert.Equal(t, "writes it", pausedLine(store.Task{Line: "writes it"}, paused("")))
	assert.Equal(t, "No session", pausedLine(store.Task{Line: "writes it"}, paused("No session")))
	assert.Equal(t, "No session. It asks: Merge it?", pausedLine(store.Task{Line: "Merge it?", Need: 3}, paused("No session")))
}

func TestRow_PublicState(t *testing.T) {
	tests := []struct {
		row  Row
		want string
	}{
		{Row{State: Assigning}, "starting"},
		{Row{State: store.StageOpening}, "starting"},
		{Row{State: Working}, "working"},
		{Row{State: store.StageReviewing}, "working"},
		{Row{State: store.StageWaiting}, "waiting"},
		{Row{State: Needs}, "needs"},
		{Row{State: Needs, Need: 5, Answered: true}, "working"},
		{Row{State: Needs, Answered: true}, "needs"},
		{Row{State: Needs, Aside: true}, "waiting"},
		{Row{State: Needs, Aside: true, Answered: true}, "waiting"},
		{Row{State: store.StagePaused}, "paused"},
		{Row{State: store.StageStopped}, "stopped"},
		{Row{State: store.StageHalted}, "stopped"},
		{Row{State: Completed, Result: 5}, "done"},
		{Row{State: store.StageFinalizing, Result: 5}, "done"},
		{Row{State: store.StageMoved, Result: 5, Moved: true}, "moved"},
		{Row{State: Unknown}, "unknown"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, tt.row.Public(), tt.row.State)
	}
}
