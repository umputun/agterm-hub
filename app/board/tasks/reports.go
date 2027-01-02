package tasks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/board/history"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	waitingOnly = "Waiting is only for a long wait on something outside this session, or for a session the user keeps open while you need nothing from them. " +
		"It is never for what is under way, such as CI, a build, a merge or a deploy, nor for a review or your own test run. For what you need from the user, run need. " +
		"For the others, report the stage the work is in now."
	leftOut = "--left %d was left out: it is the minutes of work until all of the task is done, and you said %.0f with %.0f minutes of work since. " +
		"If you meant steps, or only this phase, run this again with the minutes for all of the task. If it is right, go on."
	noneMarked = "\nNo answer was marked as recommended. Leave this question as it is. In the next one put the answer you recommend first, " +
		`ending in " (Recommended)", with its reason as a point of the question, unless none is better.`
)

// Call is one command that a session or the supervisor runs.
type Call struct {
	Name       string
	Args       []string
	Caller     store.Caller
	Agent      string // the name of the agent that calls, by its own word
	Entrypoint string // how that was started, as it says it itself
}

// Verb is what one command does. Usage is its arguments, of which it takes Low to High.
type Verb struct {
	Usage     string
	Low, High int
	Run       func(ctx context.Context, c Call) (string, error)
}

// ReportsStore is the part of the record that Reports needs.
type ReportsStore interface {
	Post(ctx context.Context, m store.Message) (string, error)
	Answer(ctx context.Context, by store.Caller, ask int64, text string) (store.Entry, error)
	Report(ctx context.Context, by store.Caller, r store.Report) (store.Task, error)
	Told(ctx context.Context, by store.Caller) ([]store.Entry, error)
	Reports(ctx context.Context, by store.Caller) (store.Task, error)
	AtWork(ctx context.Context, by store.Caller) ([]store.Task, error)
	Waiting(ctx context.Context, by store.Caller) (store.Task, error)
	Plan(ctx context.Context, by store.Caller, steps store.Steps, minutes int) (store.Task, error)
	AnsweredHere(ctx context.Context, by store.Caller, question int64) error
}

// ReportsParams is what Reports needs.
type ReportsParams struct {
	Store   ReportsStore
	Live    *live.Reader
	Rows    *rows.Maker
	Agents  *agents.Registry
	Callers *Callers
	// Words are the texts as the agent of this name reads them
	Words func(agent string) *words.Words
	// ReadAll has an agent read a long record to its end
	ReadAll func() string
	Now     func() time.Time
}

// Reports takes what the session of a task says about it, by command.
type Reports struct{ p ReportsParams }

// NewReports makes Reports.
func NewReports(p ReportsParams) *Reports { return &Reports{p: p} }

// Verb is a command that any session may run, false for a name it does not know.
func (rp *Reports) Verb(name string) (Verb, bool) {
	res, ok := map[string]Verb{
		"stage":    {"NAME 'LINE' [--left MINUTES] [--answer]", 2, 5, rp.stage},
		"plan":     {"DONE [--left MINUTES] 'STEP' ...", 2, stepsMax + 2, rp.plan},
		"need":     {"'QUESTION' ['LIKELY ANSWER' ...]", 1, 1 + choicesMax, rp.need},
		"answered": {"QUESTION", 1, 1, rp.answeredHere},
		"finish":   {"'RESULT' [--good|--bad] [--answer]", 1, 3, rp.finish},
		"moved":    {"'WHO WORKS ON IT NOW'", 1, 1, rp.movedTo},
		"reply":    {"ASK 'ANSWER'", 2, 2, rp.replyAsk},
		"history":  {"", 0, 0, rp.history},
		"tell":     {"TASK 'TEXT'", 2, 2, rp.tellTask},
	}[name]
	return res, ok
}

// answersReport is what a report is answered with: the question the task has open, and why its minutes were left out.
func (rp *Reports) answersReport(t store.Task, minutes int) string {
	said := ""
	if t.Need > 0 {
		said = fmt.Sprintf("ok. %s\nIf the user answered all of it in this session, run %s answered %d", t.StillWaits(), rp.p.Words(t.Agent).Program(), t.Need)
	}
	pace, _ := t.Bar()
	// a number that was taken is the last one there
	if minutes == 0 || pace.Guess() == 0 || pace.Guess() == float64(minutes) {
		return said
	}
	if said == "" {
		said = "ok."
	}
	return said + "\n" + fmt.Sprintf(leftOut, minutes, pace.Guess(), pace.Ran(rp.p.Live.Now())/60)
}

