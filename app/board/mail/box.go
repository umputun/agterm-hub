package mail

import (
	"context"
	"fmt"
	"strings"

	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	errWentAway   = store.RefusedError("The question went away")
	errNewAsk     = store.RefusedError("The task has a new question")
	errNotMoved   = store.RefusedError("This task is not with another session any more. Enter now sends your text to it")
	errTaken      = store.RefusedError("Another session took this work over. Enter now starts your text as a new task")
	errMovedOn    = store.RefusedError("The task moved on since you began this. Enter now starts your text as a new task")
	errTakenOffer = store.RefusedError("Another session took this work over, so start it as a new task")
	errWentOn     = store.RefusedError("You went on with something else in its session, so start it as a new task")
	errUnseen     = store.RefusedError("It said something that is not on the page yet. Press again once you see it")
	reportShown   = 300      // how much of a result the supervisor gets with a text typed at its task
	textMax       = 64 << 10 // bytes of one text of the user
)

// BoxStore is the part of the record that Box needs.
type BoxStore interface {
	SeeChat(ctx context.Context, window string, chat, line int64) error
	ClearChat(ctx context.Context, window string, chat int64) error
	Lines(ctx context.Context, window string, task int64) ([]store.Entry, error)
	Add(ctx context.Context, e store.Entry, from *store.Box) (int64, error)
	HideSaid(ctx context.Context, window string, entry int64) error
	Listed(ctx context.Context, window string, id int64) (store.Task, error)
	See(ctx context.Context, window string, task, line int64) error
	SendOffered(ctx context.Context, o store.Offered) (string, error)
	Separate(ctx context.Context, window string, entry int64) (id int64, err error)
	DropOffered(ctx context.Context, window string, entry int64) error
	TakeBack(ctx context.Context, window string, entry int64, unasked bool) (store.Draft, error)
	Reply(ctx context.Context, d store.Draft, goesOn string) (string, error)
}

// BoxParams is what a Box needs.
type BoxParams struct {
	Hub      store.Hub
	Store    BoxStore
	Live     *live.Reader
	Rows     *rows.Maker
	Delivery *Delivery
	Talk     *Talk
	Board    Board
	// Words are the texts as the agent of this name reads them
	Words func(agent string) *words.Words
}

// Box takes what the user typed, and what they do with a text that was offered, said or not delivered.
type Box struct{ p BoxParams }

// NewBox makes a Box.
func NewBox(p BoxParams) *Box { return &Box{p: p} }

// Send is a text the user sends from a box.
type Send struct {
	store.Draft
	After    int64 `json:"after"`    // the result of moved work the text goes on from
	Separate bool  `json:"separate"` // a new task, whatever is open
}

// Send takes what the user typed: a reply goes to its task, one at a finished task whose session closed and all else to
// the supervisor. It returns the line of a text for the supervisor, an empty one for a reply.
func (b *Box) Send(ctx context.Context, req Send) (store.Entry, error) {
	if err := CheckText(req.Text); err != nil {
		return store.Entry{}, err
	}
	b.p.Board.Lock()
	defer b.p.Board.Unlock()
	defer b.p.Board.Again(ctx)
	req.Window = b.p.Hub.Window
	if req.Task > 0 {
		id, err := b.reply(ctx, req)
		if err != nil {
			return store.Entry{}, err
		}
		return b.p.Talk.Entry(ctx, id)
	}
	view := req.View
	if view == store.ViewAttention {
		// what is typed over the list of a forge is for the supervisor as in Tasks
		view = store.ViewTasks
	}
	e := store.Entry{View: view, Text: req.Text, Chat: req.Chat, Pilot: req.Pilot}
	if req.Separate {
		e.Context = store.ContextSeparate
	}
	id, err := b.ToSupervisor(ctx, e, req.Draft)
	if err != nil {
		return store.Entry{}, err
	}
	return b.p.Talk.Entry(ctx, id)
}

// CheckText refuses a text that no session can get.
func CheckText(text string) error {
	switch {
	case strings.TrimSpace(text) == "":
		return store.RefusedError("Nothing to send")
	case len(text) > textMax:
		return store.RefusedError("The message is over 64 KB")
	}
	return nil
}

