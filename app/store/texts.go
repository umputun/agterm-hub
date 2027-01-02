package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Offer puts a text that names no task under the one it seems meant for, unsent until the user sends it there.
func (s *Store) Offer(ctx context.Context, window string, entry, task int64) error {
	return s.tx(ctx, "offer a text to a task", func(c *conn) error {
		t, ok := c.taskIn(window, task)
		if !ok || t.Archived != 0 && (t.Result == 0 || t.Stage == StageMoved) {
			return refusef("There is no task %d", task)
		}
		if t.Stage == StageHalted {
			return refusef("The user stopped task %d, so ask with say what they want", task)
		}
		e, err := c.typed(window, entry)
		if err != nil {
			return err
		}
		if e.Context == ContextSeparate {
			return ErrSeparate
		}
		c.putUnder(t, e, "", "")
		return nil
	})
}

// putUnder offers a text to a task, with what it is about. With words only that part of it goes, and the entry stays open
// for the rest.
func (c *conn) putUnder(t Task, e Entry, words, about string) {
	if words == "" {
		words = e.Text
		c.settleTyped(e.ID)
	}
	// a question asked after the text was typed is not one it answers
	asked := t.Asked
	if asked >= e.ID {
		asked = 0
	}
	c.addEntry(Entry{
		Window:  t.Window,
		View:    ViewTasks,
		Author:  AuthorUser,
		Kind:    KindText,
		Text:    words,
		Task:    t.ID,
		State:   StateFailed,
		Reason:  ReasonOffered,
		ReplyTo: asked,
		Context: offer(t.BoundTo(c.lines(t.ID)), about),
		Pilot:   e.Pilot,
	})
	t.Archived = 0
	c.saveTask(t)
}

// Forwarding is a text that names no task and goes to the one it is about.
type Forwarding struct {
	Window string
	Entry  int64
	Task   int64
	Words  string // only that part of it goes, and the entry stays open for the rest
	About  string // what the words refer to, which the session cannot know from them
	Brief  string // the instructions for a new session, for a finished task whose session is gone
}

// Forward hands a text to a task as a remark: a question that task has stays open. One for a paused task waits under it
// as an offered one does, since only the user has that go on.
func (s *Store) Forward(ctx context.Context, f Forwarding) error {
	// an empty line ends it in the record
	f.About = strings.Join(slices.DeleteFunc(textLines(f.About), func(line string) bool { return strings.TrimSpace(line) == "" }), "\n")
	return s.tx(ctx, "forward a text to a task", func(c *conn) error {
		t, ok := c.taskIn(f.Window, f.Task)
		if !ok || t.Stage == StageHalted || t.Archived != 0 && (t.Result == 0 || t.Stage == StageMoved) {
			return refusef("There is no task %d", f.Task)
		}
		e, err := c.typed(f.Window, f.Entry)
		if err != nil {
			return err
		}
		if e.Context == ContextSeparate {
			return ErrSeparate
		}
		if t.Result != 0 && (t.Stage == StageMoved || f.Brief == "" && len(c.current(t.caller(), false)) > 0) {
			return RefusedError("Its session is on other work now")
		}
		if err := c.unsent(f.Window, f.Entry, f.Task); err != nil {
			return err
		}
		tell := Entry{
			Window:  f.Window,
			View:    e.View,
			Author:  AuthorSupervisor,
			Kind:    KindText,
			Text:    fmt.Sprintf("Sent to task %d, “%s”.", t.ID, t.Title),
			ReplyTo: f.Entry,
			Context: sentTo(f.Task),
			Chat:    e.Chat,
		}
		if t.Stage == StagePaused {
			c.putUnder(t, e, f.Words, f.About)
			tell.Text = fmt.Sprintf("You paused task %d, “%s”, so this waits there until you send it.", t.ID, t.Title)
			c.addEntry(tell)
			return nil
		}
		words := firstOf(f.Words, e.Text)
		if f.Words == "" {
			c.settleTyped(f.Entry)
		}
		if f.Brief != "" {
			if _, err := c.renew(&t, words, with{about: f.About, brief: f.Brief}); err != nil {
				return err
			}
		} else {
			line := c.addEntry(Entry{
				Window:  f.Window,
				View:    ViewTasks,
				Author:  AuthorUser,
				Kind:    KindText,
				Text:    words,
				Task:    f.Task,
				State:   StateOpen,
				Context: given(f.About, ""),
			})
			c.mailTask(t, Message{Kind: MailForward, Text: words, Log: line})
		}
		c.addEntry(tell)
		// the user looks for what he sent on the page, also at a task that was kept off it. a finished one in its own
		// session is open again once that has the text
		t.Quiet, t.Archived = false, 0
		c.saveTask(t)
		return nil
	})
}