func (rp *Reports) stage(ctx context.Context, c Call) (string, error) {
	name := c.Args[0]
	if !store.IsStage(name) && name != store.StageWaiting {
		return "", store.Refuse("A stage is one of %s, %s", strings.Join(store.Stages, ", "), store.StageWaiting)
	}
	line, minutes, err := minutesIn(c.Args[1:])
	if err != nil {
		return "", err
	}
	r := store.Report{Kind: store.KindStage, Context: name, Minutes: minutes}
	if slices.Contains(line, "--answer") {
		line, r.Reason = slices.DeleteFunc(line, func(arg string) bool { return arg == "--answer" }), store.ReasonAnswer
	}
	if len(line) != 1 {
		return "", ErrUsage
	}
	r.Text, err = Prose(line[0], lineMax)
	if err != nil {
		return "", err
	}
	t, err := rp.p.Store.Report(ctx, c.Caller, r)
	if err != nil {
		return "", err
	}
	said := rp.answersReport(t, minutes)
	if name != store.StageWaiting {
		return said, nil
	}
	// a session loses its brief when its conversation is compacted, and then takes a review of the user for a wait
	if said == "" {
		return "ok. " + waitingOnly, nil
	}
	return said + "\n" + waitingOnly, nil
}

func (rp *Reports) plan(ctx context.Context, c Call) (string, error) {
	steps, minutes, err := minutesIn(c.Args[1:])
	if err != nil {
		return "", err
	}
	if len(steps) == 0 || len(steps) > stepsMax {
		return "", ErrUsage
	}
	done, err := Number(c.Args[0])
	if err != nil {
		return "", err
	}
	for i, step := range steps {
		if steps[i], err = Text(step, lineMax); err != nil {
			return "", err
		}
	}
	if done >= int64(len(steps)) {
		// the record takes no minutes with all steps done
		minutes = 0
	}
	t, err := rp.p.Store.Plan(ctx, c.Caller, store.Steps{Done: int(done), Items: steps}, minutes)
	if err != nil {
		return "", err
	}
	return rp.answersReport(t, minutes), nil
}

// shows is what the calling agent has open to ask the user already, "" with nothing or when that cannot be read.
func (rp *Reports) shows(ctx context.Context, by store.Caller) string {
	l, err := rp.p.Live.Read(ctx)
	if err != nil {
		return ""
	}
	s := l.Sessions[by.Session]
	if s == nil {
		return ""
	}
	if slices.ContainsFunc(rows.Listed(s), func(r review.Listed) bool { return r.Pane == "" || s.PaneID(r.Pane) == by.Pane }) {
		return "review"
	}
	caller := store.Task{
		Window:       by.Window,
		Session:      by.Session,
		Pane:         by.Pane,
		Conversation: by.Conversation,
	}
	there, ok := rp.p.Live.Find(caller, l)
	if !ok {
		return ""
	}
	if turn, err := rp.p.Live.Turn(there.Agent, there.Conversation, false); err == nil && turn.Ask != nil {
		return "dialog"
	}
	return ""
}

func (rp *Reports) need(ctx context.Context, c Call) (string, error) {
	choices, err := Likely(c.Args[1:])
	if err != nil {
		return "", err
	}
	text, err := Prose(c.Args[0], SayMax)
	if err != nil {
		return "", err
	}
	if shown := rp.shows(ctx, c.Caller); shown != "" {
		// a task the user removed is not on the page, which this refuses in its own words
		if _, err = rp.p.Store.AtWork(ctx, c.Caller); err != nil {
			return "", err
		}
		return "", store.Refuse("The %s is already on the user's page. If a separate question remains, ask it after the %s.", shown, shown)
	}
	t, err := rp.p.Store.Report(ctx, c.Caller, store.Report{Kind: store.KindNeed, Text: text, Context: choices})
	if err != nil {
		return "", err
	}
	said := fmt.Sprintf("ok, question %d is on the user's page and stays until they answer it. End the turn now, and open no page or dialog for the same question. "+
		"If they answer all of it in this session, run %s answered %d", t.Need, rp.p.Words(t.Agent).Program(), t.Need)
	if len(c.Args) > 2 && !slices.ContainsFunc(c.Args[1:], isRecommended) {
		// about the next one only: asked again, this one would be a second question and lose what the user picked
		said += noneMarked
	}
	return said, nil
}

