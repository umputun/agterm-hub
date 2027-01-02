package store

import "context"

// Autopilot is whether the switch of a window is on.
func (s *Store) Autopilot(ctx context.Context, window string) (bool, error) {
	return recall(ctx, s, keyOf("autopilot", window), func(c *conn) bool {
		return c.has("SELECT 1 FROM autopilot WHERE window = ?", window)
	})
}

// SetAutopilot turns the switch of a window.
func (s *Store) SetAutopilot(ctx context.Context, window string, on bool) error {
	return s.tx(ctx, "turn autopilot", func(c *conn) error {
		if on {
			c.exec("INSERT OR IGNORE INTO autopilot (window) VALUES (?)", window)
			return nil
		}
		c.exec("DELETE FROM autopilot WHERE window = ?", window)
		return nil
	})
}

// PilotTurn is what a session was not told yet of the autopilot of its task.
type PilotTurn int

// all turns of autopilot
const (
	PilotSame PilotTurn = 0
	PilotOn   PilotTurn = 1
	PilotOff  PilotTurn = -1
)

// PilotTurned compares the autopilot of a task with what its conversation was told last. So a switch turned there and
// back is no turn, and one that was never told of autopilot is not told that it ended.
//
// The task is the one a text is for that has it go on, or 0 for the one the conversation is at. With 0 there is no turn
// while that task waits, since what the user says of autopilot must not start work over an open question. A review that
// is open does not count: the record does not know of it.
func (s *Store) PilotTurned(ctx context.Context, to Address, task int64) (PilotTurn, error) {
	return recall(ctx, s, keyOf("pilot turned", to, task), func(c *conn) PilotTurn {
		t, ok := c.task(task)
		if task == 0 {
			t, ok = c.busyWith(to)
		}
		if !ok {
			return PilotSame
		}
		on := t.Pilot > 0 || t.Pilot == 0 && c.has("SELECT 1 FROM autopilot WHERE window = ?", t.Window)
		told := c.has("SELECT 1 FROM piloted WHERE conversation = ?", to.Conversation)
		switch {
		case on && !told:
			return PilotOn
		case told && !on:
			return PilotOff
		}
		return PilotSame
	})
}

// busyWith is the one task a conversation can work on right now.
func (c *conn) busyWith(at Address) (Task, bool) {
	found := []Task{}
	c.all(&found, "SELECT * FROM tasks WHERE session = ? AND pane = ? AND conversation = ? AND conversation != '' AND archived = 0 AND result = 0",
		at.Session, at.Pane, at.Conversation)
	if len(found) != 1 {
		return Task{}, false
	}
	t := found[0]
	return t, t.goesOn() && t.Need == 0 && t.Stage != StageWaiting && Handed(c.lines(t.ID)).State != StateFailed
}

// TellPilot keeps what a conversation was told of autopilot.
func (s *Store) TellPilot(ctx context.Context, conversation string, turn PilotTurn) error {
	return s.tx(ctx, "keep what a session was told of autopilot", func(c *conn) error {
		switch turn {
		case PilotOn:
			c.exec("INSERT OR IGNORE INTO piloted (conversation) VALUES (?)", conversation)
		case PilotOff:
			c.exec("DELETE FROM piloted WHERE conversation = ?", conversation)
		case PilotSame:
		}
		return nil
	})
}

// AutoAnswer is what autopilot answers.
type AutoAnswer struct {
	ID     string // of the dialog or the review, not used for a question a task reported
	Asked  string // the question in words
	Choice string // what the page shows of the answer
	Text   string // what the session reads, for a question a task reported
}

// TakeAnswer sends the automatic answer to the question a task reported, as the caller saw it, and returns the id of the
// message.
func (s *Store) TakeAnswer(ctx context.Context, seen Task, a AutoAnswer) (string, error) {
	var id string
	err := s.tx(ctx, "answer for the user", func(c *conn) error {
		t, ok := c.taskIn(seen.Window, seen.ID)
		if !ok || t.Need == 0 || t.Need != seen.Need || t.Conversation != seen.Conversation {
			return RefusedError(ReasonStale)
		}
		if _, open := c.openTurn(t.ID); open {
			return RefusedError(ReasonStale)
		}
		line := c.autoAnswer(t, About{ID: idOf(t.Need), Asked: a.Asked}, a.Choice, t.Need)
		id = c.mailTask(t, Message{Kind: MailPilot, Text: a.Text, Log: line, Need: t.Need})
		return nil
	})
	return id, err
}

