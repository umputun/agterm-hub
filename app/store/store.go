package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"
	"modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// versions has one script for each version of the schema, run in order from the one a file is at.
var versions = []string{schema,
	// what holds for all windows
	"CREATE TABLE marks (name TEXT PRIMARY KEY)",
	// the conversations that got the user's words for a task on autopilot, and none since for one that asks
	"CREATE TABLE piloted (conversation TEXT PRIMARY KEY)",
	// which agent works on a task and which one supervises. Until then both were Claude Code, and so was the name of the
	// supervisor as an author, whichever agent it is
	`ALTER TABLE hubs ADD COLUMN agent TEXT NOT NULL DEFAULT 'claude';
	ALTER TABLE tasks ADD COLUMN agent TEXT NOT NULL DEFAULT 'claude';
	UPDATE log SET author = 'supervisor' WHERE author = 'claude'`,
	// each command of a session looks for the tasks there, in a window that can have many thousands of filed ones
	"CREATE INDEX task_session ON tasks (window, session)",
	// an item goes by the name of its list and its number there. Until then all were of the forges, and the number of one
	// stood as the chat of its box
	`ALTER TABLE tasks ADD COLUMN item TEXT NOT NULL DEFAULT '';
	ALTER TABLE drafts RENAME TO old_drafts;
	CREATE TABLE drafts (
		window TEXT NOT NULL, view TEXT NOT NULL, chat INTEGER NOT NULL DEFAULT 0, text TEXT NOT NULL,
		task INTEGER NOT NULL DEFAULT 0, conversation TEXT NOT NULL DEFAULT '', need INTEGER NOT NULL DEFAULT 0,
		item TEXT NOT NULL DEFAULT '', PRIMARY KEY (window, view, chat, task, item)
	);
	INSERT INTO drafts SELECT window, view, CASE view WHEN 'attention' THEN 0 ELSE chat END, text, task, conversation, need,
		CASE WHEN view = 'attention' AND chat > 0 THEN 'forge/' || chat ELSE '' END FROM old_drafts;
	DROP TABLE old_drafts;
	ALTER TABLE places ADD COLUMN sorted_lists TEXT NOT NULL DEFAULT '[]';
	UPDATE places SET sorted_lists = (SELECT json_group_array(name) FROM
		(SELECT 'github' AS name WHERE github_sorted UNION ALL SELECT 'gitlab' WHERE gitlab_sorted));
	ALTER TABLE places DROP COLUMN github_sorted;
	ALTER TABLE places DROP COLUMN gitlab_sorted`}

// lockWait is how long a statement waits for another process, which can only be a reader or a backup.
const lockWait = 5 * time.Second

// ErrNewer is a record that a later version of the program wrote.
var ErrNewer = errors.New("the record was written by a newer version of agterm-hub")

// ErrNotFound is a task, a line or anything else that the record does not have.
var ErrNotFound = errors.New("not in the record")

var errReadOnly = errors.New("the record is open to read alone")

// Store reads and writes the record. One process has one, and it is the only writer.
type Store struct {
	machine string
	write   *sqlx.DB // one connection, so writes queue in this process
	read    *sqlx.DB
	rev     atomic.Uint64
	now     func() float64
	claims  *claims
	kept    kept
}

// Open opens the record, makes it when there is none and brings an older one up to date.
func Open(ctx context.Context, path, machine string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("make the folder of the record: %w", err)
	}
	// sqlite would create the file with the mode of the umask, and its -wal and -shm copy the mode of this one.
	// one that is there is left alone: closing a descriptor of it drops the locks this process holds on it
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600) //nolint:gosec // the path is the program's own
	switch {
	case err == nil:
		if err = f.Close(); err != nil {
			return nil, fmt.Errorf("create the record: %w", err)
		}
	case !errors.Is(err, os.ErrExist):
		return nil, fmt.Errorf("create the record: %w", err)
	}

	res := &Store{machine: machine, now: Now, claims: newClaims()}
	if res.write, err = connect(path, "_txlock=immediate"); err != nil {
		return nil, err
	}
	res.write.SetMaxOpenConns(1)
	if err = res.upgrade(ctx, path, versions); err != nil {
		return nil, errors.Join(err, res.write.Close())
	}
	if res.read, err = connect(path, "_pragma=query_only(1)"); err != nil {
		return nil, errors.Join(err, res.write.Close())
	}
	return res, nil
}

