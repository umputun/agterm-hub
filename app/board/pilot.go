package board

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/autopilot"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	// what the page shows of an answer, with the same words there
	decidesItself = "the session decides itself"
	tookText      = "Autopilot answers here, the user has not seen this question: %s\n" +
		"This approves no merge, push, post, delete, release or deploy: when your next step needs one, ask for that alone, in a dialog or on a " +
		"review page, with the answer you recommend marked."
	pilotLate = "Autopilot has answered this one already. The next one waits for you"
)

// errLate is an answer that is not given, since the question changed or the user took it over. That is no failure.
var errLate = errors.New("the question is not autopilot's any more")

// recommended is the mark of a recommended answer.
var recommended = regexp.MustCompile(`(?i)\(recommended\)$`)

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

// pilot answers for the user where a task is on autopilot: each question gets a clock, and once that is over the
// recommended answer. A question it has no way to answer has no clock and waits as any other.
type pilot struct {
	w      *Window
	clocks *autopilot.Clocks

	mu      sync.Mutex
	going   map[int64]question // what is being answered, by task
	refused map[string]bool    // questions whose answer was refused before it went out, which leaves no line in the record
}

func newPilot(w *Window) *pilot {
	seconds := func() time.Duration { return time.Duration(w.Settings().AutopilotSeconds) * time.Second }
	return &pilot{w: w, clocks: autopilot.New(seconds), going: map[int64]question{}, refused: map[string]bool{}}
}

// on tells whether a task goes on by itself, by its own choice or else by the switch of the window.
func (p *pilot) on(ctx context.Context, task int64) (bool, error) {
	t, err := p.w.Store.Task(ctx, p.w.id, task)
	if err != nil {
		return false, store.IgnoreMissing(err)
	}
	if t.Pilot != 0 {
		return t.Pilot > 0, nil
	}
	on, err := p.w.Store.Autopilot(ctx, p.w.id)
	if err != nil {
		return false, fmt.Errorf("read the switch of autopilot: %w", err)
	}
	return on, nil
}

func (p *pilot) isGoing(task int64) (question, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	q, ok := p.going[task]
	return q, ok
}

func (p *pilot) wasRefused(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refused[id]
}

// clock is how the question of a row goes on without the user, nil for a row that asks nothing or waits.
func (p *pilot) clock(ctx context.Context, t store.Task, r *rows.Row, l *live.Look, lines []store.Entry) (*rows.Clock, error) {
	if r.State != rows.Needs {
		p.clocks.Drop(t.ID)
		return nil, nil //nolint:nilnil // no clock is no error
	}
	if now, ok := p.isGoing(t.ID); ok && p.handing(t.ID) {
		// too late to stop it, so the row does not ask meanwhile
		return &rows.Clock{State: string(autopilot.Sending), Choice: now.choice}, nil
	}
	q, err := p.open(ctx, t, r, l, lines)
	if err != nil {
		return nil, err
	}
	if q == nil {
		p.clocks.Drop(t.ID)
		return nil, nil //nolint:nilnil // no clock is no error
	}
	key, now := p.key(t, r, *q, lines), p.w.live.Now()
	given, failed := givenTo(q.id, lines)
	failed = failed || p.wasRefused(q.id)
	// one that has its answer never gets another one from here, also after a restart in the middle of the first
	c := p.clocks.Keep(t.ID, key, !given && !failed, now)
	if c.State == autopilot.Running && now >= c.Until {
		p.start(ctx, t.ID, key, *q)
	}
	res := &rows.Clock{State: string(c.State), Choice: q.choice}
	switch {
	case c.State == autopilot.Waits && !failed:
		return nil, nil //nolint:nilnil // no clock is no error
	case c.State == autopilot.Waits:
		res.State = string(autopilot.Failed)
	case c.State == autopilot.Running:
		res.Until = c.Until
	}
	return res, nil
}

func (p *pilot) handing(task int64) (res bool) {
	_ = p.clocks.Decide(func(turn autopilot.Turn) error { res = turn.Handing(task); return nil })
	return res
}

