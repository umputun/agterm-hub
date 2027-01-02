package forge

import (
	"context"
	"database/sql"
	_ "embed" // the schema
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite" // the driver

	"github.com/umputun/agterm-hub/app/inbox"
)

//go:embed schema.sql
var schema string

// versions has one script for each version of the schema, run in order from the one a file is at.
var versions = []string{schema, addOpened}

// a list that was checked before the user had to open it is one he uses
const addOpened = `ALTER TABLE checks ADD COLUMN opened INTEGER NOT NULL DEFAULT 0; -- the user opened the list once
UPDATE checks SET opened = 1;`

// sections of the list
const (
	sectionNeeds   = "needs"
	sectionWaiting = "waiting"
	sectionHidden  = "hidden"
	sectionGone    = "gone" // it left the list of its forge
)

const (
	// an item that left is kept for a while with what was seen and hidden of it: its repo can come back with a session
	keptGone  = 7 * 24 * time.Hour
	monthsGap = time.Hour
)

var errNewer = errors.New("the list was written by a newer version of agterm-hub")

// entry is one PR, issue or discussion as it is kept.
type entry struct {
	ID      int64   `db:"id"`
	Forge   string  `db:"forge"`
	Host    string  `db:"host"`
	Repo    string  `db:"repo"`
	Kind    string  `db:"kind"`
	Number  int     `db:"number"`
	Cwd     string  `db:"cwd"`
	Title   string  `db:"title"`
	URL     string  `db:"url"`
	Author  string  `db:"author"`
	Section string  `db:"section"`
	Reason  string  `db:"reason"`
	More    string  `db:"more"`   // what stands under the reason in the open item
	Action  string  `db:"action"` // where the judge sees an issue at GitLab
	Owes    string  `db:"owes"`
	At      float64 `db:"at"`      // when a person last wrote on it, at GitLab also about it on another issue
	Changed string  `db:"changed"` // the forge's own time of its last change, or that of what was said later on an item that belongs to it
	Thread  string  `db:"thread"`
	Uploads string  `db:"uploads"` // the copies of its pictures by their address, as JSON
	LeftAt  float64 `db:"left_at"`
}

// report is the last read of a repo.
type report struct {
	Forge     string  `db:"forge"`
	Repo      string  `db:"repo"`
	Cwd       string  `db:"cwd"`
	Inventory string  `db:"inventory"`
	ReadAt    float64 `db:"read_at"`
	Error     string  `db:"error"`
}

// items is the list of all forges, in a database of its own beside the record. This process is its only writer.
type items struct {
	write *sqlx.DB // one connection, so writes queue here
	read  *sqlx.DB
	rev   atomic.Uint64
}

func openItems(ctx context.Context, path string) (*items, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("make the folder of the list: %w", err)
	}
	// sqlite would create the file with the mode of the umask, and its -wal and -shm copy the mode of this one
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600) //nolint:gosec // the path is the program's own
	if err == nil {
		err = f.Close()
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("create the list: %w", err)
	}
	res := &items{}
	if res.write, err = connect(path, "_txlock=immediate"); err != nil {
		return nil, err
	}
	res.write.SetMaxOpenConns(1)
	if err = res.upgrade(ctx); err != nil {
		return nil, errors.Join(err, res.write.Close())
	}
	if res.read, err = connect(path, "_pragma=query_only(1)"); err != nil {
		return nil, errors.Join(err, res.write.Close())
	}
	return res, nil
}

func connect(path, options string) (*sqlx.DB, error) {
	db, err := sqlx.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?_pragma=busy_timeout(5000)&"+options)
	if err != nil {
		return nil, fmt.Errorf("open the list: %w", err)
	}
	return db, nil
}

func (s *items) close() error {
	if err := errors.Join(s.read.Close(), s.write.Close()); err != nil {
		return fmt.Errorf("close the list: %w", err)
	}
	return nil
}

func (s *items) upgrade(ctx context.Context) error {
	if _, err := s.write.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		return fmt.Errorf("prepare the list: %w", err)
	}
	_, err := s.tx(ctx, "bring the list up to date", func(w *writer) {
		var version int
		if w.err = w.tx.GetContext(ctx, &version, "PRAGMA user_version"); w.err != nil {
			return
		}
		if version > len(versions) {
			w.err = errNewer
			return
		}
		for _, script := range versions[version:] {
			w.exec(script)
		}
		w.exec(fmt.Sprintf("PRAGMA user_version=%d", len(versions)))
	})
	return err
}

