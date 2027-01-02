package board

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/umputun/agterm-hub/app/inbox/forge/activity"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	// a day in any time zone, also when the clock changes
	daySeconds    = 25 * 3600.0
	eventsSeconds = 24 * 3600.0
	eventMax      = 1000
	// how long the page about the day waits for the first count of the changes, which would move all of it later
	dayWaitSeconds = 3.0
)

// Event is one line of what happened in the last day.
type Event struct {
	ID   int64   `json:"id"`
	Task int64   `json:"task"`
	Kind string  `json:"kind"`
	At   float64 `json:"at"`
	Text string  `json:"text"`
	New  bool    `json:"new"`
}

// Day is what an empty list of tasks shows about the newest day with a result.
type Day struct {
	Runs []Run           `json:"runs"`
	Rows []*Row          `json:"rows"`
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

// newestEvents is what the overview tells of the last day, oldest first: the start, the questions and the results of each
// task, without a result that was corrected.
func newestEvents(tasks []store.Task, lines map[int64][]store.Entry, now float64) []Event {
	res := []Event{}
	for _, t := range tasks {
		for i, e := range lines[t.ID] {
			if e.Created < now-eventsSeconds || i > 0 && e.Kind != store.KindNeed && e.Kind != store.KindResult {
				continue
			}
			if e.Kind == store.KindResult && corrected(lines[t.ID][i+1:]) {
				continue
			}
			event := Event{ID: e.ID, Task: t.ID, Kind: e.Kind, At: e.Created, Text: cutAtSpace(e.Text, eventMax), New: i > 0 && e.ID > t.Seen}
			switch {
			case i == 0:
				event.Kind, event.Text = "start", ""
			case e.Context == store.StageMoved:
				event.Kind = store.StageMoved
			}
			res = append(res, event)
		}
	}
	slices.SortFunc(res, func(a, b Event) int { return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.ID, b.ID)) })
	return res
}

// corrected tells by the lines after a result whether the session finished again with no new work in between. Other lines
// can stand there, such as the one that the task is done.
func corrected(later []store.Entry) bool {
	i := slices.IndexFunc(later, func(e store.Entry) bool { return e.Kind == store.KindText || reports(e) || answeredItself(e) })
	return i >= 0 && later[i].Kind == store.KindResult
}

// cutAtSpace shortens a text at the last space before its limit.
func cutAtSpace(s string, size int) string {
	all := []rune(s)
	if len(all) <= size {
		return s
	}
	head := strings.TrimRightFunc(string(all[:size]), unicode.IsSpace)
	if i := strings.LastIndexFunc(head, unicode.IsSpace); i > 0 {
		head = strings.TrimRightFunc(head[:i], unicode.IsSpace)
	}
	return head + " …"
}

// dayOf is what an empty list shows. It is nil until the changes in the code were counted for the first time.
func (w *Window) dayOf(ctx context.Context, ls lists, lines map[int64][]store.Entry, l *look) (*Day, error) {
	pauses, err := w.Store.Pauses(ctx, ids(ls.ran)...)
	if err != nil {
		return nil, fmt.Errorf("read when the tasks stood still: %w", err)
	}
	filed := slices.DeleteFunc(slices.Clone(ls.ran), func(t store.Task) bool {
		return slices.ContainsFunc(ls.done, func(d store.Task) bool { return d.ID == t.ID })
	})
	res := &Day{Runs: []Run{}, Rows: w.filedRows(ctx, filed, lines, l, true), Code: []activity.Code{}, Year: daysOf(ls.finished, w.Now())}
	for _, t := range ls.ran {
		res.Runs = append(res.Runs, runOf(t, lines[t.ID], pauses[t.ID]))
	}
	code, due := w.codeOf(ls.ran)
	if len(code) > 0 {
		res.Code = code
	}
	if len(ls.ran) == 0 || !due || w.last.Load().day != nil {
		w.daySince = 0
		return res, nil
	}
	w.daySince = cmp.Or(w.daySince, w.now())
	if w.now()-w.daySince < dayWaitSeconds {
		return nil, nil //nolint:nilnil // there is no page about the day yet, and nothing failed
	}
	return res, nil
}

// codeOf is what changed on the newest day with a result, in the projects of the tasks that ended then.
func (w *Window) codeOf(ran []store.Task) (rows []activity.Code, due bool) {
	if len(ran) == 0 {
		return nil, false
	}
	newest := 0.0
	for _, t := range ran {
		newest = math.Max(newest, t.Reported)
	}
	y, m, d := w.at(newest).Date()
	day := activity.Day{Start: seconds(time.Date(y, m, d, 0, 0, 0, 0, w.Now().Location())),
		End: seconds(time.Date(y, m, d+1, 0, 0, 0, 0, w.Now().Location())), Newest: newest}
	for _, t := range ran {
		if t.Reported >= day.Start && !slices.Contains(day.Projects, t.Project) {
			day.Projects = append(day.Projects, t.Project)
		}
	}
	slices.Sort(day.Projects)
	return w.Forges.Code(w.id, day)
}

func seconds(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }

func (w *Window) at(epoch float64) time.Time {
	return time.Unix(0, int64(epoch*1e9)).In(w.Now().Location())
}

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
