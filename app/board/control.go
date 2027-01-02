package board

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/umputun/agterm-hub/app/store"
)

// What a program can have done to tasks, by the name of its command.
const (
	CtlSnooze   = "snooze"
	CtlUnsnooze = "unsnooze"
	CtlPause    = "pause"
	CtlContinue = "continue"
	CtlStop     = "stop"
	CtlRemove   = "remove"
	CtlFlag     = "flag"
	CtlUnflag   = "unflag"
	CtlShow     = "show"
)

// why a program cannot do something to a task for which the page has no button either
const (
	errHidden       = store.RefusedError("It is hidden, since a script added it and it has not needed you yet")
	errNotBegun     = store.RefusedError("Its session has not begun with it yet. Try again in a moment")
	errFinished     = store.RefusedError("It is finished. Take it off the list with: ctl remove")
	errFiled        = store.RefusedError("It is finished and off the list already")
	errPaused       = store.RefusedError("It is paused already")
	errPausedStop   = store.RefusedError("It is paused. Take it off the list with: ctl remove")
	errStopped      = store.RefusedError("It is stopped already")
	errNoSession    = store.RefusedError("No session works on it. Start it again with: ctl continue, or take it off the list with: ctl remove")
	errAddedGone    = store.RefusedError("Its session is gone. Take it off the list with: ctl remove")
	errNotToClose   = store.RefusedError("The hub may not close its session. Take it off the list with: ctl remove, and its session stays open")
	errStopFirst    = store.RefusedError("It is at work. Stop it first with: ctl stop")
	errWorksAlready = store.RefusedError("It is at work already")
	errFinishedText = store.RefusedError("It is finished, so nothing was sent. Open a new task with: ctl new")
	errPausedText   = store.RefusedError("It is paused, so nothing was sent. Have it go on first with: ctl continue")
	errStoppedText  = store.RefusedError("It is stopped, so nothing was sent. Start it again first with: ctl continue")
	errCutOffText   = store.RefusedError("Its turn was cut off, so nothing was sent. The user has it go on")
	errOtherAsk     = store.RefusedError("That question does not wait for an answer. The one that does is in: ctl task")
	errOthersFirst  = store.RefusedError("Something else waits for the user in its session first, which a program cannot answer")
	errFlown        = store.RefusedError("Autopilot has answered it already")
	errSaidMore     = store.RefusedError("Its session said something since that is not on the page yet. Try again in a moment")
	errUsersAlone   = store.RefusedError("That question is for the user alone: its session did not ask it with need")
	errUnread       = store.RefusedError("Its session could not be read. The page says why")
)

// ErrNoProject is a folder that no task can start in.
const ErrNoProject = store.RefusedError("No task can start in that folder. These can: ctl projects")

// Control is one command for several tasks.
type Control struct {
	Name  string
	Tasks []int64
	For   string // how long to snooze
	Front bool   // show selects the page in agterm
}

// TaskInfo is a task as programs see it. They count on the names of its fields and on what these say.
type TaskInfo struct {
	Task     int64   `json:"task"`
	Title    string  `json:"title"`
	Project  string  `json:"project"`
	Window   string  `json:"window"`
	State    string  `json:"state"`
	Stage    string  `json:"stage"`
	Line     string  `json:"line"`
	Link     string  `json:"link"`
	Created  float64 `json:"created"`
	Reported float64 `json:"reported"`
	Snoozed  float64 `json:"snoozed"`
}

// TaskDetails is a task with its question, its plan and its result.
type TaskDetails struct {
	TaskInfo
	Hidden    bool          `json:"hidden"`
	Question  *QuestionInfo `json:"question"` // nil while none waits that can be answered
	Steps     []string      `json:"steps"`
	StepsDone int           `json:"steps_done"`
	Result    string        `json:"result"`
}

// QuestionInfo is a question a task reported.
type QuestionInfo struct {
	ID      int64    `json:"id"`
	Text    string   `json:"text"`
	Answers []string `json:"answers"`
}

// ProjectInfo is a folder that a task can start in.
type ProjectInfo struct {
	Folder string `json:"folder"`
	Name   string `json:"name"`
}

// Ready tells whether a round was done. Before that the window knows none of its tasks.
func (w *Window) Ready() bool { return w.last.Load().ready }

// Name is that of the agterm window, "" for one without.
func (w *Window) Name() string { return w.last.Load().name }

