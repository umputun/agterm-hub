package history

import (
	"cmp"
	"slices"

	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	eventsSeconds = 24 * 3600.0
	eventMax      = 1000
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

// NewestEvents is what the overview tells of the last day, oldest first: the start, the questions and the results of each
// task, without a result that was corrected.
func NewestEvents(tasks []store.Task, lines map[int64][]store.Entry, now float64) []Event {
	res := []Event{}
	for _, t := range tasks {
		for i, e := range lines[t.ID] {
			if e.Created < now-eventsSeconds || i > 0 && e.Kind != store.KindNeed && e.Kind != store.KindResult {
				continue
			}
			if e.Kind == store.KindResult && corrected(lines[t.ID][i+1:]) {
				continue
			}
			event := Event{
				ID:   e.ID,
				Task: t.ID,
				Kind: e.Kind,
				At:   e.Created,
				Text: words.CutAtSpace(e.Text, eventMax),
				New:  i > 0 && e.ID > t.Seen,
			}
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
