package board

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/forge/activity"
	"github.com/umputun/agterm-hub/app/store"
)

func TestNewestEvents(t *testing.T) {
	const now = 10 * eventsSeconds
	line := func(id int64, at float64, kind, stage, text string) store.Entry {
		return store.Entry{ID: id, Created: at, Kind: kind, Context: stage, Text: text}
	}
	tasks := []store.Task{{ID: 1, Seen: 100}, {ID: 2}}
	got := newestEvents(tasks, map[int64][]store.Entry{
		1: {line(1, now-eventsSeconds-60, store.KindText, "", "fix it"), line(9, now-1, store.KindResult, "", "fixed")},
		2: {line(2, now-90, store.KindText, "", "and this"), line(3, now-80, store.KindStage, "planning", "reads"), line(4, now-70, store.KindSaid, "", "hm"),
			line(5, now-60, store.KindNeed, "[]", "Red?\n"+strings.Repeat("x", 1500)), line(6, now-50, store.KindResult, store.StageMoved, "another one has it")},
	}, now)
	assert.Equal(t, []Event{
		{ID: 2, Task: 2, Kind: "start", At: now - 90},
		{ID: 5, Task: 2, Kind: store.KindNeed, At: now - 60, Text: "Red? …", New: true},
		{ID: 6, Task: 2, Kind: store.StageMoved, At: now - 50, Text: "another one has it", New: true},
		{ID: 9, Task: 1, Kind: store.KindResult, At: now - 1, Text: "fixed"},
	}, got)
}

// a session that corrected its result had two lines of a completed task, while the counter over them said one
func TestNewestEvents_ACorrectedResultShowsOnce(t *testing.T) {
	const now = 10 * eventsSeconds
	for _, tt := range []struct {
		name    string
		between []store.Entry
		want    []int64
	}{
		{"nothing in between", nil, []int64{1, 9}},
		{"only what comes with the first one", []store.Entry{{Kind: store.KindDone}, {Kind: store.KindSaid}, {Kind: store.KindTurn}}, []int64{1, 9}},
		{"a text of the user", []store.Entry{{Kind: store.KindDone}, {Author: store.AuthorUser, Kind: store.KindText}}, []int64{1, 2, 9}},
		{"a stage", []store.Entry{{Kind: store.KindStage}}, []int64{1, 2, 9}},
		{"a question", []store.Entry{{Kind: store.KindNeed}}, []int64{1, 2, 3, 9}},
		{"a new session", []store.Entry{{Kind: store.KindRenewed}}, []int64{1, 2, 9}},
		{"a dialog that autopilot answered", []store.Entry{{Kind: store.KindPilot, State: store.StateSettled}}, []int64{1, 2, 9}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lines := []store.Entry{{ID: 1, Kind: store.KindText}, {ID: 2, Kind: store.KindResult}}
			for i, e := range tt.between {
				e.ID = int64(3 + i)
				lines = append(lines, e)
			}
			lines = append(lines, store.Entry{ID: 9, Kind: store.KindResult})
			for i := range lines {
				lines[i].Created = now - 60 + float64(lines[i].ID)
			}
			events := newestEvents([]store.Task{{ID: 1}}, map[int64][]store.Entry{1: lines}, now)
			got := make([]int64, 0, len(events))
			for _, e := range events {
				got = append(got, e.ID)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRunOf(t *testing.T) {
	stage := func(at float64, context string) store.Entry {
		return store.Entry{Author: store.AuthorSession, Kind: store.KindStage, Context: context, Created: at}
	}
	kind := func(at float64, kind string) store.Entry {
		return store.Entry{Author: store.AuthorSession, Kind: kind, Created: at}
	}
	said := func(at float64) store.Entry {
		return store.Entry{Author: store.AuthorServer, Kind: store.KindText, Text: store.TextRestarted, Created: at}
	}
	planning, analyzing, waiting := "planning", "analyzing", store.StageWaiting
	implementing, reviewing := store.StageImplementing, store.StageReviewing
	for _, tt := range []struct {
		name   string
		lines  []store.Entry
		pauses []store.Pause
		want   []Part
	}{
		{"a stage said while a question waits", []store.Entry{stage(10, planning), kind(30, store.KindNeed), stage(35, implementing), stage(60, ""), kind(89, store.KindResult)},
			[]store.Pause{{Since: 30, Until: 40}}, []Part{{0.0, 10.0, ""}, {10.0, 30.0, planning}, {40.0, 60.0, implementing}, {60.0, 89.0, implementing}, {89.0, 90.0, ""}}},
		{"a line written late", []store.Entry{stage(10, analyzing), stage(40, implementing), stage(20, planning)},
			nil, []Part{{0.0, 10.0, ""}, {10.0, 20.0, analyzing}, {20.0, 40.0, planning}, {40.0, 90.0, implementing}}},
		{"a question ends a wait", []store.Entry{stage(10, implementing), stage(20, waiting), kind(30, store.KindNeed)},
			[]store.Pause{{Since: 30, Until: 40}}, []Part{{0.0, 10.0, ""}, {10.0, 20.0, implementing}, {20.0, 30.0, waiting}, {40.0, 90.0, implementing}}},
		{"a wait under a question", []store.Entry{stage(10, implementing), kind(30, store.KindNeed), stage(35, waiting)},
			[]store.Pause{{Since: 30, Until: 40}}, []Part{{0.0, 10.0, ""}, {10.0, 30.0, implementing}, {40.0, 90.0, implementing}}},
		{"a wait after the answer", []store.Entry{stage(10, implementing), kind(30, store.KindNeed), stage(50, waiting)},
			[]store.Pause{{Since: 30, Until: 40}}, []Part{{0.0, 10.0, ""}, {10.0, 30.0, implementing}, {40.0, 50.0, implementing}, {50.0, 90.0, waiting}}},
		{"a new session", []store.Entry{stage(20, planning), said(49), stage(70, reviewing), kind(90, store.KindResult)},
			[]store.Pause{{Since: 0, Until: 10}, {Since: 30, Until: 50}}, []Part{{10.0, 20.0, ""}, {20.0, 30.0, planning}, {50.0, 70.0, ""}, {70.0, 90.0, reviewing}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, Run{Task: 1, Parts: tt.want}, runOf(store.Task{ID: 1, IdleSince: 90}, tt.lines, tt.pauses))
		})
	}
}

func TestDaysOf(t *testing.T) {
	zone := time.FixedZone("here", -6*3600)
	now := time.Date(2026, 3, 11, 9, 0, 0, 0, zone)
	midnight := func(back int) float64 { return float64(time.Date(2026, 3, 11-back, 0, 0, 0, 0, zone).Unix()) }
	got := daysOf([]store.Task{{Reported: midnight(0)}, {Reported: midnight(0) - 1}, {Reported: midnight(1)}, {Reported: midnight(400)}}, now)
	first, err := time.ParseInLocation(time.DateOnly, got.First, zone)
	require.NoError(t, err)
	assert.Equal(t, time.Sunday, first.Weekday())
	assert.Len(t, got.Done, 52*7+4)
	assert.Equal(t, []int{0, 2, 1}, got.Done[len(got.Done)-3:])
	sum := 0
	for _, n := range got.Done {
		sum += n
	}
	assert.Equal(t, 3, sum)
}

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
		assert.InDelta(t, daySeconds-3600, asked.End-asked.Start, 1)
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