// Control does one thing to several tasks and gives those it was refused for with the reason.
func (w *Window) Control(ctx context.Context, c Control) []Refusal {
	res, fit := []Refusal{}, make([]int64, 0, len(c.Tasks))
	for _, id := range c.Tasks {
		if err := w.fits(ctx, c.Name, id); err != nil {
			res = append(res, Refusal{Task: id, Error: err.Error()})
			continue
		}
		fit = append(fit, id)
	}
	one := func(do func(id int64) error) []Refusal {
		for _, id := range fit {
			if err := do(id); err != nil {
				res = append(res, Refusal{Task: id, Error: err.Error()})
			}
		}
		return res
	}
	if len(fit) == 0 {
		return res
	}
	switch c.Name {
	case CtlSnooze:
		return append(res, w.Snooze(ctx, fit, c.For)...)
	case CtlUnsnooze:
		// the session of a finished task can work on another one by now, whose snooze this would end
		fit = slices.DeleteFunc(fit, func(id int64) bool { r := w.listed(id); return r != nil && r.Flagged == nil })
		return append(res, w.Snooze(ctx, fit, "")...)
	case CtlPause:
		return append(res, w.Stop(ctx, w.seen(fit), pickPause)...)
	case CtlStop:
		return append(res, w.Stop(ctx, w.seen(fit), pickStop)...)
	case CtlRemove:
		return append(res, w.removeNow(ctx, fit)...)
	case CtlContinue:
		return one(func(id int64) error { return w.StartAgain(ctx, id) })
	case CtlFlag, CtlUnflag:
		return one(func(id int64) error { return w.Flag(ctx, id, c.Name == CtlFlag) })
	case CtlShow:
		return one(func(id int64) error { return w.BringUp(ctx, id, c.Front) })
	}
	return one(func(int64) error { return fmt.Errorf("%w: %s", ErrValue, c.Name) })
}

// fits refuses what the page has no button for. The methods behind the buttons take it for a click that came too late and
// would give a wrong reason.
func (w *Window) fits(ctx context.Context, name string, id int64) error {
	t, err := w.task(ctx, id)
	switch {
	case err != nil:
		return err
	case t.Quiet:
		return errHidden
	case name == CtlShow:
		return nil
	case t.Archived > 0 && t.Result == 0:
		return errNotListed
	case t.Archived > 0:
		return errFiled
	case name == CtlUnsnooze:
		return nil
	}
	return w.offers(ctx, name, t)
}

// offers refuses what the row of a listed task has no button for.
func (w *Window) offers(ctx context.Context, name string, t store.Task) error {
	briefed, err := w.briefed(ctx)
	if err != nil {
		return err
	}
	r := w.listed(t.ID)
	if r == nil {
		return errNotBegun
	}
	if r.State == rowUnknown {
		return errUnread
	}
	// the row of one that goes on after a pause has its conversation from before
	starts := r.Result == 0 && !r.Again && (t.Conversation == "" || briefed[t.ID])
	flags := name == CtlFlag || name == CtlUnflag
	switch {
	case starts && name != CtlContinue && (!flags || r.Flagged == nil):
		return errNotBegun
	case name == CtlPause || name == CtlStop:
		return w.endable(r, name)
	case name == CtlRemove:
		return w.removable(r)
	case name == CtlContinue:
		return w.continuable(r)
	}
	return nil
}

func (w *Window) continuable(r *Row) error {
	switch {
	case r.Result > 0:
		return errFinished
	case r.Why == whyUnheard:
		return errUnheard
	case !r.Again:
		return errWorksAlready
	}
	return nil
}

// endable refuses to close the session of a task that has none at work, or one that is not the hub's to close.
func (w *Window) endable(r *Row, name string) error {
	switch {
	case r.Stops == stopsClose:
		return nil
	case r.Stops == stopsRemove:
		return errNotToClose
	case r.Result > 0:
		return errFinished
	case r.State == store.StagePaused && name == CtlPause:
		return errPaused
	case r.State == store.StagePaused:
		return errPausedStop
	case r.Why == whyUnheard:
		return errUnheard
	case r.State == store.StageStopped && r.Why == "":
		return errStopped
	case r.Again && r.Added:
		return errAddedGone
	case r.Again:
		return errNoSession
	}
	return nil
}

func (w *Window) removable(r *Row) error {
	switch {
	case r.Stops == stopsClose:
		return errStopFirst
	case r.Why == whyUnheard:
		return errUnheard
	}
	return nil
}

// listed is the row of a task in Tasks as the last round made it, nil for none.
func (w *Window) listed(id int64) *Row {
	rows := w.last.Load().rows
	if at := slices.IndexFunc(rows, func(r *Row) bool { return r.ID == id }); at >= 0 {
		return rows[at]
	}
	return nil
}

// seen are tasks to end as their rows showed them, which is what a click on the page sends along.
func (w *Window) seen(ids []int64) []Stop {
	res := make([]Stop, 0, len(ids))
	for _, id := range ids {
		at := Stop{Task: id}
		if r := w.listed(id); r != nil {
			at.Session, at.Conversation, at.Parent = r.Session, r.Conversation, r.Parent
		}
		res = append(res, at)
	}
	return res
}

