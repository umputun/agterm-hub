package questions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	// what the page shows of an answer, with the same words there
	decidesItself = "the session decides itself"
	tookText      = "Autopilot answers here, the user has not seen this question: %s\n" +
		"This approves no merge, push, post, delete, release or deploy: when your next step needs one, ask for that alone, in a dialog or on a " +
		"review page, with the answer you recommend marked."
)

// errLate is an answer that is not given, since the question changed or the user took it over. That is no failure.
var errLate = errors.New("the question is not autopilot's any more")

// kinds of questions autopilot can answer
const (
	askedNeed   = "need"
	askedDialog = "dialog"
	askedReview = "review"
)

// question is one autopilot can answer, with its answer.
type question struct {
	kind   string
	id     string // of the reported question, the call or the review
	title  string
	choice string        // the answer in a few words, for the page
	picks  []screen.Pick // of a dialog
	take   review.Take   // of a review
	itself bool          // the session decides a reported question by itself
}

// Pilot answers for the user where a task is on autopilot: each question gets a clock, and once that is over the
// recommended answer, whatever that does. A question it has no way to answer has no clock and waits as any other.
type Pilot struct {
	p       Params
	sw      *Switch
	cards   *Cards
	reviews *Reviews

	mu      sync.Mutex
	going   map[int64]question // what is being answered, by task
	refused map[string]bool    // questions whose answer was refused before it went out, which leaves no line in the record
}

type pilotStore interface {
	TakeAnswer(ctx context.Context, seen store.Task, a store.AutoAnswer) (string, error)
	BeginAnswer(ctx context.Context, task int64, a store.AutoAnswer) (int64, error)
	EndAnswer(ctx context.Context, line int64, failed string) error
	DropAnswer(ctx context.Context, line int64) error
	Draft(ctx context.Context, b store.Box) (store.Draft, error)
	Lines(ctx context.Context, window string, task int64) ([]store.Entry, error)
}

// TickClocks begins a round for the clocks.
func (p *Pilot) TickClocks() { p.sw.clocks.tick(p.p.Live.Now()) }

func (p *Pilot) isGoing(task int64) (question, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	q, ok := p.going[task]
	return q, ok
}

func (p *Pilot) wasRefused(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refused[id]
}

// ClockOf is how the question of a row goes on without the user, nil for a row that asks nothing or waits.
func (p *Pilot) ClockOf(ctx context.Context, t store.Task, r *rows.Row, l *live.Look, lines []store.Entry) (*rows.Clock, error) {
	if r.State != rows.Needs {
		p.sw.clocks.drop(t.ID)
		return nil, nil //nolint:nilnil // no clock is no error
	}
	if now, ok := p.isGoing(t.ID); ok && p.handing(t.ID) {
		// too late to stop it, so the row does not ask meanwhile
		return &rows.Clock{State: string(clockSends), Choice: now.choice}, nil
	}
	q, err := p.open(ctx, t, r, l, lines)
	if err != nil {
		return nil, err
	}
	if q == nil {
		p.sw.clocks.drop(t.ID)
		return nil, nil //nolint:nilnil // no clock is no error
	}
	key, now := p.key(t, r, *q, lines), p.p.Live.Now()
	given, failed := givenTo(q.id, lines)
	failed = failed || p.wasRefused(q.id)
	// one that has its answer never gets another one from here, also after a restart in the middle of the first
	c := p.sw.clocks.keep(t.ID, key, !given && !failed, now)
	if c.state == clockRuns && now >= c.until {
		p.start(ctx, t.ID, key, *q)
	}
	res := &rows.Clock{State: string(c.state), Choice: q.choice}
	switch {
	case c.state == clockWaits && !failed:
		return nil, nil //nolint:nilnil // no clock is no error
	case c.state == clockWaits:
		res.State = string(clockFailed)
	case c.state == clockRuns:
		res.Until = c.until
	}
	return res, nil
}

func (p *Pilot) handing(task int64) (res bool) {
	_ = p.sw.clocks.decide(func(turn deciding) error { res = turn.handing(task); return nil })
	return res
}

func (p *Pilot) start(ctx context.Context, task int64, key string, q question) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.going[task]; ok {
		return
	}
	p.going[task] = q
	p.p.Board.Later(func() { p.answer(context.WithoutCancel(ctx), task, key, q) })
}

