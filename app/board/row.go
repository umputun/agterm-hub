package board

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
)

// SourceSession is the source of a session that added itself, which is no flow of its own.
const SourceSession = "session"

// states of a row beside the stages its session reports
const (
	rowAssigning = "assigning"
	rowWorking   = "working"
	rowNeeds     = "needs"
	rowCompleted = "completed"
	rowUnknown   = "unknown"
)

// why a task stands still that nobody stopped
const (
	whyUnstarted    = "unstarted"
	whyClosed       = "closed"
	whyConversation = "conversation"
	whyUnheard      = "unheard"
	whyCut          = "cut"
)

// Row is a task as the page shows it. The page reads the details of a task again when anything in its row differs, so
// every line of a task has to show here somehow, and nothing may change without a reason.
type Row struct {
	ID           int64           `json:"id"`
	Session      string          `json:"session"`
	Title        string          `json:"title"`
	Heading      string          `json:"heading"` // the title with those of the items it names, which strangers wrote
	Project      string          `json:"project"`
	Name         string          `json:"name"`
	Place        string          `json:"place"` // the name with its workspace before it
	Conversation string          `json:"conversation"`
	Origin       string          `json:"origin"`
	Link         string          `json:"link"`
	State        string          `json:"state"`
	Stage        string          `json:"stage"`
	Source       string          `json:"source"`
	From         int64           `json:"from"` // the text of the user it was made from, 0 for none
	Flew         bool            `json:"flew"`
	Told         bool            `json:"told"`
	Added        bool            `json:"added"`
	Quiet        bool            `json:"quiet"`
	Line         string          `json:"line"`
	Report       string          `json:"report"`
	Steps        json.RawMessage `json:"steps"`
	Pace         json.RawMessage `json:"pace"`
	Need         int64           `json:"need"`     // the question that can be answered now
	Question     int64           `json:"question"` // also while a dialog comes before it
	Free         bool            `json:"free"`     // it has no likely answers
	Kept         string          `json:"kept"`     // why the session of a finished task is still open
	Held         bool            `json:"held"`     // its log has a question whose dialog is not drawn yet
	Asked        int64           `json:"asked"`
	Result       int64           `json:"result"`
	Dialog       string          `json:"dialog"` // the pane that asks
	Prompt       string          `json:"prompt"` // names what it asks
	Panel        bool            `json:"panel"`  // a program lies over its session and can wait for input there
	Review       string          `json:"review"`
	page         bool

	Decisions *review.Decisions `json:"decisions"`
	Preview   *review.Preview   `json:"preview"`
	Aside     bool              `json:"aside"`
	Notes     int               `json:"notes"`
	There     bool              `json:"there"`
	Again     bool              `json:"again"`
	Why       string            `json:"why"`
	Stops     string            `json:"stops"`
	Parent    string            `json:"parent"`
	Moved     bool              `json:"moved"`
	Closed    bool              `json:"closed"`
	Now       *Said             `json:"now"`
	Answered  bool              `json:"answered"`
	Snoozed   float64           `json:"snoozed"`
	Flagged   *bool             `json:"flagged"` // nil for a filed task, and while no session of its own can have the flag
	Reported  float64           `json:"reported"`
	Created   float64           `json:"created"`
	Idle      float64           `json:"idle"`
	IdleSince float64           `json:"idle_since"`
	Last      int64             `json:"last"`
	New       bool              `json:"new"`
	Blink     bool              `json:"blink"`
	Pilot     int               `json:"pilot"`
	Clock     *Clock            `json:"clock"`
	Answer    bool              `json:"answer"`
	Unsent    []Unsent          `json:"unsent"`
	Sending   bool              `json:"sending"`
	Program   bool              `json:"program"`         // all that is on its way there is of programs
	Older     *bool             `json:"older,omitempty"` // only of a completed one that is filed

	unanswered *Said   // a dialog the user closed there
	began      float64 // when its turn began, 0 for one that a note started
	typed      float64 // when the user wrote there last
	over       bool    // its turn ended and nothing says so on the page
	still      bool    // nothing runs in its session
	cut        bool    // its turn was cut off, also while a question of it waits
	end        *ending
}

// Said is what a session said, and when.
type Said struct {
	Text string  `json:"text"`
	At   float64 `json:"at"`
}

