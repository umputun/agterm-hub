package messages

import (
	"context"
	_ "embed" // the schema
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/umputun/agterm-hub/app/sqlite"
)

//go:embed schema.sql
var schema string

// versions has one script for each version of the schema, run in order from the one a file is at.
var versions = []string{schema}

const (
	// an older message asks no judge unless its request is open
	newsFor  = 7 * 24 * time.Hour
	keptFor  = 30 * 24 * time.Hour
	dayAhead = 24 * time.Hour
	// how many messages of a chat are given to the judge at once, and how many are shown
	postsMost = 100
	// after so many answers in a row that cannot be used a chat waits for news
	failedMost = 3
)

// book is the database of the chats and requests. This process is its only writer.
type book struct {
	*sqlite.DB
}

// state is where the adapter goes on and how the last check went.
type state struct {
	Command string  `db:"command"`
	Cursor  string  `db:"cursor"`
	User    string  `db:"user"`
	Brought float64 `db:"brought"`
	Checked float64 `db:"checked"`
	Error   string  `db:"error"`
	Opened  bool    `db:"opened"`
}

// chat is a conversation as its judge is asked about it.
type chat struct {
	ID    string    `db:"id"`
	Name  string    `db:"name"`
	Kind  string    `db:"kind"`
	posts []post    // the oldest first
	more  bool      // there is more news, later than these
	open  []request // found earlier and not settled
	// of each message that belongs to a request, whether one of them is still open
	owned map[string]bool
}

// request is one thing somebody wants from the user, as it is kept.
type request struct {
	Number    int64   `db:"number"`
	Chat      string  `db:"chat"`
	Title     string  `db:"title"`
	Summary   string  `db:"summary"`
	Next      string  `db:"next"`
	Action    string  `db:"action"`
	Owes      string  `db:"owes"`
	Suggested string  `db:"suggested"`
	Picked    string  `db:"picked"`
	Version   int64   `db:"version"`
	Held      float64 `db:"held"`
	Closed    float64 `db:"closed"`
	posts     []string
}

// row is a request with what the list shows of its chat and its messages.
type row struct {
	request
	Name   string  `db:"name"`
	Kind   string  `db:"kind"`
	Author string  `db:"author"` // who asked first
	Link   string  `db:"link"`   // of the newest message of others in it
	At     float64 `db:"at"`     // of the newest one
	New    bool    `db:"new"`
	Hidden bool    `db:"hidden"`
	Read   float64 `db:"read"` // up to when the judge knows its chat
}

func openBook(ctx context.Context, path string) (*book, error) {
	db, err := sqlite.Open(ctx, path, versions)
	if err != nil {
		return nil, fmt.Errorf("open the messages: %w", err)
	}
	return &book{DB: db}, nil
}

func (b *book) state(ctx context.Context) (state, error) {
	var res state
	_, err := b.Get(ctx, "read how the last check went", &res, "SELECT command, cursor, user, brought, checked, error, opened FROM feed")
	return res, err
}

// open keeps that the user opened the list.
func (b *book) open(ctx context.Context) error {
	_, err := b.Exec(ctx, "keep that the list was opened", "UPDATE feed SET opened = 1")
	return err
}

// save keeps what a run of the adapter brought, and its cursor with it: one without the other would lose messages.
func (b *book) save(ctx context.Context, got batch, at float64) error {
	_, err := b.Tx(ctx, "keep the new messages", func(tx *sqlite.Tx) {
		// an adapter with nothing new can leave its cursor out
		tx.Exec(`UPDATE feed SET cursor = CASE WHEN ?2 = '' AND command = ?1 THEN cursor ELSE ?2 END, command = ?1,
			user = ifnull(nullif(?3, ''), user), brought = ?4`, got.command, got.cursor, got.user, at)
		for _, one := range got.chats {
			b.add(tx, one, at)
		}
	})
	return err
}

