package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// Lists is the window's current tasks in the order they were given and its filed ones, newest first, at one moment: a
// task can come back between two reads, which would then find it on neither.
func (s *Store) Lists(ctx context.Context, window string) (current, filed []Task, err error) {
	type lists struct{ current, filed []Task }
	res, err := recall(ctx, s, keyOf("lists", window), func(c *conn) lists {
		var res lists
		c.all(&res.current, "SELECT * FROM tasks WHERE window = ? AND archived = 0 ORDER BY id", window)
		c.all(&res.filed, "SELECT * FROM tasks WHERE window = ? AND archived > 0 ORDER BY archived DESC, id DESC", window)
		return res
	})
	return append([]Task{}, clones(res.current, Task.clone)...), append([]Task{}, clones(res.filed, Task.clone)...), err
}

// Tasks is the window's current tasks in the order they were given.
func (s *Store) Tasks(ctx context.Context, window string) ([]Task, error) {
	res, _, err := s.Lists(ctx, window)
	return res, err
}

// Task is one task of the window, filed or not, ErrNotFound when it is not there.
func (s *Store) Task(ctx context.Context, window string, id int64) (Task, error) {
	res, err := recall(ctx, s, keyOf("task", window, id), func(c *conn) Task {
		res, _ := c.taskIn(window, id)
		return res
	})
	if err == nil && res.ID == 0 {
		err = ErrNotFound
	}
	return res.clone(), err
}

// Listed is one task of the window, ErrNotListed when it is not there. One the user removed at work keeps its session, which
// nothing may reach from here.
func (s *Store) Listed(ctx context.Context, window string, id int64) (Task, error) {
	res, err := s.Task(ctx, window, id)
	if errors.Is(err, ErrNotFound) || res.Archived > 0 && res.Stage == StageHalted {
		return Task{}, ErrNotListed
	}
	if err != nil {
		return Task{}, fmt.Errorf("read task %d: %w", id, err)
	}
	return res, nil
}

// WindowOf is the window a task belongs to. The numbers are of all windows together.
func (s *Store) WindowOf(ctx context.Context, task int64) (string, error) {
	res, err := recall(ctx, s, keyOf("window of", task), func(c *conn) string {
		t, _ := c.task(task)
		return t.Window
	})
	if err == nil && res == "" {
		err = ErrNotFound
	}
	return res, err
}

func (t Task) clone() Task {
	t.Assignment = pointed(t.Assignment)
	return t
}

// Change is new values for what the server alone decides about a task. A nil one stays as it is.
type Change struct {
	Stage  *string
	Reply  *string
	PRs    *string
	Opened *bool
	Quiet  *bool
	Pilot  *int
	Flew   *int
}

// ChangeTask writes a change of a task.
func (s *Store) ChangeTask(ctx context.Context, id int64, ch Change) error {
	return s.tx(ctx, "change a task", func(c *conn) error {
		t, ok := c.task(id)
		if !ok {
			return ErrNotFound
		}
		set(&t.Stage, ch.Stage)
		set(&t.Reply, ch.Reply)
		set(&t.PRs, ch.PRs)
		set(&t.Opened, ch.Opened)
		set(&t.Quiet, ch.Quiet)
		set(&t.Pilot, ch.Pilot)
		set(&t.Flew, ch.Flew)
		c.saveTask(t)
		return nil
	})
}

func set[T any](field, value *T) {
	if value != nil {
		*field = *value
	}
}

// See records the newest line of a task that was on screen.
func (s *Store) See(ctx context.Context, window string, task, line int64) error {
	return s.tx(ctx, "record what was read of a task", func(c *conn) error {
		c.exec("UPDATE tasks SET seen = ? WHERE window = ? AND id = ? AND seen < ?", line, window, task, line)
		return nil
	})
}

// Assignment is one part of an open text of the user, to become a task.
type Assignment struct {
	Entry int64
	Part  int
	Task  Task
	Words string // what goes to its session
	Brief string // the instructions for that session
}