// Clock is that of autopilot over a question. Choice is what it will answer.
type Clock struct {
	State  string  `json:"state"`
	Until  float64 `json:"until"`
	Choice string  `json:"choice"`
}

// Unsent is a text of the user that went nowhere and waits under its task.
type Unsent struct {
	ID           int64  `json:"id"`
	Text         string `json:"text"`
	Reason       string `json:"reason"`
	To           int64  `json:"to"`
	Offered      bool   `json:"offered"`
	Picked       bool   `json:"picked"`
	Conversation string `json:"conversation"`
}

// ending is a turn that did not say where its task stands, for the supervisor to settle.
type ending struct {
	at   float64
	said string
	runs bool // something its session started still runs
}

// stands is the state of a task as the record alone tells it.
func stands(t store.Task) string {
	switch {
	case moved(t):
		return store.StageMoved
	case t.Result > 0:
		return rowCompleted
	case t.Need > 0:
		return rowNeeds
	case t.Stage != "":
		return t.Stage
	case t.Source != "":
		return rowWorking
	}
	return rowAssigning
}

// rowOf is the row of a task without a look at its session.
func (w *Window) rowOf(ctx context.Context, t store.Task, lines []store.Entry, older bool) *Row {
	res := &Row{ID: t.ID, Session: t.Session, Title: t.Title, Project: t.Project, Name: w.nameOf(t.Project), Place: w.placeOf(t.Project),
		Conversation: t.BoundTo(lines), Origin: w.Forges.Address(ctx, t.Project), State: stands(t), Stage: t.Stage, Flew: t.Flew > 0,
		Added: t.Source != "", Quiet: t.Quiet, Line: t.Line, Report: t.Line, Steps: object(t.Steps), Pace: object(t.Pace), Need: t.Need,
		Question: t.Need, Asked: t.Asked, Result: t.Result, There: t.Session != "", Moved: moved(t), Reported: t.Reported, Created: t.Created,
		Idle: t.Idle, IdleSince: t.IdleSince, Pilot: t.Pilot, Told: w.known.Load().told[t.Result], Unsent: []Unsent{}}
	typed := typedIn(lines)
	res.Heading = w.headingOf(t, lines, typed, older)
	res.Link = w.linkOf(ctx, t, typed)
	res.From, _ = madeFrom(t)
	if t.Stage == store.StageWaiting {
		// a turn that runs after the wait shows the stage from before it
		res.Stage = store.Worked(lines)
	}
	if t.Origin != SourceSession {
		res.Source = t.Origin
	}
	if len(lines) > 0 {
		res.Last = lines[len(lines)-1].ID
	}
	res.read(t, lines)
	return res
}

// read puts into the row what the lines of the task say.
func (r *Row) read(t store.Task, lines []store.Entry) {
	began := store.Handed(lines)
	for _, e := range lines {
		users := e.Author == store.AuthorUser
		r.New = r.New || e.ID > t.Seen && isReport(e)
		if e.State == store.StateOpen {
			r.onItsWay(t, e)
		}
		if t.Need > 0 && e.ID == t.Need {
			r.Free = len(e.Choices()) == 0
		}
		if users && e.State == store.StateFailed && e.ID != began.ID {
			r.Unsent = append(r.Unsent, unsent(t, e, lines))
		}
	}
	r.Answer = t.Result > t.Seen && !r.Sending && slices.ContainsFunc(lines, func(e store.Entry) bool {
		return e.ID == t.Result && e.Context == store.KindAnswer
	})
}

// onItsWay puts into the row that its session is about to get what an open line says, if it is a text for it.
func (r *Row) onItsWay(t store.Task, e store.Entry) {
	program := e.Author == store.AuthorProgram
	if e.Author == store.AuthorUser || program || e.Kind == store.KindPilot && e.ReplyTo > 0 {
		r.Sending, r.Program = true, program && (r.Program || !r.Sending)
		r.Answered = r.Answered || t.Need > 0 && e.ReplyTo == t.Need
	}
}

// isReport tells whether a line says where the task stands, by its session or by the supervisor for it.
func isReport(e store.Entry) bool {
	return (e.Author == store.AuthorSession || e.Author == store.AuthorSupervisor) && (e.Kind == store.KindStage || e.Kind == store.KindNeed || e.Kind == store.KindResult)
}

