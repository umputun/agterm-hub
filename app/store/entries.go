package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Filter picks lines of the log by all of its fields that are set. A list fits any of its values, and an empty one is
// not set.
type Filter struct {
	Tasks      []int64 // lines of these tasks
	NoTask     bool    // lines of no task
	AnyTask    bool    // lines of any task
	Chats      []int64
	OpenChats  bool  // lines of all chats that were not cleared
	ReplyTo    int64 // lines about that one
	After      int64 // lines after that one
	Before     int64
	Views      []string
	Authors    []string
	Kinds      []string
	NotKinds   []string
	States     []string
	Context    string
	Reason     string
	NotReasons []string
	NotTexts   []string
	Later      float64 // lines written after that time
	Until      float64 // lines written up to that time
}

// Lines is all of the log of one task, oldest first.
func (s *Store) Lines(ctx context.Context, window string, task int64) ([]Entry, error) {
	return s.Entries(ctx, window, Filter{Tasks: []int64{task}})
}

// LinesOf are the lines that fit the filter, by their task. A filter without tasks fits none.
func (s *Store) LinesOf(ctx context.Context, window string, f Filter) (map[int64][]Entry, error) {
	res := map[int64][]Entry{}
	if len(f.Tasks) == 0 {
		return res, nil
	}
	all, err := s.Entries(ctx, window, f)
	if err != nil {
		return nil, fmt.Errorf("read the lines of the tasks: %w", err)
	}
	for _, e := range all {
		res[e.Task] = append(res[e.Task], e)
	}
	return res, nil
}

// Entries is the lines of the window's log that fit any of the filters, all of them without one, oldest first.
func (s *Store) Entries(ctx context.Context, window string, anyOf ...Filter) ([]Entry, error) {
	return s.entries(ctx, window, -1, anyOf)
}

// Newest is the newest lines that fit the filter, at most limit of them, oldest first.
func (s *Store) Newest(ctx context.Context, window string, limit int, f Filter) ([]Entry, error) {
	return s.entries(ctx, window, limit, []Filter{f})
}

func (s *Store) entries(ctx context.Context, window string, limit int, anyOf []Filter) ([]Entry, error) {
	res, err := recall(ctx, s, keyOf("entries", window, limit, anyOf), func(c *conn) []Entry {
		where, args := []string{}, []any{window}
		for _, f := range anyOf {
			fits, values := f.where()
			where, args = append(where, "("+fits+")"), append(args, values...)
		}
		if len(where) == 0 {
			where = append(where, "1")
		}
		res := []Entry{}
		c.all(&res, "SELECT * FROM log WHERE window = ? AND ("+strings.Join(where, " OR ")+") ORDER BY id DESC LIMIT ?", append(args, limit)...)
		slices.Reverse(res)
		return res
	})
	return slices.Clone(res), err
}

func (f Filter) where() (string, []any) {
	res, args := []string{"1"}, []any{}
	add := func(set bool, fits string, arg ...any) {
		if set {
			res, args = append(res, fits), append(args, arg...)
		}
	}
	add(len(f.Tasks) > 0, "task IN (?)", f.Tasks)
	add(f.NoTask, "task = 0")
	add(f.AnyTask, "task > 0")
	add(len(f.Chats) > 0, "chat IN (?)", f.Chats)
	add(f.OpenChats, "EXISTS (SELECT 1 FROM chats WHERE chats.id = log.chat AND chats.window = log.window AND NOT cleared)")
	add(f.ReplyTo != 0, "reply_to = ?", f.ReplyTo)
	add(f.After != 0, "id > ?", f.After)
	add(f.Before != 0, "id < ?", f.Before)
	add(len(f.Views) > 0, "view IN (?)", f.Views)
	add(len(f.Authors) > 0, "author IN (?)", f.Authors)
	add(len(f.Kinds) > 0, "kind IN (?)", f.Kinds)
	add(len(f.NotKinds) > 0, "kind NOT IN (?)", f.NotKinds)
	add(len(f.States) > 0, "state IN (?)", f.States)
	add(f.Context != "", "context = ?", f.Context)
	add(f.Reason != "", "reason = ?", f.Reason)
	add(len(f.NotReasons) > 0, "reason NOT IN (?)", f.NotReasons)
	add(len(f.NotTexts) > 0, "text NOT IN (?)", f.NotTexts)
	add(f.Later != 0, "created > ?", f.Later)
	add(f.Until != 0, "created <= ?", f.Until)
	return strings.Join(res, " AND "), args
}