func (b *book) add(tx *sqlite.Tx, got talk, at float64) {
	tx.Exec(`INSERT INTO chats (id, name, kind) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, kind = excluded.kind`, got.id, got.name, got.kind)
	news := false
	for _, one := range got.posts {
		var had post
		known := tx.Get(&had, "SELECT * FROM posts WHERE chat = ? AND id = ?", got.id, one.ID)
		if one.Deleted {
			if !known {
				continue
			}
			one = had
			one.Text, one.Files, one.Deleted = "", "[]", true
		}
		one.News = had.News
		if !known || !one.same(had) {
			one.News = one.At > at-newsFor.Seconds() || had.News || b.isOpen(tx, one)
			news = news || one.News
		}
		if one == had {
			continue
		}
		tx.Named(`INSERT OR REPLACE INTO posts (chat, id, thread, author, mine, at, text, link, files, deleted, news)
			VALUES (:chat, :id, :thread, :author, :mine, :at, :text, :link, :files, :deleted, :news)`, one)
	}
	if news {
		tx.Exec("UPDATE chats SET failed = 0 WHERE id = ? AND failed > 0", got.id)
	}
}

// isOpen tells whether a message belongs to an open request.
func (b *book) isOpen(tx *sqlite.Tx, one post) bool {
	var found bool
	tx.Get(&found, `SELECT EXISTS (SELECT 1 FROM request_posts JOIN requests ON number = request
		WHERE chat = ? AND post = ? AND closed = 0)`, one.Chat, one.ID)
	return found
}

// due are the chats with something new for the judge, the one that was tried longest ago first. News that fill leaves out is
// taken as read, which is what was taken back or got too old and is in no open request. So is what only the user wrote
// where no request is open.
func (b *book) due(ctx context.Context, at float64) ([]chat, error) {
	_, err := b.Tx(ctx, "take messages as read", func(tx *sqlite.Tx) {
		tx.Exec(`UPDATE posts SET news = 0 WHERE news = 1 AND (deleted = 1 OR at <= ?) AND (chat, id) NOT IN
			(SELECT chat, post FROM request_posts JOIN requests ON number = request WHERE closed = 0)`, at-newsFor.Seconds())
		tx.Exec(`UPDATE posts SET news = 0 WHERE news = 1
			AND chat NOT IN (SELECT chat FROM posts WHERE news = 1 AND mine = 0)
			AND chat NOT IN (SELECT chat FROM requests WHERE closed = 0)`)
	})
	if err != nil {
		return nil, err
	}
	var res []chat
	err = b.Read.SelectContext(ctx, &res, `SELECT id, name, kind FROM chats
		WHERE failed < ? AND id IN (SELECT chat FROM posts WHERE news = 1) ORDER BY tried, id`, failedMost)
	if err != nil {
		return nil, fmt.Errorf("read which chats have news: %w", err)
	}
	return res, nil
}

// fill gives a chat its messages and its open requests, as its judge gets them. Of a lot of news these are the oldest, with
// nothing that came later, so that no part is judged before what was said ahead of it.
func (b *book) fill(ctx context.Context, c *chat, at float64) error {
	since := at - newsFor.Seconds()
	later := post{At: math.MaxFloat64}
	var err error
	c.more, err = b.Get(ctx, "count the news of a chat", &later, `SELECT * FROM posts WHERE chat = ? AND news = 1 AND deleted = 0 AND at > ?
		ORDER BY at, id LIMIT 1 OFFSET ?`, c.ID, since, postsMost)
	if err != nil {
		return err
	}
	// those of open requests, the news and the newest ones, and what these answer
	err = b.Read.SelectContext(ctx, &c.posts, `
		WITH own AS (SELECT post AS id FROM request_posts JOIN requests ON number = request WHERE chat = ?1 AND closed = 0),
			recent AS (SELECT id FROM posts WHERE chat = ?1 AND at > ?2 AND deleted = 0 AND (at, id) < (?4, ?5)
				ORDER BY news DESC, at DESC, id DESC LIMIT ?3),
			given AS (SELECT id, thread FROM posts WHERE chat = ?1 AND (id IN (SELECT id FROM own) OR id IN (SELECT id FROM recent)))
		SELECT * FROM posts WHERE chat = ?1 AND (id IN (SELECT id FROM given) OR id IN (SELECT thread FROM given)) ORDER BY at, id`,
		c.ID, since, postsMost, later.At, later.ID)
	if err != nil {
		return fmt.Errorf("read the messages of a chat: %w", err)
	}
	if err = b.Read.SelectContext(ctx, &c.open, "SELECT * FROM requests WHERE chat = ? AND closed = 0 ORDER BY number", c.ID); err != nil {
		return fmt.Errorf("read the open requests of a chat: %w", err)
	}
	var owned []struct {
		Request int64  `db:"request"`
		Post    string `db:"post"`
		Open    bool   `db:"open"`
	}
	err = b.Read.SelectContext(ctx, &owned, `SELECT request, post, closed = 0 AS open FROM request_posts
		JOIN requests ON number = request WHERE chat = ? ORDER BY request, post`, c.ID)
	if err != nil {
		return fmt.Errorf("read what belongs to the requests of a chat: %w", err)
	}
	c.owned = map[string]bool{}
	for _, one := range owned {
		c.owned[one.Post] = c.owned[one.Post] || one.Open
		for i := range c.open {
			if c.open[i].Number == one.Request {
				c.open[i].posts = append(c.open[i].posts, one.Post)
			}
		}
	}
	return nil
}

