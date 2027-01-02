package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Caller is a conversation that reports, and where it runs.
type Caller struct {
	Window       string
	Session      string
	Pane         string
	Conversation string
}

func (t Task) caller() Caller {
	return Caller{Window: t.Window, Session: t.Session, Pane: t.Pane, Conversation: t.Conversation}
}

// Report is what a session says about its task.
type Report struct {
	Kind    string // KindStage, KindNeed or KindResult
	Text    string
	Context string // the stage, a need's likely answers as a JSON list, KindAnswer or StageMoved for a result
	Minutes int    // the work left that a stage came with, 0 for none
	Reason  string // ReasonGood or ReasonBad for a result, ReasonAnswer for a stage
}

// said is a report with who made it.
type said struct {
	Report
	author string
	ended  float64 // when the turn ended that it was made for, 0 for a report of now
}

// Report records where the calling conversation's task stands and returns the task after it. A finished task that was
// filed is back on the board with it, since the user would not see a question there.
func (s *Store) Report(ctx context.Context, by Caller, r Report) (Task, error) {
	var res Task
	err := s.tx(ctx, "record a report", func(c *conn) error {
		t, err := c.reported(by)
		if err != nil {
			return err
		}
		if t.Archived != 0 && t.Stage == StageMoved {
			return errNoTask
		}
		if err := c.report(&t, said{Report: r, author: AuthorSession}); err != nil {
			return err
		}
		t.Archived = 0
		c.saveTask(t)
		res = t
		return nil
	})
	return res, err
}

// Told is every line of the calling conversation's task, oldest first.
func (s *Store) Told(ctx context.Context, by Caller) ([]Entry, error) {
	res := []Entry{}
	err := s.view(ctx, "read the lines of a task", func(c *conn) error {
		t, err := c.reported(by)
		if err != nil {
			return err
		}
		res = c.lines(t.ID)
		return nil
	})
	return res, err
}

// Reports is the task the calling conversation reports on: its unfinished one, else the one it finished last.
func (s *Store) Reports(ctx context.Context, by Caller) (Task, error) {
	var res Task
	err := s.view(ctx, "read the task of a session", func(c *conn) (err error) {
		res, err = c.reported(by)
		return err
	})
	return res.clone(), err
}

// AtWork is the unfinished tasks the calling conversation can report on, ErrLetGo once the user stopped or removed one.
func (s *Store) AtWork(ctx context.Context, by Caller) ([]Task, error) {
	res := []Task{}
	err := s.view(ctx, "read the tasks of a session", func(c *conn) (err error) {
		res, err = c.atWork(by)
		return err
	})
	return res, err
}

// Waiting is the calling conversation's unfinished task while a question of it waits, else ErrNotFound.
func (s *Store) Waiting(ctx context.Context, by Caller) (Task, error) {
	var res Task
	err := s.view(ctx, "read the question of a session", func(c *conn) error {
		found := c.current(by, false)
		i := slices.IndexFunc(found, func(t Task) bool { return t.Need != 0 })
		if i < 0 {
			return ErrNotFound
		}
		res = found[i]
		return nil
	})
	return res, err
}

// StillWaits names the question a task has open, with its words, since the supervisor can have put it.
func (t Task) StillWaits() string {
	return fmt.Sprintf("Question %d still waits for the user:\n%s", t.Need, quoted(t.Line))
}

// Plan records the steps of the calling conversation's task with the minutes of work left, 0 for none given, and returns
// the task. Each step done since the last plan is a line, as long as both plans have the same steps up to there.
func (s *Store) Plan(ctx context.Context, by Caller, steps Steps, minutes int) (Task, error) {
	if steps.Done < 0 || steps.Done > len(steps.Items) {
		return Task{}, RefusedError("More steps are done than there are")
	}
	var res Task
	err := s.tx(ctx, "record a plan", func(c *conn) error {
		t, err := c.onlyWork(by)
		if err != nil {
			return err
		}
		now, last := c.now(), t.Plan()
		if len(last.Items) >= steps.Done && slices.Equal(last.Items[:steps.Done], steps.Items[:steps.Done]) {
			for i := last.Done; i < steps.Done; i++ {
				c.addEntry(Entry{
					Window:  t.Window,
					View:    ViewTasks,
					Author:  AuthorSession,
					Kind:    KindStep,
					Text:    steps.Items[i],
					Task:    t.ID,
					Context: fmt.Sprintf("%d of %d", i+1, len(steps.Items)),
					Created: now,
				})
			}
		}
		left := minutes
		if steps.Done == len(steps.Items) {
			// nothing is left to estimate, and a number then would count among those the next bars are corrected by
			left = 0
		}
		t.Steps, t.Pace, t.Reported = jsonOf(steps), t.paced("", left, c.scale(), now), now
		if asked, ok := c.entry(t.Window, t.Asked); ok && t.Need == 0 && t.Line == asked.Text {
			// a question answered in the session is no longer where the task stands
			t.Line = ""
		}
		c.saveTask(t)
		res = t
		return nil
	})
	return res, err
}

