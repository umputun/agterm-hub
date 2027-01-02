//go:build e2e && shots

package e2e

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/store"
)

var shotsTo = flag.String("shots", "", "the folder for the pictures")

// pictures.sh shows the staged page in agterm itself
var holdAt = flag.String("hold", "", "a file that gets the address of the staged page, which stays until the folder of the file is gone")

// wide is the size of a window of agterm without its sidebar, less its title bar.
var wide = look{width: 1424, height: 805, scale: 2}

// told is one report of a session, so many minutes before now.
type told struct {
	ago  float64
	name string
	args []string
}

func stage(ago float64, kind, line string) told { return told{ago, "stage", []string{kind, line}} }

// job is a task of the staged day.
type job struct {
	session, title, project, workspace string
	words                              string // what the user typed
	began                              float64
	full                               float64 // how far its bar is
	reports                            []told
}

// shot saves what the page shows, or one element of it with some room around.
func (p *page) shot(name string, selector ...string) {
	p.t.Helper()
	p.quiet()
	// the folder of a test is not where a user has these files
	p.eval(`() => { const at = document.querySelector('.prefs .foot code'); if (at) at.textContent = at.textContent.replace(/^.*\/config\//, '~/.config/agterm-hub/'); }`)
	p.frames()
	path := filepath.Join(*shotsTo, name+".png")
	opts := playwright.PageScreenshotOptions{Path: &path}
	if len(selector) > 0 {
		box, err := p.Locator(selector[0]).First().BoundingBox()
		require.NoError(p.t, err)
		opts.Clip = &playwright.Rect{X: box.X, Y: box.Y, Width: box.Width, Height: box.Height}
	}
	_, err := p.Screenshot(opts)
	require.NoError(p.t, err)
}

// told puts the last line of a task back to when it was said.
func (h *hub) told(id int64, ago float64) {
	h.t.Helper()
	at := store.Now() - ago*60
	h.sql("UPDATE log SET created = ?1 WHERE id = (SELECT max(id) FROM log WHERE task = ?2)", at, id)
	h.sql("UPDATE tasks SET reported = ?1 WHERE id = ?2", at, id)
}

func (h *hub) does(j job) int64 {
	h.t.Helper()
	id := h.work(j.session, j.title, j.project)
	h.moves(j.session, j.workspace)
	start := store.Now() - j.began*60
	h.sql("UPDATE tasks SET created = ?1 WHERE id = ?2", start, id)
	h.sql("UPDATE log SET created = ?1 WHERE task = ?2", start, id)
	h.sql("UPDATE log SET text = ?1 WHERE task = ?2 AND author = 'user'", j.words, id)
	for _, one := range j.reports {
		h.claude(j.session).run(one.name, one.args...)
		h.told(id, one.ago)
	}
	if j.full > 0 {
		h.pace(id, 1, j.full, 1e9, 0, false)
	}
	return id
}

// ended is a task that was completed so long ago and is in Done.
func (h *hub) ended(j job, ago float64, result string) {
	h.t.Helper()
	id := h.does(j)
	h.claude(j.session).run("finish", result, "--good")
	at := store.Now() - ago*60
	h.sql("UPDATE log SET created = ?1 WHERE task = ?2 AND kind IN ('result', 'done')", at, id)
	h.sql("UPDATE tasks SET reported = ?1, archived = ?1, idle = 0, idle_since = ?1, seen = 1 << 40 WHERE id = ?2", at, id)
	h.app.Close(j.session)
}

// before is a picture of a form before and after a change.
func (p *page) before() string {
	p.t.Helper()
	const form = `<style>body{margin:0;font:15px -apple-system;background:#e9ebef;display:flex;gap:28px;padding:22px 28px;width:744px}
figure{margin:0;flex:1}figcaption{color:#667;font-size:13px;margin:0 0 8px}main{background:#fff;border-radius:12px;padding:20px;height:206px;box-shadow:0 1px 4px #0002}
i{display:block;font-style:normal;border:1px solid #c9ccd4;border-radius:7px;padding:9px 11px;color:#889;margin:0 0 10px}i.bad{border-color:#d2483f;color:#222}
b{display:block;background:#2f6fdd;color:#fff;border-radius:7px;padding:10px;text-align:center;font-weight:600}p{color:#c23a31;margin:0 0 10px;font-size:13px;line-height:18px}</style>
<figure><figcaption>Before</figcaption><main><p>The password is wrong. Check it and try again, or ask for a new one.</p><i>ann@example.com</i><i class=bad>••••••••</i><b>Sign in</b></main></figure>
<figure><figcaption>After</figcaption><main><i>ann@example.com</i><i class=bad style="margin-bottom:4px">••••••••</i><p style="margin-bottom:12px">The password is wrong.</p><b>Sign in</b></main></figure>`
	other, err := p.Context().NewPage()
	require.NoError(p.t, err)
	defer other.Close()
	require.NoError(p.t, other.SetViewportSize(800, 320))
	require.NoError(p.t, other.SetContent(form))
	path := filepath.Join(p.h.project("app"), "before-after.png")
	_, err = other.Screenshot(playwright.PageScreenshotOptions{Path: &path})
	require.NoError(p.t, err)
	return path
}