// CanForward refuses a second forward of one entry to one task.
func (s *Store) CanForward(ctx context.Context, window string, entry, task int64) error {
	return s.view(ctx, "look for an earlier forward", func(c *conn) error { return c.unsent(window, entry, task) })
}

func (c *conn) unsent(window string, entry, task int64) error {
	if c.has("SELECT 1 FROM log WHERE window = ? AND author = ? AND reply_to = ? AND context = ?", window, AuthorSupervisor, entry, sentTo(task)) {
		return RefusedError("Its part went to that task before")
	}
	return nil
}

// sentTo is the context of the line that says where a text went.
func sentTo(task int64) string { return fmt.Sprintf("task %d", task) }

// offered is an offered text that still waits.
func (c *conn) offered(window string, id int64) (Entry, error) {
	e, ok := c.entry(window, id)
	if !ok || e.Author != AuthorUser || e.State != StateFailed || e.Reason != ReasonOffered {
		return Entry{}, errNoOffer
	}
	return e, nil
}

// Offered is an offered text the user sends to its task, as he saw that.
type Offered struct {
	Window       string
	Entry        int64
	Conversation string
	Need         int64  // the last question of the task at that time
	Brief        string // the instructions for a new session, for a finished task whose session is gone
	GoesOn       string // what a paused task reads first as it goes on
}

// SendOffered sends an offered text to its task as the answer to the question shown beside it, and returns the id of
// its message.
func (s *Store) SendOffered(ctx context.Context, o Offered) (string, error) {
	var id string
	err := s.tx(ctx, "send an offered text", func(c *conn) error {
		e, err := c.offered(o.Window, o.Entry)
		if err != nil {
			return err
		}
		if _, open := c.openTurn(e.Task); open {
			return errUnseen
		}
		_, about := e.Offered()
		c.exec("DELETE FROM log WHERE id = ?", e.ID)
		id, err = c.reply(Draft{
			Window:       o.Window,
			View:         ViewTasks,
			Text:         e.Text,
			Task:         e.Task,
			Conversation: o.Conversation,
			Need:         o.Need,
		},
			with{about: about, brief: o.Brief, goesOn: o.GoesOn})
		return err
	})
	return id, err
}

// Separate makes a text that was offered to a task new work for the supervisor, once, and returns its entry as that.
func (s *Store) Separate(ctx context.Context, window string, entry int64) (id int64, err error) {
	err = s.tx(ctx, "make an offered text new work", func(c *conn) error {
		e, refused := c.offered(window, entry)
		if refused != nil {
			return refused
		}
		c.exec("DELETE FROM log WHERE id = ?", entry)
		id = c.addEntry(Entry{
			Window:  window,
			View:    ViewTasks,
			Author:  AuthorUser,
			Kind:    KindText,
			Text:    e.Text,
			State:   StateOpen,
			Context: ContextSeparate,
			Pilot:   e.Pilot,
		})
		return nil
	})
	return id, err
}

// DropOffered keeps an offered text as a line that was not sent, once the user says it is dealt with.
func (s *Store) DropOffered(ctx context.Context, window string, entry int64) error {
	return s.tx(ctx, "drop an offered text", func(c *conn) error {
		e, err := c.offered(window, entry)
		if err != nil {
			return err
		}
		c.setEntry(e.ID, StateDropped, e.Reason)
		return nil
	})
}