// Assign records a task and its first message before anything is opened for it, and tells whether it is new. The same
// entry and part again is the same task, so a start repeated after a restart opens nothing twice.
func (s *Store) Assign(ctx context.Context, a Assignment) (task Task, isNew bool, err error) {
	key := fmt.Sprintf("%d:%d", a.Entry, a.Part)
	err = s.tx(ctx, "assign a task", func(c *conn) error {
		t := a.Task
		if c.one(&task, "SELECT * FROM tasks WHERE window = ? AND assignment = ?", t.Window, key) {
			if task.Project != t.Project || t.Session != "" && task.Session != t.Session {
				return refusef("Part %d of entry %d is already task %d in %s", a.Part, a.Entry, task.ID, task.Project)
			}
			return nil
		}
		given, ok := c.entry(t.Window, a.Entry)
		if !ok || given.Author != AuthorUser || given.State != StateOpen {
			return refusef("Entry %d is not open", a.Entry)
		}
		if there := c.current(t.caller(), false); len(there) > 0 {
			if there[0].Stage == StageHalted {
				return RefusedError("The user took off the page what that session works on. Start this in a session of its own")
			}
			return RefusedError("That session has a task already: the user's words for it go in as a reply to that task")
		}
		t.Assignment, t.Pilot = &key, given.Pilot
		task, isNew = c.addTask(t), true
		c.giveTask(task, firstText{author: AuthorUser, entry: a.Entry, Words: a.Words, Brief: a.Brief})
		return nil
	})
	return task.clone(), isNew, err
}

// First is what a task begins with.
type First struct {
	Words string
	Brief string // the instructions for its session
}

type firstText struct {
	First
	author string
	entry  int64 // the text of the user it was made from, 0 for none
}

// giveTask writes the text a task begins with and the message that brings it to the session.
func (c *conn) giveTask(t Task, f firstText) {
	line := c.addEntry(Entry{
		Window:  t.Window,
		View:    ViewTasks,
		Author:  f.author,
		Kind:    KindText,
		Text:    f.Words,
		Task:    t.ID,
		ReplyTo: f.entry,
		Context: f.Brief,
	})
	kind := MailUser
	if f.author == AuthorProgram {
		kind = MailProgram
	}
	c.mailTask(t, Message{Kind: kind, Text: f.Words, Brief: f.Brief, Log: line})
}

// Beginning is a task the user starts from an item of a forge.
type Beginning struct {
	Task  Task
	Box   string // the item whose box the text was typed in, "" for the box over the list
	Words string
	Brief string
	There int64 // the task the item has, 0 for none
}

// Begin records a task started from an item and empties the box, and tells whether it is new. An item has one task at a
// time: one that is there is given back, shown from now on, and the box stays as it is.
func (s *Store) Begin(ctx context.Context, b Beginning) (task Task, isNew bool, err error) {
	err = s.tx(ctx, "begin a task", func(c *conn) error {
		if t, ok := c.taskIn(b.Task.Window, b.There); ok && t.Archived == 0 && t.Result == 0 && t.Stage != StageHalted {
			t.Quiet = false
			c.saveTask(t)
			task, isNew = t, false
			return nil
		}
		if refused := c.empty(Box{Window: b.Task.Window, View: ViewAttention, Item: b.Box}); refused != nil {
			return refused
		}
		task, isNew = c.addTask(b.Task), true
		c.giveTask(task, firstText{author: AuthorUser, Words: b.Words, Brief: b.Brief})
		return nil
	})
	return task.clone(), isNew, err
}

// Hand records a task that the session of another one opened for the user, in the user's words as it passed them on.
func (s *Store) Hand(ctx context.Context, t Task, words, brief string) (Task, error) {
	err := s.tx(ctx, "hand on a task", func(c *conn) error {
		t = c.addTask(t)
		c.giveTask(t, firstText{author: AuthorUser, Words: words, Brief: brief})
		return nil
	})
	return t.clone(), err
}

// HandProgram records a task that a program opened with a text of its own.
func (s *Store) HandProgram(ctx context.Context, t Task, f First) (Task, error) {
	err := s.tx(ctx, "open a task for a program", func(c *conn) error {
		t = c.addTask(t)
		c.giveTask(t, firstText{author: AuthorProgram, First: f})
		return nil
	})
	return t.clone(), err
}

// Companions has each new companion and those at work in its window told of each other. Without Alive nobody is told.
// Both run inside a write, so they may only look at what is in memory.
type Companions struct {
	// Alive tells whether a task is unfinished work in a companion that can take a note
	Alive func(t Task) bool
	// Note is what the companion of one task reads about another one, joins when that other one is the new one. brief
	// is a short form for one that gets several notes at once, after the first
	Note func(to, about Task, joins bool) (text, brief string)
}

// Joining is a session that was already there, to be followed as a task.
type Joining struct {
	Task       Task
	About      string // what stands as its first line
	Brief      string // is mailed to its agent, "" for nothing
	Rename     bool   // gives a task that is there the new title, since the work of a session changes
	Rebrief    Rebrief
	Companions Companions
}