// AnswerProgram sends the answer of a program to the question a task reported, as the caller saw it. It is refused while
// another answer is on its way there.
func (s *Store) AnswerProgram(ctx context.Context, seen Task, text string) error {
	return s.tx(ctx, "send the answer of a program", func(c *conn) error {
		t, ok := c.taskIn(seen.Window, seen.ID)
		if !ok || t.Need == 0 || t.Need != seen.Need || t.Conversation != seen.Conversation {
			return RefusedError(ReasonStale)
		}
		if _, open := c.openTurn(t.ID); open {
			return RefusedError(ReasonStale)
		}
		if c.has("SELECT 1 FROM log WHERE task = ? AND state = ? AND reply_to = ?", t.ID, StateOpen, t.Need) {
			return errAnswered
		}
		line := c.addEntry(Entry{
			Window:  t.Window,
			View:    ViewTasks,
			Author:  AuthorProgram,
			Kind:    KindText,
			Text:    text,
			Task:    t.ID,
			ReplyTo: t.Need,
			State:   StateOpen,
		})
		c.mailTask(t, Message{Kind: MailProgram, Text: text, Log: line, Need: t.Need})
		return nil
	})
}

// AnswersItself is whether an automatic answer to the question a task reported is on its way to the session.
func (s *Store) AnswersItself(ctx context.Context, t Task) (bool, error) {
	return recall(ctx, s, keyOf("answers itself", t.ID, t.Need), func(c *conn) bool { return c.piloted(t) })
}

func (c *conn) piloted(t Task) bool {
	return t.Need != 0 && c.has("SELECT 1 FROM log WHERE task = ? AND kind = ? AND state = ? AND reply_to = ?", t.ID, KindPilot, StateOpen, t.Need)
}

// BeginAnswer records the automatic answer to a dialog or a review before it goes there, or one cut off half way would
// pass for the user's. It returns the line, for EndAnswer or DropAnswer.
func (s *Store) BeginAnswer(ctx context.Context, task int64, a AutoAnswer) (int64, error) {
	var line int64
	err := s.tx(ctx, "begin an automatic answer", func(c *conn) error {
		t, ok := c.task(task)
		if !ok {
			return ErrNotFound
		}
		line = c.autoAnswer(t, About{ID: a.ID, Asked: a.Asked}, a.Choice, 0)
		return nil
	})
	return line, err
}

func (c *conn) autoAnswer(t Task, about About, choice string, question int64) int64 {
	c.exec("UPDATE tasks SET flew = 1 WHERE id = ?", t.ID)
	return c.addEntry(Entry{
		Window:  t.Window,
		View:    ViewTasks,
		Author:  AuthorServer,
		Kind:    KindPilot,
		Text:    choice,
		Task:    t.ID,
		ReplyTo: question,
		State:   StateOpen,
		Context: jsonOf(about),
	})
}

// EndAnswer says that the answer of BeginAnswer arrived, or with failed why nobody can tell.
func (s *Store) EndAnswer(ctx context.Context, line int64, failed string) error {
	return s.tx(ctx, "end an automatic answer", func(c *conn) error {
		state := StateSettled
		if failed != "" {
			state = StateFailed
		}
		c.setEntry(line, state, failed)
		return nil
	})
}

// DropAnswer forgets the answer of BeginAnswer, of which nothing went out.
func (s *Store) DropAnswer(ctx context.Context, line int64) error {
	return s.tx(ctx, "drop an automatic answer", func(c *conn) error {
		c.exec("DELETE FROM log WHERE id = ? AND kind = ?", line, KindPilot)
		return nil
	})
}

// LoseAnswers gives up those a server was typing when it ended. One to a reported question has mail that tells how it
// went.
func (s *Store) LoseAnswers(ctx context.Context, window string) error {
	return s.tx(ctx, "give up automatic answers", func(c *conn) error {
		c.exec("UPDATE log SET state = ?, reason = ? WHERE window = ? AND kind = ? AND state = ? AND reply_to = 0",
			StateFailed, ReasonCutOff, window, KindPilot, StateOpen)
		return nil
	})
}