const (
	signIn  = "Sign-in: the button jumps when the password is wrong"
	uploads = "Review app PR 42: retry a failed upload"
)

// day is the staged day: six tasks at work in two projects and some that are completed.
func (h *hub) day() {
	h.t.Helper()
	for id, one := range map[string][2]string{"APP": {"app", "work"}, "API": {"api", "work"}, "SITE": {"site", "open source"}} {
		h.session(agtermtest.Session{ID: id, Name: one[0], Cwd: h.checkout(one[0])})
		h.moves(id, one[1])
	}
	h.programs.sums("The change retries a failed upload three times. One case is left open: a file that is deleted between two tries.")
	h.ended(job{session: "D1", title: "The export to CSV drops the last row", project: "app", workspace: "work", words: "export to csv loses the last row in app",
		began: 212, reports: []told{stage(205, "implementing", "The last row had no newline")}}, 171, "The export has all rows again, with a test for a file without a newline at its end: [PR 38](https://github.com/owner/app/pull/38), merged.")
	h.ended(job{session: "D2", title: "Update the dependencies", project: "api", workspace: "work", words: "update deps in api, minor versions only",
		began: 166, reports: []told{stage(160, "reviewing", "All tests pass with the new versions")}}, 139, "Seven minor updates are in, all tests pass: [PR 91](https://github.com/owner/api/pull/91), merged.")
	h.ended(job{session: "D3", title: "The build of the docs is slow", project: "site", workspace: "open source", words: "docs build takes 6 minutes, why?",
		began: 131, reports: []told{stage(124, "analyzing", "Two thirds of the time go into pictures")}}, 104, "The build takes 50 seconds in place of 6 minutes, since pictures that did not change are kept: [PR 17](https://github.com/owner/site/pull/17), merged.")
	h.ended(job{session: "D4", title: "Answer issue 51 about time zones", project: "app", workspace: "work", words: "look into issue 51 in app",
		began: 98, reports: []told{stage(95, "analyzing", "Reading the issue")}}, 81, "It is a bug and has a fix: the day of a report was taken in UTC. [PR 41](https://github.com/owner/app/pull/41), merged, and the issue is closed.")

	h.does(job{session: "S1", title: "Search is slow with many notes", project: "app", workspace: "work", words: "search in app is slow once I have a few thousand notes, find out why and fix it",
		began: 74, full: .62, reports: []told{stage(72, "analyzing", "Measuring where a search spends its time"),
			{66, "plan", []string{"0", "find what is slow", "search in an index", "keep the index up to date", "review and merge"}},
			{58, "plan", []string{"1", "find what is slow", "search in an index", "keep the index up to date", "review and merge"}},
			stage(57, "implementing", "Each search reads every note from the disk. An index takes its place"),
			{21, "plan", []string{"2", "find what is slow", "search in an index", "keep the index up to date", "review and merge"}},
			stage(12, "implementing", "A search in 5,000 notes takes 20 ms in place of 3 s. Now the index follows each change of a note")}})
	h.does(job{session: "S2", title: uploads, project: "app", workspace: "work", words: "review PR 42 in app", began: 47, full: .8,
		reports: []told{stage(45, "analyzing", "Reading the change and its tests"), stage(16, "reviewing", "The review is done and has two questions for you")}})
	h.does(job{session: "S3", title: signIn, project: "app", workspace: "work", words: "when the password is wrong the sign in button jumps down, ugly. fix it", began: 23, full: .45,
		reports: []told{stage(21, "analyzing", "Looking where the message about the password is drawn"),
			{17, "plan", []string{"0", "find why it jumps", "keep the button in its place", "review and merge"}},
			{14, "plan", []string{"1", "find why it jumps", "keep the button in its place", "review and merge"}},
			stage(13, "implementing", "The message pushes the form down. It gets room of its own under the password")}})
	h.does(job{session: "S4", title: "Dark colors for the docs", project: "site", workspace: "open source", words: "docs need a dark theme that follows the system", began: 52, full: .7,
		reports: []told{stage(50, "planning", "Listing the colors that are written into the pages"),
			{44, "plan", []string{"0", "collect the colors", "dark colors for the text", "dark colors for the code", "review and merge"}},
			{19, "plan", []string{"2", "collect the colors", "dark colors for the text", "dark colors for the code", "review and merge"}},
			stage(9, "implementing", "The text is done, now the colors of the code samples")}})
	h.does(job{session: "S5", title: "Move the examples into a folder of their own", project: "site", workspace: "open source", words: "move examples out of the readme into examples/", began: 65, full: .93,
		reports: []told{stage(60, "implementing", "Moving the examples and the links to them"), stage(6, "waiting", "PR 18 is open and goes in after the release on Friday")}})
	// a session whose turn goes on does not wait
	c := h.claude("S5")
	c.talk(prompt("go", 3900), said("PR 18 is open.", 365), ended(359))
	c.listen()
	auto := h.does(job{session: "S6", title: "Release notes for 2.4", project: "site", workspace: "open source", words: "write release notes for 2.4", began: 31, full: .55,
		reports: []told{stage(30, "analyzing", "Reading what was merged since 2.3"), stage(8, "implementing", "Writing the notes, the new features first")}})
	h.pilots(auto, 1)
	h.sql("UPDATE tasks SET seen = 1 << 40 WHERE title NOT IN (?, ?)", signIn, uploads)
}