func unsent(t store.Task, e store.Entry, lines []store.Entry) Unsent {
	res := Unsent{ID: e.ID, Text: e.Text, Reason: e.Reason, To: e.ReplyTo, Offered: e.Reason == store.ReasonOffered, Picked: e.Context == store.ContextPick}
	if res.Offered {
		res.Conversation, _ = e.Offered()
		if t.Fits(res.Conversation, lines) {
			res.Conversation = t.BoundTo(lines)
		}
	}
	return res
}

// object is JSON from the record, or an empty object.
func object(s string) json.RawMessage {
	if s == "" {
		s = "{}"
	}
	return json.RawMessage(s)
}

// madeFrom is the text of the user a task was made from and which part of it, 0 for a task with none.
func madeFrom(t store.Task) (entry int64, part int) {
	if t.Assignment == nil {
		return 0, 0
	}
	id, n, _ := strings.Cut(*t.Assignment, ":")
	entry, _ = strconv.ParseInt(id, 10, 64)
	part, _ = strconv.Atoi(n)
	return entry, part
}

// typedIn is all that the user wrote in a task, without what is only offered to it, and the text it began with also when
// that is of a program. What a program sends later must not change what the task is about.
func typedIn(lines []store.Entry) string {
	var res []string
	for i, e := range lines {
		if e.Author == store.AuthorUser && e.Reason != store.ReasonOffered || i == 0 && e.Author == store.AuthorProgram {
			res = append(res, e.Text)
		}
	}
	return strings.Join(res, " ")
}

// placeOf names a project with its workspace, since several can have one of that name.
func (w *Window) placeOf(project string) string {
	name := w.nameOf(project)
	if space := w.known.Load().homes[project].workspace; space != "" {
		return space + " > " + name
	}
	return name
}

// nameOf is what the user calls a project in agterm's sidebar, else its folder.
func (w *Window) nameOf(project string) string {
	return cmp.Or(w.known.Load().homes[project].name, filepath.Base(project))
}

// row is the task as the page shows it. With sending a text is about to go, and an ended turn counts also while other
// work runs in the session. It is only called with busy held.
func (w *Window) row(ctx context.Context, t store.Task, l *look, lines []store.Entry, sending bool) (*Row, error) {
	r := w.rowOf(ctx, t, lines, false)
	switch {
	case t.Stage == store.StageHalted:
		r.State, r.Again, r.There = store.StageStopped, true, false
		return r, nil
	case t.Stage == store.StagePaused:
		r.State, r.Stage, r.Again = store.StagePaused, store.Worked(lines), true
		r.Line = pausedLine(t, lines)
		return r, nil
	case t.Session == "" && t.Stage == store.StageStopped:
		r.State, r.Again, r.Why = store.StageStopped, true, whyUnstarted
		return r, nil
	case t.Session == "":
		r.State, r.Line = rowAssigning, "Opening a session in "+r.Place
		return r, nil
	}
	r.There = l.sessions[t.Session] != nil
	midway := w.hold(ctx, t.Session, l)
	if t.Conversation == "" {
		return w.startingRow(ctx, t, l, r, sending)
	}
	s, ok := w.live(t, l)
	if !ok {
		w.endedRow(t, l, lines, r)
		return r, nil
	}
	if handed := store.Handed(lines); handed.State == store.StateFailed {
		r.State, r.Again, r.Why, r.Line = store.StageStopped, true, whyUnstarted, handed.Reason
		return r, nil
	}
	s.midway = midway
	return w.liveRow(ctx, t, s, l, lines, r, sending)
}

// pausedLine says why a paused task could not go on before where the work was, and beside a question, which a text under
// it can answer.
func pausedLine(t store.Task, lines []store.Entry) string {
	failed := ""
	for _, e := range lines {
		if e.Kind == store.KindPaused {
			failed = e.Reason
		}
	}
	switch {
	case failed == "":
		return t.Line
	case t.Need > 0:
		return failed + ". It asks: " + t.Line
	}
	return failed
}