// ToSupervisor records a text the supervisor is to deal with, and empties the box it was typed in.
func (b *Box) ToSupervisor(ctx context.Context, e store.Entry, from store.Draft) (int64, error) {
	e.Window, e.Author, e.Kind, e.State = b.p.Hub.Window, store.AuthorUser, store.KindText, store.StateOpen
	box := from.Box()
	id, err := b.p.Store.Add(ctx, e, &box)
	if err != nil {
		return 0, fmt.Errorf("record the text: %w", err)
	}
	return id, nil
}

// reply sends a text to the task it was typed at. It returns the entry of one that went to the supervisor, 0 for others.
func (b *Box) reply(ctx context.Context, req Send) (int64, error) {
	t, l, err := b.p.Rows.TaskNow(ctx, req.Task)
	if err != nil {
		return 0, err
	}
	d := req.Draft
	switch {
	case t.Moved():
		return b.replyMoved(ctx, t, req)
	case req.After > 0:
		return 0, errNotMoved
	case b.p.Live.Closed(t, l):
		return b.replyClosed(ctx, t, d)
	}
	waits, err := b.begins(t, l)
	if err != nil {
		return 0, err
	}
	if waits {
		_, err = b.p.Store.Reply(ctx, d, b.p.Words(t.Agent).Resumed())
		return 0, store.ForUser(err)
	}
	if t.Need > 0 {
		if err := b.unseen(ctx, t, l); err != nil {
			return 0, err
		}
	}
	return 0, b.goes(ctx, t, l, func() (string, error) { return b.p.Store.Reply(ctx, d, "") })
}

// goes sends a text of the user to a session that can take it now. The record decides at the end, since a task can move on
// meanwhile.
func (b *Box) goes(ctx context.Context, t store.Task, l *live.Look, write func() (string, error)) error {
	if err := b.p.Delivery.Uncovered(ctx, t, l); err != nil {
		return err
	}
	if err := b.p.Live.Accept(ctx, t, l, true); err != nil {
		return err
	}
	if err := b.p.Delivery.KeepWords(ctx, t, l); err != nil {
		return err
	}
	// the round right after it delivers it, after what waited there before
	_, err := write()
	return store.ForUser(err)
}

// replyMoved makes new work of a text at a task another session took over. That session is not the one to ask any more.
func (b *Box) replyMoved(ctx context.Context, t store.Task, req Send) (int64, error) {
	switch {
	case req.Picked:
		return 0, errWentAway
	case req.After != t.Result:
		return 0, errTaken
	case req.Conversation != t.Conversation || req.Need != t.Asked:
		return 0, errMovedOn
	}
	about := fmt.Sprintf("It follows task %d, %s in %s, which is not done: another session took it over. The one that had it said:\n%s",
		t.ID, t.Title, t.Project, words.Quoted(t.Line))
	return b.ToSupervisor(ctx, store.Entry{
		View:    store.ViewTasks,
		Text:    req.Text,
		Context: about,
		Pilot:   req.Pilot,
	}, req.Draft)
}

