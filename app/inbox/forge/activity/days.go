package activity

import (
	"slices"
	"sort"
	"time"

	"github.com/umputun/agterm-hub/app/inbox"
)

const (
	monthDays = 30
	// the columns of a year of days, the present week with them, as at GitHub
	weeks = 53
)

// YearStart is the Sunday that the 53 weeks of a year begin with, the week of now as the last.
func YearStart(now time.Time) time.Time {
	return midnight(now, -int(now.Weekday())-7*(weeks-1))
}

// YearDays is when each day of the year began here, today as the last, and when tomorrow does.
func YearDays(now time.Time) []float64 {
	first, end := YearStart(now), midnight(now, 1)
	days := make([]float64, 0, weeks*7+1)
	// not 24 hours each around a change of the clock
	for day := first; !day.After(end); day = midnight(day, 1) {
		days = append(days, float64(day.Unix()))
	}
	return days
}

// midnight is the start of the day that many days after the one of at.
func midnight(at time.Time, days int) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day()+days, 0, 0, 0, 0, at.Location())
}

// lastDays are the starts of the last 30 days, today as the last, and of tomorrow.
func lastDays(now time.Time) []float64 {
	days := YearDays(now)
	return days[len(days)-monthDays-1:]
}

// dayIn is which of these days a time is in, -1 outside of them. The last of them is only the end.
func dayIn(days []float64, at float64) int {
	n := sort.Search(len(days), func(i int) bool { return days[i] > at }) - 1
	if n >= len(days)-1 {
		return -1
	}
	return n
}

func yearOf(now time.Time, done []int, repos []string) *inbox.Year {
	return &inbox.Year{
		First: YearStart(now).Format(time.DateOnly),
		Done:  done,
		Start: float64(YearStart(now).Unix()),
		Repos: repos,
	}
}

// knownDays is what the last count says of the days before the last 30, from the first of the year on. It has none of
// them once other repos count, or the days begin at another time since the Mac is in another zone.
func knownDays(now time.Time, last *inbox.Year, repos []string) []int {
	if last == nil || !slices.Equal(last.Repos, repos) {
		return nil
	}
	first, err := time.ParseInLocation(time.DateOnly, last.First, now.Location())
	if err != nil || float64(first.Unix()) != last.Start || first.After(YearStart(now)) {
		return nil
	}
	passed := 0
	for day := first; day.Before(YearStart(now)); day = midnight(day, 1) {
		passed++
	}
	// the day of that count was not over
	if passed >= len(last.Done)-1 {
		return nil
	}
	known := last.Done[passed : len(last.Done)-1]
	return slices.Clone(known[:min(len(known), len(YearDays(now))-1-monthDays)])
}

// seconds is a time as a forge writes it, 0 for none.
func seconds(stamp string) float64 {
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return 0
	}
	return float64(at.UnixMicro()) / 1e6
}

// utc is a time as a forge reads it.
func utc(at float64) string {
	return time.Unix(int64(at), 0).UTC().Format(time.RFC3339)
}
