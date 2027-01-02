//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

// chats is a hub whose messages come from a program that brings these chats, and whose judge answers with these requests.
type chats struct {
	*hub
	began time.Time
}

func newChats(t *testing.T) *chats {
	t.Helper()
	h := newHub(t, setup{looks: 10 * time.Millisecond, settings: map[string]string{"messages-command": "chats", "messages-wait-minutes": "0"}})
	h.session(agtermtest.Session{ID: "OWN", Name: "own", Cwd: h.project("app")})
	h.session(agtermtest.Session{ID: "SITE", Name: "site", Cwd: h.project("site")})
	h.round()
	return &chats{hub: h, began: time.Now()}
}

// said is a message, minutes before the start of the test.
func (c *chats) said(id, author string, ago float64, text string) map[string]any {
	return map[string]any{
		"id": id, "author": author, "mine": author == "ann", "text": text, "link": "https://chat.example.com/p/" + id,
		"at": float64(c.began.Unix()) - ago*60,
	}
}

// wants is a request as the judge names it.
func wants(number int, title, project string, posts ...string) map[string]any {
	return map[string]any{
		"number": number, "posts": posts, "title": title, "summary": "More about " + title, "action": "work", "next": "Do it: " + title,
		"owes": "user", "project": project, "complete": true,
	}
}

// bring has the program bring the messages of a chat, and the judge find these requests in them.
func (c *chats) bring(name, kind string, posts []map[string]any, requests ...map[string]any) {
	c.t.Helper()
	c.programs.answer("/bin/sh -c chats", says(asJSON(map[string]any{
		"user": "ann", "cursor": "c", "conversations": []any{map[string]any{"id": name, "name": name, "kind": kind, "posts": posts}},
	})))
	if requests == nil {
		requests = []map[string]any{}
	}
	c.programs.answer("claude", says(asJSON(map[string]any{"structured_output": map[string]any{"requests": requests}})))
}

// messages is the page with the list of messages open, after a check.
func (c *chats) messages(looks ...look) *page {
	c.t.Helper()
	p := c.open(looks...)
	p.click("#to-messages")
	p.until("!document.getElementById('items').hidden && !!document.querySelector('#item-list :is(.item, .resting)')")
	return p
}

func TestMessages_NoCommandHasNoTab(t *testing.T) {
	h := newHub(t)
	h.atForge()
	p := h.open()
	assert.Equal(t, 0, p.count("#to-messages"))
	assert.Equal(t, 1, p.count("#to-github"))
}

func TestMessages_ARequestShowsItsChatAndStartsInTheProjectTheUserPicks(t *testing.T) {
	c := newChats(t)
	c.bring("carol", "direct", []map[string]any{
		c.said("p0", "carol", 180, "the new logo looks great"),
		c.said("p1", "carol", 31, "hi, got a minute?"),
		c.said("p2", "carol", 30, "the export has no last row\nagain"),
		c.said("p3", "ann", 20, "will look at it"),
		c.said("p4", "carol", 12, "thanks! ![chart](https://chat.example.com/a.png)"),
	}, wants(0, "Fix the export", "app", "p1", "p2", "p3", "p4"))
	p := c.messages()
	assert.Equal(t, []string{"Fix the export"}, p.items())
	assert.Equal(t, []string{"1", "carol", "app"}, []string{p.text("#messages-count"), p.text("#item-list .number"), p.text("#item-list .place")})
	p.openItem("Fix the export")
	assert.Equal(t, []string{"app ⌄", "direct message"}, []string{p.text("#item-about .to-project"), p.text("#item-about .number")})
	assert.Equal(t, []string{"Start ⌃R", "", "Hide until it changes", "Open the message"}, p.texts("#item-about .acts button"))
	assert.Equal(t, []string{"post other", "post", "post own", "post"}, p.each("#thread > *", "n.className"))
	assert.Equal(t, "hi, got a minute?\n\nthe export has no last row\nagain", p.str("document.querySelectorAll('#thread .post')[1].querySelector('.text').innerText.trim()"))
	assert.Equal(t, 0, p.count("#thread img"), "a picture is never read from the chat")
	assert.Equal(t, "Do it: Fix the export\nMore about Fix the export", p.str("[...document.querySelectorAll('#owed p')].map((n) => n.textContent).join('\\n')"))

	p.click("#item-about .to-project")
	assert.Equal(t, []string{"app", "site"}, p.texts("#menu button"))
	p.choose("site")
	p.until("document.querySelector('#item-about .to-project')?.textContent === 'site ⌄'")
	assert.Equal(t, "site", p.text("#item-list .place"))
	p.press("Control+r")
	p.until("!!document.querySelector('#item-about .acts .send') && document.querySelector('#item-about .acts .send').textContent === 'Open task'")
	tasks := c.tasks()
	require.Len(t, tasks, 1)
	assert.Equal(t, []string{"Message 1", "messages/1"}, []string{tasks[0].Title, tasks[0].Item})
	assert.True(t, strings.HasSuffix(tasks[0].Project, "/site"), tasks[0].Project)
	assert.Equal(t, 0, p.count("#item-about .to-project"), "a task has its project")
}

