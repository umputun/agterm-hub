package store

import (
	"context"
	"slices"
	"strings"
)

// CanEnd refuses to stop, pause or remove a task that is not at work in the session it was seen in any more, and to
// remove one while a text of the user belongs to it. It changes nothing: it comes before the session is closed.
func (s *Store) CanEnd(ctx context.Context, seen Task, remove bool) error {
	return s.view(ctx, "look whether a task can be ended", func(c *conn) error {
		t, err := c.still(seen)
		if err != nil || !remove {
			return err
		}
		return c.noTexts(t)
	})
}

// Halt ends the page's part in an unfinished task: it stays as stopped by the user, or with remove leaves the board. Its
// session was closed before that, or is let go.
//
// From CanEnd until this returns the caller has to keep every reply, report, answer and forward from that task, or this
// can refuse once the session is closed already. Then it changes nothing, and the task stands as one whose session is
// gone. It waits for a text that a hook of the session is showing.
func (s *Store) Halt(ctx context.Context, seen Task, remove bool) error {
	return s.tx(ctx, "stop a task", func(c *conn) error {
		t, err := c.still(seen)
		if err != nil {
			return err
		}
		if remove {
			if err := c.noTexts(t); err != nil {
				return err
			}
		}
		c.leave(t.ID, ReasonHalted)
		now := c.now()
		t.Stage, t.Line, t.Need, t.Reported = StageHalted, TextHalted, 0, now
		if remove {
			t.Archived = now
		}
		c.saveTask(t)
		return nil
	})
}

// Pause takes a task at work from its session, to go on in the same conversation later. how is read from the session
// before that is closed. What the caller has to hold is as for Halt.
func (s *Store) Pause(ctx context.Context, seen Task, how Reopen) error {
	return s.tx(ctx, "pause a task", func(c *conn) error {
		t, err := c.still(seen)
		if err != nil {
			return err
		}
		c.pause(t, how, ReasonPaused, Entry{Text: textPaused})
		return nil
	})
}

// Resume has a paused task go on in a session still to be opened, which reads text first.
func (s *Store) Resume(ctx context.Context, task int64, text string) error {
	return s.tx(ctx, "go on with a paused task", func(c *conn) error {
		t, ok := c.task(task)
		if !ok || t.Archived != 0 || t.Stage != StagePaused {
			return RefusedError("The task is not paused any more")
		}
		c.goOn(&t, text)
		c.saveTask(t)
		return nil
	})
}

// Unopened stops a task no session could be opened for, and line says why. The text it was to begin with stays for a
// start again. One that was to go on after a pause is paused again.
func (s *Store) Unopened(ctx context.Context, task int64, line string) error {
	return s.tx(ctx, "stop a task that has no session", func(c *conn) error {
		t, ok := c.task(task)
		if !ok {
			return ErrNotFound
		}
		lines := c.lines(task)
		if how, again := ReopenOf(lines); again {
			c.pause(t, how, line, Entry{Text: textUnpaused, Reason: line})
			return nil
		}
		c.settleStart(lines)
		t.Session, t.Stage, t.Line = "", StageStopped, line
		c.saveTask(t)
		return nil
	})
}

// Again is a task that is to start in a new session.
type Again struct {
	Task  int64
	Lost  int64  // the failed line of the text its session never got, 0 for none
	Brief string // the instructions for work that was continued in the session that did it, which got none
	// Words puts together what the new session reads with the text
	Words func(l Later, brief string) string
}