func (p *pilot) start(ctx context.Context, task int64, key string, q question) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.going[task]; ok {
		return
	}
	p.going[task] = q
	p.w.job(func() { p.answer(context.WithoutCancel(ctx), task, key, q) })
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
func (p *pilot) key(t store.Task, r *rows.Row, q question, lines []store.Entry) string {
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
func (p *pilot) open(ctx context.Context, t store.Task, r *rows.Row, l *live.Look, lines []store.Entry) (*question, error) {
	on, err := p.on(ctx, t.ID)
	if err != nil || !on {
		return nil, err
	}
	if s := l.Sessions[t.Session]; s != nil && p.w.live.OnScreen(s, l) || len(r.Unsent) > 0 || p.w.isAnswered(t.ID) {
		return nil, nil //nolint:nilnil // none is no error
	}
	d, err := p.w.Store.Draft(ctx, store.Box{Window: p.w.id, View: store.ViewTasks, Task: t.ID})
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

func (p *pilot) ofReview(ctx context.Context, t store.Task, r *rows.Row, l *live.Look) *question {
	found, ok := p.w.waiting(t, r.Review, l)
	if !ok {
		return nil
	}
	read, ok := p.w.maker.ReadReview(ctx, found)
	if !ok {
		return nil
	}
	take, ok := read.Take(p.w.Words.Decide())
	if !ok {
		return nil
	}
	return &question{kind: askedReview, id: read.ID, title: read.Title, choice: take.Choice, take: take}
}

func (p *pilot) ofDialog(ctx context.Context, t store.Task, r *rows.Row, l *live.Look, lines []store.Entry) (*question, error) {
	s, ok := p.w.live.Find(t, l)
	if !ok || r.Dialog != agterm.Left {
		return nil, nil //nolint:nilnil // none is no error
	}
	turn, err := p.w.live.Turn(s.Agent, s.Conversation, false)
	if err != nil {
		return nil, err
	}
	if turn.Ask == nil || turn.Ask.ID != r.Prompt {
		return nil, nil //nolint:nilnil // none is no error
	}
	// an answer of its own changes the dialog too
	if given, _ := givenTo(turn.Ask.ID, lines); !given && !p.wasRefused(turn.Ask.ID) {
		begun, err := p.w.Dialogs.Begun(ctx, p.w.live.Dialog(t, s, turn))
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
			one.Text = p.w.Words.Decide()
		}
		res.picks = append(res.picks, one)
		titles, choices = append(titles, q.Text), append(choices, choice)
	}
	res.title, res.choice = strings.Join(titles, " · "), strings.Join(choices, " · ")
	return res, nil
}

func (p *pilot) ofNeed(r *rows.Row, lines []store.Entry) *question {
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
	return &question{kind: askedNeed, id: strconv.FormatInt(need.ID, 10), title: need.Text, choice: choice, itself: len(take) == 0}
}

// pick is the options to take, none when the session decides by itself, and the same in words.
func pick(labels []string, several bool) (take []int, choice string) {
	marks := make([]bool, len(labels))
	for i, label := range labels {
		marks[i] = recommended.MatchString(label)
	}
	take = autopilot.Pick(marks, several)
	if len(take) == 0 {
		return nil, decidesItself
	}
	res := make([]string, len(take))
	for i, at := range take {
		res[i] = strings.TrimSpace(recommended.ReplaceAllString(labels[at], ""))
	}
	return take, strings.Join(res, ", ")
}

// answer gives the answer to a question whose time is over. One that fails is not tried again.
func (p *pilot) answer(ctx context.Context, task int64, key string, q question) {
	defer p.w.Wake()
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
			err = store.IgnoreLate(p.w.Store.EndAnswer(ctx, line, ""))
		}
		if err != nil {
			log.Printf("[WARN] the answer of autopilot to task %d stays open in the record: %v", task, err)
		}
		p.clocks.Sent(task, p.w.live.Now())
		return
	}
	if errors.Is(err, errLate) {
		return
	}
	log.Printf("[WARN] autopilot could not answer task %d: %v", task, err)
	if line > 0 {
		var refused *screen.RefusedError
		if errors.Is(err, errNotAsked) || errors.As(err, &refused) && !refused.Final() {
			err = p.w.Store.DropAnswer(ctx, line)
		} else {
			err = p.w.Store.EndAnswer(ctx, line, err.Error())
		}
		if err = store.IgnoreLate(err); err != nil {
			log.Printf("[WARN] the answer of autopilot to task %d stays open in the record: %v", task, err)
		}
	}
	p.mu.Lock()
	p.refused[q.id] = true
	p.mu.Unlock()
	p.clocks.Fail(task, key)
}

