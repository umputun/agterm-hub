package board

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/forge/activity"
)

func TestWindow_ThePageAboutTheDayComesWithTheFirstCount(t *testing.T) {
	inWindow(t, func(b *bench) {
		var asked activity.Day
		code, due := []activity.Code(nil), true
		b.forges.CodeFunc = func(_ string, day activity.Day) ([]activity.Code, bool) {
			asked = day
			return code, due
		}
		task := b.aCompleted("PR #7")
		b.after(time.Minute)
		assert.Nil(t, b.shows(StateQuery{}).Day, "there is a task")
		b.after(5 * time.Minute)
		require.True(t, b.aFiled(task))
		assert.Nil(t, b.shows(StateQuery{}).Day, "it would move once the count comes")
		assert.Equal(t, []string{b.project}, asked.Projects)
		assert.InDelta(t, b.aTask(task.ID).Reported, asked.Newest, 0.001)
		assert.InDelta(t, 24*3600.0, asked.End-asked.Start, 1)
		b.after(4 * time.Second)
		day := b.shows(StateQuery{}).Day
		require.NotNil(t, day, "a count that takes too long")
		assert.Empty(t, day.Code)
		require.Len(t, day.Runs, 1)
		assert.Equal(t, task.ID, day.Runs[0].Task)
		code, due = []activity.Code{{}}, false
		b.round()
		assert.Len(t, b.shows(StateQuery{}).Day.Code, 1)

		b.aAdded("PR #8", true)
		assert.NotNil(t, b.shows(StateQuery{}).Day, "one that is not on the page")
		b.aAdded("PR #9", false)
		assert.Nil(t, b.shows(StateQuery{}).Day)
	})
}

func TestWindow_TheDayHasTheTasksThatWereFiledLongAgo(t *testing.T) {
	inWindow(t, func(b *bench) {
		old := b.aCompleted("PR #6")
		b.after(12 * time.Hour)
		b.after(18 * time.Hour)
		first := b.aCompleted("PR #7")
		b.after(6 * time.Minute)
		last := b.aCompleted("PR #8")
		b.after(6 * time.Minute)
		b.after(48 * time.Hour)
		require.True(t, b.aFiled(old))
		on := b.shows(StateQuery{})
		require.NotNil(t, on.Day)
		runs, rows := make([]int64, 0, len(on.Day.Runs)), make([]int64, 0, len(on.Day.Rows))
		for _, run := range on.Day.Runs {
			runs = append(runs, run.Task)
		}
		for _, r := range on.Day.Rows {
			rows = append(rows, r.ID)
		}
		assert.ElementsMatch(t, []int64{first.ID, last.ID}, runs)
		assert.ElementsMatch(t, runs, rows, "the page has no other rows of them")
		assert.Empty(t, on.Completed)
		assert.Equal(t, 3, on.Older)
	})
}