// writer is one write transaction. After an error it does nothing more, and the transaction is rolled back.
type writer struct {
	ctx     context.Context //nolint:containedctx // it lives as long as one call
	tx      *sqlx.Tx
	changed int64 // rows
	err     error
}

func (w *writer) exec(query string, args ...any) {
	if w.err == nil {
		w.done(w.tx.ExecContext(w.ctx, query, args...))
	}
}

// named takes the values from the fields of a struct.
func (w *writer) named(query string, from any) {
	if w.err == nil {
		w.done(w.tx.NamedExecContext(w.ctx, query, from))
	}
}

func (w *writer) done(res sql.Result, err error) {
	var n int64
	if err == nil {
		n, err = res.RowsAffected()
	}
	w.changed, w.err = w.changed+n, err
}

// tx runs fn in one write transaction, which holds the lock from its start. It tells how many rows that changed.
func (s *items) tx(ctx context.Context, what string, fn func(w *writer)) (int64, error) {
	tx, err := s.write.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	// after a commit it does nothing
	defer func() { _ = tx.Rollback() }()
	w := &writer{ctx: ctx, tx: tx}
	fn(w)
	if w.err != nil {
		return 0, fmt.Errorf("%s: %w", what, w.err)
	}
	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	s.rev.Add(1)
	return w.changed, nil
}

// exec is one statement as a write of its own; it tells how many rows it changed.
func (s *items) exec(ctx context.Context, what, query string, args ...any) (int64, error) {
	return s.tx(ctx, what, func(w *writer) { w.exec(query, args...) })
}