// givenTo tells whether a question has an automatic answer already, and whether that failed.
func givenTo(id string, lines []store.Entry) (given, failed bool) {
	for _, e := range lines {
		if e.Kind == store.KindPilot && e.About().ID == id {
			return true, e.State == store.StateFailed
		}
	}
	return false, false
}

// key names a question together with the newest words of the user, which give it its full time again.
func (p *Pilot) key(t store.Task, r *rows.Row, q question, lines []store.Entry) string {
	own := int64(0)
	for _, e := range lines {
		if e.Author == store.AuthorUser {
			own = e.ID
		}
	}
	return fmt.Sprintf("%s %s %d %f", t.Conversation, q.id, own, r.Turn.Typed)
}

// open is the question of a row that is autopilot's to answer, nil for none and for one the user is at: its session is
// on screen, or a text or an answer on its way is there.
func (p *Pilot) open(ctx context.Context, t store.Task, r *rows.Row, l *live.Look, lines []store.Entry) (*question, error) {
	on, err := p.sw.OnPilot(ctx, t.ID)
	if err != nil || !on {
		return nil, err
	}
	if s := l.Sessions[t.Session]; s != nil && p.p.Live.OnScreen(s, l) || len(r.Unsent) > 0 || p.cards.IsAnswered(t.ID) {
		return nil, nil //nolint:nilnil // none is no error
	}
	d, err := p.p.Store.Draft(ctx, store.Box{Window: p.p.Hub.Window, View: store.ViewTasks, Task: t.ID})
	if err != nil {
		return nil, fmt.Errorf("read the box of task %d: %w", t.ID, err)
	}
	if strings.TrimSpace(d.Text) != "" {
		return nil, nil //nolint:nilnil // none is no error
	}
	switch {
	case r.Review != "":
		return p.ofReview(ctx, t, r, l), nil
	case r.Dialog != "":
		return p.ofDialog(ctx, t, r, l, lines)
	}
	return p.ofNeed(r, lines), nil
}

func (p *Pilot) ofReview(ctx context.Context, t store.Task, r *rows.Row, l *live.Look) *question {
	found, ok := p.reviews.waiting(t, r.Review, l)
	if !ok {
		return nil
	}
	read, ok := p.p.Rows.ReadReview(ctx, found)
	if !ok {
		return nil
	}
	take, ok := read.Take(p.p.Words.Decide())
	if !ok {
		return nil
	}
	return &question{kind: askedReview, id: read.ID, title: read.Title, choice: take.Choice, take: take}
}

func (p *Pilot) ofDialog(ctx context.Context, t store.Task, r *rows.Row, l *live.Look, lines []store.Entry) (*question, error) {
	s, ok := p.p.Live.Find(t, l)
	if !ok || r.Dialog != agterm.Left {
		return nil, nil //nolint:nilnil // none is no error
	}
	turn, err := p.p.Live.Turn(s.Agent, s.Conversation, false)
	if err != nil {
		return nil, err
	}
	if turn.Ask == nil || turn.Ask.ID != r.Prompt {
		return nil, nil //nolint:nilnil // none is no error
	}
	// an answer of its own changes the dialog too
	if given, _ := givenTo(turn.Ask.ID, lines); !given && !p.wasRefused(turn.Ask.ID) {
		begun, err := p.p.Dialogs.Begun(ctx, p.p.Live.Dialog(t, s, turn))
		if err != nil || begun {
			// an answer would undo what the user began in the session, and a pane that cannot be read tells nothing
			return nil, nil //nolint:nilnil,nilerr // none is no error
		}
	}
	res := &question{kind: askedDialog, id: turn.Ask.ID}
	var titles, choices []string
	for _, q := range turn.Ask.Questions {
		labels := make([]string, len(q.Options))
		for i, o := range q.Options {
			labels[i] = o.Label
		}
		take, choice := pick(labels, q.Multi)
		one := screen.Pick{Choices: take}
		if len(take) == 0 {
			one.Text = p.p.Words.Decide()
		}
		res.picks = append(res.picks, one)
		titles, choices = append(titles, q.Text), append(choices, choice)
	}
	res.title, res.choice = strings.Join(titles, " · "), strings.Join(choices, " · ")
	return res, nil
}

