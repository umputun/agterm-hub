# Tests of the page

They drive the page in a headless WebKit, over the true server (`hub.Run` in this process) and a stand-in for agterm.

```bash
make e2e-install   # once: the driver of playwright and its WebKit, about 200 MB in the user's cache folder
make e2e           # all of them. A picture of each page that failed stays in .bin/_artifacts
make e2e PART=2/3  # the second third of them. At GitHub three jobs run a third each
go test -tags e2e -count=1 -timeout 110s -run 'TestPicks_' -v ./e2e/   # some of them
```

| Flag | |
|---|---|
| `-pages 5` | tests that run at once, for about four cores. More of them take the Mac from the user and hide what a test costs |
| `-browsers 1` | WebKit processes they share |
| `-late 100ms` | delays each request of a page and each answer by a random time up to this one, see “Waiting” |
| `-hublog` | shows what the servers log |
| `-artifacts -outputdir DIR` | keeps a picture of the page for each test that failed, in `DIR/_artifacts`. At GitHub it is an artifact of the run |

`e2e/pictures.sh DIR` takes the pictures of the main README again, with the tasks that `shots_test.go` makes up. It takes
about 20 seconds and needs agterm in the Applications folder and ImageMagick. These tests have the build tag `shots`, so
`make e2e` leaves them out.

A test costs about 0.4 s of processor time: 0.1 s for its server and its page, 20 ms for a press that opens a task, 13 ms
for a key. One that takes over a second waits for something that never comes by itself, see “Waiting”. All of them have to
end within a minute on these four cores, see the tests in `.claude/rules/go.md`.

## A test

```go
func TestReply_ATextTypedInATaskGoesToItsSession(t *testing.T) {
	h := newHub(t)
	p, _, two, _ := h.three()
	p.openTask("two")
	p.types("and the docs")
	p.press("Enter")
	p.until("document.getElementById('box').value === ''")
	assert.Contains(t, h.claude("S2").takes(), "and the docs")
	assert.Empty(t, h.draft(store.ViewTasks, 0, two))
}
```

`newHub` makes the test parallel and gives it a server, a record, an agterm and a config of its own. A `setup` says what
is not as usual: settings by their name, the name of the window, how often the server looks at what is due by itself
(`looks`, an hour here, so no list is checked and no title of a PR is read unless a test asks for it), and that the user
never opened the lists of GitHub and GitLab (`unopened`), before which nothing is read there. In subtests of one hub use
`h := h.at(t)`.

| File | Helpers |
|---|---|
| `hub_test.go` | tasks: `work`, `trio`, `three`, `many`; folders: `project`, `checkout` (with an origin); the record: `task`, `tasks`, `lines`, `entries`, `newest`, `draft`, `drafts`, `savedPlace`; writing past the server: `change`, `sql`; `post`, `round`, `restart` |
| `claude_test.go` | the Claude of a session: `h.claude("S1")`, `h.boss` for the supervisor. Its transcript (`talk`, `adds` with `prompt`, `said`, `calls`, `returned`, `ended`), its commands (`run`, `try`), its hooks (`hook`), its mail (`takes` at work, `listen` and `got` when idle, `deaf`). Once the server started another one in a session, `h.claude` gives that one |
| `dialogs_test.go` | `asks` for a question dialog, `permits` for a permission, `shows` for any other screen, `onKeys` and `typed` for what is typed there |
| `reviews_test.go` | `review` with `decide` and `remark`, `approves` for a draft, `submitted`, what is open over the hub: `overHub` for a review, `panel` for a session, `folder` for files |
| `chats_test.go` | `asked`, `answered` |
| `items_test.go` | lists of GitHub and GitLab: `found`, `thread`, `month`, `checked`, `attention`, `openItem` |
| `messages_test.go` | the list of messages: `newChats` with an adapter, `said` for a message, `wants` for what the judge finds, `bring` for both |
| `calm_test.go` | `calm`, a day whose tasks are all filed |
| `programs_test.go` | what `gh`, `glab`, `git`, `claude -p` and the web answer: `h.programs.answer`, `sums`, `ran`, `web`. Without an answer they fail |
| `front_test.go` | a proxy between the page and the server, `h.front`: `hold` a request, `stand` in for the server, `edits` of a reply, `posts` that were sent |
| `page_test.go` | the page: `open` with a `look` (size, `phone`, colors, time zone), `click`, `tap`, `press`, `types`, `menu`, `choose`, and what is on it |