// AnsweredHere takes a question off the calling conversation's task, which the user answered in a dialog or on a review
// page there.
func (s *Store) AnsweredHere(ctx context.Context, by Caller, question int64) error {
	return s.tx(ctx, "take a question off", func(c *conn) error {
		t, err := c.onlyWork(by)
		if err != nil {
			return err
		}
		if question == 0 || t.Need != question {
			waits := ""
			if t.Need != 0 {
				waits = ". " + t.StillWaits()
			}
			return refusef("Question %d does not wait, so nothing changed%s", question, waits)
		}
		t.Need, t.Line = 0, ""
		c.wake(&t)
		c.saveTask(t)
		return nil
	})
}

// Answered takes a question off a task that the user answered by typing in its session. A newer one stays.
func (s *Store) Answered(ctx context.Context, task, question int64) error {
	return s.tx(ctx, "take a question off", func(c *conn) error {
		c.exec("UPDATE tasks SET need = 0 WHERE id = ? AND need = ?", task, question)
		return nil
	})
}

// Turn is one that ended without a report.
type Turn struct {
	Task   int64
	Reply  string // its last words
	Ended  float64
	Reason string // ReasonRuns while something its session started still runs
}

// EndTurn records a turn that ended without a report, in place of an older one still open. That one still waits for a
// word of the user, so its text comes first in the new one.
func (s *Store) EndTurn(ctx context.Context, e Turn) error {
	return s.tx(ctx, "record the end of a turn", func(c *conn) error {
		t, ok := c.task(e.Task)
		if !ok {
			return ErrNotFound
		}
		text := e.Reply
		if old, open := c.openTurn(t.ID); open {
			text = old.Text
			if !strings.HasSuffix(old.Text, e.Reply) {
				text = strings.TrimSpace(old.Text + "\n\n" + e.Reply)
			}
		}
		c.closeTurns(t.ID)
		// a report made for it later counts from that end, or the session would look at work since
		c.addEntry(Entry{
			Window:  t.Window,
			View:    ViewTasks,
			Author:  AuthorServer,
			Kind:    KindTurn,
			Text:    text,
			Task:    t.ID,
			State:   StateOpen,
			Context: strconv.FormatFloat(e.Ended, 'f', -1, 64),
			Reason:  e.Reason,
		})
		return nil
	})
}

// DropTurn settles the ended turn of a task that needs no word from anybody any more.
func (s *Store) DropTurn(ctx context.Context, task int64) error {
	return s.tx(ctx, "drop the end of a turn", func(c *conn) error {
		c.closeTurns(task)
		return nil
	})
}

// SettleTurn is the supervisor saying where a task stands whose turn ended without a report. A stage without a context
// keeps that of the task, or brings back the one before a wait.
func (s *Store) SettleTurn(ctx context.Context, window string, turn int64, r Report) error {
	return s.tx(ctx, "settle a turn", func(c *conn) error {
		e, ok := c.entry(window, turn)
		if !ok || e.Kind != KindTurn || e.State != StateOpen {
			return refusef("Turn %d is settled: the task reported since, or got new work", turn)
		}
		if r.Kind == KindResult && r.Context != StageMoved && e.Reason == ReasonRuns {
			return RefusedError("Not finished: something it started still runs in its session. Settle it as stage, finalizing or waiting")
		}
		t, ok := c.task(e.Task)
		if !ok {
			return ErrNotFound
		}
		ended := e.Ended()
		read := []string{}
		c.all(&read, "SELECT kind FROM messages WHERE task = ? AND delivered > ?", t.ID, ended)
		forwarded, sent := slices.Contains(read, MailForward), slices.Contains(read, MailProgram)
		// a note alone changes nothing: only a report made since then is newer
		if r.Kind != KindNeed && (forwarded || sent || slices.ContainsFunc(read, func(kind string) bool { return slices.Contains(Notes, kind) }) && t.Reported > ended) {
			when := textEarlier
			switch {
			case forwarded:
				when = textBefore
			case sent:
				when = textBeforeProgram
			}
			// it went on since, so this says where it stood then: the stage it has is of the newer work
			c.addEntry(Entry{
				Window:  window,
				View:    ViewTasks,
				Author:  AuthorSupervisor,
				Kind:    KindStage,
				Text:    when + " " + r.Text,
				Task:    t.ID,
				Reason:  e.Reason,
				Created: ended,
			})
			c.closeTurns(t.ID)
			return nil
		}
		if r.Kind == KindStage && r.Context == "" {
			r.Context = t.Stage
			if t.Stage == StageWaiting {
				r.Context = Worked(c.lines(t.ID))
			}
		}
		r.Reason, r.Minutes = e.Reason, 0
		return c.saveReport(t, said{Report: r, author: AuthorSupervisor, ended: ended})
	})
}

