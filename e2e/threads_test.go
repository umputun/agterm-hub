//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/forge"
)

func posts(count int) string {
	return fmt.Sprintf("document.querySelectorAll('.post').length === %d", count)
}

func TestThread_OpensAtItsNewestPostAndKeepsThePlace(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5, title: "short end", thread: thread(long, "the end")})
	h.found(item{number: 6, title: "long end", thread: thread("before", long)})
	p := h.attention()
	const seen = "((n) => { const a = document.getElementById('thread').getBoundingClientRect(), b = n.getBoundingClientRect(); return [b.top >= a.top - 1, b.bottom <= a.bottom + 1]; })([...document.querySelectorAll('.post')].at(-1))"
	p.openItem("short end")
	// regression: the next round built the lines over it again, and webkit moved it up
	p.rounds()
	assert.Equal(t, []bool{true, true}, get[[]bool](p, seen))
	p.openItem("long end")
	assert.Equal(t, []bool{true, false}, get[[]bool](p, seen))
	p.eval(place + " = 40")
	h.found(item{number: 6, title: "long end", changed: later, thread: thread("before", long, "one more")})
	p.until(posts(4))
	assert.InDelta(t, 40, p.num(place), 0)
}

func TestThread_APostThatCameInOutOfSightStaysNewAndIsNotHidden(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprintf("text selected %t", held), func(t *testing.T) {
			h := newHub(t)
			id := h.found(item{number: 5, title: "as it was", thread: thread(long, "the end")})
			p := h.attention()
			p.openItem("as it was")
			p.untilHere("it counts as seen", func() bool { return h.looked(id) == version })
			p.quiet()
			if held {
				p.eval("(() => { const r = document.createRange(); r.selectNodeContents(document.querySelector('#thread .text p')); getSelection().removeAllRanges(); getSelection().addRange(r); })()")
			}
			h.found(item{number: 5, title: "changed", changed: later, thread: thread(long, "the end", long, "unseen")})
			p.until("document.querySelector('#item-about h2').textContent === 'changed'")
			if held {
				p.quiet()
				assert.Equal(t, version, h.looked(id))
				p.eval("getSelection().removeAllRanges()")
			}
			p.until(posts(5))
			p.quiet()
			assert.Equal(t, version, h.looked(id))
			asked := p.asks("/api/hide", func() { p.click("text=Hide until it changes") })
			assert.Equal(t, version, asked["changed"], "what was seen is hidden")
			assert.Empty(t, h.hidden(id))
			p.press("Escape")
			p.openItem("changed")
			p.quiet()
			assert.Equal(t, later, h.looked(id))
		})
	}
}