// OpenReadOnly opens a record that is there without ever changing it, for a command that runs beside the server. An
// older one, which the server has not opened since an update, is read from a copy in memory and gets no later writes.
func OpenReadOnly(ctx context.Context, path string) (*Store, error) {
	db, err := connect(path, "mode=ro")
	if err != nil {
		return nil, err
	}
	var version int
	if err = db.GetContext(ctx, &version, "PRAGMA user_version"); err != nil {
		return nil, errors.Join(fmt.Errorf("read the record: %w", err), db.Close())
	}
	if version > len(versions) {
		return nil, errors.Join(fmt.Errorf("the record has version %d and this program reads %d", version, len(versions)), db.Close())
	}
	res := &Store{read: db, now: Now, claims: newClaims()}
	if version == len(versions) {
		return res, nil
	}
	if err = db.Close(); err != nil {
		return nil, fmt.Errorf("close the record: %w", err)
	}
	if res.read, err = inMemory(ctx, path); err != nil {
		return nil, err
	}
	res.write = res.read
	if err = res.migrate(ctx, versions); err != nil {
		return nil, errors.Join(err, res.read.Close())
	}
	res.write = nil
	return res, nil
}

func inMemory(ctx context.Context, path string) (*sqlx.DB, error) {
	db, err := sqlx.Open("sqlite", ":memory:")
	if err != nil {
		return nil, fmt.Errorf("make a copy of the record: %w", err)
	}
	// each connection would have a database of its own
	db.SetMaxOpenConns(1)
	if err = restore(ctx, db, dsn(path, "mode=ro")); err != nil {
		return nil, errors.Join(fmt.Errorf("copy the record: %w", err), db.Close())
	}
	return db, nil
}