// Surface makes the end of a turn the supervisor was not told of a question to the user, and takes back mail about it.
func (s *Store) Surface(ctx context.Context, turn Entry, text string) error {
	return s.tx(ctx, "make a turn a question", func(c *conn) error {
		unsettled := []string{StateOpen, StateFailed}
		if c.exec("UPDATE log SET state = ? WHERE id = ? AND state IN (?)", StateSettled, turn.ID, unsettled) == 0 {
			return nil
		}
		c.exec("DELETE FROM messages WHERE log = ? AND delivered IS NULL", turn.ID)
		t, ok := c.task(turn.Task)
		if !ok || t.Result != 0 {
			return nil
		}
		if asked, ok := c.entry(t.Window, t.Need); ok {
			text = asked.WithChoices() + "\n\n" + text
		}
		t.Quiet = false
		return c.saveReport(t, said{Kind: KindNeed, Text: text, author: AuthorServer, ended: turn.Ended()})
	})
}

// CloseCard makes a question with likely answers one the user answers in his own words. It goes on waiting.
func (s *Store) CloseCard(ctx context.Context, task, question int64) error {
	return s.tx(ctx, "close the card of a question", func(c *conn) error {
		t, ok := c.task(task)
		asked, there := c.entry(t.Window, question)
		if !ok || !there || t.Need != question || asked.Task != task || asked.Kind != KindNeed {
			return RefusedError("That question does not wait any more")
		}
		c.exec("UPDATE log SET text = ?, context = '[]' WHERE id = ?", asked.WithChoices(), question)
		return nil
	})
}

// AskAgain makes a dialog of the session that the user closed on the page a question of the task, unless the task has
// one, is finished or reported since it was read.
func (s *Store) AskAgain(ctx context.Context, seen Task, text string, ended float64) error {
	return s.tx(ctx, "ask again", func(c *conn) error {
		t, ok := c.task(seen.ID)
		if !ok || t.Need != 0 || t.Result != 0 || t.Reported != seen.Reported {
			return nil
		}
		return c.saveReport(t, said{Kind: KindNeed, Text: text, Context: "[]", author: AuthorServer, ended: ended})
	})
}

func (c *conn) saveReport(t Task, r said) error {
	if err := c.report(&t, r); err != nil {
		return err
	}
	c.saveTask(t)
	return nil
}

// report writes a report and changes the task by it. The caller saves the task.
func (c *conn) report(t *Task, r said) error {
	moved, question := r.Context == StageMoved, t.Need
	if r.Kind == KindResult && !moved {
		if err := t.unfinished(r.author); err != nil {
			return err
		}
	}
	at := r.ended
	if at == 0 {
		at = c.now()
	}
	// said when that turn ended, so a remark delivered since then is newer than it
	line := c.addEntry(Entry{
		Window:  t.Window,
		View:    ViewTasks,
		Author:  r.author,
		Kind:    r.Kind,
		Text:    r.Text,
		Task:    t.ID,
		Context: r.Context,
		Reason:  r.Reason,
		Created: at,
	})
	stays := r.Kind == KindStage && c.wentOn(t.ID, question)
	switch r.Kind {
	case KindStage:
		t.Pace = t.paced(r.Context, r.Minutes, c.scale(), c.now())
		c.stage(t, r)
	case KindNeed:
		if t.Stage == StageMoved {
			t.Stage = ""
		}
		if t.Stage == StageWaiting {
			t.Stage = Worked(c.lines(t.ID))
		}
		t.Line, t.Need, t.Asked, t.Result = r.Text, line, line, 0
	default:
		if t.Stage == StageMoved {
			t.Stage = ""
		}
		if moved {
			t.Stage = StageMoved
			// an answer still on its way was for the work this session no longer has
			c.failTexts(t.ID, ReasonTakenOver)
		} else {
			c.keepWork(*t, line, at)
		}
		// what comes after it is new work
		t.Line, t.Need, t.Result, t.Pace = r.Text, 0, line, ""
	}
	if r.Kind != KindStage && t.IdleSince == 0 {
		t.IdleSince = c.now()
	}
	t.Reported = at
	if r.ended != 0 || !stays {
		c.closeTurns(t.ID)
	}
	return nil
}

// stage changes a task by a report of where its work is. A question that waits keeps its place.
func (c *conn) stage(t *Task, r said) {
	t.Result = 0
	if t.Need == 0 {
		t.Stage, t.Line = r.Context, r.Text
		c.wake(t)
		return
	}
	// with a wait the line would be the question's, and once that is answered the row would say that it waits for that
	if r.Context != StageWaiting {
		t.Stage = r.Context
	}
}