// judged keeps what an answer changes, and that the messages were read which the judge was given.
func (b *book) judged(ctx context.Context, c chat, changes []change, r round) error {
	ids := make([]string, len(c.posts))
	for i, one := range c.posts {
		ids[i] = one.ID
	}
	given, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("keep the requests of a chat: %w", err)
	}
	_, err = b.Tx(ctx, "keep the requests of a chat", func(tx *sqlite.Tx) {
		tx.Exec("UPDATE posts SET news = 0 WHERE chat = ? AND news = 1 AND id IN (SELECT value FROM json_each(?))", c.ID, string(given))
		tx.Exec("UPDATE chats SET failed = 0, tried = ?1, read = CASE WHEN ?2 THEN read ELSE ?1 END WHERE id = ?3", r.at, c.more, c.ID)
		for _, one := range changes {
			number := one.number
			if number == 0 {
				until := r.hold
				if one.complete {
					until = 0
				}
				tx.Get(&number, `INSERT INTO requests (chat, title, summary, next, action, owes, suggested, held)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING number`,
					c.ID, one.title, one.summary, one.next, one.action, one.owes, one.suggested, until)
			} else {
				b.update(tx, one, r.at)
			}
			for _, id := range one.posts {
				tx.Exec("INSERT OR IGNORE INTO request_posts (request, post) VALUES (?, ?)", number, id)
			}
		}
	})
	return err
}

func (b *book) update(tx *sqlite.Tx, one change, at float64) {
	closed := 0.0
	if one.action == actionDone {
		closed = at
	}
	tx.Exec(`UPDATE requests SET title = ifnull(nullif(?, ''), title), summary = ifnull(nullif(?, ''), summary), next = ?, action = ?,
		owes = ?, suggested = ifnull(nullif(?, ''), suggested), version = version + ?, closed = ?,
		held = CASE WHEN ? THEN 0 ELSE held END WHERE number = ?`,
		one.title, one.summary, one.next, one.action, one.owes, one.suggested, one.news, closed, one.complete || closed > 0, one.number)
}

// unusable counts an answer that could not be used.
func (b *book) unusable(ctx context.Context, id string, at float64) error {
	_, err := b.Exec(ctx, "keep that a chat was not read", "UPDATE chats SET failed = failed + 1, tried = ? WHERE id = ?", at, id)
	return err
}

// tried puts a chat behind the others for the next check.
func (b *book) tried(ctx context.Context, id string, at float64) error {
	_, err := b.Exec(ctx, "keep that a chat was tried", "UPDATE chats SET tried = ? WHERE id = ?", at, id)
	return err
}

// again has the chats tried that were given up on.
func (b *book) again(ctx context.Context) error {
	_, err := b.Exec(ctx, "try chats again", "UPDATE chats SET failed = 0 WHERE failed > 0")
	return err
}

// end keeps how a check went and shows the requests that were held until the given time. It tells when the wait of the
// next one is over, 0 for none.
func (b *book) end(ctx context.Context, failure string, began, until float64) (float64, error) {
	var next float64
	_, err := b.Tx(ctx, "keep how the check went", func(tx *sqlite.Tx) {
		tx.Exec("UPDATE feed SET error = ?1, checked = CASE WHEN ?1 = '' THEN ?2 ELSE checked END", failure, began)
		tx.Exec("UPDATE chats SET read = (SELECT brought FROM feed) WHERE id NOT IN (SELECT chat FROM posts WHERE news = 1)")
		tx.Exec("UPDATE requests SET held = 0 WHERE held > 0 AND held <= ?", until)
		tx.Get(&next, "SELECT ifnull(min(held), 0) FROM requests WHERE held > 0")
	})
	return next, err
}

