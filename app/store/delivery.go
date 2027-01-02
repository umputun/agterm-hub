package store

import (
	"context"
	"slices"
	"sync"
)

// Delivery is the mail one hook shows to its session, from Claim until Commit or Release. Until then nobody else gets
// it, and a write that would take it back waits, so a hook has to end it within seconds, whatever became of it.
type Delivery struct {
	Letters []Letter
	store   *Store
}

// Letter is one message with what goes with it.
type Letter struct {
	Message
	Missed *Missed // the text its session was to begin with and never got, for the first text it reads after that
}

// Missed is the text a session was to begin with and never got.
type Missed struct {
	Text    string
	Program bool   // a program wrote it, not the user
	Again   bool   // another session worked on the task before
	Later   Later  // what that session got after it
	Brief   string // the instructions that went with it
	line    int64
}

// Claim takes the messages that wait for a conversation and were let out, oldest first. There are none while another hook of
// that pane has its mail, so a caller that waits for mail asks again once that one is through. A reply, or an
// automatic answer, from before the task asked something new fails here for good. A forwarded remark answers
// nothing and still goes. A note goes only while both of its companions are at work, and of several the first
// is whole and the others have their short form.
func (s *Store) Claim(ctx context.Context, to Address) (*Delivery, error) {
	res := &Delivery{Letters: []Letter{}, store: s}
	const waiting = "FROM messages WHERE session = ? AND pane = ? AND conversation = ? AND delivered IS NULL AND out = 1"
	// a hook asks after every tool, and mostly there is nothing
	some, err := recall(ctx, s, keyOf("waiting", to), func(c *conn) bool {
		return c.has("SELECT 1 "+waiting, to.Session, to.Pane, to.Conversation)
	})
	if err != nil || !some {
		return res, err
	}
	err = s.tx(ctx, "claim the mail of a session", func(c *conn) error {
		found := []Message{}
		c.all(&found, "SELECT * "+waiting+" ORDER BY rowid", to.Session, to.Pane, to.Conversation)
		for _, m := range found {
			if c.shown(m.ID) {
				return nil
			}
		}
		b := batch{conn: c}
		for _, m := range found {
			if letter, ok := b.letter(m); ok {
				res.Letters = append(res.Letters, letter)
			}
		}
		if c.err == nil {
			s.claims.take(res.ids())
		}
		return nil
	})
	if err != nil {
		s.claims.free(res.ids())
		return &Delivery{Letters: []Letter{}, store: s}, err
	}
	return res, nil
}

// Commit records the messages with these ids as delivered and gives the rest back.
func (d *Delivery) Commit(ctx context.Context, shown ...string) error {
	defer d.Release()
	return d.store.tx(ctx, "record a delivery", func(c *conn) error {
		for _, letter := range d.Letters {
			for _, id := range shown {
				if id == letter.ID {
					c.deliver(letter)
				}
			}
		}
		return nil
	})
}

// Release gives back every message that was not committed. After Commit it does nothing.
func (d *Delivery) Release() {
	d.store.claims.free(d.ids())
	d.Letters = []Letter{}
}

func (d *Delivery) ids() []string {
	res := make([]string, 0, len(d.Letters))
	for _, letter := range d.Letters {
		res = append(res, letter.ID)
	}
	return res
}

// batch is what the messages of one delivery have to know of each other.
type batch struct {
	*conn
	reopens    int64          // the finished task it opens again: its conversation works on one at a time
	introduced bool           // it has a whole note
	brought    map[int64]bool // the failed first texts it brings
}

// letter is a message as it can be shown, false for one that cannot go now or failed.
func (b *batch) letter(m Message) (Letter, bool) {
	res := Letter{Message: m}
	if m.Task == nil {
		return res, true
	}
	t, ok := b.task(*m.Task)
	// an automatic answer goes only while its question waits, which can have been answered in the session
	if !ok || (m.Kind == MailUser || m.Kind == MailPilot) && t.Asked != m.Need || m.Kind == MailPilot && t.Need != m.Need {
		b.fail(m.ID, ReasonStale)
		return Letter{}, false
	}
	if m.Kind == MailNotice {
		return b.notice(res, t)
	}
	if m.Kind == MailProgram {
		return b.program(res, t)
	}
	if m.Kind == MailNews {
		// the board takes back one for a task that ended
		return res, t.goesOn()
	}
	if !m.byUser() {
		return res, true
	}
	if t.Result != 0 {
		if b.reopens != 0 && b.reopens != t.ID || len(b.current(t.caller(), false)) > 0 {
			b.fail(m.ID, ReasonBusy)
			return Letter{}, false
		}
		b.reopens = t.ID
	}
	// instructions already have it in them
	if line, ok := b.entry(t.Window, m.Log); ok && m.Brief == "" {
		res.About, _ = line.given()
	}
	res.Missed = b.missed(t.ID)
	return res, true
}