// Restart takes a task from its lost session and has the text its present work began with wait for a new one.
func (s *Store) Restart(ctx context.Context, a Again) error {
	return s.tx(ctx, "start a task again", func(c *conn) error {
		if err := c.stillLost(a.Lost); err != nil {
			return err
		}
		t, ok := c.task(a.Task)
		lines := c.lines(a.Task)
		if !ok || len(lines) == 0 || t.Source != "" {
			return RefusedError("There is nothing to start it with")
		}
		first := began(lines)
		about, brief := first.given()
		if brief == "" && first.ID != lines[0].ID {
			brief = a.Brief
		}
		// kept with the text, since a later one has to bring it when this delivery fails
		c.exec("UPDATE log SET state = ?, reason = '', context = ? WHERE id = ?", StateSettled, given(about, brief), first.ID)
		had := t.Session + " " + t.HadLast(lines)
		c.vacate(&t, first.ID)
		c.saveTask(t)
		line := c.addEntry(Entry{
			Window:  t.Window,
			View:    ViewTasks,
			Author:  AuthorServer,
			Kind:    KindText,
			Text:    TextRestarted,
			Task:    t.ID,
			Context: had,
		})
		m := Message{
			Kind:  MailUser,
			Text:  first.Text,
			Brief: a.Words(since(lines, first), joined(about, brief)),
			Log:   line,
			Need:  t.Asked,
		}
		if first.Author == AuthorProgram {
			// with a question it would be an answer, which goes only while that waits
			m.Kind, m.Need = MailProgram, 0
		}
		c.mailTask(t, m)
		return nil
	})
}

// DropTask takes an unfinished task off the board, unless a text in its box, or one that was sent or offered to it, still
// belongs to it. lost is as in Again.
func (s *Store) DropTask(ctx context.Context, window string, task, lost int64) error {
	return s.tx(ctx, "take a task off the board", func(c *conn) error {
		if err := c.stillLost(lost); err != nil {
			return err
		}
		t, ok := c.taskIn(window, task)
		if !ok {
			return nil
		}
		if err := c.noTexts(t); err != nil {
			return err
		}
		c.settleStart(c.lines(task))
		// those of the user were refused above, and what a program sent would wait for good
		c.waitForShown(t.ID)
		unread := []string{}
		c.all(&unread, "SELECT id FROM messages WHERE task = ? AND kind = ? AND delivered IS NULL ORDER BY rowid", t.ID, MailProgram)
		for _, id := range unread {
			c.fail(id, ReasonLost)
		}
		t.Archived = c.now()
		c.saveTask(t)
		return nil
	})
}

// Filing is a task to be taken off the board as it was seen there.
type Filing struct {
	Window string
	Task   int64
	Result int64 // 0 for one without a result
	Unread bool  // also when its result was not on screen
}

// Archive takes a task off the board and tells whether it did. One with a text of the user that is on its way or went
// nowhere stays until that is settled. So does one with a text in its box that goes to no list of completed tasks, where
// nothing would show the text any more.
func (s *Store) Archive(ctx context.Context, f Filing) (bool, error) {
	var filed bool
	err := s.tx(ctx, "file a task", func(c *conn) error {
		t, ok := c.taskIn(f.Window, f.Task)
		listed := t.Result > 0 && t.Stage != StageMoved
		if !ok || t.Archived != 0 || t.Result != f.Result || !f.Unread && t.Seen < t.Result {
			return nil
		}
		unsettled := []string{StateOpen, StateFailed}
		if c.has("SELECT 1 FROM log WHERE task = ? AND author = ? AND state IN (?)", t.ID, AuthorUser, unsettled) {
			return nil
		}
		if !listed && strings.TrimSpace(c.draft(t.box()).Text) != "" {
			return nil
		}
		t.Archived = c.now()
		c.saveTask(t)
		if f.Result == 0 {
			c.closeTurns(t.ID)
		}
		filed = true
		return nil
	})
	return filed, err
}

func (t Task) box() Box { return Box{Window: t.Window, View: ViewTasks, Task: t.ID} }

// still is an unfinished task as it is now, refused once it is not at work in the session it was seen in any more.
func (c *conn) still(seen Task) (Task, error) {
	t, ok := c.taskIn(seen.Window, seen.ID)
	if !ok || t.Result != 0 || t.Archived != 0 || t.Stage == StageHalted || t.caller() != seen.caller() {
		return Task{}, errMoved
	}
	return t, nil
}