// startingRow is the row of a task whose conversation is not known yet.
func (w *Window) startingRow(ctx context.Context, t store.Task, l *look, r *Row, sending bool) (*Row, error) {
	state, err := w.starting(ctx, t, l)
	if err != nil {
		return nil, err
	}
	switch state {
	case startWaits:
		r.State, r.Line = rowAssigning, "Its session is starting"
		return r, nil
	case startFailed:
		now, err := w.task(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		if now.Stage == store.StagePaused {
			lines, err := w.Store.Lines(ctx, w.id, t.ID)
			if err != nil {
				return nil, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
			}
			return w.row(ctx, now, l, lines, sending)
		}
		r.State, r.Again, r.Why, r.Line = store.StageStopped, true, whyUnstarted, store.ReasonUnstarted
		return r, nil
	case startAsks:
		r.Line = "The agent asks whether to trust the folder " + t.Project
	case startStuck:
		r.Line, r.Again = "Its agent has not started, look at its session", t.Source == ""
	}
	// a question from before a pause waits until its session is there
	r.State, r.Dialog, r.Need = rowNeeds, left, 0
	if keys := w.Dialogs.Keys(ctx, w.lookAt(t, l.sessions[t.Session], left, "")); keys != nil {
		r.Prompt = keys.Key
	}
	return r, nil
}

// endedRow is for a task whose session is gone or on another conversation.
func (w *Window) endedRow(t store.Task, l *look, lines []store.Entry, r *Row) {
	r.Closed = w.closed(t, l)
	if t.Result > 0 {
		return
	}
	r.State, r.Again = store.StageStopped, true
	// before the look at its session: what the user asked for was read by nobody, so it must not leave the list by itself
	handed := store.Handed(lines)
	switch {
	case t.Conversation == store.NeverStarted:
		r.Why, r.Line = whyUnstarted, store.ReasonUnstarted
	case handed.State == store.StateFailed:
		r.Why, r.Line = whyUnstarted, handed.Reason
	case !r.There:
		r.Why, r.Line = whyClosed, "Its session was closed"
	case w.unheard(t, l):
		r.Again, r.Why, r.Line = false, whyUnheard, errUnheard.Error()
	default:
		r.Why, r.Line = whyConversation, "Its session runs another conversation now"
	}
}

// liveRow is for a task whose session is there with its conversation.
func (w *Window) liveRow(ctx context.Context, t store.Task, s found, l *look, lines []store.Entry, r *Row, sending bool) (*Row, error) {
	first := w.firstReview(ctx, s.Session)
	turn, err := w.turnFor(ctx, t, s, lines)
	if err != nil {
		return nil, err
	}
	// a key can leave the prompt of the other pane open with no status of its own, and this row is all that shows it
	w.lookForPrompt(ctx, t, s, turn)
	r.Blink = s.StatusBlink
	r.Held, r.cut = t.Result > 0 && turn.Ask != nil, turn.State == agents.Stopped
	turn = w.drawn(ctx, t, s, turn)
	waitsSince := waitedSince(r, lines)
	// when the turn began, or its log as far as it was read
	began := cmp.Or(turn.Started, turn.Since)
	if !turn.Noticed {
		r.began = turn.Started
		if waitsSince > 0 && turn.State == agents.Running && began > waitsSince {
			// what it waited for can have come, and with a second wait left it says so again once the turn ends
			r.State, r.Line = cmp.Or(r.Stage, rowWorking), ""
		}
	}
	since(w.reviewClosed, s.ID, slices.ContainsFunc(s.Reviews, func(o agterm.OpenReview) bool { return o.Pane != right }), w.now())
	w.seePanel(s, l)
	if err := w.keepSeen(ctx, t, turn); err != nil {
		return nil, err
	}
	r.typed = turn.LastTyped().At
	if t.Need > 0 && r.typed > math.Min(t.Reported, createdOf(lines, t.Need, t.Reported)) {
		// a progress line since the question is no reason to miss an answer that was typed before it
		return w.answeredThere(ctx, t, l, lines)
	}
	now := wordsNow(t, turn)
	if turn.State == agents.Stopped && len(turn.Unanswered) > 0 && !w.isAnswered(t.ID) {
		// one the user closes on the page becomes a question in the same moment
		r.unanswered = &Said{Text: closedText(turn.Unanswered), At: turn.Ended}
	}
	if w.waits(ctx, r, t, s, turn, first) || t.Result > 0 {
		if r.Dialog == "" && !r.Panel || turn.Ask != nil {
			return r, nil
		}
		w.askedRow(ctx, t, s, r)
		if t.Result == 0 && t.Need == 0 {
			// the words before a permission say why it is asked. Those before a question stand in its form, and under one the
			// user has not answered they would read as what came of it
			r.Now = now
		}
		return r, nil
	}
	return r, w.settleRow(ctx, t, s, turn, l, lines, r, rowEnd{now: now, began: began, waitsSince: waitsSince, sending: sending})
}

// waitedSince is when the task said that it waits for something outside, 0 for one that does not.
func waitedSince(r *Row, lines []store.Entry) float64 {
	if r.State != store.StageWaiting {
		return 0
	}
	return lastOf(lines, func(e store.Entry) bool { return e.Kind == store.KindStage && e.Context == store.StageWaiting })
}

// lookForPrompt has a session count as blocked whose prompt is on the screen alone, also beside another agent that waits
// by its own status.
func (w *Window) lookForPrompt(ctx context.Context, t store.Task, s found, turn agents.Turn) {
	if s.midway != right && w.Dialogs.Unsaid(ctx, w.dialog(t, s, turn)) {
		s.Status, s.StatusBlink, s.StatusPane = statusBlocked, false, left
	}
}

// answeredThere is the row of a task whose question the user answered in its session.
func (w *Window) answeredThere(ctx context.Context, t store.Task, l *look, lines []store.Entry) (*Row, error) {
	if err := w.Store.Answered(ctx, t.ID, t.Need); err != nil {
		return nil, fmt.Errorf("end the question of task %d: %w", t.ID, err)
	}
	now, err := w.task(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	return w.row(ctx, now, l, lines, false)
}

// rowEnd is what the last step of a row goes by.
type rowEnd struct {
	now               *Said
	began, waitsSince float64
	sending           bool
}

// settleRow says where the work of a task stands that shows the user nothing by itself.
func (w *Window) settleRow(ctx context.Context, t store.Task, s found, turn agents.Turn, l *look, lines []store.Entry, r *Row, e rowEnd) error {
	asked := createdOf(lines, t.Need, 0)
	if t.Need > 0 && (!turn.Noticed || turn.Started <= asked) {
		// it went on with a remark or a note since it asked, and can end that turn with another question
		at, err := w.Store.LastDelivered(ctx, t.ID, store.MailForward, store.MailProgram)
		if err != nil {
			return fmt.Errorf("read what task %d got: %w", t.ID, err)
		}
		if at <= asked {
			return nil
		}
	}
	works := runs(s.Session)
	r.still = !works
	silent, err := w.unreported(ctx, t, turn, lines, works)
	if err != nil {
		return err
	}
	if turn.State == agents.Ended {
		// with nothing running that would wake it, a wait it reported needs the look of the supervisor like any other end
		if !silent || e.waitsSince > 0 && e.waitsSince >= e.began && works {
			status, _ := w.stands(s.Session, turn)
			r.over = status != statusActive
		} else {
			r.end = w.endOf(ctx, s, turn, l, e.sending)
		}
	}
	if t.Need > 0 {
		return nil
	}
	r.Now = e.now
	if turn.State == agents.Stopped {
		r.State, r.Why, r.Line = store.StageStopped, whyCut, "Its turn was cut off: "+cmp.Or(turn.Failure, string(turn.Cut))
		if len(turn.Unanswered) > 0 {
			r.Line = "Its question was closed without an answer"
		}
	}
	if r.State == rowAssigning {
		at, err := w.Store.LastDelivered(ctx, t.ID)
		if err != nil {
			return fmt.Errorf("read what task %d got: %w", t.ID, err)
		}
		if at > 0 {
			r.State = rowWorking
		}
	}
	return nil
}

// endOf is the end of a turn that said nothing about its task, nil while something can still come of it.
func (w *Window) endOf(ctx context.Context, s found, turn agents.Turn, l *look, sending bool) *ending {
	works, due := runs(s.Session), w.answerDue(s.ID, turn)
	// what this turn said and nothing older: a turn of tools alone must not repeat a question the user answered
	res := &ending{at: turn.Ended, said: lastRunes(turn.Said, resultMax)}
	switch {
	case sending || !works && !due:
		return res
	case works && !due && w.now() > turn.Ended+runsSeconds && w.obstacle(ctx, w.supervisor(), l) == nil:
		res.runs = true
		return res
	}
	return nil
}

// turnFor is the last turn of a task's session, read as far back as its row needs it.
func (w *Window) turnFor(ctx context.Context, t store.Task, s found, lines []store.Entry) (agents.Turn, error) {
	typed := t.Need > 0 || slices.ContainsFunc(lines, func(e store.Entry) bool {
		return e.Kind == store.KindTurn && (e.State == store.StateOpen || e.State == store.StateFailed)
	})
	turn, err := w.turn(s.agent, s.conversation, typed)
	if err != nil || typed || turn.State != agents.Ended || turn.Started > 0 {
		return turn, err
	}
	// a turn whose start is out of sight can be one that only a note started, or the one that reported a wait
	noted, err := w.Store.LastDelivered(ctx, t.ID, store.MailNotice, store.MailTell)
	if err != nil {
		return turn, fmt.Errorf("read what task %d got: %w", t.ID, err)
	}
	if noted > 0 || t.Stage == store.StageWaiting {
		return w.turn(s.agent, s.conversation, true)
	}
	return turn, nil
}

// keepSeen keeps what the log of a session says that outlives it: its last reply and the PRs it wrote to. The task can go
// on in a session with another log.
func (w *Window) keepSeen(ctx context.Context, t store.Task, turn agents.Turn) error {
	var ch store.Change
	if turn.Reply != "" && turn.Reply != t.Reply {
		ch.Reply = &turn.Reply
	}
	known := strings.Fields(t.PRs)
	if all := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(turn.PRs), known...)))); len(all) > len(known) {
		joined := strings.Join(all, " ")
		ch.PRs = &joined
	}
	if ch == (store.Change{}) {
		return nil
	}
	if err := w.Store.ChangeTask(ctx, t.ID, ch); err != nil {
		return fmt.Errorf("keep what the session of task %d did: %w", t.ID, err)
	}
	return nil
}