A helper that only one topic needs stands in the file of that topic, such as `p.settings` in `prefs_test.go`.

A session has a short name, such as `S1`, and `h.app` takes it too. Its pane is `P-S1`.

## Waiting

A test waits for a state, never for a time.

The helpers wait by themselves until the page is through with what it does, so a test adds no wait of its own for that:

- before a press or a key, until the page takes one: it takes none while a change is on its way to the server;
- before a look at the page (`text`, `str`, `count`, `sees`, `Locator`) or at the record (`task`, `lines`, `draft`), until
  every answer is there and drawn and drafts are saved;
- before a reload or a restart, until the place of the page is saved too.

`p.eval` runs at once. What a test holds back with `h.front.hold` is not waited for. A test that
delays an answer in a handler of its own says so with `h.front.delays(path)`, else the helpers wait for it.

A test that passes on a fast Mac can still fail on a slow machine. `-late` finds it here: a run with 60 ms, 200 ms and
400 ms has to pass as one without. It takes one to four minutes, so it is for a change of the helpers and for a failure
at GitHub, not for each change. Its tests mostly sleep, so here `-pages 14 -browsers 4` is right.

- `p.until(js)` waits until the expression is true, `p.untilHere` for something outside of the page, `p.waitFor` for an
  element. While they wait the server looks at everything all the time, so a change needs no `h.round()` before them.
- `p.rounds()` lets the page ask twice, before saying that something did *not* change. `p.quiet()` is the wait of the
  looks, for a test that goes on outside of the page.
- `p.noNews(func() { ... })` keeps the state of the page as it is during some steps.
- `p.click` presses once the element itself can be hit. A press that hit it and gave no click fails the test, since the
  page lost it. So does an error of the page. For one that is expected read `p.wrong()`, which forgets it.
- An error "ResizeObserver loop" names no part of the page. The log of the test then has the last sizes the page was told
  of and those at the loop: a part with another size in both is the one that changed.
- A test never touches the user's Mac. A copy goes to `window.copied`, and a right click that the page leaves to the Mac's
  own menu sets `window.native` in place of opening it. Never take these guards out of `pool_test.go`.
- The clock of autopilot takes 3 s at least (`autopilot-seconds`), a prompt that counts down does it in true seconds, and
  the page looks once a second whether something is still begun, before it tells the server. These are the only true
  waits. Never have it look sooner: an answer that takes longer than that then keeps the page busy, and tests fail.
- A page is used again by the next test. What a test changes in `window` ends with its next load.

A transcript is about a task only from when the task began: give the rows of a turn that should count as its end `0`
seconds, as in `said("Done.", 0), ended(0)`.

## What to test

- What can break and would matter to the user: a lost or misdirected text, a wrong state, something they cannot reach or
  read. Never a color, a size, a label or the wording as such.
- Several cases of one path go into one test or a table. What another test goes through already needs no test.
- What only a browser can show. A rule of the server is tested in `app/`, where a test costs a small part of one here.
- The behavior of this server, where it differs from an older one by design.
- When a test fails, find out whether the server, the page or the test is wrong. Never make it weaker, and never run it
  again until it passes.
- Names say who does what: `TestPicks_AHiddenItemIsNotPicked`. The part before `_` is what the test is about. No
  comments, but one line on a defect that a test is there for.
- Data is made up: `app`, `web`, `site`, `owner/app`, `alice`, `bob`, `example.com`.
