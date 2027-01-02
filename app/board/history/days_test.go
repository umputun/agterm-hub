package history

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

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