func (rp *Reports) answeredHere(ctx context.Context, c Call) (string, error) {
	question, err := Number(c.Args[0])
	if err != nil {
		return "", err
	}
	return "", rp.p.Store.AnsweredHere(ctx, c.Caller, question)
}

func (rp *Reports) finish(ctx context.Context, c Call) (string, error) {
	var texts []string
	r, went := store.Report{Kind: store.KindResult}, 0
	for _, arg := range c.Args {
		switch arg {
		case "--answer":
			r.Context = store.KindAnswer
		case "--good":
			r.Reason, went = store.ReasonGood, went+1
		case "--bad":
			r.Reason, went = store.ReasonBad, went+1
		default:
			texts = append(texts, arg)
		}
	}
	if len(texts) != 1 || went > 1 {
		return "", ErrUsage
	}
	return "", rp.result(ctx, c, texts[0], r)
}

func (rp *Reports) movedTo(ctx context.Context, c Call) (string, error) {
	return "", rp.result(ctx, c, c.Args[0], store.Report{Kind: store.KindResult, Context: store.StageMoved})
}

func (rp *Reports) result(ctx context.Context, c Call, text string, r store.Report) error {
	var err error
	if r.Text, err = Prose(text, SayMax); err != nil {
		return err
	}
	_, err = rp.p.Store.Report(ctx, c.Caller, r)
	return err
}

func (rp *Reports) replyAsk(ctx context.Context, c Call) (string, error) {
	ask, err := Number(c.Args[0])
	if err != nil {
		return "", err
	}
	text, err := Text(c.Args[1], SayMax)
	if err != nil {
		return "", err
	}
	_, err = rp.p.Store.Answer(ctx, c.Caller, ask, text)
	return "", err
}

// history is what was said and reported on the caller's task, and where its earlier conversations are.
func (rp *Reports) history(ctx context.Context, c Call) (string, error) {
	a, err := rp.p.Agents.Get(c.Agent)
	if err != nil {
		return "", store.Refuse("%v", err)
	}
	lines, err := rp.p.Store.Told(ctx, c.Caller)
	if err != nil {
		return "", err
	}
	logs := history.Logs(a, history.Conversations(lines))
	if logs == "" {
		logs = "No log of an earlier conversation is left."
	}
	return history.Whole(strings.Join(append(history.Told(lines, true, rp.p.Now().Location()), logs), "\n\n"), rp.p.ReadAll), nil
}

// tellTask brings a text to the session of another task.
func (rp *Reports) tellTask(ctx context.Context, c Call) (string, error) {
	from, err := rp.p.Store.Reports(ctx, c.Caller)
	if err != nil {
		return "", err
	}
	id, err := Number(c.Args[0])
	if err != nil {
		return "", err
	}
	text, err := Text(c.Args[1], SayMax)
	if err != nil {
		return "", err
	}
	if id == from.ID {
		return "", store.Refuse("Task %d is your own", id)
	}
	to, l, err := rp.p.Rows.TaskNow(ctx, id)
	if err != nil {
		return "", err
	}
	if _, ok := rp.p.Live.Find(to, l); !ok {
		return "", store.Refuse("The session of task %d is not at work, so nothing was sent", id)
	}
	m := store.Message{
		Task:         &to.ID,
		Kind:         store.MailTell,
		Session:      to.Session,
		Pane:         to.Pane,
		Conversation: to.Conversation,
		Text:         rp.p.Words(to.Agent).Tell(words.From{Task: from.ID, Title: from.Title, Text: text}),
	}
	if _, err := rp.p.Store.Post(ctx, m); err != nil {
		return "", fmt.Errorf("send it to task %d: %w", id, err)
	}
	return fmt.Sprintf("ok, the session of task %d gets it at its next step. Do not send it again", id), nil
}

// Asks is the number and the words of the question the calling conversation's task has open, "" with none.
func (rp *Reports) Asks(ctx context.Context, name string, by store.Caller) (string, error) {
	if err := rp.p.Callers.SpeaksFor(ctx, name, by); err != nil {
		return "", err
	}
	t, err := rp.p.Store.Waiting(ctx, by)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", store.ForUser(err)
	}
	return fmt.Sprintf("%d\n%s", t.Need, t.Line), nil
}