func (p *Pilot) ofNeed(r *rows.Row, lines []store.Entry) *question {
	// the supervisor is still to say what a turn that ended without a report was
	unsettled := r.Turn.End != nil
	var need store.Entry
	for _, e := range lines {
		if e.ID == r.Need {
			need = e
		}
		unsettled = unsettled || e.Kind == store.KindTurn && (e.State == store.StateOpen || e.State == store.StateFailed)
	}
	if r.Need == 0 || need.ID == 0 || r.Answered || unsettled {
		return nil
	}
	take, choice := pick(need.Choices(), false)
	return &question{
		kind:   askedNeed,
		id:     strconv.FormatInt(need.ID, 10),
		title:  need.Text,
		choice: choice,
		itself: len(take) == 0,
	}
}

// pick is the options to take, none when the session decides by itself, and the same in words.
func pick(labels []string, several bool) (take []int, choice string) {
	marks := make([]bool, len(labels))
	for i, label := range labels {
		marks[i] = tasks.Recommended.MatchString(label)
	}
	take = taken(marks, several)
	if len(take) == 0 {
		return nil, decidesItself
	}
	res := make([]string, len(take))
	for i, at := range take {
		res[i] = strings.TrimSpace(tasks.Recommended.ReplaceAllString(labels[at], ""))
	}
	return take, strings.Join(res, ", ")
}

// answer gives the answer to a question whose time is over. One that fails is not tried again.
func (p *Pilot) answer(ctx context.Context, task int64, key string, q question) {
	defer p.p.Board.Wake()
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.going, task)
	}()
	var line int64
	var err error
	switch q.kind {
	case askedNeed:
		err = p.reply(ctx, task, key, q)
	case askedReview:
		line, err = p.submit(ctx, task, key, q)
	default:
		line, err = p.type_(ctx, task, key, q)
	}
	if err == nil {
		if line > 0 {
			err = store.IgnoreLate(p.p.Store.EndAnswer(ctx, line, ""))
		}
		if err != nil {
			log.Printf("[WARN] the answer of autopilot to task %d stays open in the record: %v", task, err)
		}
		p.sw.clocks.sent(task, p.p.Live.Now())
		return
	}
	if errors.Is(err, errLate) {
		return
	}
	log.Printf("[WARN] autopilot could not answer task %d: %v", task, err)
	if line > 0 {
		var refused *screen.RefusedError
		if errors.Is(err, errNotAsked) || errors.As(err, &refused) && !refused.Final() {
			err = p.p.Store.DropAnswer(ctx, line)
		} else {
			err = p.p.Store.EndAnswer(ctx, line, err.Error())
		}
		if err = store.IgnoreLate(err); err != nil {
			log.Printf("[WARN] the answer of autopilot to task %d stays open in the record: %v", task, err)
		}
	}
	p.mu.Lock()
	p.refused[q.id] = true
	p.mu.Unlock()
	p.sw.clocks.fail(task, key)
}