// Rebrief is a Brief that still waits, written anew for the agent that turned out to be there. The task still has the one
// it was written for. It runs inside a write, like Companions.
type Rebrief func(t Task, agent, waiting string) string

// Join records a session that was already there as a task, and tells whether it is new. A session has one unfinished
// task, so adding it again gives that one, shown when Task.Quiet is not set.
func (s *Store) Join(ctx context.Context, j Joining) (task Task, isNew bool, err error) {
	err = s.tx(ctx, "add a session", func(c *conn) error {
		t := j.Task
		if isNew = !c.one(&task, `SELECT * FROM tasks WHERE window = ? AND session = ? AND pane IN (?, '') AND conversation IN (?, '')
				AND archived = 0 AND result = 0`, t.Window, t.Session, t.Pane, t.Conversation); !isNew {
			c.joinAgain(&task, j)
			return nil
		}
		// what it reports from now on is about this task
		c.exec("UPDATE tasks SET session = '' WHERE window = ? AND session = ? AND stage = ? AND (? = '' OR conversation IN (?, ''))",
			t.Window, t.Session, StageHalted, t.Conversation, t.Conversation)
		t.Origin = t.Source
		task = c.addTask(t)
		c.addEntry(Entry{
			Window: t.Window,
			View:   ViewTasks,
			Author: AuthorServer,
			Kind:   KindText,
			Text:   j.About,
			Task:   task.ID,
		})
		if j.Brief != "" {
			c.mailTask(task, Message{Kind: MailJob, Text: j.Brief})
		}
		if t.Conversation != "" {
			c.introduce(task, j.Companions)
		}
		return nil
	})
	return task.clone(), isNew, err
}

// joinAgain takes up what is new about a session that is a task already.
func (c *conn) joinAgain(task *Task, j Joining) {
	t := j.Task
	// a task that goes on waits for its own agent, and another one there is not on it
	stranger := task.Conversation == "" && task.Agent != "" && t.Agent != "" && t.Agent != task.Agent && !c.guessed(*task)
	if t.Conversation != "" && task.Conversation == "" && t.Agent != "" && !stranger {
		c.meets(task, t.Agent, j.Rebrief)
	}
	if !t.Quiet {
		task.Quiet = false
		if j.Rename {
			task.Title = t.Title
		}
	}
	c.saveTask(*task)
	if t.Conversation != "" && !stranger {
		c.bind(task, t.Conversation, t.Pane, j.Companions)
	}
}

// Forget removes a task that never needed the user with all that is recorded about it, unless he wrote for it, and tells
// whether it did.
func (s *Store) Forget(ctx context.Context, task int64) (bool, error) {
	var gone bool
	err := s.tx(ctx, "forget a task", func(c *conn) error {
		gone = c.exec("DELETE FROM tasks WHERE id = ? AND quiet = 1 AND NOT EXISTS (SELECT 1 FROM log WHERE task = tasks.id AND author = ?)",
			task, AuthorUser) > 0
		if !gone {
			return nil
		}
		c.exec("DELETE FROM messages WHERE task = ? OR log IN (SELECT id FROM log WHERE task = ?)", task, task)
		c.exec("DELETE FROM log WHERE task = ?", task)
		c.exec("DELETE FROM pauses WHERE task = ?", task)
		c.exec("DELETE FROM facts WHERE task = ?", task)
		return nil
	})
	return gone, err
}

// Opened is the session that was opened for a task.
type Opened struct {
	Session string
	Pane    string
	Parent  string
}

// BindSession gives a task the session opened for it, from when on its first message counts as waiting.
func (s *Store) BindSession(ctx context.Context, task int64, o Opened) error {
	return s.tx(ctx, "give a task its session", func(c *conn) error {
		t, ok := c.task(task)
		if !ok {
			return ErrNotFound
		}
		lines := c.lines(task)
		t.Session, t.Pane, t.Parent, t.Opened, t.Stage = o.Session, o.Pane, o.Parent, true, ""
		if _, again := ReopenOf(lines); again {
			t.Stage = Worked(lines)
		}
		c.saveTask(t)
		c.exec("UPDATE messages SET session = ?, pane = ?, created = ? WHERE task = ? AND delivered IS NULL", o.Session, o.Pane, c.now(), task)
		return nil
	})
}