// Entry is one line of the window's log, ErrNotFound when it is not there.
func (s *Store) Entry(ctx context.Context, window string, id int64) (Entry, error) {
	res, err := recall(ctx, s, keyOf("entry", window, id), func(c *conn) Entry {
		res, _ := c.entry(window, id)
		return res
	})
	if err == nil && res.ID == 0 {
		err = ErrNotFound
	}
	return res, err
}

// Texts is everything the record of a window holds that can name a picture: its drafts and its log.
func (s *Store) Texts(ctx context.Context, window string) ([]string, error) {
	res := []string{}
	err := s.view(ctx, "read all texts", func(c *conn) error {
		c.all(&res, "SELECT text FROM drafts WHERE window = ? UNION ALL SELECT text FROM log WHERE window = ?", window, window)
		return nil
	})
	return res, err
}

// Add writes one line of the log and returns its id. One the user typed empties the box it was typed in, which is that
// of its view and chat when from is nil, and one typed in Chat with no chat open begins one.
func (s *Store) Add(ctx context.Context, e Entry, from *Box) (int64, error) {
	var id int64
	err := s.tx(ctx, "add a line", func(c *conn) error {
		line := e
		line.Created = 0
		if line.Author == AuthorUser {
			box := Box{Window: line.Window, View: line.View, Chat: line.Chat}
			if from != nil {
				box = *from
			}
			if err := c.empty(box); err != nil {
				return err
			}
			if line.View == ViewChat && line.Chat == 0 {
				line.Chat = c.newChat(line.Window)
			}
		}
		id = c.addEntry(line)
		return nil
	})
	return id, err
}

func (c *conn) empty(b Box) error {
	return c.saveDraft(Draft{Window: b.Window, View: b.View, Chat: b.Chat, Task: b.Task, Item: b.Item})
}

// KeepSaid writes what a session said as a line of its task, once. One that a later line of the task has passed is left
// out: under it, it would read as the answer to that.
func (s *Store) KeepSaid(ctx context.Context, t Task, text string, at float64) error {
	// each round brings the same words again, and a look at the record takes no lock
	passed, err := recall(ctx, s, keyOf("passed", t.ID, at), func(c *conn) bool { return c.passed(t.ID, at) })
	if err != nil || passed {
		return err
	}
	return s.tx(ctx, "keep what a session said", func(c *conn) error {
		if !c.passed(t.ID, at) {
			c.addEntry(Entry{
				Window:  t.Window,
				View:    ViewTasks,
				Author:  AuthorSession,
				Kind:    KindSaid,
				Text:    text,
				Task:    t.ID,
				Created: at,
			})
		}
		return nil
	})
}

// passed is whether the conversation of a task has a line from that time on. A turn, a renewed and a looked line are not shown,
// a text that was not sent has nothing under it, and the last words of a session can be read after its task was
// completed.
func (c *conn) passed(task int64, at float64) bool {
	return c.has(`SELECT 1 FROM log WHERE task = ? AND created >= ? AND kind NOT IN (?)
		AND NOT ((author IN (?) OR kind = ?) AND state IN (?))`, task, at, []string{KindTurn, KindDone, KindRenewed, KindLooked},
		[]string{AuthorUser, AuthorProgram}, KindPilot, []string{StateFailed, StateDropped})
}

