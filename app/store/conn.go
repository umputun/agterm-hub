package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/jmoiron/sqlx"
)

// conn is one transaction with all that its statements need, and lives no longer than that. The first statement that
// fails is kept in err, and each one after it does nothing and finds nothing, so only tx and view look at err. They
// give it back in place of whatever fn made of the empty answers.
type conn struct {
	ctx     context.Context
	db      sqlx.ExtContext
	machine string
	now     func() float64
	claims  *claims
	freed   <-chan struct{} // closed once a hook gave back mail, for errShown
	changed bool
	err     error
}

// one reads one row into dest and tells whether there was any. A slice among args fills an IN (?).
func (c *conn) one(dest any, query string, args ...any) bool {
	query, args, ok := c.expand(query, args)
	if !ok {
		return false
	}
	err := sqlx.GetContext(c.ctx, c.db, dest, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	return c.check("read", err)
}

// all reads every row into dest, a pointer to a slice.
func (c *conn) all(dest any, query string, args ...any) {
	query, args, ok := c.expand(query, args)
	if ok {
		c.check("read", sqlx.SelectContext(c.ctx, c.db, dest, query, args...))
	}
}

func (c *conn) has(query string, args ...any) bool {
	var found bool
	c.one(&found, "SELECT EXISTS ("+query+")", args...)
	return found
}

// exec runs a write and returns how many rows it changed.
func (c *conn) exec(query string, args ...any) int64 {
	query, args, ok := c.expand(query, args)
	if !ok {
		return 0
	}
	res, err := c.db.ExecContext(c.ctx, query, args...)
	if !c.check("write", err) {
		return 0
	}
	n, err := res.RowsAffected()
	c.check("write", err)
	c.changed = c.changed || n > 0
	return n
}

// put runs a write with the fields of row as its named values and returns the id of the row it made.
func (c *conn) put(query string, row any) int64 {
	if c.err != nil {
		return 0
	}
	res, err := sqlx.NamedExecContext(c.ctx, c.db, query, row)
	if !c.check("write", err) {
		return 0
	}
	id, err := res.LastInsertId()
	c.check("write", err)
	c.changed = true
	return id
}

func (c *conn) expand(query string, args []any) (string, []any, bool) {
	if c.err != nil {
		return "", nil, false
	}
	query, args, err := sqlx.In(query, args...)
	return query, args, c.check("write a query", err)
}

func (c *conn) check(doing string, err error) bool {
	if err != nil && c.err == nil {
		c.err = fmt.Errorf("%s: %w", doing, err)
	}
	return err == nil
}

const addEntry = `INSERT INTO log (window, machine, view, task, author, kind, text, reply_to, state, reason, context, created, chat, pilot)
	VALUES (:window, :machine, :view, :task, :author, :kind, :text, :reply_to, :state, :reason, :context, :created, :chat, :pilot)`

// addEntry writes one line of the log and returns its id. Without a time it is of now, without a state settled.
func (c *conn) addEntry(e Entry) int64 {
	e.Machine = c.machine
	if e.Created == 0 {
		e.Created = c.now()
	}
	if e.State == "" {
		e.State = StateSettled
	}
	return c.put(addEntry, e)
}

const addTask = `INSERT INTO tasks (window, machine, session, pane, conversation, project, title, reply, opened, parent, created,
		assignment, stage, line, steps, need, asked, result, seen, archived, reported, source, quiet, pace, prs, idle, idle_since,
		pilot, origin, flew, agent, item, item_version)
	VALUES (:window, :machine, :session, :pane, :conversation, :project, :title, :reply, :opened, :parent, :created,
		:assignment, :stage, :line, :steps, :need, :asked, :result, :seen, :archived, :reported, :source, :quiet, :pace, :prs, :idle,
		:idle_since, :pilot, :origin, :flew, :agent, :item, :item_version)`

// addTask writes a new task that begins now and returns it as it stands in the record.
func (c *conn) addTask(t Task) Task {
	t.Machine, t.Created = c.machine, c.now()
	t.ID = c.put(addTask, t)
	return t
}

const saveTask = `UPDATE tasks SET session = :session, pane = :pane, conversation = :conversation, title = :title, reply = :reply,
		opened = :opened, parent = :parent, stage = :stage, line = :line, steps = :steps, need = :need, asked = :asked,
		result = :result, seen = :seen, archived = :archived, reported = :reported, source = :source, quiet = :quiet, pace = :pace,
		prs = :prs, idle = :idle, idle_since = :idle_since, pilot = :pilot, flew = :flew, agent = :agent, item_version = :item_version
	WHERE id = :id`

// saveTask writes a task that was read in this transaction.
func (c *conn) saveTask(t Task) { c.put(saveTask, t) }

const addMessage = `INSERT INTO messages (id, machine, task, kind, text, session, pane, conversation, created, delivered, routes, brief, log, need, out, version)
	VALUES (:id, :machine, :task, :kind, :text, :session, :pane, :conversation, :created, :delivered, :routes, :brief, :log, :need, :out, :version)`

// addMessage writes a message that waits from now on and returns its new id.
func (c *conn) addMessage(m Message) string {
	id := make([]byte, 16)
	_, _ = rand.Read(id) // it never fails
	m.ID, m.Machine, m.Created, m.Delivered = hex.EncodeToString(id), c.machine, c.now(), nil
	c.put(addMessage, m)
	return m.ID
}

// mailTask writes a message for the session a task has.
func (c *conn) mailTask(t Task, m Message) string {
	m.Task, m.Session, m.Pane, m.Conversation = &t.ID, t.Session, t.Pane, t.Conversation
	return c.addMessage(m)
}

func (c *conn) task(id int64) (Task, bool) {
	var t Task
	ok := c.one(&t, "SELECT * FROM tasks WHERE id = ?", id)
	return t, ok
}

func (c *conn) taskIn(window string, id int64) (Task, bool) {
	t, ok := c.task(id)
	if !ok || t.Window != window {
		return Task{}, false
	}
	return t, true
}

func (c *conn) entry(window string, id int64) (Entry, bool) {
	var e Entry
	ok := c.one(&e, "SELECT * FROM log WHERE window = ? AND id = ?", window, id)
	return e, ok
}

// typed is an open text of the user that names no task.
func (c *conn) typed(window string, id int64) (Entry, error) {
	e, ok := c.entry(window, id)
	if !ok || e.Author != AuthorUser || e.State != StateOpen || e.Task != 0 {
		return Entry{}, refusef("Entry %d is not open", id)
	}
	return e, nil
}

// lines is all of the log of one task, oldest first.
func (c *conn) lines(task int64) []Entry {
	res := []Entry{}
	c.all(&res, "SELECT * FROM log WHERE task = ? ORDER BY id", task)
	return res
}

func (c *conn) setEntry(id int64, state, reason string) {
	c.exec("UPDATE log SET state = ?, reason = ? WHERE id = ?", state, reason, id)
}

// kept holds the answers of the reads that every round makes, for as long as the record stays as it is.
type kept struct {
	mu      sync.Mutex
	rev     uint64
	answers map[string]any
}

// recall gives the kept answer of a read, or makes it. The answer is shared, so the caller has to give away a copy.
func recall[T any](ctx context.Context, s *Store, key string, read func(c *conn) T) (T, error) {
	rev := s.Rev()
	s.kept.mu.Lock()
	found, ok := s.kept.answers[key].(T)
	ok = ok && s.kept.rev == rev
	s.kept.mu.Unlock()
	if ok {
		return found, nil
	}
	var res T
	if err := s.view(ctx, "read the record", func(c *conn) error {
		res = read(c)
		return nil
	}); err != nil {
		return res, err
	}
	// a store that only reads never learns of a change
	if s.write == nil {
		return res, nil
	}
	s.kept.mu.Lock()
	defer s.kept.mu.Unlock()
	if s.kept.answers == nil || s.kept.rev < rev {
		s.kept.rev, s.kept.answers = rev, map[string]any{}
	}
	if s.kept.rev == rev {
		s.kept.answers[key] = res
	}
	return res, nil
}

func keyOf(name string, args ...any) string { return fmt.Sprintf("%s%#v", name, args) }

// clones is a copy of a list with a copy of each of its items.
func clones[T any](list []T, clone func(T) T) []T {
	res := slices.Clone(list)
	for i := range res {
		res[i] = clone(res[i])
	}
	return res
}

func pointed[T any](p *T) *T {
	if p == nil {
		return nil
	}
	return new(*p)
}

func refusef(format string, args ...any) error { return RefusedError(fmt.Sprintf(format, args...)) }