// Bound is the conversation that started in the session of a task.
type Bound struct {
	Conversation string
	Agent        string // the name of the one it is with, "" for that of the task
	Pane         string // for a task whose pane was not known
	Rebrief      Rebrief
	Companions   Companions
}

// BindConversation gives a task that has none, and what waits for it, the conversation that started.
func (s *Store) BindConversation(ctx context.Context, task int64, b Bound) error {
	return s.tx(ctx, "give a task its conversation", func(c *conn) error {
		t, ok := c.task(task)
		if !ok {
			return ErrNotFound
		}
		if b.Agent != "" && t.Conversation == "" {
			c.meets(&t, b.Agent, b.Rebrief)
		}
		c.bind(&t, b.Conversation, b.Pane, b.Companions)
		return nil
	})
}

// meets gives a task the agent that is there, which nobody can say for sure before its conversation is known. The caller
// saves the task.
func (c *conn) meets(t *Task, agent string, rebrief Rebrief) {
	if t.Agent == agent {
		return
	}
	var brief Message
	if rebrief != nil && c.guessed(*t) && c.one(&brief, `SELECT * FROM messages WHERE task = ? AND kind = ? AND log = 0
			AND conversation = '' AND delivered IS NULL`, t.ID, MailJob) {
		// in its place, since it has to be read before what was written to the task since
		c.exec("UPDATE messages SET text = ? WHERE id = ?", rebrief(*t, agent, brief.Text), brief.ID)
	}
	t.Agent = agent
}

// guessed tells whether the agent of a task is only the one that was expected in a session somebody added. A task that
// goes on, or was started again, has its own.
func (c *conn) guessed(t Task) bool {
	if t.Source == "" || t.Conversation != "" {
		return false
	}
	lines := c.lines(t.ID)
	_, again := ReopenOf(lines)
	return !again && len(starts(lines)) <= 1
}

// WithAnother tells whether a caller is where a task is, in its conversation, and that task is known to be with another
// agent than the one named.
func (s *Store) WithAnother(ctx context.Context, by Caller, agent string) (bool, error) {
	if by.Session == "" {
		return false, nil
	}
	var res bool
	err := s.view(ctx, "read the agent of a session", func(c *conn) error {
		found := []Task{}
		// a filed task without a conversation says nothing of who is there now
		c.all(&found, `SELECT * FROM tasks WHERE window = ? AND session = ? AND pane IN (?, '') AND agent NOT IN (?, '')
			AND (conversation = '' AND archived = 0 OR conversation != '' AND conversation = ?)`,
			by.Window, by.Session, by.Pane, agent, by.Conversation)
		res = slices.ContainsFunc(found, func(t Task) bool { return !c.guessed(t) })
		return nil
	})
	return res, err
}

func (c *conn) bind(t *Task, conversation, pane string, with Companions) {
	isNew := t.Conversation == ""
	if isNew {
		t.Conversation, t.Pane = conversation, firstOf(t.Pane, pane)
		c.saveTask(*t)
	}
	c.exec("UPDATE messages SET conversation = ?, session = ?, pane = ? WHERE task = ? AND conversation = ''",
		conversation, t.Session, t.Pane, t.ID)
	if isNew {
		c.introduce(*t, with)
	}
}

// introduce has a companion whose conversation just became known, and each one at work in its window, told of the other.
func (c *conn) introduce(t Task, with Companions) {
	// a conversation that had a task before is no new companion
	if with.Alive == nil || !with.Alive(t) || c.has("SELECT 1 FROM tasks WHERE conversation = ? AND id != ?", t.Conversation, t.ID) {
		return
	}
	others := []Task{}
	c.all(&others, "SELECT * FROM tasks WHERE window = ? AND id != ? AND archived = 0 ORDER BY id", t.Window, t.ID)
	for _, other := range slices.DeleteFunc(others, func(o Task) bool { return !with.Alive(o) }) {
		c.note(t, other, false, with)
		c.note(other, t, true, with)
	}
}

func (c *conn) note(to, about Task, joins bool, with Companions) {
	text, brief := with.Note(to, about, joins)
	c.mailTask(to, Message{Kind: MailNotice, Text: text, Brief: brief, Routes: &about.ID})
}

// IDs are the numbers of these tasks, each once.
func IDs(tasks []Task) []int64 {
	res := make([]int64, 0, len(tasks))
	for _, t := range tasks {
		if !slices.Contains(res, t.ID) {
			res = append(res, t.ID)
		}
	}
	return res
}