func (s *items) get(ctx context.Context, what string, to any, query string, args ...any) (bool, error) {
	err := s.read.GetContext(ctx, to, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	return true, nil
}

func (s *items) item(ctx context.Context, id int64) (entry, bool, error) {
	var res entry
	ok, err := s.get(ctx, "read an item", &res, "SELECT * FROM items WHERE id = ?", id)
	return res, ok, err
}

// changed is the version an item has on the list, "" for one that is not there.
func (s *items) changed(ctx context.Context, one entry) (string, error) {
	var res string
	_, err := s.get(ctx, "read the version of an item", &res, "SELECT changed FROM items WHERE host = ? AND repo = ? AND kind = ? AND number = ?",
		one.Host, one.Repo, one.Kind, one.Number)
	return res, err
}

// reports are the last reads of a forge, by the repo.
func (s *items) reports(ctx context.Context, forge string) (map[string]report, error) {
	var found []report
	if err := s.read.SelectContext(ctx, &found, "SELECT * FROM reports WHERE forge = ?", forge); err != nil {
		return nil, fmt.Errorf("read what was read last: %w", err)
	}
	res := make(map[string]report, len(found))
	for _, one := range found {
		res[one.Repo] = one
	}
	return res, nil
}

// board is what a window's list shows. An item that is gone is in it only while drafted has its id.
func (s *items) board(ctx context.Context, forge, window string, drafted []int64) (inbox.List, error) {
	res := inbox.List{Labels: labels[forge], Unread: []inbox.Unread{}, Rows: []inbox.Item{}}
	tx, err := s.read.BeginTxx(ctx, nil)
	if err != nil {
		return inbox.List{}, fmt.Errorf("read the list: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	ids, err := json.Marshal(append([]int64{}, drafted...))
	if err != nil {
		return inbox.List{}, fmt.Errorf("read the list: %w", err)
	}
	var check struct {
		Checked float64 `db:"checked"`
		Error   string  `db:"error"`
		Tried   float64 `db:"tried"`
		Month   string  `db:"month"`
		Watched int     `db:"watched"`
	}
	err = errors.Join(
		tx.GetContext(ctx, &check, `SELECT ifnull(max(checks.checked), 0) AS checked, ifnull(max(checks.error), '') AS error,
			ifnull((SELECT tried FROM months WHERE forge = ?1), 0) AS tried, ifnull((SELECT data FROM months WHERE forge = ?1), 'null') AS month,
			(SELECT count(*) FROM reports WHERE forge = ?1) AS watched FROM checks WHERE forge = ?1`, forge),
		tx.SelectContext(ctx, &res.Unread, "SELECT repo, error FROM reports WHERE forge = ? AND error != '' ORDER BY repo", forge),
		tx.SelectContext(ctx, &res.Rows, `
			SELECT items.id, kind, number, title, author, reason, url, repo, host, cwd, action, owes, at, items.changed,
				looked.changed IS NOT items.changed AS new,
				CASE WHEN hides.changed = items.changed AND section != 'gone' THEN 'hidden' ELSE section END AS section
			FROM items LEFT JOIN looked ON looked.item = items.id AND looked.window = ? LEFT JOIN hides ON hides.item = items.id
			WHERE forge = ? AND (section != 'gone' OR items.id IN (SELECT value FROM json_each(?))) ORDER BY at DESC, items.id`,
			window, forge, string(ids)))
	if err != nil {
		return inbox.List{}, fmt.Errorf("read the list: %w", err)
	}
	res.Checked, res.Error, res.Tried, res.Watched = check.Checked, check.Error, check.Tried, check.Watched
	if err = json.Unmarshal([]byte(check.Month), &res.Month); err != nil {
		return inbox.List{}, fmt.Errorf("read the last 30 days: %w", err)
	}
	return res, nil
}

// open keeps that the user opened the list of a forge.
func (s *items) open(ctx context.Context, forge string) error {
	_, err := s.exec(ctx, "keep that a list was opened", "INSERT INTO checks (forge, opened) VALUES (?, 1) ON CONFLICT(forge) DO UPDATE SET opened = 1", forge)
	return err
}

// opened are the forges whose list the user opened once.
func (s *items) opened(ctx context.Context) ([]string, error) {
	var res []string
	if err := s.read.SelectContext(ctx, &res, "SELECT forge FROM checks WHERE opened = 1"); err != nil {
		return nil, fmt.Errorf("read which lists were opened: %w", err)
	}
	return res, nil
}

// end records how a check went, and keeps when the last one that worked began, since what changed later may not be in it.
func (s *items) end(ctx context.Context, forge, failure string, began float64) error {
	if failure != "" {
		began = 0
	}
	_, err := s.exec(ctx, "keep how the check went", `INSERT INTO checks (forge, checked, error) VALUES (?, ?, ?) ON CONFLICT(forge) DO UPDATE SET
		error = excluded.error, checked = CASE WHEN excluded.error = '' THEN excluded.checked ELSE checked END`, forge, began, failure)
	return err
}

// keep puts the items of one repo at GitHub in place of those it had; one that is not among them any more is gone.
func (s *items) keep(ctx context.Context, read report, found []entry) error {
	_, err := s.tx(ctx, "keep the items of a repo", func(w *writer) {
		w.exec(leave+" AND host = ? AND repo = ?", now(), read.Forge, githubHost, read.Repo)
		w.put(found)
		w.named(`INSERT OR REPLACE INTO reports (forge, repo, cwd, inventory, read_at, error)
			VALUES (:forge, :repo, :cwd, :inventory, :read_at, :error)`, read)
	})
	return err
}

// replace puts the items in place of all the host had. Those in unread did change, though they keep their old version,
// so they are hidden no more.
func (s *items) replace(ctx context.Context, read report, found, unread []entry) error {
	_, err := s.tx(ctx, "keep the items of a host", func(w *writer) {
		w.exec(leave+" AND host = ?", now(), read.Forge, read.Repo)
		w.put(found)
		for _, one := range unread {
			w.named(`DELETE FROM hides WHERE item = (SELECT id FROM items
				WHERE host = :host AND repo = :repo AND kind = :kind AND number = :number)`, one)
		}
		w.named("INSERT OR REPLACE INTO reports (forge, repo, cwd, read_at) VALUES (:forge, :repo, '', :read_at)", read)
	})
	return err
}

// leave takes the items of a forge off the list; what follows it narrows them.
const leave = "UPDATE items SET section = 'gone', left_at = ? WHERE section != 'gone' AND forge = ?"

func (w *writer) put(found []entry) {
	for _, one := range found {
		w.named(`
			INSERT INTO items (forge, host, repo, kind, number, cwd, title, url, author, section, reason, more, action, owes, at, changed, thread, uploads)
			VALUES (:forge, :host, :repo, :kind, :number, :cwd, :title, :url, :author, :section, :reason, :more, :action, :owes, :at, :changed, :thread, :uploads)
			ON CONFLICT(host, repo, kind, number) DO UPDATE SET cwd = excluded.cwd, title = excluded.title, url = excluded.url, author = excluded.author,
				section = excluded.section, reason = excluded.reason, more = excluded.more, action = excluded.action, owes = excluded.owes, at = excluded.at,
				changed = excluded.changed, thread = excluded.thread, uploads = excluded.uploads, left_at = 0`, one)
	}
}

// fail records why a repo was not read, and leaves its items as they were.
func (s *items) fail(ctx context.Context, read report, failure string) error {
	_, err := s.exec(ctx, "keep why a repo was not read", `INSERT INTO reports (forge, repo, cwd, error) VALUES (?, ?, ?, ?)
		ON CONFLICT(forge, repo) DO UPDATE SET cwd = excluded.cwd, error = excluded.error`, read.Forge, read.Repo, read.Cwd, failure)
	return err
}

// forget takes the items of repos that are watched no more off the list. At GitLab these are hosts.
func (s *items) forget(ctx context.Context, forge string, watched []string) error {
	list, err := json.Marshal(append([]string{}, watched...))
	if err != nil {
		return fmt.Errorf("take repos off the list: %w", err)
	}
	of := "repo"
	if forge == GitLab {
		of = "host"
	}
	_, err = s.tx(ctx, "take repos off the list", func(w *writer) {
		w.exec(leave+" AND "+of+" NOT IN (SELECT value FROM json_each(?))", now(), forge, string(list))
		w.exec("DELETE FROM reports WHERE forge = ? AND repo NOT IN (SELECT value FROM json_each(?))", forge, string(list))
	})
	return err
}

// prune deletes the items that are gone for long, but for those with a text of the user in their box.
func (s *items) prune(ctx context.Context, forge string, drafted []int64) error {
	list, err := json.Marshal(append([]int64{}, drafted...))
	if err != nil {
		return fmt.Errorf("delete items that are gone: %w", err)
	}
	_, err = s.tx(ctx, "delete items that are gone", func(w *writer) {
		w.exec("DELETE FROM items WHERE forge = ? AND section = 'gone' AND left_at < ? AND id NOT IN (SELECT value FROM json_each(?))",
			forge, now()-keptGone.Seconds(), string(list))
		w.exec("DELETE FROM verdicts WHERE used < ?", now()-keptGone.Seconds())
		w.exec("DELETE FROM looked WHERE item NOT IN (SELECT id FROM items)")
		w.exec("DELETE FROM hides WHERE item NOT IN (SELECT id FROM items)")
		w.exec("DELETE FROM threads WHERE item NOT IN (SELECT host || '/' || repo || ' ' || kind || ' ' || number FROM items)")
	})
	return err
}

// key names an item in the tables of verdicts and threads.
func (e entry) key() string { return fmt.Sprintf("%s/%s %s %d", e.Host, e.Repo, e.Kind, e.Number) }

// look keeps the version of an item that was seen in a window; it is new again once the item changes.
func (s *items) look(ctx context.Context, window string, id int64, changed string) error {
	_, err := s.exec(ctx, "keep what was seen", "INSERT OR REPLACE INTO looked (window, item, changed) VALUES (?, ?, ?)", window, id, changed)
	return err
}

// hide keeps an item hidden for as long as it is as the user saw it, and tells if it still was.
func (s *items) hide(ctx context.Context, id int64, changed string) (bool, error) {
	n, err := s.exec(ctx, "hide an item", "INSERT OR REPLACE INTO hides (item, changed) SELECT id, changed FROM items WHERE id = ? AND changed = ?", id, changed)
	return n > 0, err
}

// takeHidden has the items of these repos at GitHub hidden that did not change since the version they are hidden at, and
// no others.
func (s *items) takeHidden(ctx context.Context, repos map[string]map[string]string) error {
	_, err := s.tx(ctx, "take over what is hidden", func(w *writer) {
		for _, repo := range sorted(repos) {
			var own []entry
			if w.err == nil {
				w.err = w.tx.SelectContext(ctx, &own, "SELECT * FROM items WHERE forge = ? AND repo = ?", GitHub, repo)
			}
			w.exec("DELETE FROM hides WHERE item IN (SELECT id FROM items WHERE forge = ? AND repo = ?)", GitHub, repo)
			for _, one := range own {
				if at, ok := repos[repo][shelved(one)]; ok && seconds(one.Changed) <= seconds(at) {
					w.exec("INSERT INTO hides (item, changed) VALUES (?, ?)", one.ID, one.Changed)
				}
			}
		}
	})
	return err
}

func (s *items) show(ctx context.Context, id int64) error {
	_, err := s.exec(ctx, "show an item again", "DELETE FROM hides WHERE item = ?", id)
	return err
}

// kept is what a judge said of an item, with checksums of what it was told of the item and of what it goes by.
type kept struct {
	Item    string  `db:"item"`
	Text    string  `db:"text"`
	Rules   string  `db:"rules"`
	Verdict string  `db:"verdict"`
	Used    float64 `db:"used"`
}

// verdict is the last answer of a judge about an item, empty for none.
func (s *items) verdict(ctx context.Context, item string) (kept, error) {
	var res kept
	ok, err := s.get(ctx, "read what the judge said", &res, "SELECT * FROM verdicts WHERE item = ?", item)
	if day := (24 * time.Hour).Seconds(); ok && res.Used < now()-day {
		_, err = s.exec(ctx, "keep that a verdict was used", "UPDATE verdicts SET used = ? WHERE item = ?", now(), item)
	}
	return res, err
}

func (s *items) keepVerdict(ctx context.Context, one kept) error {
	_, err := s.exec(ctx, "keep what the judge said", "INSERT OR REPLACE INTO verdicts (item, text, rules, verdict, used) VALUES (?, ?, ?, ?, ?)",
		one.Item, one.Text, one.Rules, one.Verdict, now())
	return err
}

// thread are the events of an issue as they were read last, with the update time it had then.
func (s *items) thread(ctx context.Context, item string) (events []inbox.Event, updated string, err error) {
	var row struct {
		Updated string `db:"updated"`
		Events  string `db:"events"`
	}
	ok, err := s.get(ctx, "read a thread", &row, "SELECT updated, events FROM threads WHERE item = ?", item)
	if !ok {
		return []inbox.Event{}, "", err
	}
	if err = json.Unmarshal([]byte(row.Events), &events); err != nil {
		return nil, "", fmt.Errorf("read a thread: %w", err)
	}
	return events, row.Updated, nil
}

func (s *items) keepThread(ctx context.Context, item, updated string, events []inbox.Event) error {
	data, err := json.Marshal(events)
	if err != nil {
		return fmt.Errorf("keep a thread: %w", err)
	}
	_, err = s.exec(ctx, "keep a thread", "INSERT OR REPLACE INTO threads (item, updated, events) VALUES (?, ?, ?)", item, updated, string(data))
	return err
}

// tryMonth is whether the month of a forge is due, and then counts as a try, so that one that fails waits as long as
// one that works.
func (s *items) tryMonth(ctx context.Context, forge string, at float64) (bool, error) {
	n, err := s.exec(ctx, "try a month", "INSERT INTO months (forge, tried) VALUES (?, ?) ON CONFLICT(forge) DO UPDATE SET tried = excluded.tried WHERE tried <= ?",
		forge, at, at-monthsGap.Seconds())
	return n > 0, err
}

// month is what was counted last, nil before the first.
func (s *items) month(ctx context.Context, forge string) (*inbox.Month, error) {
	var data string
	ok, err := s.get(ctx, "read the last 30 days", &data, "SELECT data FROM months WHERE forge = ?", forge)
	if !ok {
		return nil, err
	}
	var res *inbox.Month
	if err = json.Unmarshal([]byte(data), &res); err != nil {
		return nil, fmt.Errorf("read the last 30 days: %w", err)
	}
	return res, nil
}

// checked is when the last check of a forge that worked began, 0 for none.
func (s *items) checked(ctx context.Context, forge string) (float64, error) {
	var res float64
	_, err := s.get(ctx, "read the last check", &res, "SELECT checked FROM checks WHERE forge = ?", forge)
	return res, err
}

// folders are the watched repos at GitHub with the checkout of each.
func (s *items) folders(ctx context.Context) (map[string]string, error) {
	reports, err := s.reports(ctx, GitHub)
	if err != nil {
		return nil, err
	}
	res := make(map[string]string, len(reports))
	for repo, one := range reports {
		res[repo] = one.Cwd
	}
	return res, nil
}

func (s *items) keepMonth(ctx context.Context, forge string, month *inbox.Month) error {
	data, err := json.Marshal(month)
	if err != nil {
		return fmt.Errorf("keep the last 30 days: %w", err)
	}
	_, err = s.exec(ctx, "keep the last 30 days", "UPDATE months SET data = ? WHERE forge = ?", string(data), forge)
	return err
}

// now is the present time as the database keeps it.
func now() float64 { return float64(time.Now().UnixMicro()) / 1e6 }

// seconds is a time as a forge writes it, 0 for none.
func seconds(stamp string) float64 {
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return 0
	}
	return float64(at.UnixMicro()) / 1e6
}
