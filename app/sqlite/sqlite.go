// Package sqlite opens the databases of the hub, each of which has one writer in one process.
//
// It exists since each of them needs the same care: a file for the user alone, a write that queues in the process
// before it waits for the lock of the file, and a schema with versions.
//
// A list keeps its rows in a DB. The record of the tasks has transactions of its own, which wait for hooks, and takes
// Create, Connect and Copy alone. What the tables are, and which write belongs together, is for the package that has them.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"
	driver "modernc.org/sqlite"
)

// lockWait is how long a statement waits for another process, which can only be a reader or a backup.
const lockWait = 5 * time.Second

// errNewer is a database that a later version of the program wrote.
var errNewer = errors.New("it was written by a newer version of agterm-hub")

// Create makes the file of a database when there is none, for the user alone. One that is there is left alone: closing a
// descriptor of it drops the locks this process holds on it.
func Create(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("make the folder of %s: %w", filepath.Base(path), err)
	}
	// sqlite would create the file with the mode of the umask, and its -wal and -shm copy the mode of this one
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600) //nolint:gosec // the path is the program's own
	if err == nil {
		err = f.Close()
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("create %s: %w", filepath.Base(path), err)
	}
	return nil
}

// Connect opens a database with options of the driver, such as mode=ro.
func Connect(path, options string) (*sqlx.DB, error) {
	db, err := sqlx.Open("sqlite", dsn(path, options))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	return db, nil
}

// Copy is a database in memory with all that a file has now. Nothing done to it reaches the file, and it gets no later
// writes of that.
func Copy(ctx context.Context, path string) (*sqlx.DB, error) {
	db, err := sqlx.Open("sqlite", ":memory:")
	if err != nil {
		return nil, fmt.Errorf("make a copy of %s: %w", filepath.Base(path), err)
	}
	// each connection would have a database of its own
	db.SetMaxOpenConns(1)
	if err = restore(ctx, db, dsn(path, "mode=ro")); err != nil {
		return nil, errors.Join(fmt.Errorf("copy %s: %w", filepath.Base(path), err), db.Close())
	}
	return db, nil
}

func restore(ctx context.Context, db *sqlx.DB, from string) error {
	c, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connect to the copy: %w", err)
	}
	defer c.Close()
	err = c.Raw(func(conn any) error {
		to, ok := conn.(interface {
			NewRestore(from string) (*driver.Backup, error)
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

func dsn(path, options string) string {
	return fmt.Sprintf("file:%s?_pragma=busy_timeout(%d)&%s", (&url.URL{Path: path}).EscapedPath(), lockWait.Milliseconds(), options)
}

// DB is a database of one list. This process is its only writer.
type DB struct {
	Read  *sqlx.DB // it refuses each write
	write *sqlx.DB // one connection, so writes queue here
	rev   atomic.Uint64
}

// Open opens a database, makes it when there is none and brings an older one up to date. versions has one script for each
// version of its schema, which are run in order from the one the file is at.
func Open(ctx context.Context, path string, versions []string) (*DB, error) {
	if err := Create(path); err != nil {
		return nil, err
	}
	write, err := Connect(path, "_txlock=immediate")
	if err != nil {
		return nil, err
	}
	write.SetMaxOpenConns(1)
	res := &DB{write: write}
	if err = res.upgrade(ctx, versions); err != nil {
		return nil, errors.Join(fmt.Errorf("open %s: %w", filepath.Base(path), err), write.Close())
	}
	if res.Read, err = Connect(path, "_pragma=query_only(1)"); err != nil {
		return nil, errors.Join(err, write.Close())
	}
	return res, nil
}

// Close closes the database.
func (d *DB) Close() error {
	if err := errors.Join(d.Read.Close(), d.write.Close()); err != nil {
		return fmt.Errorf("close a database: %w", err)
	}
	return nil
}

// Rev changes with every write, so what was read at one Rev is good for as long as it stays.
func (d *DB) Rev() uint64 { return d.rev.Load() }

func (d *DB) upgrade(ctx context.Context, versions []string) error {
	if _, err := d.write.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		return fmt.Errorf("prepare it: %w", err)
	}
	_, err := d.Tx(ctx, "bring it up to date", func(tx *Tx) {
		var version int
		tx.Get(&version, "PRAGMA user_version")
		if version > len(versions) {
			tx.err = errNewer
			return
		}
		for _, script := range versions[version:] {
			tx.Exec(script)
		}
		tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", len(versions)))
	})
	return err
}

// Tx is one write transaction. After an error it does nothing more, and all of it is rolled back.
type Tx struct {
	ctx     context.Context //nolint:containedctx // it lives as long as one call
	tx      *sqlx.Tx
	changed int64 // rows
	err     error
}

// Exec is one statement of it.
func (t *Tx) Exec(query string, args ...any) {
	if t.err == nil {
		t.done(t.tx.ExecContext(t.ctx, query, args...))
	}
}

// Named is one statement that takes the values from the fields of a struct.
func (t *Tx) Named(query string, from any) {
	if t.err == nil {
		t.done(t.tx.NamedExecContext(t.ctx, query, from))
	}
}

// Get reads one row, and is false when there is none.
func (t *Tx) Get(to any, query string, args ...any) bool {
	if t.err != nil {
		return false
	}
	err := t.tx.GetContext(t.ctx, to, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	t.err = err
	return err == nil
}

// Select reads all rows.
func (t *Tx) Select(to any, query string, args ...any) {
	if t.err == nil {
		t.err = t.tx.SelectContext(t.ctx, to, query, args...)
	}
}

func (t *Tx) done(res sql.Result, err error) {
	var n int64
	if err == nil {
		n, err = res.RowsAffected()
	}
	t.changed, t.err = t.changed+n, err
}

// Tx runs fn in one write transaction, which holds the lock from its start. It tells how many rows that changed.
func (d *DB) Tx(ctx context.Context, what string, fn func(tx *Tx)) (int64, error) {
	tx, err := d.write.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	// after a commit it does nothing
	defer func() { _ = tx.Rollback() }()
	t := &Tx{ctx: ctx, tx: tx}
	fn(t)
	if t.err != nil {
		return 0, fmt.Errorf("%s: %w", what, t.err)
	}
	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	d.rev.Add(1)
	return t.changed, nil
}

// Exec is one statement as a write of its own. It tells how many rows that changed.
func (d *DB) Exec(ctx context.Context, what, query string, args ...any) (int64, error) {
	return d.Tx(ctx, what, func(tx *Tx) { tx.Exec(query, args...) })
}

// Get reads one row, and is false when there is none.
func (d *DB) Get(ctx context.Context, what string, to any, query string, args ...any) (bool, error) {
	err := d.Read.GetContext(ctx, to, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	return true, nil
}