// waits puts into the row what the session itself shows the user and waits for: its first review, a panel or a dialog.
func (w *Window) waits(ctx context.Context, r *Row, t store.Task, s found, turn agents.Turn, first *review.Open) bool {
	status, _ := w.stands(s.Session, turn)
	other := status != statusBlocked && s.Status == statusBlocked && s.StatusPane == right
	asks := other || turn.State != agents.Stopped && (status == statusBlocked || s.Status == statusBlocked) &&
		!w.Dialogs.LeftOver(ctx, w.dialog(t, s, turn))
	// before a blocked status, which can be left over from the command that opened the panel
	panel := w.panelWaits(s, turn, asks)
	// with the reply of the user on its way, a review put aside is what the session waits for again
	if first != nil && (!first.Aside() || !asks && !panel && (r.Need == 0 || r.Answered)) {
		w.reviewRow(r, *first)
		r.Blink = !r.Aside
		return true
	}
	if panel {
		r.State, r.Need, r.Panel, r.Line = rowNeeds, 0, true, "A panel open in its session waits for you"
		return true
	}
	if !asks {
		for _, slot := range []string{left, right} {
			at := w.promptIn(t, s.Session, slot)
			w.Dialogs.LookClear(ctx, []screen.Pane{at.Pane}, newestOf(at.Commands))
		}
		return false
	}
	r.State, r.Need, r.Dialog, r.Line, r.Prompt = rowNeeds, 0, left, screen.PermissionLine, ""
	switch {
	case other:
		r.Dialog, r.Line = right, "Its other agent waits for you"
	case turn.Ask != nil:
		questions := make([]string, len(turn.Ask.Questions))
		for i, q := range turn.Ask.Questions {
			questions[i] = q.Text
		}
		r.Prompt, r.Line = turn.Ask.ID, strings.Join(questions, " · ")
	default:
		if call, ok := turn.Shell(); ok {
			r.Prompt, r.Line = call.ID, "It wants to run: "+screen.Visible(call.Command)
		}
	}
	underPage(r, s, turn)
	return true
}

