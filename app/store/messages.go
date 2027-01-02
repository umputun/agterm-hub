package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
)

// Address is where a message goes: a conversation and the pane it runs in.
type Address struct {
	Session      string `json:"session"`
	Pane         string `json:"pane"`
	Conversation string `json:"conversation"`
}

// Address is where the message goes.
func (m Message) Address() Address {
	return Address{Session: m.Session, Pane: m.Pane, Conversation: m.Conversation}
}

// Asked is the conversation a question of the supervisor went to, and an answer came from. Any other line has none.
func (e Entry) Asked() Address {
	var res Address
	if e.Kind == KindAsk || e.Kind == KindAnswer {
		_ = json.Unmarshal([]byte(e.Context), &res)
	}
	return res
}

func (m Message) clone() Message {
	m.Task, m.Delivered, m.Routes = pointed(m.Task), pointed(m.Delivered), pointed(m.Routes)
	return m
}

// Post stores a message that waits from now on and returns its new id.
func (s *Store) Post(ctx context.Context, m Message) (string, error) {
	var id string
	err := s.tx(ctx, "store a message", func(c *conn) error {
		id = c.addMessage(m)
		return nil
	})
	return id, err
}

// PostNews tells the session of a task that its item has another version. Of news that wait for it only the last stay: it
// reads the item as it is then.
func (s *Store) PostNews(ctx context.Context, m Message) error {
	return s.tx(ctx, "store news for a task", func(c *conn) error {
		n := c.exec("UPDATE messages SET version = ? WHERE task = ? AND kind = ? AND delivered IS NULL", m.Version, *m.Task, MailNews)
		if n == 0 {
			m.Kind = MailNews
			c.addMessage(m)
		}
		return nil
	})
}

// ProgramText is what a program sends to a task.
type ProgramText struct {
	Window string
	Task   int64
	Text   string
}

// PostProgram sends the text of a program to an unfinished task as a remark: a question that task has stays open. One for
// a session that is still starting waits for it.
func (s *Store) PostProgram(ctx context.Context, p ProgramText) error {
	return s.tx(ctx, "send the text of a program", func(c *conn) error {
		t, ok := c.taskIn(p.Window, p.Task)
		if !ok || !t.goesOn() {
			return errMoved
		}
		line := c.addEntry(Entry{
			Window: t.Window,
			View:   ViewTasks,
			Author: AuthorProgram,
			Kind:   KindText,
			Text:   p.Text,
			Task:   t.ID,
			State:  StateOpen,
		})
		c.mailTask(t, Message{Kind: MailProgram, Text: p.Text, Log: line})
		return nil
	})
}

// LetOut has a waiting message given to its session from now on, also after a restart. Before that no hook gets it, so
// that a round can see to all that has to come first.
func (s *Store) LetOut(ctx context.Context, id string) error {
	return s.tx(ctx, "let out a message", func(c *conn) error {
		c.exec("UPDATE messages SET out = 1 WHERE id = ? AND delivered IS NULL", id)
		return nil
	})
}

// Undelivered is every message of the window that waits, oldest first.
func (s *Store) Undelivered(ctx context.Context, window string) ([]Message, error) {
	res, err := recall(ctx, s, keyOf("undelivered", window), func(c *conn) []Message {
		res := []Message{}
		c.all(&res, `SELECT * FROM messages WHERE delivered IS NULL AND (log IN (SELECT id FROM log WHERE window = ?)
			OR task IN (SELECT id FROM tasks WHERE window = ?)) ORDER BY rowid`, window, window)
		return res
	})
	return clones(res, Message.clone), err
}

// Mail is the messages that carried one line of the log, oldest first.
func (s *Store) Mail(ctx context.Context, line int64) ([]Message, error) {
	res, err := recall(ctx, s, keyOf("mail", line), func(c *conn) []Message {
		res := []Message{}
		c.all(&res, "SELECT * FROM messages WHERE log = ? ORDER BY rowid", line)
		return res
	})
	return clones(res, Message.clone), err
}

// AsksDelivered is when a conversation got each question of the supervisor.
func (s *Store) AsksDelivered(ctx context.Context, to Address) ([]float64, error) {
	res, err := recall(ctx, s, keyOf("asks delivered", to), func(c *conn) []float64 {
		res := []float64{}
		c.all(&res, `SELECT delivered FROM messages WHERE kind = ? AND session = ? AND pane = ? AND conversation = ?
			AND delivered IS NOT NULL ORDER BY rowid`, MailAsk, to.Session, to.Pane, to.Conversation)
		return res
	})
	return slices.Clone(res), err
}

// LastDelivered is when the task's session got its newest message of these kinds, of all but notes without any, 0 when
// it got none.
func (s *Store) LastDelivered(ctx context.Context, task int64, kinds ...string) (float64, error) {
	if len(kinds) == 0 {
		kinds = append([]string{MailJob, MailAsk}, texts...)
	}
	return recall(ctx, s, keyOf("last delivered", task, kinds), func(c *conn) float64 {
		var res float64
		c.one(&res, "SELECT coalesce(max(delivered), 0) FROM messages WHERE task = ? AND kind IN (?)", task, kinds)
		return res
	})
}