// ready is a fresh look in which the question still stands as it was, with nothing of the user there. It is called with
// the lock of the board held.
func (p *Pilot) ready(ctx context.Context, task int64, key string, q question) (store.Task, *live.Look, error) {
	t, l, err := p.p.Rows.TaskNow(ctx, task)
	if err != nil {
		return t, nil, err
	}
	lines, err := p.p.Store.Lines(ctx, p.p.Hub.Window, t.ID)
	if err != nil {
		return t, nil, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	r, err := p.p.Rows.Row(ctx, t, l, lines, false)
	if err != nil {
		return t, nil, err
	}
	if r.State != rows.Needs {
		return t, nil, errLate
	}
	now, err := p.open(ctx, t, r, l, lines)
	if err != nil {
		return t, nil, err
	}
	if now == nil || !reflect.DeepEqual(*now, q) || p.key(t, r, q, lines) != key {
		return t, nil, errLate
	}
	return t, l, nil
}

// send makes it too late for the user to take the question over, unless that came first.
func (p *Pilot) send(ctx context.Context, task int64, key string) error {
	return p.sw.clocks.decide(func(turn deciding) error {
		on, err := p.sw.OnPilot(ctx, task)
		if err != nil {
			return err
		}
		if !on || !turn.send(task, key, p.p.Live.Now()) {
			return errLate
		}
		return nil
	})
}

// begin records the answer to a dialog or a review right before it goes out.
func (p *Pilot) begin(ctx context.Context, t store.Task, l *live.Look, key string, q question) (int64, error) {
	if err := p.send(ctx, t.ID, key); err != nil {
		return 0, err
	}
	if s, ok := p.p.Live.Find(t, l); ok {
		turn, err := p.p.Live.Turn(s.Agent, s.Conversation, false)
		if err != nil {
			return 0, err
		}
		if err := p.p.Delivery.KeepSaid(ctx, t, &rows.Row{Now: rows.WordsNow(t, turn)}); err != nil {
			return 0, err
		}
	}
	line, err := p.p.Store.BeginAnswer(ctx, t.ID, store.AutoAnswer{ID: q.id, Asked: q.title, Choice: q.choice})
	return line, store.ForUser(err)
}

// submit gives the answer to a review, which agterm refuses once anybody did something on it after this look.
func (p *Pilot) submit(ctx context.Context, task int64, key string, q question) (int64, error) {
	p.p.Board.Lock()
	defer p.p.Board.Unlock()
	t, l, err := p.ready(ctx, task, key, q)
	if err != nil {
		return 0, err
	}
	found, ok := p.reviews.waiting(t, q.id, l)
	if !ok {
		return 0, errLate
	}
	read, ok := p.p.Rows.ReadReview(ctx, found)
	if !ok {
		return 0, errLate
	}
	// one the user changed or ended in the last moment is no failure
	if _, ok := read.Take(p.p.Words.Decide()); !ok {
		return 0, errLate
	}
	answers, err := read.Submit(q.take.Answers)
	if err != nil {
		return 0, err //nolint:wrapcheck // words for the user
	}
	line, err := p.begin(ctx, t, l, key, q)
	if err != nil {
		return line, err
	}
	by := ""
	if read.Draft() {
		by = store.ByAutopilot
	}
	return line, p.reviews.submit(ctx, read, answers, by)
}

// type_ answers a question dialog, through its hook or with keys.
func (p *Pilot) type_(ctx context.Context, task int64, key string, q question) (int64, error) {
	line, at, prompt, err := p.beginTyping(ctx, task, key, q)
	if err != nil {
		return line, err
	}
	defer p.cards.endAnswer(task)
	_, err = p.cards.answerAsk(ctx, at, prompt, q.picks)
	return line, err
}

func (p *Pilot) beginTyping(ctx context.Context, task int64, key string, q question) (line int64, at screen.Look, prompt string, err error) {
	p.p.Board.Lock()
	defer p.p.Board.Unlock()
	t, l, err := p.p.Rows.TaskNow(ctx, task)
	if err != nil {
		return 0, at, "", err
	}
	s, ok := p.p.Live.Find(t, l)
	if !ok {
		return 0, at, "", errLate
	}
	at = p.p.Live.LookAt(t, s.Session, agterm.Left, s.Conversation)
	// before the last look at the question: the next one can open after it, and the picks are not for that one
	now, err := p.cards.readPrompt(ctx, at)
	if err != nil {
		return 0, at, "", err
	}
	if t, l, err = p.ready(ctx, task, key, q); err != nil {
		return 0, at, "", err
	}
	if now.Ask == nil {
		return 0, at, "", store.RefusedError(cmp.Or(now.Error, live.ErrEnded.Error()))
	}
	if err = p.cards.beginAnswer(task); err != nil {
		return 0, at, "", err
	}
	if line, err = p.begin(ctx, t, l, key, q); err != nil {
		p.cards.endAnswer(task)
	}
	return line, at, now.Ask.Key, err
}

// reply sends the answer to a reported question as mail.
func (p *Pilot) reply(ctx context.Context, task int64, key string, q question) error {
	p.p.Board.Lock()
	defer p.p.Board.Unlock()
	t, l, err := p.ready(ctx, task, key, q)
	if err != nil {
		return err
	}
	some, err := p.p.Delivery.RecordEnded(ctx, t, l, true)
	switch {
	case err != nil:
		return err
	case some:
		return errLate // it asked something else since
	}
	if err = p.p.Delivery.Uncovered(ctx, t, l); err != nil {
		return err
	}
	if err = p.p.Live.Accept(ctx, t, l, false); err != nil {
		return err
	}
	if err = p.p.Delivery.KeepWords(ctx, t, l); err != nil {
		return err
	}
	if err = p.send(ctx, task, key); err != nil {
		return err
	}
	text := p.p.Words.Decide()
	if !q.itself {
		text = fmt.Sprintf(tookText, q.choice)
	}
	// the round that answer wakes delivers it
	_, err = p.p.Store.TakeAnswer(ctx, t, store.AutoAnswer{Asked: q.title, Choice: q.choice, Text: text})
	return store.ForUser(err)
}