// ready is a fresh look in which the question still stands as it was, with nothing of the user there. It is called with
// busy held.
func (p *pilot) ready(ctx context.Context, task int64, key string, q question) (store.Task, *live.Look, error) {
	t, l, err := p.w.maker.TaskNow(ctx, task)
	if err != nil {
		return t, nil, err
	}
	lines, err := p.w.Store.Lines(ctx, p.w.id, t.ID)
	if err != nil {
		return t, nil, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	r, err := p.w.maker.Row(ctx, t, l, lines, false)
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
func (p *pilot) send(ctx context.Context, task int64, key string) error {
	return p.clocks.Decide(func(turn autopilot.Turn) error { //nolint:wrapcheck // it is ours
		on, err := p.on(ctx, task)
		if err != nil {
			return err
		}
		if !on || !turn.Send(task, key, p.w.live.Now()) {
			return errLate
		}
		return nil
	})
}

// begin records the answer to a dialog or a review right before it goes out.
func (p *pilot) begin(ctx context.Context, t store.Task, l *live.Look, key string, q question) (int64, error) {
	if err := p.send(ctx, t.ID, key); err != nil {
		return 0, err
	}
	if s, ok := p.w.live.Find(t, l); ok {
		turn, err := p.w.live.Turn(s.Agent, s.Conversation, false)
		if err != nil {
			return 0, err
		}
		if err := p.w.delivery.KeepSaid(ctx, t, &rows.Row{Now: rows.WordsNow(t, turn)}); err != nil {
			return 0, err
		}
	}
	line, err := p.w.Store.BeginAnswer(ctx, t.ID, store.AutoAnswer{ID: q.id, Asked: q.title, Choice: q.choice})
	return line, store.ForUser(err)
}

// submit gives the answer to a review, which agterm refuses once anybody did something on it after this look.
func (p *pilot) submit(ctx context.Context, task int64, key string, q question) (int64, error) {
	p.w.busy.Lock()
	defer p.w.busy.Unlock()
	t, l, err := p.ready(ctx, task, key, q)
	if err != nil {
		return 0, err
	}
	found, ok := p.w.waiting(t, q.id, l)
	if !ok {
		return 0, errLate
	}
	read, ok := p.w.maker.ReadReview(ctx, found)
	if !ok {
		return 0, errLate
	}
	// one the user changed or ended in the last moment is no failure
	if _, ok := read.Take(p.w.Words.Decide()); !ok {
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
	return line, p.w.submit(ctx, read, answers, by)
}

// type_ answers a question dialog, through its hook or with keys.
func (p *pilot) type_(ctx context.Context, task int64, key string, q question) (int64, error) {
	line, at, prompt, err := p.beginTyping(ctx, task, key, q)
	if err != nil {
		return line, err
	}
	defer p.w.endAnswer(task)
	_, err = p.w.answerAsk(ctx, at, prompt, q.picks)
	return line, err
}

func (p *pilot) beginTyping(ctx context.Context, task int64, key string, q question) (line int64, at screen.Look, prompt string, err error) {
	p.w.busy.Lock()
	defer p.w.busy.Unlock()
	t, l, err := p.w.maker.TaskNow(ctx, task)
	if err != nil {
		return 0, at, "", err
	}
	s, ok := p.w.live.Find(t, l)
	if !ok {
		return 0, at, "", errLate
	}
	at = p.w.live.LookAt(t, s.Session, agterm.Left, s.Conversation)
	// before the last look at the question: the next one can open after it, and the picks are not for that one
	now, err := p.w.readPrompt(ctx, at)
	if err != nil {
		return 0, at, "", err
	}
	if t, l, err = p.ready(ctx, task, key, q); err != nil {
		return 0, at, "", err
	}
	if now.Ask == nil {
		return 0, at, "", store.RefusedError(firstOf(now.Error, live.ErrEnded.Error()))
	}
	if err = p.w.beginAnswer(task); err != nil {
		return 0, at, "", err
	}
	if line, err = p.begin(ctx, t, l, key, q); err != nil {
		p.w.endAnswer(task)
	}
	return line, at, now.Ask.Key, err
}

func firstOf(texts ...string) string {
	at := slices.IndexFunc(texts, func(s string) bool { return s != "" })
	if at < 0 {
		return ""
	}
	return texts[at]
}

// reply sends the answer to a reported question as mail.
func (p *pilot) reply(ctx context.Context, task int64, key string, q question) error {
	p.w.busy.Lock()
	defer p.w.busy.Unlock()
	t, l, err := p.ready(ctx, task, key, q)
	if err != nil {
		return err
	}
	some, err := p.w.delivery.RecordEnded(ctx, t, l, true)
	switch {
	case err != nil:
		return err
	case some:
		return errLate // it asked something else since
	}
	if err = p.w.delivery.Uncovered(ctx, t, l); err != nil {
		return err
	}
	if err = p.w.live.Accept(ctx, t, l, false); err != nil {
		return err
	}
	if err = p.w.delivery.KeepWords(ctx, t, l); err != nil {
		return err
	}
	if err = p.send(ctx, task, key); err != nil {
		return err
	}
	text := p.w.Words.Decide()
	if !q.itself {
		text = fmt.Sprintf(tookText, q.choice)
	}
	// the round that answer wakes delivers it
	_, err = p.w.Store.TakeAnswer(ctx, t, store.AutoAnswer{Asked: q.title, Choice: q.choice, Text: text})
	return store.ForUser(err)
}

// letGo ends the clock over the question a task has, whose answer somebody else gives. The switch of autopilot stays.
func (p *pilot) letGo(task int64) error {
	return p.clocks.Decide(func(turn autopilot.Turn) error { //nolint:wrapcheck // it is ours
		if turn.Answered(task) {
			return errFlown
		}
		turn.LetGo(task)
		return nil
	})
}

// choose sets one task on autopilot or has it ask the user, and tells whether that came too late for the question it has.
func (p *pilot) choose(ctx context.Context, task int64, on bool) (late bool, err error) {
	t, err := p.w.Store.Listed(ctx, p.w.id, task)
	if err != nil {
		return false, err
	}
	err = p.clocks.Decide(func(turn autopilot.Turn) error {
		choice := 1
		if !on {
			choice = -1
			sent, e := p.w.Store.AnswersItself(ctx, t)
			if e != nil {
				return fmt.Errorf("read the answer of autopilot: %w", e)
			}
			late = sent || turn.Answered(t.ID)
		}
		if err = p.w.Store.ChangeTask(ctx, t.ID, store.Change{Pilot: &choice}); err != nil {
			return fmt.Errorf("choose autopilot for task %d: %w", t.ID, err)
		}
		if !on {
			turn.LetGo(t.ID)
		}
		return nil
	})
	return late, err //nolint:wrapcheck // it is ours
}

// fresh is a row with what the user chose since it was made. The row itself is never changed.
func (p *pilot) fresh(ctx context.Context, r *rows.Row) (*rows.Row, error) {
	t, err := p.w.Store.Task(ctx, p.w.id, r.ID)
	if err != nil {
		return r, store.IgnoreMissing(err)
	}
	clock := r.Clock
	if clock != nil && clock.State == string(autopilot.Running) {
		on, err := p.on(ctx, r.ID)
		if err != nil {
			return r, err
		}
		switch now, ok := p.clocks.Now(r.ID); {
		case !on:
			clock = nil
		case ok && now.State == autopilot.Running && now.Until != clock.Until:
			clock = &rows.Clock{State: clock.State, Until: now.Until, Choice: clock.Choice}
		}
	}
	if t.Pilot == r.Pilot && clock == r.Clock {
		return r, nil
	}
	res := *r
	res.Pilot, res.Clock = t.Pilot, clock
	return &res, nil
}

// SwitchPilot turns autopilot on or off for all tasks that have no choice of their own.
func (w *Window) SwitchPilot(ctx context.Context, on bool) error {
	defer w.Wake()
	return w.pilot.clocks.Decide(func(turn autopilot.Turn) error { //nolint:wrapcheck // it is ours
		if err := w.Store.SetAutopilot(ctx, w.id, on); err != nil {
			return fmt.Errorf("switch autopilot: %w", err)
		}
		if on {
			return nil
		}
		tasks, err := w.Store.Tasks(ctx, w.id)
		if err != nil {
			return fmt.Errorf("read the tasks: %w", err)
		}
		for _, t := range tasks {
			if t.Pilot == 0 {
				turn.LetGo(t.ID)
			}
		}
		return nil
	})
}

// ConfirmPilot keeps that the user read what autopilot does.
func (w *Window) ConfirmPilot(ctx context.Context) error {
	return w.Store.SetMark(ctx, store.MarkAutopilot, true) //nolint:wrapcheck // it is ours
}

// ChoosePilot sets one task on autopilot or has it ask the user, and tells whether that came too late.
func (w *Window) ChoosePilot(ctx context.Context, task int64, on bool) (late bool, err error) {
	defer w.Wake()
	return w.pilot.choose(ctx, task, on)
}

// ChoosePilots does so for the tasks the user picked, and gives those it came too late for or that are gone.
func (w *Window) ChoosePilots(ctx context.Context, tasks []int64, on bool) []Refusal {
	defer w.Wake()
	res := []Refusal{}
	for _, id := range tasks {
		late, err := w.pilot.choose(ctx, id, on)
		switch {
		case err != nil:
			res = append(res, Refusal{Task: id, Error: err.Error()})
		case late:
			res = append(res, Refusal{Task: id, Error: pilotLate})
		}
	}
	return res
}

// TakeOver has a task ask the user from now on, when its question has a clock that runs. Without one nothing changes.
func (w *Window) TakeOver(task int64) {
	defer w.Wake()
	ctx := context.Background()
	err := w.pilot.clocks.Decide(func(turn autopilot.Turn) error {
		if !turn.GoesOn(task) {
			return nil
		}
		asks := -1
		if err := w.Store.ChangeTask(ctx, task, store.Change{Pilot: &asks}); err != nil {
			return fmt.Errorf("take task %d over: %w", task, err)
		}
		turn.LetGo(task)
		return nil
	})
	if err != nil {
		log.Printf("[WARN] %v", err)
	}
}

// RestartClock gives the question of a task the user opened its full time.
func (w *Window) RestartClock(task int64) {
	w.pilot.clocks.Again(task, w.live.Now())
}