// TakeBack moves a text of the user that went nowhere into the box it was typed in, when that box is empty, and returns
// what the box then holds. A chat it was all of ends with that, and it goes into the box for a new one. A text the
// supervisor was to place goes into the box for new work. What the text is about stands before it there, where the
// user can change it: a draft has no other place for that, and the last lines of a text are its pictures.
//
// It still answers the question it was written for. Unasked, it moves only while that question waits and nothing else
// was sent since. A likely answer that was picked stays one while its question waits, and no draft keeps it. Of a paused
// task, which shows no question, it is a text like any other.
func (s *Store) TakeBack(ctx context.Context, window string, entry int64, unasked bool) (Draft, error) {
	var res Draft
	err := s.tx(ctx, "take a text back", func(c *conn) error {
		e, ok := c.entry(window, entry)
		if !ok || e.Author != AuthorUser || e.State != StateFailed || e.Reason == ReasonOffered || e.Task != 0 && c.gave(e) {
			return errNoOffer
		}
		box, err := c.boxFor(e)
		if err != nil {
			return err
		}
		t, there := c.task(e.Task)
		waits := there && t.Need == e.ReplyTo
		if unasked && (e.ReplyTo == 0 || !waits ||
			c.has("SELECT 1 FROM log WHERE task = ? AND author = ? AND id > ? AND reason != ?", e.Task, AuthorUser, entry, ReasonOffered)) {
			return errNoOffer
		}
		about, _ := e.given()
		res = Draft{Window: window, View: box.View, Text: joined(about, e.Text), Task: e.Task, Chat: box.Chat}
		if there {
			lines := c.lines(e.Task)
			res.Conversation = t.BoundTo(lines)
			// what went to the session before keeps its conversation, so it is not for the new one until it was seen there
			if left, gone := leftSince(lines, entry); gone {
				res.Conversation = left
			}
			res.Need, res.Picked = e.ReplyTo, waits && e.Context == ContextPick && t.Stage != StagePaused
		}
		if !res.Picked {
			if err := c.saveDraft(res); err != nil {
				return err
			}
		}
		c.exec("DELETE FROM messages WHERE log = ?", entry)
		c.exec("DELETE FROM log WHERE id = ?", entry)
		return nil
	})
	if err != nil {
		return Draft{}, err
	}
	return res, nil
}

// boxFor is the empty box a text goes back into.
func (c *conn) boxFor(e Entry) (Box, error) {
	res := Box{Window: e.Window, View: e.View, Chat: e.Chat, Task: e.Task}
	if e.View == ViewAsked {
		res.View = ViewChat
	}
	if e.Chat != 0 {
		if err := c.listed(e.Window, e.Chat); err != nil {
			return Box{}, err
		}
		if !c.has("SELECT 1 FROM log WHERE chat = ? AND id != ?", e.Chat, e.ID) {
			res.Chat = 0
		}
	}
	if strings.TrimSpace(c.draft(res).Text) == "" {
		return res, nil
	}
	which := ""
	if res.Chat != e.Chat {
		which = "for a new chat "
	}
	return Box{}, refusef("The box %sholds another text: send or clear it first", which)
}

// gave is whether the entry is the text its task began with, which the task keeps to start again from.
func (c *conn) gave(e Entry) bool { return began(c.lines(e.Task)).ID == e.ID }

// Reply sends the draft's text to the task it answers, empties the box of that task and returns the id of the message.
// It is refused once the task is not as it was when the text was begun. goesOn is what the session of a paused task
// reads first, which goes on with this text.
func (s *Store) Reply(ctx context.Context, d Draft, goesOn string) (string, error) {
	var id string
	err := s.tx(ctx, "reply to a task", func(c *conn) (err error) {
		if id, err = c.reply(d, with{goesOn: goesOn}); err != nil {
			return err
		}
		return c.empty(d.Box())
	})
	return id, err
}

