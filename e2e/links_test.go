//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

// linksOf are the words and the address of each link in a selector.
func (p *page) linksOf(selector string) [][2]string {
	p.t.Helper()
	return get[[][2]string](p, "[...document.querySelectorAll("+quoted(selector)+")].map((a) => [a.textContent, a.title])")
}

// openedOver are the addresses or paths the server opened over the page of the hub, by the field that has them.
func (h *hub) openedOver(field string) []string {
	h.t.Helper()
	res := []string{}
	for _, one := range h.app.Requests("session.overlay.open") {
		if source, _ := one.Args[field].(string); source != "" && !strings.Contains(source, "/?t=") {
			res = append(res, source)
		}
	}
	return res
}

// toFirstChat goes to the chats and opens the first one there, unless one is open.
func (p *page) toFirstChat() {
	p.t.Helper()
	p.press("Control+j")
	if !p.sees("#chat") {
		p.click(".chat-row")
	}
	p.until("document.querySelector('#chat .mine')?.offsetHeight > 0")
}

func TestMention_OpensItsTaskWhereverItIsNamed(t *testing.T) {
	h := newHub(t)
	one := h.work("S1", "restart after tasks 2 and 3", "app")
	h.work("S2", "two", "web")
	h.work("S3", "three", "app")
	h.writes(one, store.AuthorUser, store.KindText, "wait for task 3")
	h.says(one, "after tasks 2, #3 and 99, task 2, **Task 3**, not #2, `task 2`, task 25, subtask 2, /task 2, task 2.5, in task 3, 2 failed or [task 2](http://e.example.com/a)")
	p := h.open()
	p.click(".task >> text=restart after")
	p.until("document.querySelector('#lines .claude [data-task]') !== null")
	assert.Equal(t, [][2]string{{"2", "two"}, {"#3", "three"}, {"2", "two"}, {"3", "three"}, {"3", "three"}}, p.linksOf("#lines .claude [data-task]"))
	assert.Equal(t, [][2]string{{"2", "two"}, {"3", "three"}}, p.linksOf("#about h2 a"))
	assert.Equal(t, [][2]string{{"2", "two"}, {"3", "three"}, {"3", "three"}}, p.linksOf("#lines .you a"))
	assert.Zero(t, p.count("#board a"))
	p.click("#lines .claude [data-task='2']")
	assert.Equal(t, "two", p.title())
	p.click(".task >> text=restart after")
	p.click("#about h2 [data-task='3']")
	assert.Equal(t, "three", p.title())
}

func TestMention_InAChatLeadsToItsTaskPastAFilterAndTakesNoTextAlong(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.answered("where?", "see task 2")
	p.types("new work")
	p.toFirstChat()
	p.focus("#dialogue [data-task]")
	p.press("Enter")
	p.until(openTitle + " === 'two'")
	assert.True(t, p.sees("#board"))
	assert.Empty(t, p.box())
	p.press("Escape")
	assert.Equal(t, []string{"New task", "new work"}, []string{p.str("document.querySelector('#bound b').textContent"), p.box()})
	p.press("Control+f")
	p.types("where")
	p.toFirstChat()
	p.click("#dialogue [data-task]")
	p.until(openTitle + " === 'two'")
	assert.Empty(t, p.str("document.getElementById('query').value"))
	assert.Contains(t, p.titles(), "two")
}

func TestMention_SaidBeforeItsTaskIsListedBecomesALinkWithIt(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	h.work("S2", "two", "app")
	h.front.edits("/api/state", func(reply map[string]any) {
		if tasks, _ := reply["tasks"].([]any); len(tasks) > 1 {
			reply["tasks"] = tasks[:1]
		}
	})
	p := h.open()
	h.tells("note", h.asked("fix it"), "Started it as task 2")
	p.until("document.getElementById('asked').innerText.includes('task 2')")
	assert.Zero(t, p.count("#asked a"))
	h.front.edits("/api/state", nil)
	h.claude("S1").run("stage", "implementing", "at it")
	p.until("document.querySelector('#asked [data-task]')?.title === 'two'")
}