func (h *hub) asksForReview() {
	h.t.Helper()
	h.review("S2", agtermtest.Review{Title: "Decision: app PR 42, retry a failed upload", Content: decision, Cards: []agtermtest.Card{
		decide(13, "What should happen with PR 42?", "Approve and merge (Recommended): the open case is rare, and the next upload repairs it",
			"Ask for the fix first: the author adds the check to this PR", "Post nothing: it stays as it is"),
		decide(17, "Is three the right number of tries?", "Yes (Recommended): most failures are gone at the second one", "Make it a setting")}})
}

// decision is the text of the staged review.
const decision = `# PR 42: retry a failed upload

An upload that fails is tried again, up to three times, with a longer pause each time. Until now it was lost and
the user had to pick the file again.

- **Author**: alice, her second change in this project
- **Size**: 64 lines of code, 41 of tests, nothing else is touched

## Is it ready?

The change is correct and its tests cover each way an upload can fail.

One case is left open: a file that is deleted between two tries gives an error that says nothing about the file.

## The number of tries

It is fixed at three, with pauses of 1, 2 and 4 seconds.
`

func (h *hub) asksAboutSignIn(picture string) {
	h.t.Helper()
	h.claude("S3").run("need", "Is this how the sign-in error should look?\n- The message is under the password now, and the button keeps its place.\n"+
		"- Its text is shorter, so it fits in one line on a phone.\n- [Before and after]("+picture+")",
		"Yes, open the pull request (Recommended)", "Yes, but keep the longer text", "Leave more room for the message")
}

func TestHold(t *testing.T) {
	if *holdAt == "" {
		t.Skip("it runs until its folder is removed, so only with -hold")
	}
	h := newHub(t, longClock)
	h.day()
	p := h.open(wide)
	h.asksForReview()
	h.asksAboutSignIn(p.before())
	p.until("document.querySelectorAll('.task.needs').length === 2")
	folder := filepath.Dir(*holdAt)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "decision.md"), []byte(decision), 0o600))
	require.NoError(t, os.WriteFile(*holdAt, []byte(h.address()), 0o600))
	require.Eventually(t, func() bool { _, err := os.Stat(folder); return os.IsNotExist(err) }, 10*time.Minute, 200*time.Millisecond)
}