// prune deletes what is over for long, but for the requests with a text of the user in their box.
func (b *book) prune(ctx context.Context, drafted []int64, at float64) error {
	list, err := json.Marshal(append([]int64{}, drafted...))
	if err != nil {
		return fmt.Errorf("delete old messages: %w", err)
	}
	old := at - keptFor.Seconds()
	_, err = b.Tx(ctx, "delete old messages", func(tx *sqlite.Tx) {
		tx.Exec(`DELETE FROM requests WHERE number NOT IN (SELECT value FROM json_each(?1)) AND (closed > 0 AND closed < ?2
			OR EXISTS (SELECT 1 FROM hides WHERE request = number AND hides.version = requests.version AND hides.at < ?2))`, string(list), old)
		tx.Exec("DELETE FROM request_posts WHERE request NOT IN (SELECT number FROM requests)")
		tx.Exec("DELETE FROM looked WHERE request NOT IN (SELECT number FROM requests)")
		tx.Exec("DELETE FROM hides WHERE request NOT IN (SELECT number FROM requests)")
		// what a request consists of stays, and the start of a thread that goes on
		tx.Exec(`WITH own AS (SELECT posts.chat, posts.id, posts.thread FROM request_posts JOIN requests ON number = request
				JOIN posts ON posts.chat = requests.chat AND posts.id = post)
			DELETE FROM posts WHERE at < ?1 AND (chat, id) NOT IN (SELECT chat, id FROM own)
				AND (chat, id) NOT IN (SELECT chat, thread FROM own) AND (chat, id) NOT IN (SELECT chat, thread FROM posts WHERE at >= ?1)`, old)
		tx.Exec("DELETE FROM chats WHERE id NOT IN (SELECT chat FROM posts) AND id NOT IN (SELECT chat FROM requests)")
	})
	return err
}

// rows are the requests a window shows, the newest first. One that is settled is among them only while drafted has it.
func (b *book) rows(ctx context.Context, window string, drafted []int64) ([]row, error) {
	list, err := json.Marshal(append([]int64{}, drafted...))
	if err != nil {
		return nil, fmt.Errorf("read the requests: %w", err)
	}
	var res []row
	err = b.Read.SelectContext(ctx, &res, rowsQuery+` WHERE held = 0 AND (closed = 0 OR number IN (SELECT value FROM json_each(?)))
		ORDER BY at DESC, number DESC`, window, string(list))
	if err != nil {
		return nil, fmt.Errorf("read the requests: %w", err)
	}
	return res, nil
}

// row is one request, also one that is settled.
func (b *book) row(ctx context.Context, number int64) (row, bool, error) {
	var res row
	ok, err := b.Get(ctx, "read a request", &res, rowsQuery+" WHERE number = ? AND held = 0", "", number)
	return res, ok, err
}

// rowsQuery takes a window first, for what was seen there.
const rowsQuery = `
	SELECT requests.*, chats.name, chats.kind, chats.read,
		ifnull((SELECT author FROM request_posts JOIN posts ON posts.chat = requests.chat AND posts.id = post
			WHERE request = number AND mine = 0 ORDER BY posts.at, posts.id LIMIT 1), '') AS author,
		ifnull((SELECT link FROM request_posts JOIN posts ON posts.chat = requests.chat AND posts.id = post
			WHERE request = number AND mine = 0 AND deleted = 0 AND link != '' ORDER BY posts.at DESC, posts.id DESC LIMIT 1), '') AS link,
		ifnull((SELECT max(posts.at) FROM request_posts JOIN posts ON posts.chat = requests.chat AND posts.id = post
			WHERE request = number), 0) AS at,
		looked.version IS NOT requests.version AS new, hides.version IS requests.version AS hidden
	FROM requests JOIN chats ON chats.id = requests.chat LEFT JOIN looked ON looked.request = number AND looked.window = ?
		LEFT JOIN hides ON hides.request = number`

// unread names the chats that were given up on.
func (b *book) unread(ctx context.Context) ([]string, error) {
	var res []string
	if err := b.Read.SelectContext(ctx, &res, "SELECT name FROM chats WHERE failed >= ? ORDER BY name", failedMost); err != nil {
		return nil, fmt.Errorf("read which chats were not read: %w", err)
	}
	return res, nil
}