// with is what goes to a session beside a text of the user.
type with struct {
	about  string // what the words refer to
	brief  string // the instructions for a new session
	goesOn string // what the session of a paused task reads first
}

// reply writes a text for a task that still is as it was when the text was begun, and returns the id of the message.
// With brief the task is a finished one whose session is gone, and a new session gets the text with it. One for a
// session that is still starting waits for its conversation, as the text the task began with does.
func (c *conn) reply(d Draft, w with) (string, error) {
	t, ok := c.taskIn(d.Window, d.Task)
	if err := c.takes(t, ok, d); err != nil {
		return "", err
	}
	if w.brief != "" {
		return c.renew(&t, d.Text, w)
	}
	if t.Result != 0 && len(c.current(t.caller(), false)) > 0 {
		return "", RefusedError(ReasonBusy)
	}
	if t.Stage == StagePaused {
		c.goOn(&t, w.goesOn)
	}
	// after a remark it can have asked more than the question on the page
	if _, open := c.openTurn(t.ID); open && t.Need != 0 {
		return "", errUnseen
	}
	how := given(w.about, "")
	if d.Picked {
		how = ContextPick
	}
	line := c.addEntry(Entry{
		Window:  d.Window,
		View:    ViewTasks,
		Author:  AuthorUser,
		Kind:    KindText,
		Text:    d.Text,
		Task:    t.ID,
		ReplyTo: d.Need,
		State:   StateOpen,
		Context: how,
	})
	id := c.mailTask(t, Message{Kind: MailUser, Text: d.Text, Log: line, Need: d.Need})
	c.closeTurns(t.ID)
	t.Archived = 0
	c.saveTask(t)
	return id, nil
}

// takes refuses a text for a task that is not as it was when the text was begun.
func (c *conn) takes(t Task, there bool, d Draft) error {
	switch {
	case there && t.Conversation == NeverStarted:
		return RefusedError(ReasonUnstarted)
	case !there || !t.Fits(d.Conversation, c.lines(t.ID)):
		return RefusedError("That conversation ended")
	case t.Stage == StageHalted:
		return RefusedError(TextHalted)
	case t.Result != 0 && t.Stage == StageMoved:
		return RefusedError("Another session took this work over, so start it as a new task")
	case t.Asked != d.Need:
		return RefusedError("The task has a new question")
	case d.Picked && t.Need == 0:
		return RefusedError("The question went away")
	case d.Picked && c.piloted(t):
		return RefusedError("Autopilot answered it already")
	case d.Picked && c.has("SELECT 1 FROM log WHERE task = ? AND author = ? AND state = ? AND reply_to = ?", t.ID, AuthorProgram, StateOpen, t.Need):
		return errAnswered
	}
	return nil
}

// renew has a finished task go on from a text of the user in a session still to be opened, and returns the id of the
// message for it.
func (c *conn) renew(t *Task, text string, w with) (string, error) {
	if t.Result == 0 {
		return "", RefusedError("The task went on meanwhile")
	}
	session, conversation := t.Session, t.Conversation
	c.vacate(t, 0)
	line := c.addEntry(Entry{
		Window:  t.Window,
		View:    ViewTasks,
		Author:  AuthorUser,
		Kind:    KindText,
		Text:    text,
		Task:    t.ID,
		State:   StateOpen,
		Context: given(w.about, w.brief),
	})
	c.addEntry(Entry{
		Window:  t.Window,
		View:    ViewTasks,
		Author:  AuthorServer,
		Kind:    KindRenewed,
		Task:    t.ID,
		ReplyTo: line,
		Context: session + " " + conversation,
	})
	// one that was added is from here on a task of the page, in a session the page opens
	t.Source, t.Quiet, t.Archived = "", false, 0
	c.saveTask(*t)
	return c.mailTask(*t, Message{
		Kind:  MailUser,
		Text:  text,
		Brief: joined(w.about, w.brief),
		Log:   line,
		Need:  t.Asked,
	}), nil
}