// picture answers for a picture of an item, 300 px high.
func picture(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="300"/>`))
}

func TestThread_APictureThatLoadsKeepsThePlaceAndReadsNoNewPost(t *testing.T) {
	h := newHub(t)
	keep := func(changed string, more ...string) int64 {
		return h.found(item{number: 5, changed: changed, uploads: map[string]string{"/uploads/a/s.png": "/tmp/s.png"},
			thread: opening("![shot](/uploads/a/s.png)", thread(append([]string{long, "the end"}, more...)...))})
	}
	id := keep(version)
	h.front.stand("/api/item-image", picture)
	p := h.attention()
	p.openItem("add a flag")
	p.until("document.querySelector('#thread img')?.naturalHeight === 300")
	p.quiet()
	stood := p.num(place)
	assert.Greater(t, stood, 300.0)
	// regression: the picture is drawn anew with the thread, and its load led to the newest post
	keep(later, "unseen")
	p.until(posts(4) + " && document.querySelector('#thread img').naturalHeight === 300")
	p.quiet()
	assert.InDelta(t, stood, p.num(place), 0)
	assert.Equal(t, version, h.looked(id))
}

func TestThread_ANewPostUnderPicturesThatStillLoadIsNotRead(t *testing.T) {
	h := newHub(t)
	uploads, shots := map[string]string{}, []string{}
	for n := range 4 {
		name := fmt.Sprintf("/uploads/a/%d.png", n)
		uploads[name] = "/tmp/s.png"
		shots = append(shots, "![shot]("+name+")")
	}
	id := h.found(item{number: 5, uploads: uploads})
	p := h.attention()
	h.front.stand("/api/item-image", picture)
	release := h.front.hold("/api/item-image")
	p.openItem("add a flag")
	p.quiet()
	h.found(item{number: 5, uploads: uploads, changed: later, thread: thread(strings.Join(shots, "\n\n"), "the answer")})
	p.until(posts(3))
	p.untilHere("the pictures are asked for", func() bool { return h.front.holding("/api/item-image") >= len(shots) })
	release()
	p.until("[...document.querySelectorAll('#thread img')].every((i) => i.naturalHeight === 300)")
	p.quiet()
	assert.Zero(t, p.num(place))
	assert.Equal(t, version, h.looked(id))
	p.eval(place + " = 1e6")
	p.quiet()
	assert.Equal(t, later, h.looked(id))
}

func TestThread_APushUnderALongPostIsSeenOnlyAtTheEnd(t *testing.T) {
	named := system("system", later, "mentioned in commit abc")
	for name, added := range map[string][]forge.Event{"a push": {system("commit", later, "abc")}, "a fold": {named, named}} {
		t.Run(name, func(t *testing.T) {
			h := newHub(t)
			id := h.found(item{number: 5, thread: thread(long)})
			p := h.attention()
			p.openItem("add a flag")
			p.quiet()
			h.found(item{number: 5, changed: later, thread: with(thread(long), added...)})
			p.until("document.querySelector('#thread .happened') !== null")
			p.quiet()
			assert.Equal(t, version, h.looked(id))
			p.eval(place + " = 1e6")
			p.quiet()
			assert.Equal(t, later, h.looked(id))
		})
	}
}

func TestThread_OwnEntriesStandOutAndTheLinesAboutCommitsAreOne(t *testing.T) {
	h := newHub(t)
	own := func(minute int, kind, body string) forge.Event {
		return forge.Event{Kind: kind, Author: "user", At: fmt.Sprintf("2026-12-03T10:%02d:00Z", minute), Body: body, IsViewer: true}
	}
	h.found(item{number: 5, thread: with(thread("a question"), own(1, "comment", "the answer"), own(2, "system", "mentioned in commit aaa"),
		own(3, "system", "mentioned in merge request !77"), own(4, "system", "mentioned in commit bbb"), own(5, "label", "add label resolved"),
		own(6, "system", "mentioned in issue #9"))})
	p := h.attention()
	p.openItem("add a flag")
	assert.Equal(t, []string{"false", "false", "true"}, p.each("#thread .post", "n.classList.contains('own')"))
	assert.Equal(t, []string{"Mentioned in 2 commits and !77", "user add label resolved", "user mentioned in issue #9"}, p.each("#thread > .happened", "n.innerText.trim()"))
	p.fill("#query", "bbb")
	p.until("document.getElementById('hits').textContent === 'none'")
	p.click("#thread summary")
	p.until("document.getElementById('hits').textContent === '1 of 1'")
	h.found(item{number: 6, title: "another"})
	p.until("document.querySelectorAll('#item-list .item').length === 2")
	for _, what := range []string{"commit aaa", "merge request !77", "commit bbb"} {
		assert.True(t, p.sees("text=mentioned in "+what), what)
	}
}

func TestThread_APartTheUserOpenedStaysOpenAndIsReadToItsEnd(t *testing.T) {
	h := newHub(t)
	day := func(n int) string { return fmt.Sprintf("2026-12-0%dT00:00:00Z", n) }
	const fold = "<details>\n<summary>The log</summary>\n\nin\n\n</details>"
	talk := opening(fold, thread(long))
	other := forge.Reference{Source: "owner/other#7", URL: "https://localhost:1/7", At: "2026-12-01T11:00:00Z", Author: "bob", Body: fold}
	talk.References = []forge.Reference{other, other}
	var named []forge.Event
	for n := range 60 {
		named = append(named, system("system", day(3), fmt.Sprintf("mentioned in commit %d", n)))
	}
	id := h.found(item{number: 5, changed: day(1), thread: talk})
	h.found(item{number: 6, title: "another", thread: talk})
	p := h.attention()
	p.openItem("add a flag")
	p.quiet()
	h.found(item{number: 5, changed: day(3), thread: with(talk, named...)})
	p.until("document.querySelector('#thread > details') !== null")
	p.eval("document.querySelectorAll('#thread details').forEach((n, i) => { n.open = i !== 1; })")
	p.eval("document.querySelector('#thread > details').scrollIntoView()")
	p.quiet()
	assert.Equal(t, day(1), h.looked(id))
	p.eval(place + " = 1e6")
	p.quiet()
	assert.Equal(t, day(3), h.looked(id))
	was := p.num(place)
	h.found(item{number: 5, changed: day(4), thread: with(talk, append(named, system("system", day(4), "mentioned in commit 60"), comment(day(4), long))...)})
	p.until(posts(5))
	p.quiet()
	assert.Equal(t, []string{"true", "false", "true", "true"}, p.each("#thread details", "n.open"))
	assert.InDelta(t, was, p.num(place), 0)
	assert.Equal(t, day(3), h.looked(id))
	p.openItem("another")
	assert.False(t, p.is("document.querySelector('#thread details').open"))
}

func TestThread_APostMadeToStopThePageOpens(t *testing.T) {
	h := newHub(t)
	bodies := []string{strings.Repeat("<summary></summary>", 60) + "x", strings.Repeat("<details>\n", 3000), strings.Repeat("<summary>", 7000)[:60000],
		strings.Repeat("<img src=x>", 3000), "```ini\n" + strings.Repeat("a", 59000), strings.Repeat("<!---", 13000)}
	for n, body := range bodies {
		h.found(item{number: n + 1, title: fmt.Sprintf("post %d", n+1), thread: opening(body, thread())})
	}
	slow := []string{}
	for range 12 {
		slow = append(slow, "```sh\n"+strings.Repeat("if.", 1660)+"=", "```html\n"+strings.Repeat("<script>", 250)+strings.Repeat("a", 2990))
	}
	h.found(item{number: 7, title: "post 7", thread: thread(slow...)})
	p := h.attention()
	for n := range 7 {
		p.openItem(fmt.Sprintf("post %d", n+1))
	}
	p.openItem("post 5")
	assert.True(t, p.is("document.querySelector('#thread').textContent.includes('There is more of it on GitHub.')"))
}

