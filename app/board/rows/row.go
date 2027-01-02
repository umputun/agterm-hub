package rows

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// SourceSession is the source of a session that added itself, which is no flow of its own.
const SourceSession = "session"

// states of a row beside the stages its session reports
const (
	Assigning = "assigning"
	Working   = "working"
	Needs     = "needs"
	Completed = "completed"
	Unknown   = "unknown"
)

// why a task stands still that nobody stopped
const (
	WhyUnstarted    = "unstarted"
	WhyClosed       = "closed"
	WhyConversation = "conversation"
	WhyUnheard      = "unheard"
	WhyCut          = "cut"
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

	// Turn is for the hub alone. The page gets what it needs of it in the fields above
	Turn Turn `json:"-"`
}

// Turn is what the last turn in the session of a task tells beside what the page shows.
type Turn struct {
	Unanswered *Said   // a dialog the user closed there
	Began      float64 // 0 for one that a note started
	Typed      float64 // when the user wrote there last
	Over       bool    // it ended and nothing says so on the page
	Still      bool    // nothing runs in the session
	Cut        bool    // it was cut off, also while a question of it waits
	UnderPage  bool    // a page lies over the pane that asks, and that is all that is known of it
	End        *Ending // that it did not say where its task stands, nil for one that did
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

// Ending is a turn that did not say where its task stands, for the supervisor to settle.
type Ending struct {
	At   float64
	Said string
	Runs bool // something its session started still runs
}

// stands is the state of a task as the record alone tells it.
func stands(t store.Task) string {
	switch {
	case t.Moved():
		return store.StageMoved
	case t.Result > 0:
		return Completed
	case t.Need > 0:
		return Needs
	case t.Stage != "":
		return t.Stage
	case t.Source != "":
		return Working
	}
	return Assigning
}

// RowOf is the row of a task without a look at its session.
func (m *Maker) RowOf(ctx context.Context, t store.Task, lines []store.Entry, older bool) *Row {
	res := &Row{
		ID:           t.ID,
		Session:      t.Session,
		Title:        t.Title,
		Project:      t.Project,
		Name:         m.NameOf(t.Project),
		Place:        m.PlaceOf(t.Project),
		Conversation: t.BoundTo(lines),
		Origin:       m.p.Forges.Address(ctx, t.Project),
		State:        stands(t),
		Stage:        t.Stage,
		Flew:         t.Flew > 0,
		Added:        t.Source != "",
		Quiet:        t.Quiet,
		Line:         t.Line,
		Report:       t.Line,
		Steps:        store.Object(t.Steps),
		Pace:         store.Object(t.Pace),
		Need:         t.Need,
		Question:     t.Need,
		Asked:        t.Asked,
		Result:       t.Result,
		There:        t.Session != "",
		Moved:        t.Moved(),
		Reported:     t.Reported,
		Created:      t.Created,
		Idle:         t.Idle,
		IdleSince:    t.IdleSince,
		Pilot:        t.Pilot,
		Told:         m.known.Load().told[t.Result],
		Unsent:       []Unsent{},
	}
	typed := store.Typed(lines)
	res.Heading = m.headingOf(t, lines, typed, older)
	res.Link = m.LinkOf(ctx, t, typed)
	res.From, _ = t.MadeFrom()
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
	res := Unsent{
		ID:      e.ID,
		Text:    e.Text,
		Reason:  e.Reason,
		To:      e.ReplyTo,
		Offered: e.Reason == store.ReasonOffered,
		Picked:  e.Context == store.ContextPick,
	}
	if res.Offered {
		res.Conversation, _ = e.Offered()
		if t.Fits(res.Conversation, lines) {
			res.Conversation = t.BoundTo(lines)
		}
	}
	return res
}

// PlaceOf names a project with its workspace, since several can have one of that name.
func (m *Maker) PlaceOf(project string) string {
	name := m.NameOf(project)
	if space := m.known.Load().homes[project].Workspace; space != "" {
		return space + " > " + name
	}
	return name
}

// NameOf is what the user calls a project in agterm's sidebar, else its folder.
func (m *Maker) NameOf(project string) string {
	return cmp.Or(m.known.Load().homes[project].Name, filepath.Base(project))
}

// Row is the task as the page shows it. With sending a text is about to go, and an ended turn counts also while other
// work runs in the session.
func (m *Maker) Row(ctx context.Context, t store.Task, l *live.Look, lines []store.Entry, sending bool) (*Row, error) {
	r := m.RowOf(ctx, t, lines, false)
	switch {
	case t.Stage == store.StageHalted:
		r.State, r.Again, r.There = store.StageStopped, true, false
		return r, nil
	case t.Stage == store.StagePaused:
		r.State, r.Stage, r.Again = store.StagePaused, store.Worked(lines), true
		r.Line = pausedLine(t, lines)
		return r, nil
	case t.Session == "" && t.Stage == store.StageStopped:
		r.State, r.Again, r.Why = store.StageStopped, true, WhyUnstarted
		return r, nil
	case t.Session == "":
		r.State, r.Line = Assigning, "Opening a session in "+r.Place
		return r, nil
	}
	r.There = l.Sessions[t.Session] != nil
	midway := m.p.Live.Hold(ctx, t.Session, l)
	if t.Conversation == "" {
		return m.startingRow(ctx, t, l, r, sending)
	}
	s, ok := m.p.Live.Find(t, l)
	if !ok {
		m.endedRow(t, l, lines, r)
		return r, nil
	}
	if handed := store.Handed(lines); handed.State == store.StateFailed {
		r.State, r.Again, r.Why, r.Line = store.StageStopped, true, WhyUnstarted, handed.Reason
		return r, nil
	}
	s.Midway = midway
	return m.liveRow(ctx, t, s, l, lines, r, sending)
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
func (m *Maker) startingRow(ctx context.Context, t store.Task, l *live.Look, r *Row, sending bool) (*Row, error) {
	state, err := m.p.AdvanceStart(ctx, t, l)
	if err != nil {
		return nil, err
	}
	switch state {
	case StartWaits:
		r.State, r.Line = Assigning, "Its session is starting"
		return r, nil
	case StartFailed:
		now, err := m.p.Store.Listed(ctx, m.p.Window, t.ID)
		if err != nil {
			return nil, err
		}
		if now.Stage == store.StagePaused {
			lines, err := m.p.Store.Lines(ctx, m.p.Window, t.ID)
			if err != nil {
				return nil, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
			}
			return m.Row(ctx, now, l, lines, sending)
		}
		r.State, r.Again, r.Why, r.Line = store.StageStopped, true, WhyUnstarted, store.ReasonUnstarted
		return r, nil
	case StartAsks:
		r.Line = "The agent asks whether to trust the folder " + t.Project
	case StartStuck:
		r.Line, r.Again = "Its agent has not started, look at its session", t.Source == ""
	}
	// a question from before a pause waits until its session is there
	r.State, r.Dialog, r.Need = Needs, agterm.Left, 0
	if keys := m.p.Dialogs.Keys(ctx, m.p.Live.LookAt(t, l.Sessions[t.Session], agterm.Left, "")); keys != nil {
		r.Prompt = keys.Key
	}
	return r, nil
}

// endedRow is for a task whose session is gone or on another conversation.
func (m *Maker) endedRow(t store.Task, l *live.Look, lines []store.Entry, r *Row) {
	r.Closed = m.p.Live.Closed(t, l)
	if t.Result > 0 {
		return
	}
	r.State, r.Again = store.StageStopped, true
	// before the look at its session: what the user asked for was read by nobody, so it must not leave the list by itself
	handed := store.Handed(lines)
	switch {
	case t.Conversation == store.NeverStarted:
		r.Why, r.Line = WhyUnstarted, store.ReasonUnstarted
	case handed.State == store.StateFailed:
		r.Why, r.Line = WhyUnstarted, handed.Reason
	case !r.There:
		r.Why, r.Line = WhyClosed, "Its session was closed"
	case m.p.Live.Unheard(t, l):
		r.Again, r.Why, r.Line = false, WhyUnheard, live.ErrUnheard.Error()
	default:
		r.Why, r.Line = WhyConversation, "Its session runs another conversation now"
	}
}

// liveRow is for a task whose session is there with its conversation.
func (m *Maker) liveRow(ctx context.Context, t store.Task, s live.Found, l *live.Look, lines []store.Entry, r *Row, sending bool) (*Row, error) {
	first := m.FirstReview(ctx, s.Session)
	turn, err := m.turnFor(ctx, t, s, lines)
	if err != nil {
		return nil, err
	}
	// a key can leave the prompt of the other pane open with no status of its own, and this row is all that shows it
	m.lookForPrompt(ctx, t, s, turn)
	r.Blink = s.StatusBlink
	r.Held, r.Turn.Cut = t.Result > 0 && turn.Ask != nil, turn.State == agents.Stopped
	turn = m.p.Live.Drawn(ctx, t, s, turn)
	waitsSince := waitedSince(r, lines)
	// when the turn began, or its log as far as it was read
	began := cmp.Or(turn.Started, turn.Since)
	if !turn.Noticed {
		r.Turn.Began = turn.Started
		if waitsSince > 0 && turn.State == agents.Running && began > waitsSince {
			// what it waited for can have come, and with a second wait left it says so again once the turn ends
			r.State, r.Line = cmp.Or(r.Stage, Working), ""
		}
	}
	SeenGone(m.reviewClosed, s.ID, slices.ContainsFunc(s.Reviews, func(o agterm.OpenReview) bool { return o.Pane != agterm.Right }), m.p.Live.Now())
	m.p.Live.SeePanel(s, l)
	if err := m.keepSeen(ctx, t, turn); err != nil {
		return nil, err
	}
	r.Turn.Typed = turn.LastTyped().At
	if t.Need > 0 && r.Turn.Typed > math.Min(t.Reported, createdOf(lines, t.Need, t.Reported)) {
		// a progress line since the question is no reason to miss an answer that was typed before it
		return m.answeredThere(ctx, t, l, lines)
	}
	now := WordsNow(t, turn)
	if turn.State == agents.Stopped && len(turn.Unanswered) > 0 && !m.p.Answered(t.ID) {
		// one the user closes on the page becomes a question in the same moment
		r.Turn.Unanswered = &Said{Text: ClosedText(turn.Unanswered), At: turn.Ended}
	}
	if m.waits(ctx, r, t, s, turn, first) || t.Result > 0 {
		if r.Dialog == "" && !r.Panel || turn.Ask != nil {
			return r, nil
		}
		m.askedRow(ctx, t, s, r)
		if t.Result == 0 && t.Need == 0 {
			// the words before a permission say why it is asked. Those before a question stand in its form, and under one the
			// user has not answered they would read as what came of it
			r.Now = now
		}
		return r, nil
	}
	return r, m.settleRow(ctx, t, s, turn, l, lines, r, rowEnd{
		now:        now,
		began:      began,
		waitsSince: waitsSince,
		sending:    sending,
	})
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
func (m *Maker) lookForPrompt(ctx context.Context, t store.Task, s live.Found, turn agents.Turn) {
	if s.Midway != agterm.Right && m.p.Dialogs.Unsaid(ctx, m.p.Live.Dialog(t, s, turn)) {
		s.Status, s.StatusBlink, s.StatusPane = agterm.StatusBlocked, false, agterm.Left
	}
}

// answeredThere is the row of a task whose question the user answered in its session.
func (m *Maker) answeredThere(ctx context.Context, t store.Task, l *live.Look, lines []store.Entry) (*Row, error) {
	if err := m.p.Store.Answered(ctx, t.ID, t.Need); err != nil {
		return nil, fmt.Errorf("end the question of task %d: %w", t.ID, err)
	}
	now, err := m.p.Store.Listed(ctx, m.p.Window, t.ID)
	if err != nil {
		return nil, err
	}
	return m.Row(ctx, now, l, lines, false)
}

// rowEnd is what the last step of a row goes by.
type rowEnd struct {
	now               *Said
	began, waitsSince float64
	sending           bool
}

// settleRow says where the work of a task stands that shows the user nothing by itself.
func (m *Maker) settleRow(ctx context.Context, t store.Task, s live.Found, turn agents.Turn, l *live.Look, lines []store.Entry, r *Row, e rowEnd) error {
	asked := createdOf(lines, t.Need, 0)
	if t.Need > 0 && (!turn.Noticed || turn.Started <= asked) {
		// it went on with a remark or a note since it asked, and can end that turn with another question
		at, err := m.p.Store.LastDelivered(ctx, t.ID, store.MailForward, store.MailProgram)
		if err != nil {
			return fmt.Errorf("read what task %d got: %w", t.ID, err)
		}
		if at <= asked {
			return nil
		}
	}
	works := live.Runs(s.Session)
	r.Turn.Still = !works
	silent, err := m.unreported(ctx, t, turn, lines, works)
	if err != nil {
		return err
	}
	if turn.State == agents.Ended {
		// with nothing running that would wake it, a wait it reported needs the look of the supervisor like any other end
		if !silent || e.waitsSince > 0 && e.waitsSince >= e.began && works {
			status, _ := m.p.Live.Stands(s.Session, turn)
			r.Turn.Over = status != agterm.StatusActive
		} else {
			r.Turn.End = m.endOf(ctx, s, turn, l, e.sending)
		}
	}
	if t.Need > 0 {
		return nil
	}
	r.Now = e.now
	if turn.State == agents.Stopped {
		r.State, r.Why, r.Line = store.StageStopped, WhyCut, "Its turn was cut off: "+cmp.Or(turn.Failure, string(turn.Cut))
		if len(turn.Unanswered) > 0 {
			r.Line = "Its question was closed without an answer"
		}
	}
	if r.State == Assigning {
		at, err := m.p.Store.LastDelivered(ctx, t.ID)
		if err != nil {
			return fmt.Errorf("read what task %d got: %w", t.ID, err)
		}
		if at > 0 {
			r.State = Working
		}
	}
	return nil
}

// endOf is the end of a turn that said nothing about its task, nil while something can still come of it.
func (m *Maker) endOf(ctx context.Context, s live.Found, turn agents.Turn, l *live.Look, sending bool) *Ending {
	works, due := live.Runs(s.Session), m.answerDue(s.ID, turn)
	// what this turn said and nothing older: a turn of tools alone must not repeat a question the user answered
	res := &Ending{At: turn.Ended, Said: words.LastRunes(turn.Said, ResultMax)}
	switch {
	case sending || !works && !due:
		return res
	case works && !due && m.p.Live.Now() > turn.Ended+RunsSeconds && m.p.Live.Obstacle(ctx, m.p.Live.Supervisor(), l) == nil:
		res.Runs = true
		return res
	}
	return nil
}

// turnFor is the last turn of a task's session, read as far back as its row needs it.
func (m *Maker) turnFor(ctx context.Context, t store.Task, s live.Found, lines []store.Entry) (agents.Turn, error) {
	typed := t.Need > 0 || slices.ContainsFunc(lines, func(e store.Entry) bool {
		return e.Kind == store.KindTurn && (e.State == store.StateOpen || e.State == store.StateFailed)
	})
	turn, err := m.p.Live.Turn(s.Agent, s.Conversation, typed)
	if err != nil || typed || turn.State != agents.Ended || turn.Started > 0 {
		return turn, err
	}
	// a turn whose start is out of sight can be one that only a note started, or the one that reported a wait
	noted, err := m.p.Store.LastDelivered(ctx, t.ID, store.MailNotice, store.MailTell)
	if err != nil {
		return turn, fmt.Errorf("read what task %d got: %w", t.ID, err)
	}
	if noted > 0 || t.Stage == store.StageWaiting {
		return m.p.Live.Turn(s.Agent, s.Conversation, true)
	}
	return turn, nil
}

// keepSeen keeps what the log of a session says that outlives it: its last reply and the PRs it wrote to. The task can go
// on in a session with another log.
func (m *Maker) keepSeen(ctx context.Context, t store.Task, turn agents.Turn) error {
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
	if err := m.p.Store.ChangeTask(ctx, t.ID, ch); err != nil {
		return fmt.Errorf("keep what the session of task %d did: %w", t.ID, err)
	}
	return nil
}

// waits puts into the row what the session itself shows the user and waits for: its first review, a panel or a dialog.
func (m *Maker) waits(ctx context.Context, r *Row, t store.Task, s live.Found, turn agents.Turn, first *review.Open) bool {
	status, _ := m.p.Live.Stands(s.Session, turn)
	other := status != agterm.StatusBlocked && s.Status == agterm.StatusBlocked && s.StatusPane == agterm.Right
	asks := other || turn.State != agents.Stopped && (status == agterm.StatusBlocked || s.Status == agterm.StatusBlocked) &&
		!m.p.Dialogs.LeftOver(ctx, m.p.Live.Dialog(t, s, turn))
	// before a blocked status, which can be left over from the command that opened the panel
	panel := m.p.Live.PanelWaits(s, turn, asks)
	// with the reply of the user on its way, a review put aside is what the session waits for again
	if first != nil && (!first.Aside() || !asks && !panel && (r.Need == 0 || r.Answered)) {
		m.reviewRow(r, *first)
		r.Blink = !r.Aside
		return true
	}
	if panel {
		r.State, r.Need, r.Panel, r.Line = Needs, 0, true, "A panel open in its session waits for you"
		return true
	}
	if !asks {
		for _, slot := range []string{agterm.Left, agterm.Right} {
			at := m.promptIn(t, s.Session, slot)
			m.p.Dialogs.LookClear(ctx, []screen.Pane{at.Pane}, newestOf(at.Commands))
		}
		return false
	}
	r.State, r.Need, r.Dialog, r.Line, r.Prompt = Needs, 0, agterm.Left, screen.PermissionLine, ""
	switch {
	case other:
		r.Dialog, r.Line = agterm.Right, "Its other agent waits for you"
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
func underPage(r *Row, s live.Found, turn agents.Turn) {
	if _, open := s.PageOver(r.Dialog); open && turn.Ask == nil {
		r.Turn.UnderPage, r.Prompt, r.Line = true, "", "It waits for you in its session"
	}
}

// askedRow has the row say what a prompt asks that the log does not tell for sure.
func (m *Maker) askedRow(ctx context.Context, t store.Task, s live.Found, r *Row) {
	if r.Dialog == "" {
		return
	}
	keys := m.p.Dialogs.Keys(ctx, m.promptIn(t, s.Session, r.Dialog))
	if keys == nil {
		return
	}
	r.Prompt = cmp.Or(r.Prompt, keys.Key)
	if r.Dialog == agterm.Left {
		r.Line = screen.Visible(keys.Line())
	}
}

// promptIn is a pane that can show a prompt, with the conversation and the waiting commands of the agent there.
func (m *Maker) promptIn(t store.Task, s *agterm.Session, slot string) screen.Look {
	a, conversation := m.p.Live.Connected(s, slot)
	res := m.p.Live.LookAt(t, s, slot, conversation)
	res.Commands = m.CommandsOf(a, conversation)
	return res
}

// CommandsOf are those that wait for a permission in a conversation, none without an agent.
func (m *Maker) CommandsOf(a agents.Agent, conversation string) []screen.Command {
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

// WordsNow is what a task's session said since it last reported, nil for nothing.
func WordsNow(t store.Task, turn agents.Turn) *Said {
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
	text := words.Clip(strings.Join(own, "\n"), ResultMax)
	if text == "" {
		return nil
	}
	return &Said{Text: text, At: turn.SaidAt}
}

// ClosedText is how a question dialog that was closed stands in the conversation.
func ClosedText(questions []agents.Question) string {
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

// newestOf is when the last command was reported.
func newestOf(commands []screen.Command) float64 {
	res := 0.0
	for _, c := range commands {
		res = math.Max(res, c.At)
	}
	return res
}

// Rests tells whether the time of a task does not count, as it waits for the user, is paused or is over.
func (r *Row) Rests() bool {
	// a review page or a dialog beside a question the user answered still waits
	if r.State == store.StageStopped || r.State == store.StagePaused || r.State == Needs && (r.Need == 0 || !r.Answered) {
		return true
	}
	// a wait that nothing in the session watches is mostly for the user, who keeps it open. The user's next text starts the
	// time again before the session has read it
	return (r.Result > 0 || r.State == store.StageWaiting && r.Turn.Still) && !r.Sending
}

// Works tells whether a row counts as work of its session. An opening one does.
func (r *Row) Works() bool {
	switch r.State {
	case Completed, store.StageMoved, store.StageWaiting, store.StagePaused, store.StageStopped, Unknown:
		return false
	}
	return !r.Aside
}

// Asks tells whether a program may answer this question of the task right now.
func (r *Row) Asks(e store.Entry) bool {
	return r.State == Needs && r.Need == e.ID && !r.Answered && !r.Turn.Cut && e.Author == store.AuthorSession
}

// Public is the state of a task in words of their own, since those of the page change with it.
func (r *Row) Public() string {
	switch {
	case r.State == Needs && r.Aside:
		return "waiting"
	case r.State == Needs && r.Need > 0 && r.Answered:
		return "working"
	case r.State == Needs, r.State == Unknown, r.State == store.StagePaused:
		return r.State
	case r.Moved:
		return "moved"
	case r.Result > 0:
		return "done"
	case r.State == store.StageStopped, r.State == store.StageHalted:
		return "stopped"
	case r.State == Assigning, r.State == store.StageOpening:
		return "starting"
	case r.State == store.StageWaiting:
		return "waiting"
	}
	return "working"
}

// TaskNow is a task and the sessions as they are now.
func (m *Maker) TaskNow(ctx context.Context, id int64) (store.Task, *live.Look, error) {
	t, err := m.p.Store.Listed(ctx, m.p.Window, id)
	if err != nil {
		return t, nil, err
	}
	l, err := m.p.Live.Read(ctx)
	if err != nil {
		return t, nil, err
	}
	if m.p.Live.Own(l) == nil {
		return t, nil, live.ErrNoHub
	}
	return t, l, nil
}

// RowNow is the row of a task with its lines as they are.
func (m *Maker) RowNow(ctx context.Context, t store.Task, l *live.Look, sending bool) (*Row, error) {
	lines, err := m.p.Store.Lines(ctx, m.p.Window, t.ID)
	if err != nil {
		return nil, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	return m.Row(ctx, t, l, lines, sending)
}