func TestMessages_StartWithNoProjectAsksForItFirst(t *testing.T) {
	c := newChats(t)
	posts := []map[string]any{c.said("p1", "dave", 5, "please add bob to the build server")}
	delete(posts[0], "link")
	c.bring("#ops", "channel", posts, wants(0, "Add bob", "", "p1"))
	p := c.messages()
	assert.Equal(t, []string{"no project", "dave in #ops"}, []string{p.text("#item-list .place"), p.text("#item-list .number")})
	entries := p.menu("#item-list >> text=Add bob")
	assert.NotContains(t, entries, "Open the message")
	assert.NotContains(t, entries, "Copy link")
	p.press("Escape")
	p.openItem("Add bob")
	assert.Equal(t, "#ops", p.text("#item-about .number"))
	assert.NotContains(t, p.texts("#item-about .acts button"), "Open the message")
	p.click("#item-about .acts .send")
	p.until("!document.getElementById('menu').hidden")
	assert.Empty(t, c.tasks())
	p.press("Escape")
	assert.Empty(t, c.tasks())
	p.press("Control+r")
	p.choose("app")
	c.eventually("the task began", func() bool { return len(c.tasks()) == 1 })
	assert.True(t, strings.HasSuffix(c.tasks()[0].Project, "/app"))
}

// the open chat stayed as it was, and its news counted as read
func TestMessages_AnOpenRequestShowsWhatComesMeanwhile(t *testing.T) {
	c := newChats(t)
	c.bring("carol", "direct", []map[string]any{c.said("p1", "carol", 30, "fix the export please")}, wants(0, "Fix the export", "app", "p1"))
	p := c.messages()
	p.openItem("Fix the export")
	assert.Equal(t, "Start on this message. Shift+Enter starts a new line", p.attr("#send", "title"))
	c.bring("carol", "direct", []map[string]any{c.said("p2", "carol", 0, "it is urgent")}, wants(1, "Fix the export", "app", "p1", "p2"))
	p.asks("/api/check", func() { p.click("#items :is(#folds, .list-ends) button:has-text('Checked')") })
	p.until("document.querySelectorAll('#thread .post').length === 2")
	assert.Equal(t, []string{"fix the export please", "it is urgent"}, p.each("#thread .post .text .text", "n.textContent.trim()"))
}

func TestMessages_AHiddenRequestComesBackWithNews(t *testing.T) {
	c := newChats(t)
	first := c.said("p1", "carol", 5, "fix the export please")
	c.bring("carol", "direct", []map[string]any{first}, wants(0, "Fix the export", "app", "p1"))
	p := c.messages()
	p.openItem("Fix the export")
	p.click("#item-about >> text=Hide until it changes")
	p.until("!document.querySelector('#item-list .item')")
	assert.Equal(t, []string{"Nothing needs you1 chat checked just now"}, p.texts("#item-list .resting h2"))
	c.bring("carol", "direct", []map[string]any{c.said("p2", "carol", 0, "it is urgent")}, wants(1, "Fix the export today", "app", "p1", "p2"))
	p.asks("/api/check", func() { p.click("#items :is(#folds, .list-ends) button:has-text('Checked')") })
	p.until("document.querySelector('#item-list .item h3')?.textContent === 'Fix the export today'")
}

