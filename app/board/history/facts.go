package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	factsAtOnce = 20
	// ownWords is by how much a wait can end before the line of the answer that ended it
	ownWords = 2.0
)

// mergeLink is the address of a PR or an MR, without what follows the number, such as /files.
var mergeLink = regexp.MustCompile(`^https://[\w.-]+/[\w./-]+?/(?:-/)?(?:pulls?|merge_requests)/\d+`)

// facts is how the work up to a result went, as the page shows it. The logs are gone for the ones without logged.
type facts struct {
	Origin string   `json:"origin"` // the program that added the task
	Added  bool     `json:"added"`
	Began  float64  `json:"began"`
	Flew   int      `json:"flew"`
	Auto   int      `json:"auto"` // answers of autopilot
	Work   float64  `json:"work"`
	Waited *float64 `json:"waited"` // for the user, nil when that was not kept
	PRs    []string `json:"prs"`
	*logged
}

// logged is what the logs of the sessions say.
type logged struct {
	Rounds   int      `json:"rounds"` // of review
	Models   []string `json:"models"`
	Efforts  []string `json:"efforts"`
	Accounts []string `json:"accounts"`
	Tokens   int      `json:"tokens"`
	Yours    int      `json:"yours"` // answers of the user
}

// Facts keeps how the work on each finished task went. It is for one caller at a time.
type Facts struct {
	window string // its id
	store  Store
	live   *live.Reader
	untold map[int64]bool // the results whose facts could not be read
}

// NewFacts makes the Facts of the window with this id.
func NewFacts(window string, st Store, l *live.Reader) *Facts {
	return &Facts{window: window, store: st, live: l, untold: map[int64]bool{}}
}

// Tell finds how the work went on the newest finished tasks that nobody looked at yet, and tells whether there were
// any. It reads their logs, which can take a while, and none of a task twice.
func (f *Facts) Tell(ctx context.Context) (bool, error) {
	tasks, err := f.store.WithoutFacts(ctx, f.window)
	if err != nil {
		return false, fmt.Errorf("read the finished tasks: %w", err)
	}
	tasks = slices.DeleteFunc(tasks, func(t store.Task) bool { return f.untold[t.Result] })
	tasks = tasks[:min(len(tasks), factsAtOnce)]
	for _, t := range tasks {
		err = f.tell(ctx, t)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			// it would hold up all others if it were tried again
			f.untold[t.Result] = true
			log.Printf("[WARN] no facts of task %d: %v", t.ID, err)
		}
	}
	return len(tasks) > 0, nil
}

func (f *Facts) tell(ctx context.Context, t store.Task) (err error) {
	defer func() {
		if what := recover(); what != nil {
			err = fmt.Errorf("it broke: %v", what)
		}
	}()
	lines, err := f.store.Lines(ctx, f.window, t.ID)
	if err != nil {
		return fmt.Errorf("read its lines: %w", err)
	}
	pauses, err := f.store.Pauses(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("read its pauses: %w", err)
	}
	at := slices.IndexFunc(lines, func(e store.Entry) bool { return e.ID == t.Result })
	if at < 0 {
		return errors.New("its result is gone")
	}
	conversations := Conversations(lines)
	if t.Conversation != "" && !slices.Contains(conversations, t.Conversation) {
		conversations = append(conversations, t.Conversation)
	}
	found, there, err := f.live.Worker(t).Facts(ctx, conversations, spansOf(t, lines[at], lines))
	if err != nil {
		return err //nolint:wrapcheck // it says what it did
	}
	res := factsOf(t, lines[at], lines, pauses[t.ID])
	if there {
		res.logged = loggedIn(found, lines[:at+1], pauses[t.ID])
		for _, pr := range found.PRs {
			if link := mergeLink.FindString(pr); link != "" {
				res.PRs = append(res.PRs, link)
			}
		}
	}
	data, err := json.Marshal(res)
	if err != nil {
		return fmt.Errorf("write them: %w", err)
	}
	return f.store.KeepFacts(ctx, store.Facts{Result: t.Result, Task: t.ID, Data: string(data)})
}

// spansOf is when a task was worked on up to a result: after an earlier one its session can have had other work until the
// task went on.
func spansOf(t store.Task, result store.Entry, lines []store.Entry) []agents.Span {
	res := []agents.Span{{Since: t.Created, Until: result.Created}}
	for i, e := range lines {
		if e.Kind != store.KindResult || e.ID >= result.ID {
			continue
		}
		next := result
		for _, later := range lines[i+1:] {
			if later.Created >= e.Created && reports(later) {
				next = later
				break
			}
		}
		res[len(res)-1].Until = e.Created
		since := next.Created
		if next.Kind == store.KindResult {
			// with nothing said before the next result nobody can tell when that work began
			since = e.Created
		}
		res = append(res, agents.Span{Since: since, Until: result.Created})
	}
	return res
}