func restore(ctx context.Context, db *sqlx.DB, from string) error {
	c, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connect to the copy: %w", err)
	}
	defer c.Close()
	err = c.Raw(func(driver any) error {
		to, ok := driver.(interface {
			NewRestore(from string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("the driver cannot copy")
		}
		pages, begun := to.NewRestore(from)
		if begun != nil {
			return fmt.Errorf("begin: %w", begun)
		}
		_, copied := pages.Step(-1)
		return errors.Join(copied, pages.Finish())
	})
	if err != nil {
		return fmt.Errorf("read its pages: %w", err)
	}
	return nil
}

// Close closes the record.
func (s *Store) Close() error {
	var errs []error
	for _, db := range []*sqlx.DB{s.read, s.write} {
		if db != nil {
			errs = append(errs, db.Close())
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("close the record: %w", err)
	}
	return nil
}

// Rev changes with every write, so an answer made at one Rev is good for as long as it stays.
func (s *Store) Rev() uint64 { return s.rev.Load() }

// Machine is the name of this Mac in the record.
func (s *Store) Machine() string { return s.machine }

// Now is the present time as the record keeps it.
func Now() float64 { return float64(time.Now().UnixMicro()) / 1e6 }

// tx runs fn in one write transaction, which holds the lock from its start, so what fn reads stays true. fn can run
// again: a write that would take back a text a hook is showing right now waits until that hook is done.
// What fn refuses is returned as it is, for the user or a session to read.
func (s *Store) tx(ctx context.Context, what string, fn func(c *conn) error) error {
	if s.write == nil {
		return fmt.Errorf("%s: %w", what, errReadOnly)
	}
	for {
		c := s.conn(ctx)
		err := s.attempt(c, fn)
		if err == nil {
			return nil
		}
		if refused, ok := errors.AsType[RefusedError](err); ok {
			return refused
		}
		if !errors.Is(err, errShown) {
			return fmt.Errorf("%s: %w", what, err)
		}
		select {
		case <-c.freed:
		case <-ctx.Done():
			return fmt.Errorf("%s: %w", what, ctx.Err())
		}
	}
}

func (s *Store) attempt(c *conn, fn func(c *conn) error) error {
	tx, err := s.write.BeginTxx(c.ctx, nil)
	if err != nil {
		return fmt.Errorf("begin a write: %w", err)
	}
	// after a commit it does nothing, and a panic of fn would else keep the only connection
	defer func() { _ = tx.Rollback() }()
	c.db = tx
	err = fn(c)
	if c.err != nil {
		return c.err
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit a write: %w", err)
	}
	if c.changed {
		s.rev.Add(1)
	}
	return nil
}

// view runs fn on the record as it is at one moment.
func (s *Store) view(ctx context.Context, what string, fn func(c *conn) error) error {
	c := s.conn(ctx)
	tx, err := s.read.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	defer func() { _ = tx.Rollback() }()
	c.db = tx
	err = fn(c)
	if c.err != nil {
		err = c.err
	}
	if refused, ok := errors.AsType[RefusedError](err); ok {
		return refused
	}
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func (s *Store) conn(ctx context.Context) *conn {
	return &conn{ctx: ctx, machine: s.machine, now: s.now, claims: s.claims}
}

func (s *Store) upgrade(ctx context.Context, path string, versions []string) error {
	if _, err := s.write.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		return fmt.Errorf("set the journal of the record: %w", err)
	}
	if err := s.keepOld(ctx, path, len(versions)); err != nil {
		return err
	}
	return s.migrate(ctx, versions)
}

func (s *Store) migrate(ctx context.Context, versions []string) error {
	return s.tx(ctx, "bring the record up to date", func(c *conn) error {
		var version int
		c.one(&version, "PRAGMA user_version")
		if version > len(versions) {
			return ErrNewer
		}
		for _, script := range versions[version:] {
			c.exec(script)
		}
		c.exec(fmt.Sprintf("PRAGMA user_version=%d", len(versions)))
		return nil
	})
}

// keepOld copies a record that is about to be upgraded, since an older program cannot read it after that.
func (s *Store) keepOld(ctx context.Context, path string, newest int) error {
	var version int
	if err := s.write.GetContext(ctx, &version, "PRAGMA user_version"); err != nil {
		return fmt.Errorf("read the version of the record: %w", err)
	}
	if version == 0 || version >= newest {
		return nil
	}
	old := fmt.Sprintf("%s.version-%d", path, version)
	// an earlier copy stays until this one is whole, and SQLite takes an empty file that is there
	part, err := os.CreateTemp(filepath.Dir(path), filepath.Base(old)+"-")
	if err != nil {
		return fmt.Errorf("copy the record before its upgrade: %w", err)
	}
	defer func() { _ = os.Remove(part.Name()) }()
	_ = part.Close()
	if _, err = s.write.ExecContext(ctx, "VACUUM INTO ?", part.Name()); err != nil {
		return fmt.Errorf("copy the record before its upgrade: %w", err)
	}
	if err = os.Rename(part.Name(), old); err != nil {
		return fmt.Errorf("copy the record before its upgrade: %w", err)
	}
	return nil
}

func connect(path, params string) (*sqlx.DB, error) {
	db, err := sqlx.Open("sqlite", dsn(path, params))
	if err != nil {
		return nil, fmt.Errorf("open the record: %w", err)
	}
	return db, nil
}

func dsn(path, params string) string {
	return fmt.Sprintf("file:%s?_pragma=busy_timeout(%d)&%s", (&url.URL{Path: path}).EscapedPath(), lockWait.Milliseconds(), params)
}