// removeNow takes tasks off the list, each as its button does.
func (w *Window) removeNow(ctx context.Context, ids []int64) []Refusal {
	var done []Done
	var gone, letGo []int64
	for _, id := range ids {
		r := w.listed(id)
		switch {
		case r != nil && r.Result > 0:
			done = append(done, Done{Task: id, Result: r.Result})
		case r != nil && r.Stops == stopsRemove:
			letGo = append(letGo, id)
		default:
			gone = append(gone, id)
		}
	}
	res := []Refusal{}
	if len(done)+len(gone) > 0 {
		res = append(res, w.TakeOff(ctx, done, gone)...)
	}
	if len(letGo) > 0 {
		res = append(res, w.Stop(ctx, w.seen(letGo), pickRemove)...)
	}
	return res
}

// TaskInfos are the tasks the page lists, those in Done after the others, as the last round saw them.
func (w *Window) TaskInfos() []TaskInfo {
	last := w.last.Load()
	res := make([]TaskInfo, 0, len(last.rows)+len(last.done))
	for _, r := range slices.Concat(last.rows, last.done) {
		if !r.Quiet {
			res = append(res, w.infoOf(r))
		}
	}
	return res
}

func (w *Window) infoOf(r *Row) TaskInfo {
	res := TaskInfo{Task: r.ID, Title: r.Title, Project: r.Project, Window: w.id, State: r.publicState(), Line: r.Report, Link: r.Link,
		Created: r.Created, Reported: r.Reported, Snoozed: r.Snoozed}
	if store.IsStage(r.Stage) {
		res.Stage = r.Stage
	}
	return res
}

// TaskDetails is any task of this window, also one that is on no list.
func (w *Window) TaskDetails(ctx context.Context, id int64) (TaskDetails, error) {
	t, err := w.Store.Task(ctx, w.id, id)
	if err != nil {
		return TaskDetails{}, fmt.Errorf("read task %d: %w", id, err)
	}
	lines, err := w.Store.Lines(ctx, w.id, id)
	if err != nil {
		return TaskDetails{}, fmt.Errorf("read the lines of task %d: %w", id, err)
	}
	r, last := (*Row)(nil), w.last.Load()
	for _, at := range slices.Concat(last.rows, last.done) {
		if at.ID == id {
			r = at
		}
	}
	if r == nil {
		r = w.rowOf(ctx, t, lines, true)
	}
	var steps store.Steps
	if t.Steps != "" {
		if err := json.Unmarshal([]byte(t.Steps), &steps); err != nil {
			return TaskDetails{}, fmt.Errorf("read the plan of task %d: %w", id, err)
		}
	}
	res := TaskDetails{TaskInfo: w.infoOf(r), Hidden: t.Quiet, Steps: append([]string{}, steps.Items...), StepsDone: steps.Done}
	dropped := t.Archived > 0 && t.Result == 0
	if dropped {
		// its record keeps what it did last
		res.State = "stopped"
	}
	for _, e := range lines {
		switch {
		case e.ID == t.Result:
			res.Result = e.Text
		case !dropped && e.ID == t.Need && r.asks(e):
			res.Question = &QuestionInfo{ID: e.ID, Text: e.Text, Answers: append([]string{}, e.Choices()...)}
		}
	}
	return res, nil
}

// NewTask is a task that a program opens.
type NewTask struct {
	Project string // the full folder
	Title   string
	Text    string
}

// Starts tells whether a task can start in this folder from this window.
func (w *Window) Starts(project string) bool {
	_, err := w.startsIn(project)
	return err == nil
}

// OpenTask puts a task of a program on the page, whose session the next round opens. It is off autopilot until the user
// turns that on.
func (w *Window) OpenTask(ctx context.Context, n NewTask) (int64, error) {
	if err := checkTitle(n.Title); err != nil {
		return 0, err
	}
	text, err := textOf(n.Text, sayMax)
	if err != nil {
		return 0, err
	}
	if !w.Starts(n.Project) {
		return 0, ErrNoProject
	}
	task := store.Task{Window: w.id, Project: n.Project, Agent: w.Settings().WorkerAgent, Title: n.Title, Pilot: -1}
	t, err := w.Store.HandProgram(ctx, task, store.First{Words: text, Brief: w.wordsFor(task.Agent).FromProgram()})
	if err != nil {
		return 0, fmt.Errorf("open a task: %w", err)
	}
	w.Wake()
	return t.ID, nil
}