// underPage has the row of a pane that is blocked under a page say only that. The status does not tell whether the page
// set it or an agent that asks under it.
func underPage(r *Row, s found, turn agents.Turn) {
	if _, open := s.PageOver(r.Dialog); open && turn.Ask == nil {
		r.page, r.Prompt, r.Line = true, "", "It waits for you in its session"
	}
}

// seePanel keeps when a program came up over a session that the user does not look at. agterm does not tell who opened it.
func (w *Window) seePanel(s found, l *look) {
	_, open := s.OpenProgram()
	hub := l.sessions[w.Hub.Session]
	// what is selected here says nothing about a user who has the page on another Mac
	away := hub != nil && hub.LedElsewhere(left)
	if !open || s.Selected && !away {
		delete(w.panelSince, s.ID)
		return
	}
	if _, seen := w.panelSince[s.ID]; !seen {
		w.panelSince[s.ID] = w.now()
	}
}

// panelWaits tells whether a program over a session at work can wait for the user. A short one is gone before it counts,
// and what a pane beside it asks can be answered on the page.
func (w *Window) panelWaits(s found, turn agents.Turn, asks bool) bool {
	place, open := s.OpenProgram()
	if !open || turn.Ask != nil || asks && place != agterm.Whole && place != w.owner(s.Session) {
		return false
	}
	at, seen := w.panelSince[s.ID]
	return seen && w.now() >= at+panelSeconds && (turn.State == agents.Running || runs(s.Session))
}