// noTexts refuses to take a task off the board while a text in its box, or one that was sent or offered to it, belongs to
// it, other than the words it began with.
func (c *conn) noTexts(t Task) error {
	if strings.TrimSpace(c.draft(t.box()).Text) != "" {
		return RefusedError("Send or clear the text in the box first")
	}
	texts := []Entry{}
	c.all(&texts, "SELECT * FROM log WHERE task = ? AND author = ? AND state IN (?) ORDER BY id", t.ID, AuthorUser, []string{StateOpen, StateFailed})
	for _, e := range texts {
		if e.Reason == ReasonOffered {
			return RefusedError("Say first what to do with the text under it")
		}
		if c.gave(e) {
			continue
		}
		if e.State == StateOpen {
			return RefusedError("A text of yours is still on its way to it")
		}
		return RefusedError("A text of yours under it was not sent. Put it in the box first, then send or clear it")
	}
	return nil
}

// pause leaves a task paused with one line, which says it on the page. unread is the reason for the texts no session read.
func (c *conn) pause(t Task, how Reopen, unread string, line Entry) {
	c.leave(t.ID, unread)
	// a wait for the user ends here: what follows is no time it waits for him
	c.wake(&t)
	line.Window, line.View, line.Author, line.Kind, line.Task, line.Context = t.Window, ViewTasks, AuthorServer, KindPaused, t.ID, jsonOf(how)
	c.addEntry(line)
	t.Session, t.Pane, t.Conversation, t.Stage, t.IdleSince = "", "", how.Conversation, StagePaused, c.now()
	c.saveTask(t)
}

// goOn has a paused task wait for a new session of its conversation, which reads text first. The caller saves the task.
func (c *conn) goOn(t *Task, text string) {
	how := ""
	for _, e := range slices.Backward(c.lines(t.ID)) {
		if e.Kind == KindPaused {
			how = e.Context
			break
		}
	}
	c.addEntry(Entry{
		Window:  t.Window,
		View:    ViewTasks,
		Author:  AuthorServer,
		Kind:    KindContinued,
		Text:    textContinued,
		Task:    t.ID,
		Context: how,
	})
	t.Conversation, t.Stage = "", ""
	c.wake(t)
	c.mailTask(*t, Message{Kind: MailJob, Text: text})
}

// leave gives back what was written to a task and its session did not read, with why, and drops all else that was to go
// there.
func (c *conn) leave(task int64, why string) {
	c.failTexts(task, why)
	c.exec("DELETE FROM messages WHERE task = ? AND delivered IS NULL", task)
	c.closeTurns(task)
}

// vacate takes a task from its lost session with all that was still to go there. start is the text a new one begins
// with, 0 for one still to come. The caller saves the task.
func (c *conn) vacate(t *Task, start int64) {
	c.waitForShown(t.ID)
	c.exec("UPDATE log SET state = ?, reason = ? WHERE task = ? AND (author IN (?) OR kind = ?) AND state = ? AND id != ?",
		StateFailed, ReasonLost, t.ID, []string{AuthorUser, AuthorProgram}, KindPilot, StateOpen, start)
	c.exec("UPDATE log SET state = ? WHERE task = ? AND kind = ?", StateSettled, t.ID, KindTurn)
	c.exec("DELETE FROM messages WHERE delivered IS NULL AND (task = ? OR log IN (SELECT id FROM log WHERE task = ?))", t.ID, t.ID)
	// they name the session it had
	c.exec("UPDATE messages SET routes = NULL WHERE kind = ? AND routes = ? AND delivered IS NULL", MailNotice, t.ID)
	t.Session, t.Pane, t.Conversation, t.Opened, t.Stage, t.Line, t.Steps, t.Pace = "", "", "", false, "", "", "", ""
	t.Need, t.Result, t.Reply, t.Reported = 0, 0, "", c.now()
}

// settleStart has the text of a task that got no session count as on its way no more.
func (c *conn) settleStart(lines []Entry) {
	c.exec("UPDATE log SET state = ? WHERE id = ? AND author IN (?) AND state = ?", StateSettled, began(lines).ID, []string{AuthorUser, AuthorProgram}, StateOpen)
}

// stillLost refuses what was pressed for a session that never got its first text, once a later one brought it.
func (c *conn) stillLost(line int64) error {
	if line != 0 && !c.has("SELECT 1 FROM log WHERE id = ? AND state = ?", line, StateFailed) {
		return RefusedError("Its session got the text meanwhile")
	}
	return nil
}