func TestThread_AFoldedPartOfAPostStaysOpenWhileNothingChanges(t *testing.T) {
	h := newHub(t)
	h.found(item{number: 5, thread: thread("before\n\n<details>\n<summary>The **log**</summary>\n\nline <b>one</b>\n\n</details>\n\nafter\n\n```\n<details>\n```\n")})
	p := h.attention()
	p.openItem("add a flag")
	assert.Equal(t, 1, p.count("#thread details"))
	assert.Equal(t, "The log", p.text("#thread summary"))
	assert.False(t, p.sees("text=line one"))
	p.click("#thread summary")
	assert.True(t, p.sees("text=line one"))
	h.found(item{number: 6, title: "another"})
	p.until("document.querySelectorAll('#item-list .item').length === 2")
	assert.True(t, p.sees("text=line one"))
}

func TestThread_AnIssueAtGitLabHasItsPicturesAndIsHiddenAndShownAgain(t *testing.T) {
	h := newHub(t)
	folder := h.state("pictures")
	require.NoError(t, os.MkdirAll(folder, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "s.png"), png, 0o600))
	talk := thread("![the screen](/uploads/a/my%20shot.png) and <img src=\"/uploads/a/my%20shot.png\" width=\"20\"> and ![lost](/uploads/a/lost.png)")
	talk.References = []forge.Reference{{Source: "owner/other#7", URL: "https://gitlab.com/owner/other/-/issues/7", At: "2026-12-01T11:00:00Z", Author: "carol", Body: "see app#5"}}
	h.found(item{number: 5, forge: forge.GitLab, kind: "issue", uploads: map[string]string{"/uploads/a/my shot.png": "s.png"}, thread: talk})
	h.atForge(gitlabHost)
	p := h.open()
	p.click("#to-gitlab")
	p.openItem("add a flag")
	p.until("document.querySelector('#thread img')?.naturalWidth > 0")
	assert.Equal(t, 2, p.count("#thread img"))
	assert.Equal(t, []string{"alice · description", "carol · in owner/other#7", "bob"}, p.each(".by", "n.textContent.replace(/ · .* ago/, '')"))
	p.click("#thread img >> nth=0")
	assert.True(t, p.is("document.getElementById('large').open"))
	p.press("Escape")
	p.quiet()
	p.click("text=Hide until it changes")
	p.until("document.getElementById('item').hidden && !document.querySelector('#item-list .item')")
	p.click("text=Hidden 1")
	p.openItem("add a flag")
	p.menu("#item-list >> text=add a flag")
	p.choose("Show it again")
	p.until("document.querySelector('.part')?.textContent === 'Needs you 1'")
}