func TestMention_OfACompletedTaskStaysInCompletedAndOneAtWorkLeavesIt(t *testing.T) {
	h := newHub(t)
	h.trio()
	h.claude("S1").ends("follows task 2, before task 3")
	h.claude("S2").ends("done")
	p := h.open()
	p.until("document.getElementById('done-count').textContent === '2'")
	p.click("#to-done")
	p.openTask("one")
	p.click("#lines [data-task='2']")
	assert.Equal(t, "two", p.title())
	assert.ElementsMatch(t, []string{"one", "two"}, p.titles())
	p.openTask("one")
	p.click("#lines [data-task='3']")
	assert.Equal(t, "three", p.title())
	assert.Contains(t, p.titles(), "three")
}

func TestMention_LeavesAnUnsentReplyWhereItWasBegun(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").run("need", "before task 2?")
	p.openTask("one")
	p.waitFor("#ask [data-task]")
	p.types("yes")
	p.click("#ask [data-task]")
	assert.Equal(t, []string{"two", "", ""}, []string{p.title(), p.box(), p.said()})
	p.openTask("one")
	assert.Equal(t, "yes", p.box())
}

func TestChat_ShowsTheTasksItStartedAndAPressOpensThem(t *testing.T) {
	h := newHub(t)
	_, two, three := h.trio()
	old, off := h.work("S4", "old", "app"), h.work("S5", "off", "app")
	h.claude("S4").ends("done")
	h.sql("UPDATE tasks SET archived = ? WHERE id = ?", store.Now()-3*24*3600, old)
	h.sql("UPDATE tasks SET archived = ? WHERE id = ?", store.Now(), off)
	entry := h.asked("fix them", -1)
	for part, task := range []int64{three, two, old, off} {
		h.sql("UPDATE tasks SET assignment = ? WHERE id = ?", fmt.Sprintf("%d:%d", entry.ID, part+1), task)
	}
	h.tells("note", entry, "Started them.")
	h.boss.run("done", strconv.FormatInt(entry.ID, 10))
	p := h.open()
	p.toFirstChat()
	p.until("document.querySelectorAll('#dialogue > *').length === 6")
	assert.Equal(t, []string{"fix them", "three", "two", "old", "off", "Started them."}, p.each("#dialogue > *", "n.querySelector('b')?.lastChild.textContent || n.innerText.trim()"))
	assert.Equal(t, 3, p.count("#dialogue a.started"))
	assert.Equal(t, []string{"Started", "off", "#5", "Off", "the", "list"}, strings.Fields(p.text("#dialogue div.started")))
	for _, title := range []string{"two", "old"} {
		p.click("#dialogue a.started:has-text('" + title + "')")
		p.until(openTitle + " === " + quoted(title))
		p.toFirstChat()
	}
	// the chat stays open behind the other views
	p.click("#to-done")
	p.rounds()
	assert.NotContains(t, p.titles(), "old")
}

func TestChat_ATextPassedOnNamesItsTaskWithALinkAndBringsWhatItIsAbout(t *testing.T) {
	h := newHub(t)
	_, two, _ := h.trio()
	chat := h.answered("is owner/app#7 fixed?", "Yes, the release has it.")
	entry := h.asked("ask that release task to deal with this too", chat)
	h.boss.run("forward", strconv.FormatInt(entry.ID, 10), strconv.FormatInt(two, 10), "--brief", "“this” is owner/app#7")
	assert.Contains(t, h.claude("S2").takes(), "> “this” is owner/app#7\n")
	p := h.open()
	p.toFirstChat()
	p.until("document.querySelector('#dialogue').textContent.includes('Sent to task 2, “two”.')")
	p.click("#dialogue [data-task='2']")
	p.until(openTitle + " === 'two'")
}

func TestNumber_StandsOnTheRowInTheHeaderAndInTheOverviewAndFindsItsTask(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	h.claude("S1").run("finish", "done")
	p.until("document.querySelector('#events .result') !== null")
	for at, want := range map[string][]string{"#board .task": {"one #1", "two #2", "three #3"}, "#events .event": {"one #1", "two #2", "three #3", "one #1"}} {
		assert.ElementsMatch(t, want, p.each(at, "n.querySelector('h3').textContent + ' ' + n.querySelector('.number').textContent"), at)
	}
	p.openTask("two")
	assert.Equal(t, "#2", p.text("#about .number"))
	p.press("Escape", "Control+f")
	p.types("#2")
	p.until("document.querySelectorAll('.task').length === 1")
	assert.Equal(t, []string{"two"}, p.titles())
}