// KeepDone writes once under a task's result that the task is completed, unless it moved, went on or got a text of the
// user meanwhile. The reason of that line is the seconds the task took until this result.
func (s *Store) KeepDone(ctx context.Context, task, result int64) error {
	return s.tx(ctx, "tell that a task is completed", func(c *conn) error {
		t, ok := c.task(task)
		if !ok || t.Result != result || t.Stage == StageMoved ||
			c.has("SELECT 1 FROM log WHERE task = ? AND author = ? AND state = ?", task, AuthorUser, StateOpen) ||
			c.has("SELECT 1 FROM log WHERE task = ? AND kind = ? AND id > ?", task, KindDone, result) {
			return nil
		}
		plan, steps := t.Plan(), ""
		if n := len(plan.Items); n > 0 && plan.Done == n {
			steps = strconv.Itoa(n) + " steps"
			if n == 1 {
				steps = "1 step"
			}
		}
		// kept with the line, since a later result changes what the task says
		end := t.IdleSince
		if end == 0 {
			end = t.Reported
		}
		c.addEntry(Entry{
			Window:  t.Window,
			View:    ViewTasks,
			Author:  AuthorServer,
			Kind:    KindDone,
			Text:    "Done",
			Task:    task,
			Context: steps,
			Reason:  strconv.Itoa(int(end - t.Created - t.Idle)),
		})
		return nil
	})
}

// HideSaid takes a text of the supervisor from over the box, unless it is a question back or a refusal. In its chat it
// stays.
func (s *Store) HideSaid(ctx context.Context, window string, entry int64) error {
	return s.tx(ctx, "hide what the supervisor said", func(c *conn) error {
		c.exec("UPDATE log SET state = ? WHERE window = ? AND id = ? AND author = ? AND kind = ? AND context != ?",
			StateHidden, window, entry, AuthorSupervisor, KindText, KindOpen)
		return nil
	})
}

// SettleEntry ends an open line with the mail about it, and tells whether it was open.
func (s *Store) SettleEntry(ctx context.Context, window string, entry int64) (bool, error) {
	return s.closeEntry(ctx, Entry{Window: window, ID: entry, State: StateSettled})
}

// FailEntry gives up on an open line with the mail about it, and tells whether it was open.
func (s *Store) FailEntry(ctx context.Context, window string, entry int64, reason string) (bool, error) {
	return s.closeEntry(ctx, Entry{Window: window, ID: entry, State: StateFailed, Reason: reason})
}

func (s *Store) closeEntry(ctx context.Context, e Entry) (bool, error) {
	var closed bool
	err := s.tx(ctx, "close a line", func(c *conn) error {
		closed = c.exec("UPDATE log SET state = ?, reason = ? WHERE window = ? AND id = ? AND state = ?",
			e.State, e.Reason, e.Window, e.ID, StateOpen) > 0
		if closed {
			c.exec("DELETE FROM messages WHERE log = ? AND kind != ? AND delivered IS NULL", e.ID, MailUser)
		}
		return nil
	})
	return closed, err
}

// FinishEntry is the supervisor saying that everything one text asked for is started or answered.
func (s *Store) FinishEntry(ctx context.Context, window string, entry int64) error {
	return s.tx(ctx, "finish an entry", func(c *conn) error {
		if _, err := c.typed(window, entry); err != nil {
			return err
		}
		about, answers := []Entry{}, []Entry{}
		c.all(&about, "SELECT * FROM log WHERE reply_to = ?", entry)
		c.all(&answers, `SELECT * FROM log WHERE kind = ? AND state = ?
			AND reply_to IN (SELECT id FROM log WHERE reply_to = ? AND kind = ?)`, KindAnswer, StateOpen, entry, KindAsk)
		unread := slices.ContainsFunc(answers, func(e Entry) bool {
			return !c.has("SELECT 1 FROM messages WHERE log = ? AND delivered IS NOT NULL", e.ID)
		})
		if unread || slices.ContainsFunc(about, func(e Entry) bool { return e.Kind == KindAsk && e.State == StateOpen }) {
			return RefusedError("An answer to one of your asks is still to come")
		}
		if !slices.ContainsFunc(about, func(e Entry) bool { return e.Task != 0 || e.Author == AuthorSupervisor && e.Kind == KindText }) {
			return RefusedError("Nothing came of it yet: start a task or say something")
		}
		c.settleTyped(entry)
		for _, answer := range answers {
			c.settleTyped(answer.ID)
		}
		return nil
	})
}

// settleTyped ends a line that the supervisor dealt with and takes back the mail about it.
func (c *conn) settleTyped(entry int64) {
	c.exec("UPDATE log SET state = ? WHERE id = ?", StateSettled, entry)
	c.exec("DELETE FROM messages WHERE log = ? AND kind = ? AND delivered IS NULL", entry, MailJob)
}