// SendText brings the text of a program to a task whose session is at work or still starting.
func (w *Window) SendText(ctx context.Context, task int64, text string) error {
	text, err := textOf(text, sayMax)
	if err != nil {
		return err
	}
	return w.write(ctx, func() error {
		t, l, err := w.taskNow(ctx, task)
		if err != nil {
			return err
		}
		r, err := w.rowNow(ctx, t, l, false)
		if err != nil {
			return err
		}
		if err := w.reads(t, r); err != nil {
			return err
		}
		if err := w.keepSaid(ctx, t, r); err != nil {
			return err
		}
		return w.Store.PostProgram(ctx, store.ProgramText{Window: w.id, Task: t.ID, Text: text})
	})
}

// ProgramAnswer is the answer of a program to a question.
type ProgramAnswer struct {
	Task     int64
	Question int64
	Text     string
}

// AnswerNeed answers the question that the session of a task reported and waits with. A dialog, a prompt and a review are
// for the user alone. Autopilot stays as it is set, for the next question.
func (w *Window) AnswerNeed(ctx context.Context, a ProgramAnswer) error {
	text, err := textOf(a.Text, sayMax)
	if err != nil {
		return err
	}
	// a round in between could start the clock of autopilot again
	return w.write(ctx, func() error {
		t, l, err := w.taskNow(ctx, a.Task)
		if err != nil {
			return err
		}
		r, err := w.rowNow(ctx, t, l, true)
		if err != nil {
			return err
		}
		if err := w.waitsWith(ctx, t, r, a.Question); err != nil {
			return err
		}
		if r.end != nil {
			// a round waits for what still runs there before it does this
			if err := w.recordTurn(ctx, r); err != nil {
				return err
			}
			return errSaidMore
		}
		if err := w.uncovered(ctx, t, l); err != nil {
			return err
		}
		if err := w.accept(ctx, t, l, false); err != nil {
			return err
		}
		if err := w.keepSaid(ctx, t, r); err != nil {
			return err
		}
		if err := w.pilot.letGo(t.ID); err != nil {
			return err
		}
		return w.Store.AnswerProgram(ctx, t, text)
	})
}

// waitsWith refuses an answer to a question that is not the one a task waits with.
func (w *Window) waitsWith(ctx context.Context, t store.Task, r *Row, question int64) error {
	if err := w.reads(t, r); err != nil {
		return err
	}
	switch {
	case t.Need == 0 || t.Need != question:
		return errOtherAsk
	case r.State == rowAssigning:
		return errNotBegun
	case r.State != rowNeeds:
		// the user answered it in the session, which the look at the row just found
		return errOtherAsk
	case r.Need != question:
		return errOthersFirst
	}
	asked, err := w.entry(ctx, question)
	if err != nil {
		return err
	}
	if asked.Author != store.AuthorSession {
		return errUsersAlone
	}
	return nil
}

// asks tells whether a program may answer this question of the task right now.
func (r *Row) asks(e store.Entry) bool {
	return r.State == rowNeeds && r.Need == e.ID && !r.Answered && !r.cut && e.Author == store.AuthorSession
}

// reads refuses a text for a task that has no session to read it.
func (w *Window) reads(t store.Task, r *Row) error {
	switch {
	case t.Quiet:
		return errHidden
	case t.Archived > 0 && t.Result == 0:
		return errNotListed
	case t.Archived > 0:
		return errFiled
	case t.Result > 0:
		return errFinishedText
	case t.Stage == store.StagePaused:
		return errPausedText
	case t.Stage == store.StageHalted:
		return errStoppedText
	case r.cut:
		return errCutOffText
	case r.Why == whyUnheard:
		return errUnheard
	case r.Again && r.Added:
		return errAddedGone
	case r.Again:
		return errNoSession
	}
	return nil
}

// Startable are the folders that a task can start in from this window.
func (w *Window) Startable() []ProjectInfo {
	all := w.Sessions.Projects(w.last.Load().projects)
	res := make([]ProjectInfo, len(all))
	for i, folder := range all {
		res[i] = ProjectInfo{Folder: folder, Name: w.nameOf(folder)}
	}
	return res
}

// publicState is the state of a task in words of their own, since those of the page change with it.
func (r *Row) publicState() string {
	switch {
	case r.State == rowNeeds && r.Aside:
		return "waiting"
	case r.State == rowNeeds && r.Need > 0 && r.Answered:
		return "working"
	case r.State == rowNeeds, r.State == rowUnknown, r.State == store.StagePaused:
		return r.State
	case r.Moved:
		return "moved"
	case r.Result > 0:
		return "done"
	case r.State == store.StageStopped, r.State == store.StageHalted:
		return "stopped"
	case r.State == rowAssigning, r.State == store.StageOpening:
		return "starting"
	case r.State == store.StageWaiting:
		return "waiting"
	}
	return "working"
}