func TestNumber_ALongTitleGivesWayToIt(t *testing.T) {
	h := newHub(t)
	h.work("S1", strings.Repeat("a long title ", 15), "a-project-with-a-long-name")
	h.sql("UPDATE tasks SET source = 'nightly', origin = 'nightly'")
	for _, one := range []struct {
		look   look
		widths []int
	}{{look{}, []int{1100, 900, 480}}, {phone, []int{390}}} {
		p := h.open(one.look)
		for _, width := range one.widths {
			p.size(width, 700)
			assert.Empty(t, get[[]string](p, `(() => { const row = document.querySelector('.task'), end = row.getBoundingClientRect().right;
  return ['.number', '.source', '.place'].filter((at) => row.querySelector(at)?.getBoundingClientRect().right > end); })()`), "%d", width)
			assert.True(t, p.sees(".task .number") && p.count(".task .source") == 1)
		}
	}
}

// a number, a wheel, a flag and a time stood on up to three lines
func TestTitle_WhatStandsBesideItSharesOneMiddle(t *testing.T) {
	h := newHub(t)
	twoLines := strings.Repeat("a long title ", 15)
	for id, title := range map[string]string{"S1": "short", "S2": twoLines} {
		h.pilots(h.work(id, title, "app"), 1)
		h.app.ChangeSession(id, func(s *agtermtest.Session) { s.Flagged = true })
	}
	h.sql("UPDATE tasks SET source = 'nightly', origin = 'nightly'")
	h.found(item{number: 1, title: "short"})
	h.found(item{number: 2, title: twoLines})
	p := h.attention(look{scale: 2})
	for _, tt := range []struct {
		name, row string
		opens     func()
		parts     []string
	}{
		{"items", "#item-list .item", func() {}, []string{".place", ".age"}},
		{"tasks by project", "#board .task", func() { p.click("#to-tasks") }, []string{".wheel", ".flag", ".source", ".age"}},
		{"tasks by time", "#board .task", func() { p.click("#sort"); p.waitFor("#board .title .place") }, []string{".wheel", ".flag", ".source", ".place", ".age"}},
	} {
		tt.opens()
		for _, width := range []int{1100, 900} {
			p.size(width, 700)
			for _, part := range tt.parts {
				off := get[[]float64](p, fmt.Sprintf(`[...document.querySelectorAll(%q)].map((row) => {
  const [a, b] = ['.number', %q].map((at) => row.querySelector(at).getBoundingClientRect()); return Math.abs(a.top + a.bottom - b.top - b.bottom) / 2; })`, tt.row, part))
				require.Len(t, off, 2)
				assert.Less(t, slices.Max(off), .3, "%s of %s at %d", part, tt.name, width)
			}
		}
	}
}

func TestLink_OpensOverThisPageAndPlainHTTPOfAPublicHostBesideIt(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	here := []string{"https://example.com/pull/7", "HTTPS://Example.com/a", "http://localhost:5173/", "http://nas:80/", "http://nas.local/", "http://a.localhost/",
		"http://127.0.0.1:8080/a", "http://10.0.0.5/", "http://10.0.0.6/", "http://172.16.0.1/", "http://169.254.1.1/"}
	beside := []string{"http://e.example.com/a", "http://8.8.8.8/", "http://172.32.0.1/", "http://10.example.com/", "http://127.0.0.1.example.com/", "http://127.0.0.1@example.com/", "http://local.example.com/"}
	texts := make([]string, 0, len(here)+len(beside))
	for n, url := range slices.Concat(here, beside) {
		texts = append(texts, fmt.Sprintf("[link%d](%s)", n, url))
	}
	h.says(one, strings.Join(texts, " and "))
	p.openTask("one")
	p.until(fmt.Sprintf("document.querySelectorAll('#lines a').length === %d", len(texts)))
	for n := range here {
		p.asks("/api/web", func() {
			if n == 0 {
				p.focus("#lines a")
				p.press("Enter")
				return
			}
			p.click(fmt.Sprintf("#lines a >> nth=%d", n))
		})
	}
	want := slices.Clone(here)
	want[1] = "https://Example.com/a"
	assert.Equal(t, want, h.openedOver("url"))
	assert.Len(t, p.Context().Pages(), 1)
	p.eval("() => { window.left = []; addEventListener('click', (e) => { if (!e.defaultPrevented) left.push(e.target.getAttribute('href')); e.preventDefault(); }); }")
	for n := len(here); n < len(texts); n++ {
		p.click(fmt.Sprintf("#lines a >> nth=%d", n))
	}
	assert.Equal(t, beside, get[[]string](p, "window.left"))
	assert.Len(t, h.openedOver("url"), len(here))
	h.app.Fail(agtermtest.Fault{Cmd: "session.overlay.open", Refuse: "overlay already open"})
	p.click("#lines a")
	p.until("document.body.innerText.includes('The link cannot open here, something else may be open over this page')")
}