func TestThread_HTMLInAPostIsItsText(t *testing.T) {
	const table = "<table><tr><td><strong>Status:</strong></td><td>done</td></tr><tr><td>Preview:</td><td><a href='https://localhost:1/x'>https://localhost:1/x</a></td></tr></table>"
	cases := []struct {
		name, body, link string
		want             []string
	}{
		{"table", table, "https://localhost:1/x", []string{"Status: done", "Preview: https://localhost:1/x"}},
		{"table over lines", strings.NewReplacer("</tr>", "</tr>\n", "<td>", "\n<td>").Replace(table), "", []string{"Status:", "done", "Preview:", "https://localhost:1/x"}},
		{"breaks", "first<br>second\n\n<p>one</p><p>two</p>", "", []string{"first", "second", "one", "two"}},
		{"comment", "before <!-- made by a bot --> after", "", []string{"before after"}},
		{"picture", "<img data-src=\"x\" width=\"10\" alt=\"it's a shot\" src=\"https://localhost:1/p_(1).png\">", "https://localhost:1/p_(1).png", []string{"it's a shot"}},
		{"code", "an `<img>`\n\n````\n```\n<td>code</td>\n```\n````", "", []string{"an <img>", "```", "<td>code</td>", "```"}},
		{"in a link", "[https://localhost:1/in <br> text](https://localhost:1/out)\n\n[https://localhost:1/in <b>text</b> <br> more](/tmp/a.md)", "https://localhost:1/out",
			[]string{"https://localhost:1/in", "text", "https://localhost:1/in text", "more (/tmp/a.md)"}},
		{"own tags", "a <code-block> and <p-button> stay", "", []string{"a <code-block> and <p-button> stay"}},
		{"no tags", "x<b with y\nstatus: pending -> done\n\nPair<A, B> and Map<string>\n\nrun <a.log\n> quoted", "",
			[]string{"x<b with y", "status: pending -> done", "Pair<A, B> and Map<string>", "run <a.log", "quoted"}},
	}
	h := newHub(t)
	for n, one := range cases {
		h.found(item{number: n + 1, title: one.name, thread: opening(one.body, thread())})
	}
	p := h.attention()
	for _, one := range cases {
		p.openItem(one.name)
		lines := []string{}
		for line := range strings.SplitSeq(p.text("#thread .text"), "\n") {
			if line = strings.Join(strings.Fields(line), " "); line != "" {
				lines = append(lines, line)
			}
		}
		assert.Equal(t, one.want, lines, one.name)
		if one.link != "" {
			assert.Equal(t, []string{one.link}, p.each("#thread .text a", "n.getAttribute('href')"), one.name)
		}
	}
}

