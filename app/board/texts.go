package board

import (
	"context"
	"fmt"
	"slices"
	"strings"

	log "github.com/go-pkgz/lgr"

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
	errReviewOpen = store.RefusedError("A review page waits for you there")
	errOtherAgent = store.RefusedError("Its other agent waits for you there")
	errPanelOpen  = store.RefusedError("A panel open in its session waits for you there")
	reportShown   = 300 // how much of a result the supervisor gets with a text typed at its task
)

// SaveImage keeps a pasted picture and returns the path a text names it by.
func (w *Window) SaveImage(_ context.Context, data []byte) (string, error) {
	path, err := w.Images.Save(data)
	if err != nil {
		return "", err //nolint:wrapcheck // words for the user
	}
	return path, nil
}

// Send takes what the user typed: a reply goes to its task, one at a finished task whose session closed and all else to
// the supervisor. It returns the line of a text for the supervisor, an empty one for a reply.
func (w *Window) Send(ctx context.Context, req Send) (store.Entry, error) {
	if err := checkText(req.Text); err != nil {
		return store.Entry{}, err
	}
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.again(ctx)
	req.Window = w.id
	if req.Task > 0 {
		id, err := w.reply(ctx, req)
		if err != nil {
			return store.Entry{}, err
		}
		return w.entry(ctx, id)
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
	id, err := w.toSupervisor(ctx, e, req.Draft)
	if err != nil {
		return store.Entry{}, err
	}
	return w.entry(ctx, id)
}

// checkText refuses a text that no session can get.
func checkText(text string) error {
	switch {
	case strings.TrimSpace(text) == "":
		return store.RefusedError("Nothing to send")
	case len(text) > textMax:
		return store.RefusedError("The message is over 64 KB")
	}
	return nil
}

// toSupervisor records a text the supervisor is to deal with, and empties the box it was typed in.
func (w *Window) toSupervisor(ctx context.Context, e store.Entry, from store.Draft) (int64, error) {
	e.Window, e.Author, e.Kind, e.State = w.id, store.AuthorUser, store.KindText, store.StateOpen
	box := from.Box()
	id, err := w.Store.Add(ctx, e, &box)
	if err != nil {
		return 0, fmt.Errorf("record the text: %w", err)
	}
	return id, nil
}

// reply sends a text to the task it was typed at. It returns the entry of one that went to the supervisor, 0 for others.
func (w *Window) reply(ctx context.Context, req Send) (int64, error) {
	t, l, err := w.taskNow(ctx, req.Task)
	if err != nil {
		return 0, err
	}
	d := req.Draft
	switch {
	case moved(t):
		return w.replyMoved(ctx, t, req)
	case req.After > 0:
		return 0, errNotMoved
	case w.closed(t, l):
		return w.replyClosed(ctx, t, d)
	}
	waits, err := w.begins(t, l)
	if err != nil {
		return 0, err
	}
	if waits {
		_, err = w.Store.Reply(ctx, d, w.Words.Resumed())
		return 0, w.replied(err)
	}
	if t.Need > 0 {
		if err := w.unseen(ctx, t, l); err != nil {
			return 0, err
		}
	}
	return 0, w.goes(ctx, t, l, func() (string, error) { return w.Store.Reply(ctx, d, "") })
}

// goes sends a text of the user to a session that can take it now. The record decides at the end, since a task can move on
// meanwhile.
func (w *Window) goes(ctx context.Context, t store.Task, l *look, write func() (string, error)) error {
	if err := w.uncovered(ctx, t, l); err != nil {
		return err
	}
	if err := w.accept(ctx, t, l, true); err != nil {
		return err
	}
	if err := w.keepWords(ctx, t, l); err != nil {
		return err
	}
	// the round right after it delivers it, after what waited there before
	_, err := write()
	return w.replied(err)
}

// replied passes on what the record refused in words for the user.
func (w *Window) replied(err error) error {
	if err == nil || isRefused(err) {
		return err
	}
	return fmt.Errorf("record the text: %w", err)
}

// replyMoved makes new work of a text at a task another session took over. That session is not the one to ask any more.
func (w *Window) replyMoved(ctx context.Context, t store.Task, req Send) (int64, error) {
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
	return w.toSupervisor(ctx, store.Entry{View: store.ViewTasks, Text: req.Text, Context: about, Pilot: req.Pilot}, req.Draft)
}

// replyClosed has the supervisor place a text at a finished task whose session closed. What it says decides whether it
// goes on with that work, since the user can have left the task open for hours.
func (w *Window) replyClosed(ctx context.Context, t store.Task, d store.Draft) (int64, error) {
	lines, err := w.Store.Lines(ctx, w.id, t.ID)
	if err != nil {
		return 0, fmt.Errorf("read the lines of task %d: %w", t.ID, err)
	}
	switch {
	case d.Picked:
		return 0, errWentAway
	case !t.Fits(d.Conversation, lines):
		return 0, errEnded
	case d.Need != t.Asked:
		return 0, errNewAsk
	}
	about := fmt.Sprintf("It was typed with task %d, %s in %s, open, which is finished and whose session has closed. Its result:\n%s\n\nThe words:",
		t.ID, t.Title, t.Project, words.Quoted(shorten(t.Line, reportShown)))
	return w.toSupervisor(ctx, store.Entry{View: store.ViewTasks, Text: d.Text, Context: about}, d)
}

// shorten puts a text on one line and cuts it between two words.
func shorten(s string, size int) string {
	all := strings.Fields(s)
	res := ""
	for i, word := range all {
		next := strings.TrimSpace(res + " " + word)
		room := size
		if i < len(all)-1 {
			room -= len(" ...")
		}
		if len([]rune(next)) > room {
			return strings.TrimSpace(res + " ...")
		}
		res = next
	}
	return res
}

// begins tells whether the session of a task is still to come or its Claude to start, so that a text waits for it in the
// record. For a paused task the text brings one.
func (w *Window) begins(t store.Task, l *look) (bool, error) {
	if t.Stage == store.StagePaused {
		return true, nil
	}
	gone := t.Conversation == "" && (t.Stage == store.StageStopped || t.Session != "" && l.sessions[t.Session] == nil)
	if t.Conversation == store.NeverStarted || gone {
		return false, store.RefusedError(store.ReasonUnstarted)
	}
	return t.Conversation == "", nil
}

// unseen refuses a text while its session has said something at the end of a turn that the page does not show yet.
func (w *Window) unseen(ctx context.Context, t store.Task, l *look) error {
	some, err := w.recordEnded(ctx, t, l, true)
	if err == nil && some {
		return errUnseen
	}
	return err
}

// uncovered refuses a text while the page shows something else to answer there than the task's question.
func (w *Window) uncovered(ctx context.Context, t store.Task, l *look) error {
	w.hold(ctx, t.Session, l)
	s := l.sessions[t.Session]
	panel := false
	if s != nil {
		// the row is from the last round, and the panel can have closed since
		_, open := w.panelOf(s)
		panel = open && slices.ContainsFunc(w.rows, func(r *Row) bool { return r.ID == t.ID && r.Panel })
	}
	if first := w.firstReview(ctx, s); first != nil && (t.Need == 0 && !panel || !first.Aside()) {
		return errReviewOpen
	}
	if s != nil && t.Need > 0 && s.Status == statusBlocked && s.StatusPane == right {
		return errOtherAgent
	}
	if t.Need > 0 && panel {
		if _, page := w.pageOf(s); page {
			return errWaitsThere
		}
		return errPanelOpen
	}
	return nil
}

// keepWords keeps what the session said since the last round, which has no place in the conversation once a later text is
// there.
func (w *Window) keepWords(ctx context.Context, t store.Task, l *look) error {
	r, err := w.rowNow(ctx, t, l, false)
	if err != nil {
		return err
	}
	return w.keepSaid(ctx, t, r)
}

// keepSaid keeps what a row says of the session's words, the older first, since a line that a later one passed is left
// out.
func (w *Window) keepSaid(ctx context.Context, t store.Task, r *Row) error {
	for _, said := range []*Said{r.Now, r.unanswered} {
		if said == nil {
			continue
		}
		if err := w.Store.KeepSaid(ctx, t, said.Text, said.At); err != nil {
			return fmt.Errorf("keep what the session of task %d said: %w", t.ID, err)
		}
	}
	return nil
}

// SaveDraft keeps an unsent text, and deletes the pictures that nothing names any more.
func (w *Window) SaveDraft(ctx context.Context, d store.Draft) error {
	d.Window = w.id
	before, err := w.Store.Draft(ctx, d.Box())
	if err != nil {
		return fmt.Errorf("read the unsent text: %w", err)
	}
	return w.tidied(ctx, before.Text, d.Text, func() error {
		// the task of the box can be ending, which an unsent text would stop half way
		defer w.holdDrafts()()
		if err := w.Store.SaveDraft(ctx, d); err != nil {
			return fmt.Errorf("keep the unsent text: %w", err)
		}
		return nil
	})
}

// tidied does a write after which a picture can have no text that names it, and deletes those.
func (w *Window) tidied(ctx context.Context, before, after string, write func() error) error {
	if !w.Images.Drops(before, after) {
		return write()
	}
	// without a round or a send in between, whose new text could name the same picture
	w.busy.Lock()
	defer w.busy.Unlock()
	had, err := w.Store.Texts(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read the texts: %w", err)
	}
	if err = write(); err != nil {
		return err
	}
	has, err := w.Store.Texts(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read the texts: %w", err)
	}
	if err := w.Images.Tidy(had, has); err != nil {
		// the write is done, and must not be reported as failed
		log.Printf("[WARN] pictures of no text are left: %v", err)
	}
	return nil
}

// TakeBack puts a text that went nowhere back into its box, and returns the draft it is now.
func (w *Window) TakeBack(ctx context.Context, entry int64, unasked bool) (store.Draft, error) {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.again(ctx)
	line, err := w.entry(ctx, entry)
	if err != nil {
		return store.Draft{}, err
	}
	d, err := w.Store.TakeBack(ctx, w.id, entry, unasked)
	if err != nil {
		return d, w.replied(err)
	}
	// the button beside the box says it again, since no draft keeps it
	d.Pilot = line.Pilot
	return d, nil
}

// SendOffered sends a text the supervisor offered to a task there.
func (w *Window) SendOffered(ctx context.Context, entry int64, conversation string, need int64) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.again(ctx)
	line, err := w.entry(ctx, entry)
	if err != nil {
		return err
	}
	if line.ID == 0 {
		return store.RefusedError("That text is not waiting any more")
	}
	t, l, err := w.taskNow(ctx, line.Task)
	if err != nil {
		return err
	}
	o := store.Offered{Window: w.id, Entry: entry, Conversation: conversation, Need: need}
	switch {
	case moved(t):
		return errTakenOffer
	case w.closed(t, l):
		o.Brief = w.Words.Continues()
		_, err = w.Store.SendOffered(ctx, o)
		return w.replied(err)
	}
	waits, err := w.begins(t, l)
	if err != nil {
		return err
	}
	if waits {
		o.GoesOn = w.Words.Resumed()
		_, err := w.Store.SendOffered(ctx, o)
		return w.replied(err)
	}
	if on, err := w.wentOn(t); err != nil || on {
		if err == nil {
			err = errWentOn
		}
		return err
	}
	if err := w.unseen(ctx, t, l); err != nil {
		return err
	}
	return w.goes(ctx, t, l, func() (string, error) { return w.Store.SendOffered(ctx, o) })
}