// wentOn is whether the session read a remark or a note after the question of the task, or after a turn that ended
// without a report. What it only said in that turn still waits. The remark can precede a turn that asks a second one, so
// the time of the reported question counts too.
func (c *conn) wentOn(task, question int64) bool {
	return c.has(`SELECT 1 FROM log JOIN messages ON messages.task = log.task AND messages.kind IN (?)
			AND delivered > CASE log.kind WHEN ? THEN CAST(log.context AS REAL) ELSE log.created END
		WHERE log.task = ? AND (log.id = ? OR log.kind = ? AND log.state IN (?))`,
		append([]string{MailForward, MailProgram}, Notes...), KindTurn, task, question, KindTurn, []string{StateOpen, StateFailed})
}

// unfinished refuses a result while a question waits, and that of the session while its plan has open steps. A finished
// task takes no plan any more, so one with a result has no way to put its steps right.
func (t Task) unfinished(author string) error {
	if t.Need != 0 {
		what := fmt.Sprintf("If the user answered all of it in this session, run the same program with `answered %d`, then finish again. "+
			"Otherwise end the turn: the task waits for that answer.", t.Need)
		if author == AuthorSupervisor {
			what = "Settle it as stage, and the question stays."
		}
		return refusef("Not finished. %s\n%s", t.StillWaits(), what)
	}
	plan := t.Plan()
	if author != AuthorSession || t.Result != 0 || plan.Done >= len(plan.Items) {
		return nil
	}
	steps := make([]string, 0, len(plan.Items))
	for i, item := range plan.Items {
		step := fmt.Sprintf("> %d. %s", i+1, item)
		if i >= plan.Done {
			step += " (open)"
		}
		steps = append(steps, step)
	}
	return refusef("Not finished. Your plan has %d of %d steps done:\n%s\n"+
		"If the open ones are done or no longer part of this task, run plan again with the steps as they are now, then finish. "+
		"If one has to wait for something outside this session, start a background command that watches for it and end the turn, "+
		"after stage waiting only when that is a long wait and not CI, a build, a merge or a deploy under way. "+
		"Otherwise do them first.", plan.Done, len(plan.Items), strings.Join(steps, "\n"))
}

// current is the unfinished tasks of one conversation, or its finished ones, also those filed, the last result first.
// One the user removed counts as unfinished, since its session can still be at work on it.
func (c *conn) current(by Caller, finished bool) []Task {
	res := []Task{}
	if by.Conversation == "" {
		return res
	}
	c.all(&res, `SELECT * FROM tasks WHERE window = ? AND session = ? AND pane = ? AND conversation = ?
		AND (archived = 0 OR stage = ? OR result > 0) AND (result > 0) = ? ORDER BY result DESC, id DESC`,
		by.Window, by.Session, by.Pane, by.Conversation, StageHalted, finished)
	return res
}

func (c *conn) atWork(by Caller) ([]Task, error) {
	res := c.current(by, false)
	if slices.ContainsFunc(res, func(t Task) bool { return t.Stage == StageHalted }) {
		return []Task{}, ErrLetGo
	}
	return res, nil
}

func (c *conn) onlyWork(by Caller) (Task, error) {
	found, err := c.atWork(by)
	if err != nil {
		return Task{}, err
	}
	if len(found) != 1 {
		return Task{}, errNoWork
	}
	return found[0], nil
}

// reported is the task a conversation can say something about: its unfinished one, else the last it finished.
func (c *conn) reported(by Caller) (Task, error) {
	found, err := c.atWork(by)
	switch {
	case err != nil:
		return Task{}, err
	case len(found) > 1:
		return Task{}, errManyTasks
	case len(found) == 1:
		return found[0], nil
	}
	if found = c.current(by, true); len(found) == 0 {
		return Task{}, errNoTask
	}
	return found[0], nil
}

// openTurn is the turn of a task that ended without a report and still waits for a word.
func (c *conn) openTurn(task int64) (Entry, bool) {
	var res Entry
	ok := c.one(&res, "SELECT * FROM log WHERE task = ? AND kind = ? AND state IN (?)", task, KindTurn, []string{StateOpen, StateFailed})
	return res, ok
}

// closeTurns settles a task's ended turns and takes back the mail about them that nobody has read.
func (c *conn) closeTurns(task int64) {
	c.exec("DELETE FROM messages WHERE delivered IS NULL AND log IN (SELECT id FROM log WHERE task = ? AND kind = ?)", task, KindTurn)
	c.exec("UPDATE log SET state = ? WHERE task = ? AND kind = ? AND state IN (?)", StateSettled, task, KindTurn, []string{StateOpen, StateFailed})
}

func quoted(text string) string {
	lines := textLines(text)
	for i := range lines {
		lines[i] = "> " + lines[i]
	}
	return strings.Join(lines, "\n")
}