func TestThread_WhatAStrangerWroteIsTextAndItsLinksGoNowhereByThemselves(t *testing.T) {
	h := newHub(t)
	task := h.work("S1", "own work", "app")
	revmux := "http://127.0.0.1:5000/" + strings.Repeat("A", 26) + "/"
	// webkit tells of no new page whose address does not answer
	there := h.front.base + "x"
	bad := fmt.Sprintf("<img src=x onerror=boom()> task %d **b** [x](%s)", task, there)
	links := []string{"[web](https://localhost:1/a)", "[revmux](" + revmux + ")", "[file](/tmp/a.md)", "/tmp/b.md", "[js](javascript:boom())", "[mine](#task-1)",
		"[data](data:text/html,x)", "![pic](https://localhost:1/p.png)", "<a href=https://localhost:1/raw data-task=1>raw</a>", "https://xn--80ak6aa92e.com/%61"}
	h.found(item{number: 5, title: bad, author: "<b>mallory</b>", reason: bad, more: bad,
		thread: opening("<details open onclick=boom()>\n<summary><img src=x onerror=boom()></summary>\n\nin\n", thread(bad+"\n\n"+strings.Join(links, "\n\n")))})
	h.found(item{number: 6, title: "other", repo: "owner/web"})
	h.itemsSQL("UPDATE reports SET error = ? WHERE repo = 'owner/web'", bad)
	h.checked(forge.GitHub, bad, 0)
	p := h.attention()
	asked := p.hears()
	assert.Equal(t, []string{"other", bad}, p.items())
	p.click("text=Not read 1")
	assert.Equal(t, "owner/web: "+bad, p.text(".unread"))
	assert.Equal(t, "The last check failed. "+bad, p.text(".list-ends p"))
	p.click("#item-list .item >> nth=-1")
	p.waitFor("#thread .post")
	assert.Equal(t, []string{bad, bad}, []string{p.text("#item-about h2"), p.text("#owed p")})
	assert.Zero(t, p.count("#items a, #item-about a, #owed a, #overview a, #item img, #items img, [onclick], [onerror], a[data-task]"))
	want := []string{there, "https://localhost:1/a", revmux, "https://localhost:1/p.png", "https://xn--80ak6aa92e.com/%61"}
	assert.Equal(t, want, p.each("#thread a", "n.getAttribute('href')"))
	assert.Equal(t, want, p.each("#thread a", "n.title"))
	assert.Equal(t, []string{"_blank noopener noreferrer"}, get[[]string](p, "[...new Set([...document.querySelectorAll('#thread a')].map((n) => n.target + ' ' + n.rel))]"))
	assert.Equal(t, "https://xn--80ak6aa92e.com/%61", p.text("#thread a >> nth=-1"))
	p.leadsAway(func() { p.click("#thread a") })
	p.eval("() => { window.left = []; addEventListener('click', (e) => { if (!e.defaultPrevented) left.push(e.target.getAttribute('href')); e.preventDefault(); }); }")
	for n := 1; n < 4; n++ {
		p.click(fmt.Sprintf("#thread a >> nth=%d", n))
	}
	assert.Equal(t, want[1:4], get[[]string](p, "left"))
	p.quiet()
	for _, url := range asked() {
		assert.Contains(t, url, "127.0.0.1")
		assert.NotRegexp(t, "/api/(web|file|revmux)", url)
	}
	assert.True(t, p.sees("#items"))
}

func TestThread_ARefusalShowsUnderAnItemAtWork(t *testing.T) {
	h := newHub(t)
	folder := h.checkout("app")
	h.found(item{number: 5, title: "one", cwd: folder})
	h.sql("UPDATE tasks SET prs = ? WHERE id = ?", pullLink+"5", h.work("S1", "Review PR 5", "app"))
	p := h.attention()
	p.openItem("one")
	assert.Equal(t, []bool{false, false}, []bool{p.sees("#box"), p.sees("#fresh")})
	h.app.Fail(agtermtest.Fault{Cmd: "session.overlay.open", Refuse: "no room"})
	p.click("text=Open on GitHub")
	p.until("document.getElementById('said').textContent.startsWith('The link cannot open here')")
}

func TestThread_AButtonOverItStaysUnderAPress(t *testing.T) {
	// news between the press and its release replaced the button, and nothing was sent
	h := newHub(t)
	h.found(item{number: 5, title: "as it was", thread: thread("one")})
	p := h.attention()
	p.openItem("as it was")
	p.quiet()
	at := get[[2]float64](p, "((r) => [r.x + r.width / 2, r.y + r.height / 2])([...document.querySelectorAll('#item-about .acts button')].at(-1).getBoundingClientRect())")
	require.NoError(t, p.Mouse().Move(at[0], at[1]))
	require.NoError(t, p.Mouse().Down())
	h.found(item{number: 5, title: "changed", changed: later, thread: thread("one", "two")})
	p.until(posts(3))
	require.NoError(t, p.Mouse().Up())
	p.until("document.querySelector('#item-about h2').textContent === 'changed'")
	p.quiet()
	assert.Len(t, h.front.posts("/api/web"), 1)
}