func TestMessages_ATypedTextStartsATaskWithIt(t *testing.T) {
	c := newChats(t)
	c.bring("carol", "direct", []map[string]any{c.said("p1", "carol", 5, "fix the export please")}, wants(0, "Fix the export", "app", "p1"))
	p := c.messages()
	p.openItem("Fix the export")
	assert.Equal(t, "Say what to do with this message, or press Start", p.attr("#box", "placeholder"))
	p.types("only look into it")
	p.press("Enter")
	c.eventually("the task began", func() bool { return len(c.tasks()) == 1 })
	task := c.tasks()[0]
	assert.Equal(t, "message 1", task.Title)
	assert.Equal(t, "only look into it\nhttps://chat.example.com/p/p1", c.lines(task.ID)[0].Text)
}

func TestMessages_OfSeveralPickedOnesTheOneWithNoProjectStays(t *testing.T) {
	c := newChats(t)
	c.bring("carol", "direct", []map[string]any{c.said("p1", "carol", 6, "fix the export"), c.said("p2", "carol", 5, "and add bob")},
		wants(0, "Fix the export", "app", "p1"), wants(0, "Add bob", "", "p2"))
	p := c.messages()
	for _, title := range []string{"Fix the export", "Add bob"} {
		p.check(title)
	}
	p.click("#picks .send")
	c.eventually("one task began", func() bool { return len(c.tasks()) == 1 })
	assert.Equal(t, "carol was not started. Pick the project of this message first", p.said())
	assert.Equal(t, 1, p.count("#item-list .picked"))
	p.press("Control+s")
	assert.Equal(t, 1, p.count(fmt.Sprintf("#item-list section:has-text(%s)", quoted("no project"))))
}

func TestMessages_ASettledRequestWithATextCanStillGetAProject(t *testing.T) {
	c := newChats(t)
	c.bring("carol", "direct", []map[string]any{c.said("p1", "carol", 5, "add bob")}, wants(0, "Add bob", "", "p1"))
	p := c.messages()
	p.openItem("Add bob")
	p.types("only look into it")
	c.eventually("the text is kept", func() bool { return len(c.itemDrafts()) == 1 })
	settled := wants(1, "Add bob", "", "p1", "p2")
	settled["action"] = "done"
	c.bring("carol", "direct", []map[string]any{c.said("p2", "ann", 0, "done")}, settled)
	p.asks("/api/check", func() { p.click("#items :is(#folds, .list-ends) button:has-text('Checked')") })
	p.until("document.querySelectorAll('#thread .post').length === 2")
	p.click("#item-about .to-project")
	p.choose("site")
	p.until("document.querySelector('#item-about .to-project')?.textContent === 'site ⌄'")
}

func TestMessages_AProjectIsPickedFromWhatCameInByItsFullName(t *testing.T) {
	c := newChats(t)
	for id, folder := range map[string]string{"A": "work/src/app", "B": "own/src/app"} {
		c.session(agtermtest.Session{ID: id, Name: id, Cwd: c.project(folder)})
	}
	waiting := wants(0, "Add bob", "", "p2")
	waiting["action"] = "waiting"
	c.bring("carol", "direct", []map[string]any{c.said("p1", "carol", 5, "fix the export"), c.said("p2", "carol", 4, "add bob")}, wants(0, "Fix the export", "site", "p1"), waiting)
	p := c.messages()
	p.until("!!document.querySelector('#events [data-item]')")
	p.menu("#events >> text=Add bob")
	p.click("#menu >> text=Start a task")
	p.until("!document.getElementById('menu').hidden && document.getElementById('menu').textContent.includes('site')")
	entries := p.texts("#menu button")
	assert.Contains(t, entries, "work/src/app")
	p.choose("own/src/app")
	c.eventually("the task began", func() bool { return len(c.tasks()) == 1 })
	assert.True(t, strings.HasSuffix(c.tasks()[0].Project, "/own/src/app"))
}
