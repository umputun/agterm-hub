//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge"
)

const (
	gitlabHost = "gitlab.com"
	version    = "2026-12-01T00:00:00Z" // of an item that did not change yet
	later      = "2026-12-03T00:00:00Z"
)

// item is one of a forge as found puts it into the list. What is empty gets a value there.
type item struct {
	number  int
	title   string // "add a flag"
	forge   string // forge.GitHub
	repo    string // owner/app
	kind    string // pr
	section string // needs
	cwd     string // where work on it starts
	author  string // alice
	reason  string // "a new PR"
	more    string
	action  string
	owes    string
	at      float64
	changed string // version
	thread  inbox.Thread
	uploads map[string]string
	bare    bool // without a thread
}

// atForge has the window at a forge: a session in a checkout from that host, github.com by default.
func (h *hub) atForge(host ...string) {
	h.t.Helper()
	h.session(agtermtest.Session{ID: "OWN", Name: "own", Cwd: h.checkout("own", host...)})
	h.round()
}

// found puts an item into the list of its forge, or changes the one of its number, and gives its id.
func (h *hub) found(i item) inbox.ID {
	h.t.Helper()
	set := func(field *string, value string) {
		if *field == "" {
			*field = value
		}
	}
	set(&i.title, "add a flag")
	set(&i.forge, forge.GitHub)
	set(&i.repo, "owner/app")
	set(&i.kind, "pr")
	set(&i.section, "needs")
	set(&i.author, "alice")
	set(&i.reason, "a new PR")
	set(&i.changed, version)
	if i.at == 0 {
		i.at = float64(time.Now().Unix() - int64(i.number))
	}
	if i.thread.Opening.Author == "" && !i.bare {
		i.thread = thread()
	}
	host, path := "github.com", map[string]string{"pr": "pull", "issue": "issues", "discussion": "discussions"}[i.kind]
	if i.forge == forge.GitLab {
		host, path = gitlabHost, map[string]string{"pr": "-/merge_requests", "issue": "-/issues"}[i.kind]
	}
	address := fmt.Sprintf("https://%s/%s/%s/%d", host, i.repo, path, i.number)
	talk, uploads := "", "{}"
	if !i.bare {
		talk = asJSON(i.thread)
	}
	if i.uploads != nil {
		uploads = asJSON(i.uploads)
	}
	var id int64
	err := h.items.GetContext(h.t.Context(), &id, `INSERT INTO items (forge, host, repo, kind, number, cwd, title, url, author, section, reason, more, action, owes, at, changed, thread, uploads)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (host, repo, kind, number) DO UPDATE SET cwd = excluded.cwd, title = excluded.title, author = excluded.author,
section = excluded.section, reason = excluded.reason, more = excluded.more, action = excluded.action, owes = excluded.owes, at = excluded.at, changed = excluded.changed,
thread = excluded.thread, uploads = excluded.uploads RETURNING id`, i.forge, host, i.repo, i.kind, i.number, i.cwd, i.title, address, i.author, i.section, i.reason, i.more, i.action, i.owes,
		i.at, i.changed, talk, uploads)
	require.NoError(h.t, err)
	h.itemsSQL("INSERT OR IGNORE INTO reports (forge, repo, cwd, read_at) VALUES (?, ?, ?, ?)", i.forge, i.repo, i.cwd, time.Now().Unix())
	return inbox.NewID("forge", id)
}

// month is what the page tells about the last 30 days at a forge when nothing there needs the user. It gets its days here.
func (h *hub) month(at string, m inbox.Month) {
	h.t.Helper()
	y, month, day := time.Now().Date()
	for n := 29; n >= 0; n-- {
		m.Days = append(m.Days, float64(time.Date(y, month, day-n, 0, 0, 0, 0, time.Local).Unix()))
	}
	h.itemsSQL("INSERT OR REPLACE INTO months (forge, tried, data) VALUES (?, ?, ?)", at, time.Now().Unix(), asJSON(m))
}

