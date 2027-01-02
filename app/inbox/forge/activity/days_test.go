package activity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	require.NoError(t, err)
	return loc
}

func TestYearDays_EachDayBeginsAtMidnightAlsoAroundAChangeOfTheClock(t *testing.T) {
	loc := zone(t, "America/Chicago")
	days := lastDays(time.Date(2026, 11, 10, 15, 0, 0, 0, loc))
	require.Len(t, days, monthDays+1)
	lengths := map[float64]bool{}
	for i, at := range days {
		assert.Equal(t, 0, time.Unix(int64(at), 0).In(loc).Hour())
		if i > 0 {
			lengths[at-days[i-1]] = true
		}
	}
	assert.Equal(t, map[float64]bool{86400: true, 90000: true}, lengths)
}

func TestYearStart_IsASunday(t *testing.T) {
	for now, want := range map[string]string{"2026-12-27": "2025-12-28", "2026-12-26": "2025-12-21", "2026-12-28": "2025-12-28"} {
		at, err := time.ParseInLocation(time.DateOnly, now, time.UTC)
		require.NoError(t, err)
		assert.Equal(t, want, YearStart(at.Add(15*time.Hour)).Format(time.DateOnly), now)
		days := YearDays(at)
		assert.InDelta(t, float64(at.Unix()+86400), days[len(days)-1], 0)
	}
}

func TestDayIn(t *testing.T) {
	days := []float64{10, 20, 30}
	for at, want := range map[float64]int{9: -1, 10: 0, 19: 0, 20: 1, 29: 1, 30: -1, 99: -1} {
		assert.Equal(t, want, dayIn(days, at), at)
	}
}

func TestKnownDays_AYearFromAnotherTimeZoneIsCountedAgain(t *testing.T) {
	at := func(name string) time.Time { return time.Date(2026, 9, 1, 12, 0, 0, 0, zone(t, name)) }
	chicago, berlin := at("America/Chicago"), at("Europe/Berlin")
	last := yearOf(chicago, make([]int, len(YearDays(chicago))-1), nil)
	assert.Len(t, knownDays(chicago, last, nil), len(last.Done)-monthDays)
	assert.Empty(t, knownDays(berlin, last, nil))
	assert.Empty(t, knownDays(chicago, last, []string{"owner/app"}))
	assert.Empty(t, knownDays(chicago, nil, nil))
}

func TestKnownDays_OnlyThoseThatWereOver(t *testing.T) {
	now := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	done := make([]int, len(YearDays(now))-1)
	for i := range done {
		done[i] = i
	}
	last := yearOf(now, done, nil)
	for days, want := range map[int][2]int{0: {0, len(done) - monthDays}, 1: {0, len(done) + 1 - monthDays}, 7: {7, len(done) - monthDays}, 40: {35, len(done) - 1 - 35}, -10: {0, 0}, 500: {0, 0}} {
		known := knownDays(now.AddDate(0, 0, days), last, nil)
		require.Len(t, known, want[1], days)
		if len(known) > 0 {
			assert.Equal(t, want[0], known[0], days)
		}
	}
}

func TestSeconds(t *testing.T) {
	assert.InDelta(t, 1767225600, seconds("2026-01-01T00:00:00Z"), 0)
	assert.InDelta(t, 1767247200.5, seconds("2026-01-01T00:00:00.5-06:00"), 0.001)
	assert.Zero(t, seconds(""))
	assert.Equal(t, "2026-01-01T00:00:00Z", utc(1767225600))
}