// watched is how many chats are known.
func (b *book) watched(ctx context.Context) (int, error) {
	var res int
	_, err := b.Get(ctx, "count the chats", &res, "SELECT count(*) FROM chats")
	return res, err
}

// versions of all requests by their numbers, those on hold left out.
func (b *book) versions(ctx context.Context) (map[int64]int64, error) {
	var found []request
	if err := b.Read.SelectContext(ctx, &found, "SELECT number, version FROM requests WHERE held = 0"); err != nil {
		return nil, fmt.Errorf("read the versions of the requests: %w", err)
	}
	res := make(map[int64]int64, len(found))
	for _, one := range found {
		res[one.Number] = one.Version
	}
	return res, nil
}

// around is the part of a chat that is shown for a request.
type around struct {
	posts     []post // the oldest first
	own       map[string]bool
	truncated bool
}

// talk is the chat around a request: its own messages, what these answer, and the newest from a day before its first one.
func (b *book) talk(ctx context.Context, one request) (around, error) {
	var res around
	const mine = "SELECT post FROM request_posts WHERE request = ?2"
	const since = "(SELECT min(at) FROM posts WHERE chat = ?1 AND id IN (" + mine + ")) - ?3"
	from := dayAhead.Seconds()
	err := b.Read.SelectContext(ctx, &res.posts, `
		WITH recent AS (SELECT id FROM posts WHERE chat = ?1 AND deleted = 0 AND at >= `+since+` ORDER BY at DESC, id DESC LIMIT ?4)
		SELECT * FROM posts WHERE chat = ?1 AND deleted = 0 AND (id IN (`+mine+`) OR id IN (SELECT id FROM recent)
			OR id IN (SELECT thread FROM posts WHERE chat = ?1 AND id IN (`+mine+`))) ORDER BY at, id`, one.Chat, one.Number, from, postsMost)
	if err != nil {
		return around{}, fmt.Errorf("read the messages of a request: %w", err)
	}
	var ids []string
	if err = b.Read.SelectContext(ctx, &ids, "SELECT post FROM request_posts WHERE request = ?", one.Number); err != nil {
		return around{}, fmt.Errorf("read which messages belong to a request: %w", err)
	}
	var count int
	if _, err = b.Get(ctx, "count the messages of a chat", &count, "SELECT count(*) FROM posts WHERE chat = ?1 AND deleted = 0 AND at >= "+since,
		one.Chat, one.Number, from); err != nil {
		return around{}, err
	}
	res.own, res.truncated = make(map[string]bool, len(ids)), count > postsMost
	for _, id := range ids {
		res.own[id] = true
	}
	return res, nil
}

// look keeps the version of a request that was seen in a window.
func (b *book) look(ctx context.Context, window string, number int64, version string) error {
	_, err := b.Exec(ctx, "keep what was seen", "INSERT OR REPLACE INTO looked (window, request, version) VALUES (?, ?, ?)", window, number, version)
	return err
}

// hide keeps a request hidden until others write on it, and tells if it still was as the user saw it.
func (b *book) hide(ctx context.Context, number int64, version string, at float64) (bool, error) {
	n, err := b.Exec(ctx, "hide a request", `INSERT OR REPLACE INTO hides (request, version, at)
		SELECT number, version, ? FROM requests WHERE number = ? AND version = CAST(? AS INTEGER)`, at, number, version)
	return n > 0, err
}

func (b *book) show(ctx context.Context, number int64) error {
	_, err := b.Exec(ctx, "show a request again", "DELETE FROM hides WHERE request = ?", number)
	return err
}

// pick keeps the project the user chose, and tells if the request is still there.
func (b *book) pick(ctx context.Context, number int64, folder string) (bool, error) {
	n, err := b.Exec(ctx, "keep the project of a request", "UPDATE requests SET picked = ? WHERE number = ?", folder, number)
	return n > 0, err
}

// seconds is a time as it is kept. moment gives the same time back, to the microsecond.
func seconds(at time.Time) float64 { return float64(at.UnixMicro()) / 1e6 }

func moment(at float64) time.Time { return time.UnixMicro(int64(math.Round(at * 1e6))) }
