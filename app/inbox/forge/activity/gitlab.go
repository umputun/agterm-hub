package activity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/umputun/agterm-hub/app/inbox"
)

// GitLab counts the user's merge requests of a year and his issues of a month, over all hosts.
type GitLab struct {
	Hosts []Host
}

// Month counts the last 30 days, and of the year before them only the days the last year does not know.
func (m GitLab) Month(ctx context.Context, at time.Time, last *inbox.Year) (*inbox.Month, error) {
	if len(m.Hosts) == 0 {
		// the last session at one can close before this runs, and zeros would take the place of the last count
		return nil, errors.New("no session is at a GitLab")
	}
	hosts := make([]string, 0, len(m.Hosts))
	for _, one := range m.Hosts {
		hosts = append(hosts, one.Name())
	}
	slices.Sort(hosts)
	known := knownDays(at, last, hosts)
	year, days := YearDays(at)[len(known):], lastDays(at)
	count := make([]int, len(year)-1)
	res := &inbox.Month{Days: days[:monthDays], GitLabMonth: &inbox.GitLabMonth{}}
	for _, one := range m.Hosts {
		if err := countHost(ctx, one, year, days, count, res); err != nil {
			return nil, err
		}
	}
	for _, n := range count[len(count)-monthDays:] {
		res.Merged = append(res.Merged, []int{n})
	}
	res.Year = yearOf(at, slices.Concat(known, count), hosts)
	return res, nil
}

// countHost adds what happened at one host: the merges of each day from the first of the year on that is asked for.
func countHost(ctx context.Context, host Host, year, days []float64, merges []int, to *inbox.Month) error {
	merged, err := rows(ctx, host, "merge_requests?scope=created_by_me&state=merged&updated_after="+utc(year[0]))
	if err != nil {
		return err
	}
	for _, one := range merged {
		if day := dayIn(year, seconds(one.MergedAt)); day >= 0 {
			merges[day]++
		}
	}
	closed, err := rows(ctx, host, "issues?scope=assigned_to_me&state=closed&updated_after="+utc(days[0]))
	if err != nil {
		return err
	}
	for _, one := range closed {
		if dayIn(days, seconds(one.ClosedAt)) >= 0 {
			to.Closed++
		}
	}
	opened, err := rows(ctx, host, "issues?scope=assigned_to_me&created_after="+utc(days[0]))
	if err != nil {
		return err
	}
	waiting, err := rows(ctx, host, "merge_requests?scope=created_by_me&state=opened")
	if err != nil {
		return err
	}
	to.Opened += len(opened)
	to.Open += len(waiting)
	return nil
}

// dated is when something at GitLab ended, each "" when it did not.
type dated struct {
	MergedAt string `json:"merged_at"`
	ClosedAt string `json:"closed_at"`
}

func rows(ctx context.Context, host Host, path string) ([]dated, error) {
	found, err := host.Rows(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("read a list of %s: %w", host.Name(), err)
	}
	res := make([]dated, len(found))
	for i, one := range found {
		if err = json.Unmarshal(one, &res[i]); err != nil {
			return nil, fmt.Errorf("read a row of %s: %w", host.Name(), err)
		}
	}
	return res, nil
}