func TestLink_AnAddressInATextIsOneWithoutTheSignsAroundIt(t *testing.T) {
	h := newHub(t)
	p, one, _, _ := h.three()
	const at = "https://example.com/"
	cases := []struct {
		text  string
		links []string
	}{
		{"Merged " + at + "pull/1350 (one) and " + at + "pull/1363.", []string{"pull/1350", "pull/1363"}},
		{at + "pull/7: done, (" + at + "8): too", []string{"pull/7", "8"}},
		{"“" + at + "a”, ‘" + at + "b’, " + at + "c’s and " + at + "d…", []string{"a", "b", "c", "d"}},
		{"«" + at + "a», (see " + at + "b.) and " + at + "c_?", []string{"a", "b", "c_"}},
		{`{"u":"` + at + `1","n":2} ["` + at + `2","` + at + `3"]`, []string{"1", "2", "3"}},
		{at + "a%20b?x=1:2&y=2#z", []string{"a%20b?x=1:2&y=2#z"}},
		{"tool.py example.com a@example.com mailto:a@example.com //example.com/x ftp://example.com/x", nil},
	}
	for _, one := range cases {
		h.claude("S1").run("stage", "reviewing", one.text)
	}
	p.openTask("one")
	p.until(fmt.Sprintf("document.querySelectorAll('#lines .claude').length === %d", len(cases)))
	shown := get[[][]string](p, "[...document.querySelectorAll('#lines .claude')].map((n) => [n.innerText.trim(), ...[...n.querySelectorAll('a')].flatMap((a) => [a.textContent, a.getAttribute('href')])])")
	for n, one := range cases {
		want := []string{one.text}
		for _, link := range one.links {
			want = append(want, at+link, at+link)
		}
		assert.Equal(t, want, shown[n])
	}
	h.says(one, strings.ReplaceAll("**Merged @1.** *@2,* **@3:** _@4._ **@5** _PR @6_ __PR @7__ ~~PR @8~~", "@", at))
	p.until("document.querySelector('#lines .claude:last-of-type a[href$=\"8\"]') !== null")
	assert.Equal(t, []string{"1", "2", "3", "4", "5", "6", "7", "8"}, p.each("#lines .claude:last-of-type a", "n.getAttribute('href').slice("+strconv.Itoa(len(at))+")"))
}

func TestLink_ALongRunOfSignsInAnAddressDoesNotStopThePage(t *testing.T) {
	const run = 20000
	masked := make([]string, 20)
	for n := range masked {
		masked[n] = fmt.Sprintf("https://token:%s@example.com/%d", strings.Repeat("*", 40), n)
	}
	h := newHub(t)
	texts := []string{strings.Join(masked, " "), "https://example.com/" + strings.Repeat(":", run) + "a", "https://example.com/" + strings.Repeat("._", run) + "a",
		"/tmp/" + strings.Repeat(".", run) + "/a", strings.Repeat("/tmp/a", run/6), strings.Repeat("http://a/_", 6000), strings.Repeat("http://a/(", 6000), strings.Repeat("/tmp/a[", 6000)}
	for n, text := range texts {
		title := fmt.Sprintf("text %d", n)
		h.says(h.work(fmt.Sprintf("S%d", n+1), title, "app"), text+" end of "+title)
	}
	p := h.open()
	for n := range texts {
		title := fmt.Sprintf("text %d", n)
		// the longest time in which the page could do nothing else, since the rest is a wait for a Mac that can be busy
		p.eval(`() => {
  let last = performance.now();
  window.stood = 0;
  clearInterval(window.looks);
  window.looks = setInterval(() => { const now = performance.now(); window.stood = Math.max(window.stood, now - last); last = now; }, 10);
}`)
		p.openTask(title)
		p.until("document.querySelector('#lines').textContent.includes(' end of " + title + "')")
		stood := number(p.eval("new Promise((done) => setTimeout(() => { clearInterval(window.looks); done(window.stood); }, 50))"))
		assert.Less(t, stood, 3000.0, title)
	}
}