func TestShots(t *testing.T) {
	if *shotsTo == "" {
		t.Skip("it needs a folder, see pictures.sh")
	}
	require.NoError(t, os.MkdirAll(*shotsTo, 0o750))

	t.Run("tasks", func(t *testing.T) {
		h := newHub(t, longClock)
		h.day()
		p := h.open(wide)
		h.asksForReview()
		h.asksAboutSignIn(p.before())
		p.until("document.querySelectorAll('.task.needs').length === 2")
		p.shot("tasks")
		p.openTask(signIn)
		p.until("[...document.querySelectorAll('#ask .pics img')].filter((i) => i.naturalWidth).length === 1")
		p.shot("question")
		p.openTask(uploads)
		p.until(cardOn)
		p.shot("review-card")
		p.click("#to-done")
		p.until("document.querySelectorAll('#done-list .task, #board .task').length > 0")
		p.shot("done")
	})
	t.Run("autopilot", func(t *testing.T) {
		h := newHub(t, setup{settings: map[string]string{"autopilot-seconds": "10"}})
		h.day()
		p := h.open(wide)
		id := h.tasks()[0].ID
		for _, one := range h.tasks() {
			if one.Title == signIn {
				id = one.ID
			}
		}
		h.pilots(id, 1)
		h.asksForReview()
		h.asksAboutSignIn(p.before())
		p.openTask(signIn)
		p.until(clockRuns + " && document.getElementById('ask').innerText.includes('in 8 s')")
		p.shot("autopilot")
	})
	t.Run("permission", func(t *testing.T) {
		h := newHub(t)
		h.day()
		p := h.open(wide)
		h.claude("S1").permits("go test -run TestIndex -bench . ./app/search", "Time the search again")
		p.openTask("Search is slow with many notes")
		p.waitFor("#ask .choice")
		p.shot("permission")
	})
	t.Run("github", func(t *testing.T) {
		h := newHub(t)
		h.day()
		h.stagedItems()
		p := h.attention(wide)
		p.click("#item-list .item:has(h3:text-is('Import notes from a folder'))", "Meta")
		p.click("#item-list .item:has(h3:text-is('A note with a colon in its title does not open'))", "Meta")
		p.openItem("Say which setting is wrong")
		p.shot("github")
	})
	t.Run("chat", func(t *testing.T) {
		h := newHub(t)
		h.day()
		h.answered("what did we change in app today?", strings.Join([]string{"Two fixes are merged in app today, and three tasks are still open.", "",
			"**Merged**", "- The export to CSV has its last row again: [PR 38](https://github.com/owner/app/pull/38)",
			"- A report takes the day in the time zone of the user: [PR 41](https://github.com/owner/app/pull/41)", "",
			"**At work**", "- Search with an index, step 3 of 4", "- The review of PR 42, which has two questions for you", "- The jumping button at sign-in"}, "\n"))
		p := h.open(wide)
		p.click("#to-chat")
		p.until("document.body.innerText.includes('Two fixes are merged')")
		p.shot("chat")
	})
	t.Run("settings", func(t *testing.T) {
		h := newHub(t)
		h.day()
		p := h.open(wide)
		p.settings("Prompts")
		p.shot("settings-prompts")
		p.click(".prefs nav button >> text=Tasks")
		p.shot("settings")
	})
	t.Run("phone", func(t *testing.T) {
		h := newHub(t, longClock)
		h.day()
		small := phone
		small.scale = 3
		p := h.open(small)
		h.asksForReview()
		h.asksAboutSignIn(p.before())
		p.until("document.querySelectorAll('.task.needs').length === 2")
		p.shot("phone-tasks")
		p.tap(fmt.Sprintf(".task h3:text-is(%s)", quoted(signIn)))
		p.until("[...document.querySelectorAll('#ask .pics img')].filter((i) => i.naturalWidth).length === 1")
		p.shot("phone-question")
	})
}

// stagedItems is the list of GitHub.
func (h *hub) stagedItems() {
	h.t.Helper()
	now := store.Now()
	h.found(item{number: 44, title: "Say which setting is wrong", author: "bob", reason: "Review requested", at: now - 40*60, changed: later,
		thread: inbox.Thread{Opening: inbox.Post{Author: "bob", At: time.Unix(int64(now)-40*60, 0).UTC().Format(time.RFC3339), Body: "An error in the settings file said only `invalid value`. It has the name of the setting and its line now:\n\n" +
			"```\nconfig:12: page-size: \"large\" is not a number\n```\n\nThe text comes from one place, so every setting has it."}, Events: []inbox.Event{}}})
	h.found(item{number: 43, title: "Import notes from a folder", author: "alice", reason: "The author answered your question", at: now - 3*3600})
	h.found(item{number: 53, title: "A note with a colon in its title does not open", repo: "owner/app", kind: "issue", author: "carol", reason: "A new issue with nobody on it", at: now - 5*3600})
	h.found(item{number: 19, title: "How do I link to a heading?", repo: "owner/site", kind: "discussion", author: "dave", reason: "A question for you", at: now - 7*3600})
	h.found(item{number: 39, title: "Keep the window where it was", author: "bob", section: "waiting", reason: "You asked for a test", at: now - 26*3600})
	h.checked(forge.GitHub, "", 0)
}