// TypedAt is when the user typed the text of a message, which for a forwarded one is before it was passed on: 0 when
// what he typed is gone.
func (s *Store) TypedAt(ctx context.Context, m Message) (float64, error) {
	if m.Kind != MailForward || m.Task == nil {
		return m.Created, nil
	}
	return recall(ctx, s, keyOf("typed at", m.Log, *m.Task), func(c *conn) float64 {
		var res float64
		// a forward writes the line that names what was typed right after the one of the message
		c.one(&res, "SELECT created FROM log WHERE id = (SELECT reply_to FROM log WHERE id = ? AND context = ?)", m.Log+1, sentTo(*m.Task))
		return res
	})
}

// DropMessage removes a message that waits and leaves its line as it is. One a hook is showing right now stays.
func (s *Store) DropMessage(ctx context.Context, id string) error {
	return s.tx(ctx, "drop a message", func(c *conn) error {
		if !c.shown(id) {
			c.exec("DELETE FROM messages WHERE id = ? AND delivered IS NULL", id)
		}
		return nil
	})
}

// FailMessage gives up on a message that waits. The words of the user stay in the log to be sent again. One a hook is
// showing right now stays.
func (s *Store) FailMessage(ctx context.Context, id, reason string) error {
	return s.tx(ctx, "give up on a message", func(c *conn) error {
		if !c.shown(id) {
			c.fail(id, reason)
		}
		return nil
	})
}

// texts are the kinds of messages that answer the task or go on with it: those of the user and of a program, and an
// automatic answer.
var texts = []string{MailUser, MailForward, MailPilot, MailProgram}

// Notes are the kinds of messages that only tell a session something. A turn that one of them started is no work of its
// task.
var Notes = []string{MailNotice, MailTell, MailNews}

// GoesOn is whether a message answers the task or has it go on.
func (m Message) GoesOn() bool { return slices.Contains(texts, m.Kind) }

// byUser is whether a message has the words of the user, which an automatic answer and the text of a program never count as.
func (m Message) byUser() bool { return m.Kind == MailUser || m.Kind == MailForward }

func (c *conn) fail(id, reason string) {
	var line int64
	if c.one(&line, "DELETE FROM messages WHERE id = ? AND delivered IS NULL RETURNING log", id) {
		c.changed = true
		// a turn keeps the mark that something still runs
		c.exec("UPDATE log SET state = ?, reason = CASE WHEN kind = ? AND reason = ? THEN reason ELSE ? END WHERE id = ?",
			StateFailed, KindTurn, ReasonRuns, reason, line)
	}
}

// failTexts gives up on every text that waits for the session of a task.
func (c *conn) failTexts(task int64, reason string) {
	c.waitForShown(task)
	ids := []string{}
	c.all(&ids, "SELECT id FROM messages WHERE task = ? AND kind IN (?) AND delivered IS NULL ORDER BY rowid", task, texts)
	for _, id := range ids {
		c.fail(id, reason)
	}
}

// errShown is a write that would take back a text while a hook is showing it.
var errShown = errors.New("a hook is showing a text of the task")

// waitForShown has the write start over once no hook is showing a text for the task.
func (c *conn) waitForShown(task int64) {
	ids := []string{}
	c.all(&ids, "SELECT id FROM messages WHERE task = ? AND kind IN (?) AND delivered IS NULL", task, texts)
	if c.err == nil && slices.ContainsFunc(ids, c.shown) {
		c.err = errShown
	}
}

// Question is one the supervisor puts to a session.
type Question struct {
	Entry int64 // the open text of the user it is for
	To    Caller
	Text  string
	// Mail is what the session reads, with the number to answer to. It runs inside a write
	Mail func(ask int64) string
}

// Ask puts a question of the supervisor to a session and returns its number.
func (s *Store) Ask(ctx context.Context, q Question) (int64, error) {
	var ask int64
	err := s.tx(ctx, "ask a session", func(c *conn) error {
		e, ok := c.entry(q.To.Window, q.Entry)
		if !ok || e.Author != AuthorUser || e.State != StateOpen {
			return refusef("Entry %d is not open", q.Entry)
		}
		ask = c.addEntry(Entry{
			Window:  q.To.Window,
			View:    ViewChat,
			Author:  AuthorSupervisor,
			Kind:    KindAsk,
			Text:    q.Text,
			ReplyTo: q.Entry,
			State:   StateOpen,
			Context: jsonOf(q.To.address()),
		})
		c.addMessage(Message{
			Kind:         MailAsk,
			Text:         q.Mail(ask),
			Session:      q.To.Session,
			Pane:         q.To.Pane,
			Conversation: q.To.Conversation,
			Log:          ask,
		})
		return nil
	})
	return ask, err
}

// Answer records the asked session's answer and returns the question it was for.
func (s *Store) Answer(ctx context.Context, by Caller, ask int64, text string) (Entry, error) {
	var res Entry
	err := s.tx(ctx, "answer the supervisor", func(c *conn) error {
		e, ok := c.entry(by.Window, ask)
		if !ok || e.Kind != KindAsk || e.State != StateOpen || e.Asked() != by.address() {
			return refusef("Ask %d is not an open question to this conversation", ask)
		}
		c.exec("UPDATE log SET state = ? WHERE id = ?", StateSettled, ask)
		c.addEntry(Entry{
			Window:  by.Window,
			View:    ViewChat,
			Author:  AuthorSession,
			Kind:    KindAnswer,
			Text:    text,
			ReplyTo: ask,
			State:   StateOpen,
			Context: e.Context,
		})
		res = e
		return nil
	})
	return res, err
}

func (c Caller) address() Address {
	return Address{Session: c.Session, Pane: c.Pane, Conversation: c.Conversation}
}

func idOf(line int64) string { return strconv.FormatInt(line, 10) }