func TestLink_AFileOpensOverThisPage(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	diff, notes := filepath.Join(h.root, "app-0a256976.diff"), filepath.Join(h.root, "my план 5%.md")
	for _, path := range []string{diff, notes} {
		require.NoError(t, os.WriteFile(path, []byte("text"), 0o600))
	}
	own := func(paths ...string) [][2]string {
		res := [][2]string{}
		for _, path := range paths {
			res = append(res, [2]string{path, path})
		}
		return res
	}
	cases := []struct {
		text  string
		links [][2]string
	}{
		{"squashed as [0a256976](" + diff + ").", [][2]string{{"0a256976", diff}}},
		{"[notes](<" + notes + ">)", [][2]string{{"notes", notes}}},
		{"See /tmp/rr-1.2.md, [/tmp/a.md] and “/private/tmp/x.log”.", own("/tmp/rr-1.2.md", "/tmp/a.md", "/private/tmp/x.log")},
		{"**/tmp/план.md.** /tmp/job%2F42.log", own("/tmp/план.md", "/tmp/job%2F42.log")},
		{"(/Users/me/a.b/c.py:12), [c.py](/Users/me/c.py:12:3) and [d.py](/Users/me/d.py#L7)",
			[][2]string{{"/Users/me/a.b/c.py:12", "/Users/me/a.b/c.py"}, {"c.py", "/Users/me/c.py"}, {"d.py", "/Users/me/d.py"}}},
		{"/tmp/out /tmp/a.d/ /tmp/cc-*.md /tmp/a.html /tmp/a.sh.bak-2026 /tmp/v1.2.3-beta /tmp/lgr@v0.11.1/ /tmp/a.b@c", own()},
		{"/var/tmp/a.md and/tmp/a.md ./tmp/a.md ../tmp/a.md …/tmp/a.md ${X}/tmp/a.md <wt>/tmp/a.md host:/tmp/a.md", own()},
		{"[page](/tmp/a.html) in [folder](/tmp/tasks) and [other](//example.com/a.md)", own()},
	}
	for _, one := range cases {
		h.claude("S1").run("stage", "reviewing", one.text)
	}
	p.openTask("one")
	p.until(fmt.Sprintf("document.querySelectorAll('#lines .claude').length === %d", len(cases)))
	found := get[[][][2]string](p, "[...document.querySelectorAll('#lines .claude')].map((n) => [...n.querySelectorAll('a')].map((a) => [a.textContent, a.title]))")
	for n, one := range cases {
		assert.Equal(t, one.links, found[n], one.text)
	}
	assert.Equal(t, "page (/tmp/a.html) in folder (/tmp/tasks) and other (//example.com/a.md)", p.text("#lines .claude:last-of-type"))
	p.asks("/api/file", func() { p.click("text=0a256976") })
	p.asks("/api/file", func() { p.focus("#lines a >> text=notes"); p.press("Enter") })
	assert.Equal(t, [][]string{{diff}, {notes}}, [][]string{h.openedOver("textFile"), h.openedOver("markdownFile")})
	h.app.Fail(agtermtest.Fault{Cmd: "session.overlay.open", Refuse: "session.overlay.open: unreadable text file: /tmp/x"})
	p.click("text=0a256976")
	p.until("document.body.innerText.includes('The file cannot open here: unreadable text file: /tmp/x')")
}

func TestLink_ARevmuxPageOpensOverThisPage(t *testing.T) {
	h := newHub(t)
	p, _, _, _ := h.three()
	path := "/" + strings.Repeat("K7", 13) + "/"
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(http.ResponseWriter, *http.Request) {})
	revmux := httptest.NewServer(mux)
	defer revmux.Close()
	url := revmux.URL + path
	h.claude("S1").run("stage", "reviewing", "[round 1]("+url+")")
	p.openTask("one")
	p.waitFor("#lines a")
	p.asks("/api/revmux", func() { p.click("#lines a") })
	p.asks("/api/revmux", func() { p.focus("#lines a"); p.press("Enter") })
	assert.Equal(t, []string{url, url}, h.openedOver("url"))
	assert.Len(t, p.Context().Pages(), 1)
	revmux.Close()
	p.click("#lines a")
	p.until("document.body.innerText.includes('This revmux page is closed')")
}