// reports tells whether a line shows that the work goes on or ended there.
func reports(e store.Entry) bool {
	return slices.Contains([]string{store.KindRenewed, store.KindStage, store.KindNeed, store.KindResult}, e.Kind)
}

// factsOf is what the record alone says of the work up to a result.
func factsOf(t store.Task, result store.Entry, lines []store.Entry, pauses []store.Pause) facts {
	res := facts{Added: t.Origin != "", Began: t.Created, Flew: t.Flew, Work: -1, PRs: []string{}}
	if t.Origin != rows.SourceSession {
		res.Origin = t.Origin
	}
	if len(lines) > 0 && lines[0].Author == store.AuthorProgram {
		res.Origin = "a program"
	}
	var before []store.Entry
	for _, e := range lines {
		if e.ID <= result.ID {
			before = append(before, e)
		} else if took, err := strconv.ParseFloat(e.Reason, 64); e.Kind == store.KindDone && err == nil && res.Work < 0 {
			res.Work = took
		}
		if e.ID <= result.ID && answeredItself(e) {
			res.Auto++
		}
	}
	rested, waited := 0.0, 0.0
	spans := spansOf(t, result, before)
	for _, p := range pauses {
		if p.Since >= result.Created {
			continue
		}
		rested += min(p.Until, result.Created) - p.Since
		last := lastBefore(before, p.Since)
		if last == store.KindPaused {
			continue
		}
		for _, span := range spans {
			// after a result nothing waited for the user until the task went on, which is when a later span starts
			if last != store.KindResult || span.Since > p.Since {
				waited += max(0, min(p.Until, span.Until)-max(p.Since, span.Since))
			}
		}
	}
	if res.Work < 0 {
		res.Work = max(0, result.Created-t.Created-rested)
	}
	if t.Flew >= 0 {
		res.Waited = &waited
	}
	return res
}

func answeredItself(e store.Entry) bool {
	return e.Kind == store.KindPilot && e.State == store.StateSettled
}

// lastBefore is the kind of the newest line at a time that says how the task stood. It goes by the times, since what the
// supervisor settles is written later than it was said.
func lastBefore(lines []store.Entry, at float64) string {
	kind, newest := "", 0.0
	for _, e := range lines {
		if e.Created <= at && (reports(e) || e.Kind == store.KindPaused || e.Kind == store.KindContinued) &&
			(e.Created > newest || e.Created == newest && e.Kind > kind) {
			kind, newest = e.Kind, e.Created
		}
	}
	return kind
}

func loggedIn(found agents.Facts, lines []store.Entry, pauses []store.Pause) *logged {
	res := &logged{
		Rounds:   found.Rounds,
		Models:   append([]string{}, found.Models...),
		Efforts:  append([]string{}, found.Efforts...),
		Accounts: append([]string{}, found.Accounts...),
		Tokens:   found.Tokens,
		Yours:    repliesIn(lines, pauses),
	}
	itself := map[string]bool{}
	for _, e := range lines {
		if answeredItself(e) {
			itself[e.About().ID] = true
		}
	}
	for _, id := range found.Answered {
		// a dialog and a page have the same id in the log as in the line of an automatic answer
		if !itself[id] {
			res.Yours++
		}
	}
	return res
}

// repliesIn is how many reported questions the user answered on the page.
func repliesIn(lines []store.Entry, pauses []store.Pause) int {
	// each later text of the user names the last question too, so only the first one after it is an answer
	first := map[int64]store.Entry{}
	var breaks []float64
	for _, e := range lines {
		if e.Kind == store.KindPaused || e.Kind == store.KindContinued {
			breaks = append(breaks, e.Created)
		}
		if _, ok := first[e.ReplyTo]; !ok && e.ReplyTo != 0 && e.State == store.StateSettled && (e.Author == store.AuthorUser || e.Author == store.AuthorProgram || e.Kind == store.KindPilot) {
			first[e.ReplyTo] = e
		}
	}
	res := 0
	for _, e := range lines {
		text, ok := first[e.ID]
		if e.Kind != store.KindNeed || !ok || text.Author != store.AuthorUser {
			continue
		}
		// one whose wait was over before was answered in the session. A pause of the task ends it too
		over := slices.ContainsFunc(pauses, func(p store.Pause) bool {
			return e.Created+ownWords < p.Until && p.Until < text.Created-ownWords &&
				!slices.ContainsFunc(breaks, func(at float64) bool { return math.Abs(p.Until-at) < ownWords })
		})
		if !over {
			res++
		}
	}
	return res
}