// askedRow has the row say what a prompt asks that the log does not tell for sure.
func (w *Window) askedRow(ctx context.Context, t store.Task, s found, r *Row) {
	if r.Dialog == "" {
		return
	}
	keys := w.Dialogs.Keys(ctx, w.promptIn(t, s.Session, r.Dialog))
	if keys == nil {
		return
	}
	r.Prompt = cmp.Or(r.Prompt, keys.Key)
	if r.Dialog == left {
		r.Line = screen.Visible(keys.Line())
	}
}

// promptIn is a pane that can show a prompt, with the conversation and the waiting commands of the agent there.
func (w *Window) promptIn(t store.Task, s *agterm.Session, slot string) screen.Look {
	a, conversation := w.connected(s, slot)
	res := w.lookAt(t, s, slot, conversation)
	res.Commands = w.commandsOf(a, conversation)
	return res
}

// commandsOf are those that wait for a permission in a conversation, none without an agent.
func (w *Window) commandsOf(a agents.Agent, conversation string) []screen.Command {
	if a == nil {
		return nil
	}
	waiting := a.Permissions(conversation)
	res := make([]screen.Command, len(waiting))
	for i, p := range waiting {
		res[i] = screen.Command(p)
	}
	return res
}

// wordsNow is what a task's session said since it last reported, nil for nothing.
func wordsNow(t store.Task, turn agents.Turn) *Said {
	if turn.Cut == agents.APIError || turn.SaidAt <= math.Max(t.Created, t.Reported) {
		// a turn that failed shows its error alone
		return nil
	}
	var own []string
	for line := range strings.Lines(turn.Said) {
		// the mail of its other agent, which it quotes
		if at := strings.TrimSpace(line); !strings.HasPrefix(at, "*←") && !strings.HasPrefix(at, "*→") {
			own = append(own, strings.TrimRight(line, "\r\n"))
		}
	}
	text := clip(strings.Join(own, "\n"), resultMax)
	if text == "" {
		return nil
	}
	return &Said{Text: text, At: turn.SaidAt}
}

// closedText is how a question dialog that was closed stands in the conversation.
func closedText(questions []agents.Question) string {
	res := make([]string, len(questions))
	for i, q := range questions {
		lines := []string{"**Question closed without an answer:** " + q.Text, ""}
		for _, o := range q.Options {
			lines = append(lines, "- "+o.Label)
		}
		res[i] = strings.Join(lines, "\n")
	}
	return strings.Join(res, "\n\n")
}

// createdOf is when a line was written, or other when it is not there.
func createdOf(lines []store.Entry, id int64, other float64) float64 {
	if i := slices.IndexFunc(lines, func(e store.Entry) bool { return e.ID == id }); id > 0 && i >= 0 {
		return lines[i].Created
	}
	return other
}

// lastOf is when the last line of a kind was written, 0 for none.
func lastOf(lines []store.Entry, is func(e store.Entry) bool) float64 {
	res := 0.0
	for _, e := range lines {
		if is(e) {
			res = math.Max(res, e.Created)
		}
	}
	return res
}

// clip shortens a text for the page.
func clip(s string, size int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= size {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:size-1])) + "…"
}

// newestOf is when the last command was reported.
func newestOf(commands []screen.Command) float64 {
	res := 0.0
	for _, c := range commands {
		res = math.Max(res, c.At)
	}
	return res
}

func lastRunes(s string, size int) string {
	if utf8.RuneCountInString(s) <= size {
		return s
	}
	all := []rune(s)
	return string(all[len(all)-size:])
}

// isRefused tells whether an error says to a user why something cannot be.
func isRefused(err error) bool {
	var refused store.RefusedError
	return errors.As(err, &refused)
}
