package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	listedMax   = 30 // how many tasks one list has
	stampFormat = "2006-01-02 15:04"
)

func (w *Window) stamp(at float64) string { return w.at(at).Format(stampFormat) }

// toldIn is what was said and reported in these lines, each with who and when. remarks is whether what a session said at
// work belongs to it.
func (w *Window) toldIn(lines []store.Entry, remarks bool) []string {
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
		res = append(res, fmt.Sprintf("%s, %s:\n%s", who, w.stamp(e.Created), words.Quoted(text)))
	}
	return res
}

// conversationsIn are the earlier conversations of a task by its lines.
func conversationsIn(lines []store.Entry) []string {
	var res []string
	for _, e := range lines {
		if _, conversation := e.Had(); conversation != "" && !slices.Contains(res, conversation) {
			res = append(res, conversation)
		}
	}
	return res
}

// logsOf names the records of these conversations of an agent that are still there, "" for none.
func (w *Window) logsOf(a agents.Agent, conversations []string) string {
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

// Records finds and shows the tasks of one window for any agent in it, and changes nothing. It needs no server and knows
// no other window: what was done at work must not get into the review of a public project.
type Records struct {
	*Window
	Session string // of the agent that asks
}

var (
	words1  = regexp.MustCompile(`[\p{L}\p{N}_]`)
	numbers = regexp.MustCompile(`^\p{Nd}+$`)
)

// query is what to look for: every word, and every item that a link leads to.
type query struct {
	words, links []string
}

func (r Records) query(asked string) query {
	res := query{links: r.hosts().Refs(asked)}
	for word := range strings.FieldsSeq(strings.ToLower(forge.WithoutLinks(asked))) {
		if words1.MatchString(word) {
			res.words = append(res.words, strings.TrimLeft(word, "#"))
		}
	}
	return res
}

// Tasks are the newest tasks that have every word, and every linked item, in what was asked, reported and done there.
func (r Records) Tasks(ctx context.Context, asked string) (string, error) {
	current, filed, err := r.Store.Lists(ctx, r.id)
	if err != nil {
		return "", fmt.Errorf("read the tasks: %w", err)
	}
	all := slices.DeleteFunc(slices.Concat(current, filed), func(t store.Task) bool { return t.Quiet })
	slices.SortFunc(all, func(a, b store.Task) int { return int(b.ID - a.ID) })
	// what a session says at work would find a common word in nearly every task
	lines, err := r.linesOf(ctx, store.Filter{Tasks: ids(all), NotReasons: []string{store.ReasonOffered}, NotTexts: []string{store.TextRestarted},
		Kinds: []string{store.KindText, store.KindStage, store.KindNeed, store.KindResult}})
	if err != nil {
		return "", err
	}
	q, left := r.query(asked), 0
	res := []string{r.Words.Past()}
	for _, t := range all {
		ok, err := r.fits(ctx, t, lines[t.ID], q)
		switch {
		case err != nil:
			return "", err
		case !ok:
			continue
		case len(res) > listedMax:
			left++
			continue
		}
		head, err := r.head(ctx, t, lines[t.ID], true)
		if err != nil {
			return "", err
		}
		res = append(res, head)
	}
	switch {
	case len(res) == 1 && strings.TrimSpace(asked) == "":
		return "No tasks", nil
	case len(res) == 1:
		return "No task fits. What sessions said at work, outside of their reports, is not searched", nil
	case left > 0:
		res = append(res, fmt.Sprintf("%d older ones are left out, more words find fewer", left))
	}
	return strings.Join(res, "\n\n"), nil
}

func (r Records) fits(ctx context.Context, t store.Task, lines []store.Entry, q query) (bool, error) {
	prs, err := r.prs(ctx, t)
	if err != nil {
		return false, err
	}
	parts := append([]string{t.Title, t.Project}, prs...)
	parts = append(parts, t.Plan().Items...)
	for _, e := range lines {
		parts = append(parts, e.WithChoices())
	}
	text := strings.Join(parts, "\n")
	low := strings.ToLower(text)
	for _, word := range q.words {
		if !has(low, word) {
			return false, nil
		}
	}
	if len(q.links) == 0 {
		return true, nil
	}
	there := append(r.hosts().Refs(text), r.refsOf(ctx, t, typedIn(lines))...)
	return !slices.ContainsFunc(q.links, func(link string) bool { return !slices.Contains(there, link) }), nil
}

// has finds a word anywhere, but a number only where it stands alone, or that of a PR would be found in longer ones and
// in commit ids.
func has(text, word string) bool {
	if !numbers.MatchString(word) {
		return strings.Contains(text, word)
	}
	for at := 0; ; {
		i := strings.Index(text[at:], word)
		if i < 0 {
			return false
		}
		from, to := at+i, at+i+len(word)
		before, _ := utf8.DecodeLastRuneInString(text[:from])
		after, _ := utf8.DecodeRuneInString(text[to:])
		if !inWord(before) && !inWord(after) {
			return true
		}
		at = to
	}
}

func inWord(r rune) bool {
	return r == '_' || r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// prs are the PRs a task opened or wrote to. Those of GitHub are on it as they come, any other one only in what was read
// of it after its result.
func (r Records) prs(ctx context.Context, t store.Task) ([]string, error) {
	res := strings.Fields(t.PRs)
	facts, err := r.Store.Facts(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("read the facts of task %d: %w", t.ID, err)
	}
	for _, data := range facts {
		var found struct {
			PRs []string `json:"prs"`
		}
		if err := json.Unmarshal([]byte(data), &found); err != nil {
			return nil, fmt.Errorf("read the facts of task %d: %w", t.ID, err)
		}
		for _, link := range found.PRs {
			if !slices.Contains(res, link) {
				res = append(res, link)
			}
		}
	}
	return res, nil
}

// head says which task it is and how it stands, with brief also its last report.
func (r Records) head(ctx context.Context, t store.Task, lines []store.Entry, brief bool) (string, error) {
	about := fmt.Sprintf("%s, begun %s, %s", t.Project, r.stamp(t.Created), standsAt(t))
	if r.Session != "" && t.Session == r.Session {
		about += ", in this session"
	}
	res := []string{fmt.Sprintf("task %d: %s", t.ID, t.Title), about}
	links, err := r.prs(ctx, t)
	if err != nil {
		return "", err
	}
	for _, link := range append([]string{r.linkOf(ctx, t, typedIn(lines))}, links...) {
		if link != "" && !slices.Contains(res, link) {
			res = append(res, link)
		}
	}
	// what a task of another program began with is the title-bar text of its session, which a stranger can have written
	given := slices.ContainsFunc(lines, func(e store.Entry) bool { return began(e) && e.Text == t.Line })
	if report := shorten(t.Line, reportShown); brief && report != "" && !given {
		res = append(res, report)
	}
	return strings.Join(res, "\n"), nil
}

// began tells whether a line is what the server wrote as the start of a task.
func began(e store.Entry) bool { return e.Author == store.AuthorServer && e.Kind == store.KindText }

// standsAt is the state of a task as the record alone tells it.
func standsAt(t store.Task) string {
	switch {
	case moved(t):
		return store.StageMoved
	case t.Result > 0:
		return "completed"
	case t.Need > 0:
		return "needs an answer"
	case t.Stage != "":
		return t.Stage
	case t.Source != "":
		return "working"
	}
	return "assigning"
}

// Task is what was asked, decided and done in one task.
func (r Records) Task(ctx context.Context, id int64) (string, error) {
	t, err := r.Store.Task(ctx, r.id, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && t.Quiet {
		return "", refuse("No task %d on this window's agterm-hub", id)
	}
	if err != nil {
		return "", fmt.Errorf("read task %d: %w", id, err)
	}
	all, err := r.Store.Lines(ctx, r.id, id)
	if err != nil {
		return "", fmt.Errorf("read the lines of task %d: %w", id, err)
	}
	head, err := r.head(ctx, t, all, false)
	if err != nil {
		return "", err
	}
	told := r.toldIn(slices.DeleteFunc(slices.Clone(all), began), false)
	if utf8.RuneCountInString(strings.Join(told, "\n\n")) > shownMax {
		// an agent would see only the start of it, and what came out is at the end
		kept := slices.DeleteFunc(slices.Clone(all), func(e store.Entry) bool {
			return e.Author != store.AuthorUser && e.Author != store.AuthorProgram && !slices.Contains([]string{store.KindNeed, store.KindResult, store.KindPilot}, e.Kind)
		})
		told = append([]string{"Its progress is left out here, since the record is long."}, r.toldIn(kept, false)...)
	}
	res := append([]string{r.Words.Past(), head}, told...)
	conversations := conversationsIn(all)
	if last := t.HadLast(all); last != "" && !slices.Contains(conversations, last) {
		conversations = append(conversations, last)
	}
	if logs := r.logsOf(r.worker(t), conversations); logs != "" {
		res = append(res, logs)
	}
	return strings.Join(res, "\n\n"), nil
}