// attention is the page with the list of GitHub open.
func (h *hub) attention(looks ...look) *page {
	h.t.Helper()
	if _, ok := h.app.Session("OWN"); !ok {
		h.atForge()
	}
	p := h.open(looks...)
	p.click("#to-github")
	p.until("!document.getElementById('items').hidden")
	return p
}

// items are the titles of the rows in the list of a forge, or of those of a selector.
func (p *page) items(selector ...string) []string {
	p.t.Helper()
	at := "#item-list .item"
	if len(selector) > 0 {
		at = selector[0]
	}
	return p.each(at, "n.querySelector('h3').textContent")
}

// openItem opens an item by its title, and waits for its thread.
func (p *page) openItem(title string) {
	p.t.Helper()
	p.click(fmt.Sprintf("#item-list h3:text-is(%s)", quoted(title)))
	p.until("document.querySelector('#item-about h2')?.textContent === " + quoted(title) + " && !!document.querySelector('#thread .post')")
}

// itemsSQL changes the lists of the forges past the server, and has it read them. An id among args goes in as its number.
func (h *hub) itemsSQL(query string, args ...any) {
	h.t.Helper()
	for i, arg := range args {
		if id, ok := arg.(inbox.ID); ok {
			_, args[i] = id.Split()
		}
	}
	_, err := h.items.ExecContext(h.t.Context(), query, args...)
	require.NoError(h.t, err)
	// it marks no item, and with that the lists as changed
	h.post("/api/seen-item", map[string]any{"item": inbox.NewID("forge", 1<<40), "changed": ""})
}

// checked is a check of a forge that ended just now, or so long ago, with an error or none.
func (h *hub) checked(at, failed string, before time.Duration) {
	h.t.Helper()
	h.itemsSQL(`INSERT INTO checks (forge, checked, error) VALUES (?, ?, ?) ON CONFLICT (forge) DO UPDATE SET error = excluded.error,
checked = CASE excluded.error WHEN '' THEN excluded.checked ELSE checked END`, at, float64(time.Now().Add(-before).UnixMilli())/1000, failed)
}

// looked is the version of an item the user has seen.
func (h *hub) looked(id inbox.ID) string {
	h.t.Helper()
	h.settles()
	_, number := id.Split()
	res := []string{}
	require.NoError(h.t, h.items.SelectContext(h.t.Context(), &res, "SELECT changed FROM looked WHERE item = ?", number))
	return strings.Join(res, " ")
}

// hidden is the version of an item the user hid, "" for one he did not hide.
func (h *hub) hidden(id inbox.ID) string {
	h.t.Helper()
	h.settles()
	_, number := id.Split()
	res := []string{}
	require.NoError(h.t, h.items.SelectContext(h.t.Context(), &res, "SELECT changed FROM hides WHERE item = ?", number))
	return strings.Join(res, " ")
}

// thread is the talk on an item: an opening of alice, and these comments of bob.
func thread(comments ...string) inbox.Thread {
	res := inbox.Thread{Opening: inbox.Post{Author: "alice", At: "2026-12-01T10:00:00Z", Body: "please look"}, Events: []inbox.Event{}}
	for n, one := range comments {
		res.Events = append(res.Events, comment(fmt.Sprintf("2026-12-02T10:%02d:00Z", n), one))
	}
	return res
}

func opening(body string, t inbox.Thread) inbox.Thread { t.Opening.Body = body; return t }

func comment(at, body string) inbox.Event {
	return inbox.Event{Kind: "comment", Author: "bob", At: at, Body: body}
}

// system is a line of a thread about what bob did.
func system(kind, at, body string) inbox.Event {
	return inbox.Event{Kind: kind, Author: "bob", At: at, Body: body}
}

func with(t inbox.Thread, more ...inbox.Event) inbox.Thread {
	t.Events = append(append([]inbox.Event{}, t.Events...), more...)
	return t
}

func asJSON(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

// long is a text that is higher than any page.
var long = func() string {
	lines := make([]string, 60)
	for n := range lines {
		lines[n] = fmt.Sprintf("line %d", n)
	}
	return strings.Join(lines, "\n\n")
}()
