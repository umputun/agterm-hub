package history

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/inbox/forge/activity"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	// a day in any time zone, also when the clock changes
	daySeconds = 25 * 3600.0
	// how long the page about the day waits for the first count of the changes, which would move all of it later
	dayWaitSeconds = 3.0
)

// Forges count what changed in the projects on a day. due is false once that was counted.
type Forges interface {
	Code(window string, day activity.Day) (rows []activity.Code, due bool)
}

// Day is what an empty list of tasks shows about the newest day with a result.
type Day struct {
	Runs []Run           `json:"runs"`
	Rows []*rows.Row     `json:"rows"`
	Code []activity.Code `json:"code"`
	Year DaysOf          `json:"year"`
}

// Run is when a completed task ran.
type Run struct {
	Task  int64  `json:"task"`
	Parts []Part `json:"parts"`
}

// Part is a time of work: its start, its end and its stage, "" before the first one of a piece of work.
type Part [3]any

// DaysOf counts the tasks that ended on each day, from a Sunday to today.
type DaysOf struct {
	First string `json:"first"`
	Done  []int  `json:"done"`
}

// Ended are the tasks that a page about the day is made from.
type Ended struct {
	All   []store.Task // that ended with a result
	Ran   []store.Task // those of the day, as LastDay gives them
	Lines map[int64][]store.Entry
}

// DaysParams is what Days need.
type DaysParams struct {
	Window string // its id
	Store  Store
	Rows   *rows.Maker
	Forges Forges
	Now    func() time.Time
}

// Days make the page about the newest day with a result. They are for one round at a time.
type Days struct {
	p     DaysParams
	since float64 // since when the page waits for its first count, 0 for not
}

// NewDays makes Days that wait for nothing yet.
func NewDays(p DaysParams) *Days { return &Days{p: p} }

// LastDay picks the tasks that ended within a day before the newest result.
func LastDay(finished []store.Task) []store.Task {
	newest := 0.0
	for _, t := range finished {
		newest = math.Max(newest, t.Reported)
	}
	return slices.DeleteFunc(slices.Clone(finished), func(t store.Task) bool { return t.Reported <= newest-daySeconds })
}

// Of is the page about the day. It is nil for some seconds while the changes in the code are counted for the
// first time, and comes without them when that takes longer. beside are the
// tasks the page has a row of already, and there is whether the last round had such a page.
func (d *Days) Of(ctx context.Context, e Ended, beside []store.Task, l *live.Look, there bool) (*Day, error) {
	pauses, err := d.p.Store.Pauses(ctx, store.IDs(e.Ran)...)
	if err != nil {
		return nil, fmt.Errorf("read when the tasks stood still: %w", err)
	}
	filed := slices.DeleteFunc(slices.Clone(e.Ran), func(t store.Task) bool {
		return slices.ContainsFunc(beside, func(b store.Task) bool { return b.ID == t.ID })
	})
	res := &Day{
		Runs: []Run{},
		Rows: d.p.Rows.FiledRows(ctx, filed, e.Lines, l, true),
		Code: []activity.Code{},
		Year: daysOf(e.All, d.p.Now()),
	}
	for _, t := range e.Ran {
		res.Runs = append(res.Runs, runOf(t, e.Lines[t.ID], pauses[t.ID]))
	}
	code, due := d.codeOf(e.Ran)
	if len(code) > 0 {
		res.Code = code
	}
	if len(e.Ran) == 0 || !due || there {
		d.since = 0
		return res, nil
	}
	now := seconds(d.p.Now())
	d.since = cmp.Or(d.since, now)
	if now-d.since < dayWaitSeconds {
		return nil, nil //nolint:nilnil // there is no page about the day yet, and nothing failed
	}
	return res, nil
}

// Skip is for a round that shows no day, since there is a task. The next page waits for its count anew.
func (d *Days) Skip() { d.since = 0 }

// codeOf is what changed on the newest day with a result, in the projects of the tasks that ended then.
func (d *Days) codeOf(ran []store.Task) (code []activity.Code, due bool) {
	if len(ran) == 0 {
		return nil, false
	}
	newest := 0.0
	for _, t := range ran {
		newest = math.Max(newest, t.Reported)
	}
	y, m, n := time.Unix(0, int64(newest*1e9)).In(d.p.Now().Location()).Date()
	day := activity.Day{
		Start:  seconds(time.Date(y, m, n, 0, 0, 0, 0, d.p.Now().Location())),
		End:    seconds(time.Date(y, m, n+1, 0, 0, 0, 0, d.p.Now().Location())),
		Newest: newest,
	}
	for _, t := range ran {
		if t.Reported >= day.Start && !slices.Contains(day.Projects, t.Project) {
			day.Projects = append(day.Projects, t.Project)
		}
	}
	slices.Sort(day.Projects)
	return d.p.Forges.Code(d.p.Window, day)
}

func seconds(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }

func daysOf(finished []store.Task, now time.Time) DaysOf {
	first := activity.YearStart(now)
	count := map[string]int{}
	for _, t := range finished {
		count[time.Unix(0, int64(t.Reported*1e9)).In(now.Location()).Format(time.DateOnly)]++
	}
	res := DaysOf{First: first.Format(time.DateOnly), Done: []int{}}
	for day, last := first, now.Format(time.DateOnly); ; day = day.AddDate(0, 0, 1) {
		at := day.Format(time.DateOnly)
		if at > last {
			return res
		}
		res.Done = append(res.Done, count[at])
	}
}

// runOf cuts the time a task ran at each pause and each stage.
func runOf(t store.Task, all []store.Entry, pauses []store.Pause) Run {
	over := func(e store.Entry) bool {
		return e.Kind == store.KindResult || e.Author == store.AuthorServer && e.Text == store.TextRestarted
	}
	var own []store.Entry
	for _, e := range all {
		if e.Kind == store.KindStage || e.Kind == store.KindNeed || over(e) {
			own = append(own, e)
		}
	}
	// a line about the end of an earlier turn is written later than those after it
	slices.SortStableFunc(own, func(a, b store.Entry) int { return cmp.Compare(a.Created, b.Created) })
	res := Run{Task: t.ID, Parts: []Part{}}
	stage, work, start := "", "", t.Created
	add := func(at float64) {
		if at > start {
			res.Parts = append(res.Parts, Part{start, at, stage})
		}
		start = at
	}
	end := cmp.Or(t.IdleSince, t.Reported)
	for _, p := range append(slices.Clone(pauses), store.Pause{Since: end, Until: end}) {
		asked, from := false, start
		for _, e := range own {
			if e.Created < from || e.Created > p.Until {
				continue
			}
			// a stage said in a pause, such as after a remark of the user, holds for the run after it
			add(math.Min(e.Created, p.Since))
			switch {
			case over(e):
				// what comes after a result or in a new session has no stage until that reports one
				stage, work = "", ""
			case e.Kind == store.KindNeed:
				// as in the record: a wait is over with a question, and none begins under one
				asked = true
				if stage == store.StageWaiting {
					stage = work
				}
			case !asked || e.Context != store.StageWaiting:
				stage = cmp.Or(e.Context, stage)
				if stage != store.StageWaiting {
					work = stage
				}
			}
		}
		add(p.Since)
		start = p.Until
	}
	return res
}
