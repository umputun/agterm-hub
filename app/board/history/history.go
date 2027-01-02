// Package history tells from the record what was done.
//
// It finds and shows tasks for an agent that asks what was done before, keeps how the work on each finished task went, and
// makes the events and the page about the day that the user sees. What a task is now is not its matter: that is the row
// package rows makes of it. It changes nothing but the facts it keeps.
package history

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// ShownMax is how much of an output an agent shows for sure. It can cut a longer one after its start.
const ShownMax = 28000

// Store is the part of the record that history is told from.
type Store interface {
	Task(ctx context.Context, window string, id int64) (store.Task, error)
	Lists(ctx context.Context, window string) (current, filed []store.Task, err error)
	Lines(ctx context.Context, window string, task int64) ([]store.Entry, error)
	LinesOf(ctx context.Context, window string, f store.Filter) (map[int64][]store.Entry, error)
	Pauses(ctx context.Context, tasks ...int64) (map[int64][]store.Pause, error)
	Facts(ctx context.Context, task int64) (map[int64]string, error)
	WithoutFacts(ctx context.Context, window string) ([]store.Task, error)
	KeepFacts(ctx context.Context, facts ...store.Facts) error
}

// Stamp is a time as a record for an agent has it.
func Stamp(at float64, zone *time.Location) string {
	return time.Unix(0, int64(at*1e9)).In(zone).Format("2006-01-02 15:04")
}

// Told is what was said and reported in these lines, each with who and when. remarks is whether what a session said at
// work belongs to it. The times are those of the zone.
func Told(lines []store.Entry, remarks bool, zone *time.Location) []string {
	var res []string
	for _, e := range lines {
		who := ""
		switch e.Kind {
		case store.KindText:
			switch e.Author {
			case store.AuthorServer:
				who = "It began as"
			case store.AuthorProgram:
				who = "A program, not the user"
			default:
				who = "The user"
			}
		case store.KindNeed:
			who = "The session asked"
		case store.KindResult:
			who = "Result"
		case store.KindStage:
			who = "Progress"
		case store.KindSaid:
			if remarks {
				who = "The session said"
			}
		case store.KindPilot:
			if e.State != store.StateOpen {
				who = "Autopilot answered"
			}
		}
		if who == "" || e.State == store.StateFailed || e.State == store.StateDropped || e.Text == store.TextRestarted {
			continue
		}
		text := e.WithChoices()
		if e.Kind == store.KindText {
			text = e.Explained()
		}
		res = append(res, fmt.Sprintf("%s, %s:\n%s", who, Stamp(e.Created, zone), words.Quoted(text)))
	}
	return res
}

// Conversations are the earlier conversations of a task by its lines.
func Conversations(lines []store.Entry) []string {
	var res []string
	for _, e := range lines {
		if _, conversation := e.Had(); conversation != "" && !slices.Contains(res, conversation) {
			res = append(res, conversation)
		}
	}
	return res
}

// Logs names the records of these conversations of an agent that are still there, "" for none.
func Logs(a agents.Agent, conversations []string) string {
	var paths []string
	for _, conversation := range conversations {
		if path := a.Record(conversation); path != "" {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return ""
	}
	return "Logs of the earlier conversations, long, so search them and never read one whole:\n" + strings.Join(paths, "\n")
}

// Whole puts a request to read all of it before a long record, since an agent may see only its start.
func Whole(record, request string) string {
	if utf8.RuneCountInString(record) <= ShownMax {
		return record
	}
	return request + "\n\n" + record
}