// program is a text of a program, which opens no finished task again. An answer goes only while its question waits.
func (b *batch) program(l Letter, t Task) (Letter, bool) {
	if t.Result != 0 {
		b.fail(l.ID, ReasonFinished)
		return Letter{}, false
	}
	if l.Need != 0 && t.Need != l.Need {
		b.fail(l.ID, ReasonStale)
		return Letter{}, false
	}
	l.Missed = b.missed(t.ID)
	return l, true
}

// notice is a note while both sides are at work. The board takes back one that is not.
func (b *batch) notice(l Letter, to Task) (Letter, bool) {
	if l.Routes == nil {
		return Letter{}, false
	}
	about, ok := b.task(*l.Routes)
	if !ok || !to.goesOn() || !about.goesOn() {
		return Letter{}, false
	}
	if b.introduced && l.Brief != "" {
		l.Text = l.Brief
	}
	b.introduced, l.Brief = true, ""
	return l, true
}

func (t Task) goesOn() bool {
	return t.Result == 0 && t.Archived == 0 && t.Stage != StageHalted && t.Stage != StagePaused
}

func (b *batch) missed(task int64) *Missed {
	lines := b.lines(task)
	start := Handed(lines)
	if start.State != StateFailed || b.brought[start.ID] {
		return nil
	}
	if b.brought == nil {
		b.brought = map[int64]bool{}
	}
	b.brought[start.ID] = true
	first := began(lines)
	return &Missed{
		Text:    first.Text,
		Program: first.Author == AuthorProgram,
		Again:   start.ID != first.ID,
		Later:   since(lines, first),
		Brief:   joined(first.given()),
		line:    start.ID,
	}
}

func (c *conn) deliver(l Letter) {
	if c.exec("UPDATE messages SET delivered = ? WHERE id = ? AND delivered IS NULL", c.now(), l.ID) == 0 {
		return
	}
	if l.GoesOn() {
		c.exec("UPDATE log SET state = ? WHERE id = ? AND state = ?", StateSettled, l.Log, StateOpen)
	}
	if l.Task == nil {
		return
	}
	if l.Missed != nil {
		c.setEntry(l.Missed.line, StateSettled, "")
	}
	t, ok := c.task(*l.Task)
	if !ok {
		return
	}
	// it can have finished while the text was on its way
	if l.byUser() && t.Result != 0 && t.Stage != StageMoved {
		t.Result, t.Archived, t.Stage, t.Steps = 0, 0, "", ""
		// no context: it left no session
		c.addEntry(Entry{
			Window:  t.Window,
			View:    ViewTasks,
			Author:  AuthorServer,
			Kind:    KindRenewed,
			Task:    t.ID,
			ReplyTo: l.Log,
		})
	}
	if slices.Contains([]string{MailUser, MailPilot, MailProgram}, l.Kind) && l.Need != 0 && t.Need == l.Need {
		t.Need = 0
	}
	if l.Kind == MailNews {
		t.ItemVersion = l.Version
	}
	c.saveTask(t)
}

// claims are the messages that hooks are showing right now. They are in memory alone: after a restart of the server
// nobody can tell what a hook got to show, and a text that comes twice is better than one that is lost.
type claims struct {
	mu   sync.Mutex
	held map[string]bool
	// closed and made anew each time some are given back
	freed chan struct{}
}

func newClaims() *claims { return &claims{held: map[string]bool{}, freed: make(chan struct{})} }

func (l *claims) take(ids []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range ids {
		l.held[id] = true
	}
}

func (l *claims) free(ids []string) {
	if len(ids) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range ids {
		delete(l.held, id)
	}
	close(l.freed)
	l.freed = make(chan struct{})
}

// shown is whether a hook is showing a message, and if so keeps what tells when that is over.
func (c *conn) shown(id string) bool {
	c.claims.mu.Lock()
	defer c.claims.mu.Unlock()
	if !c.claims.held[id] {
		return false
	}
	c.freed = c.claims.freed
	return true
}