// wentOn tells whether the user typed in a finished task's session since its result, or can have.
func (w *Window) wentOn(t store.Task) (bool, error) {
	if t.Result == 0 {
		return false, nil
	}
	turn, err := w.turn(w.Hooks.Log(t.Pane), true)
	if err != nil {
		return false, err
	}
	at := filing{t.ID, t.Result}
	if max(turn.LastTyped().At, turn.Since) > t.Reported {
		w.his[at] = true
	}
	return w.his[at], nil
}

// Separate has a text the supervisor offered to a task started as new work, and returns its entry as that.
func (w *Window) Separate(ctx context.Context, entry int64) (int64, error) {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.again(ctx)
	id, err := w.Store.Separate(ctx, w.id, entry)
	return id, w.replied(err)
}

// DropOffered takes a text the supervisor offered off the list, unsent.
func (w *Window) DropOffered(ctx context.Context, entry int64) error {
	return w.write(ctx, func() error { return w.Store.DropOffered(ctx, w.id, entry) })
}

// write is one change of the record the user made, with a round after it.
func (w *Window) write(ctx context.Context, what func() error) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.again(ctx)
	return w.replied(what())
}

// HideSaid takes what stands over the box in Tasks away.
func (w *Window) HideSaid(ctx context.Context, entry int64) error {
	return w.replied(w.Store.HideSaid(ctx, w.id, entry))
}

// SeeChat keeps how far the user has read a chat.
func (w *Window) SeeChat(ctx context.Context, chat, line int64) error {
	return w.replied(w.Store.SeeChat(ctx, w.id, chat, line))
}

// ClearChat takes a chat out of every list for good.
func (w *Window) ClearChat(ctx context.Context, chat int64) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	if err := w.Store.ClearChat(ctx, w.id, chat); err != nil {
		return w.replied(err)
	}
	return w.showLight(ctx)
}

// See keeps how far the user has read a task.
func (w *Window) See(ctx context.Context, task, line int64) error {
	t, err := w.task(ctx, task)
	if err != nil {
		return err
	}
	return w.replied(w.Store.See(ctx, w.id, t.ID, line))
}
