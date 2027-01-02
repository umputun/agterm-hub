package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_EachWindowKeepsItsLastPlace(t *testing.T) {
	e := newEnv(t)
	first := NewPlace("W1")
	first.View, first.Task, first.Sorted = "completed", 3, true
	second := NewPlace("W2")
	second.TasksSorted = ByStatus
	second.View, second.Chat, second.SortedLists = ViewChat, 4, Names{"github", "gitlab"}
	last := Place{Window: "W1", View: ViewTasks, Task: 5, SortedLists: Names{"gitlab"}, Split: 0.3}
	for _, p := range []Place{first, second, last} {
		e.do(e.SavePlace(e.ctx(), p))
	}
	for window, want := range map[string]Place{"W1": last, "W2": second, "W3": NewPlace("W3")} {
		got, err := e.Place(e.ctx(), window)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}