// replyClosed has the supervisor place a text at a finished task whose session closed. What it says decides whether it
// goes on with that work, since the user can have left the task open for hours.
func (b *Box) replyClosed(ctx context.Context, t store.Task, d store.Draft) (int64, error) {
	lines, err := b.p.Store.Lines(ctx, b.p.Hub.Window, t.ID)
	if err != nil {
		return 0, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	switch {
	case d.Picked:
		return 0, errWentAway
	case !t.Fits(d.Conversation, lines):
		return 0, live.ErrEnded
	case d.Need != t.Asked:
		return 0, errNewAsk
	}
	about := fmt.Sprintf("It was typed with task %d, %s in %s, open, which is finished and whose session has closed. Its result:\n%s\n\nThe words:",
		t.ID, t.Title, t.Project, words.Quoted(words.Shorten(t.Line, reportShown)))
	return b.ToSupervisor(ctx, store.Entry{View: store.ViewTasks, Text: d.Text, Context: about}, d)
}

// begins tells whether the session of a task is still to come or its agent to start, so that a text waits for it in the
// record. For a paused task the text brings one.
func (b *Box) begins(t store.Task, l *live.Look) (bool, error) {
	if t.Stage == store.StagePaused {
		return true, nil
	}
	gone := t.Conversation == "" && (t.Stage == store.StageStopped || t.Session != "" && l.Sessions[t.Session] == nil)
	if t.Conversation == store.NeverStarted || gone {
		return false, store.RefusedError(store.ReasonUnstarted)
	}
	return t.Conversation == "", nil
}

// unseen refuses a text while its session has said something at the end of a turn that the page does not show yet.
func (b *Box) unseen(ctx context.Context, t store.Task, l *live.Look) error {
	some, err := b.p.Delivery.RecordEnded(ctx, t, l, true)
	if err == nil && some {
		return errUnseen
	}
	return err
}

// TakeBack puts a text that went nowhere back into its box, and returns the draft it is now.
func (b *Box) TakeBack(ctx context.Context, entry int64, unasked bool) (store.Draft, error) {
	b.p.Board.Lock()
	defer b.p.Board.Unlock()
	defer b.p.Board.Again(ctx)
	line, err := b.p.Talk.Entry(ctx, entry)
	if err != nil {
		return store.Draft{}, err
	}
	d, err := b.p.Store.TakeBack(ctx, b.p.Hub.Window, entry, unasked)
	if err != nil {
		return d, store.ForUser(err)
	}
	// the button beside the box says it again, since no draft keeps it
	d.Pilot = line.Pilot
	return d, nil
}

// SendOffered sends a text the supervisor offered to a task there.
func (b *Box) SendOffered(ctx context.Context, entry int64, conversation string, need int64) error {
	b.p.Board.Lock()
	defer b.p.Board.Unlock()
	defer b.p.Board.Again(ctx)
	line, err := b.p.Talk.Entry(ctx, entry)
	if err != nil {
		return err
	}
	if line.ID == 0 {
		return store.RefusedError("That text is not waiting any more")
	}
	t, l, err := b.p.Rows.TaskNow(ctx, line.Task)
	if err != nil {
		return err
	}
	o := store.Offered{Window: b.p.Hub.Window, Entry: entry, Conversation: conversation, Need: need}
	switch {
	case t.Moved():
		return errTakenOffer
	case b.p.Live.Closed(t, l):
		o.Brief = b.p.Words(t.Agent).Continues()
		_, err = b.p.Store.SendOffered(ctx, o)
		return store.ForUser(err)
	}
	waits, err := b.begins(t, l)
	if err != nil {
		return err
	}
	if waits {
		o.GoesOn = b.p.Words(t.Agent).Resumed()
		_, err := b.p.Store.SendOffered(ctx, o)
		return store.ForUser(err)
	}
	if on, err := b.p.Live.WentOn(t); err != nil || on {
		if err == nil {
			err = errWentOn
		}
		return err
	}
	if err := b.unseen(ctx, t, l); err != nil {
		return err
	}
	return b.goes(ctx, t, l, func() (string, error) { return b.p.Store.SendOffered(ctx, o) })
}

// Separate has a text the supervisor offered to a task started as new work, and returns its entry as that.
func (b *Box) Separate(ctx context.Context, entry int64) (int64, error) {
	b.p.Board.Lock()
	defer b.p.Board.Unlock()
	defer b.p.Board.Again(ctx)
	id, err := b.p.Store.Separate(ctx, b.p.Hub.Window, entry)
	return id, store.ForUser(err)
}

// DropOffered takes a text the supervisor offered off the list, unsent.
func (b *Box) DropOffered(ctx context.Context, entry int64) error {
	b.p.Board.Lock()
	defer b.p.Board.Unlock()
	defer b.p.Board.Again(ctx)
	return store.ForUser(b.p.Store.DropOffered(ctx, b.p.Hub.Window, entry))
}

// HideSaid takes what stands over the box in Tasks away.
func (b *Box) HideSaid(ctx context.Context, entry int64) error {
	return store.ForUser(b.p.Store.HideSaid(ctx, b.p.Hub.Window, entry))
}

// SeeChat keeps how far the user has read a chat.
func (b *Box) SeeChat(ctx context.Context, chat, line int64) error {
	return store.ForUser(b.p.Store.SeeChat(ctx, b.p.Hub.Window, chat, line))
}

// ClearChat takes a chat out of every list for good.
func (b *Box) ClearChat(ctx context.Context, chat int64) error {
	b.p.Board.Lock()
	defer b.p.Board.Unlock()
	if err := b.p.Store.ClearChat(ctx, b.p.Hub.Window, chat); err != nil {
		return store.ForUser(err)
	}
	return b.p.Board.ShowLight(ctx)
}

// See keeps how far the user has read a task.
func (b *Box) See(ctx context.Context, task, line int64) error {
	t, err := b.p.Store.Listed(ctx, b.p.Hub.Window, task)
	if err != nil {
		return err
	}
	return store.ForUser(b.p.Store.See(ctx, b.p.Hub.Window, t.ID, line))
}
