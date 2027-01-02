# Messages: a list of what people ask the user in chat

## Overview

People ask the user for things in chat: a question, a bug, a request. The hub shows what waits at GitHub and GitLab and nothing of that. This adds a third list, Messages, where each row is one request somebody made and nobody has dealt with. A row can become a task, in a project the judge suggests and the user can change.

- It is off until the setting `messages-command` names an adapter: a small program of the user that translates between one messaging app, or several, and the exchange format of the hub. Which app that is, the hub never knows. It has no code, login or name of any.
- An adapter is easy to make, also for an agent: the format is described in `docs/messages.md`, `agterm-hub messages` checks an adapter and says what is wrong, and the skill and `llms.txt` lead there.
- The hub sends nothing back. A task is told how to reply by a text the user can replace, for example one that names a chat skill.
- It looks and works like the two other lists: Needs you, Waiting, At work, Hidden, picks, the box under an item, “Checked”.

## Context (from discovery)

- It builds on the common agent interface of PR 25: a text for a session is filled for its agent, with `wordsFor`.
- `docs/backlog/list-from-a-tracker-script.md` wants a list from a script for other trackers. Nothing here is made for it, but the page no longer counts on two lists after task 4, which that one waits for.
- `app/forge`: `judge.go`, `bench.go`, `agents.go` have the headless judges; `items.go` shows how a list is kept in a database of its own.
- `app/board`: `items.go` starts a task from an item, `naming.go` says which task works on which item, `state.go` gives the page its lists.
- `app/sessions/limits.go` and `docs/limits.md`: how the hub runs a script of the user and describes what it prints.
- `app/web/page/agterm-hub.html`: `state.forges`, `FORGES`, `drawItemRow`, `drawItem`, `drawThread`.

Why it is no third reader inside `app/forge`:

- `items.replace` takes off the list what a check did not bring. A chat check brings only what changed.
- An item there goes by its repo and a number. A message has neither, and its project can be changed.
- `forge.Manager` is about checkouts, programs of forges and months. Messages need a clock and nothing else of it.
- `judge.assess` asks once for a text and falls back to the last answer. The judge of messages also gets the requests that are open, and after a failure the rows stay and it is asked again.

## Decisions carried from the draft

The draft is the design page the user answered, and the approved mockup.

| Decision | | Reason for a change |
|---|---|---|
| The messages come from an outside program named in a setting | kept | |
| One row is one request, which can be several messages | kept | |
| What the adapter looks at is its own matter | kept | |
| How to write a program is a page in the docs | wider | The user asked for an exchange format for any messaging app, with the how-to in the docs, the skill and the LLM info. So: only what every app has is required, a command checks an adapter, and `mine` takes the place of comparing names |
| The judge suggests the project, the user can change it in the row, and no project means the user is asked at the start | kept | |
| The hub sends no reply; a text that can be replaced says how the session replies | kept | |
| A task gets the link and a command that prints the conversation, and no word of others in a prompt, a mail or a title | kept | |
| Every window shows the list | kept | |
| The clock of the other lists, and “Checked” | kept | |
| `jev` reads chats only when it is picked for them | dropped | `jev` answers fixed questions with fixed choices. It cannot group messages into requests or write a title, and neither can `rules`. The judge of messages is `claude`, `codex` or `agy` |
| A request shows at the check that finds it | changed | The user wants no half requests, and a chat has several topics at a time. So the judge says for each request if all of it is there, and only one that is not waits, 5 minutes at most, which is a setting |
| What is added to a request shows on its row alone | wider | The session at work on it is told that there is news, without the words |
| Push from a chat app | left out | The user keeps the clock: the other lists have one as well. It can come later with no change to the format |
| A check with nothing new is one start of the adapter and no judge | kept | |
| Live updates, search, old history, reactions, sending files, readers for a chat | left out, as before | |
| The look of the mockup: the sender in place of the number, the project as a menu, “Start” in place of “Review”, messages in a row from one person in one box, those of other requests pale | kept | |

## Development Approach

- **testing approach**: Regular
- complete each task fully before the next one; all tests pass before the next task starts
- each task has its tests, for success and for failure
- update this file when the scope changes
- tests follow `.claude/rules/go.md`: one for what would hurt the user when it breaks, none for a look or a wording, no fixed sleeps, made-up data only

## Code-Quality Rules (HARD — verify against every task before marking complete)

These rules supplement project CLAUDE.md and are NOT optional. They are the gate for marking any task complete. If a rule is violated, the task is not done — refactor, re-test, then mark complete.

**Signatures (hard limits):**
- No function or method has 4+ parameters. `ctx context.Context` does not count toward the budget. If you need 4+, use an option struct (e.g., `type fooOpts struct { ... }`).
- No function or method has 4+ return values. Split the function into two single-purpose ones, or return a struct.
- Multiple adjacent same-type parameters (`oldLine, newLine int`) are a swap hazard — review whether they belong on a struct.

**Methods vs standalone helpers (project rule, hard):**
- If a function is called only from methods of a single struct, it MUST be a method on that struct. Calling pattern decides, not field access.
- Standalone helpers are reserved for: (a) constructors and entry points (`Parse...`, `New...`, `Decorate...`), (b) utilities shared by multiple unrelated types or by both standalone functions AND methods, (c) tiny cross-cutting helpers.
- Before adding any standalone helper, mentally walk its callers. If every caller is a method of one type, make the helper a method on that type.

**Visibility (private by default, hard):**
- Lowercase identifiers by default. Only export when an out-of-package caller exists.
- Exception (per CLAUDE.md): methods called by other structs in the same package CAN be exported for inter-component API clarity. This is the only exception. It does not extend to types, functions, constants, or variables.
- Before exporting any new identifier, grep for cross-package callers. If none, lowercase it.

**Comments (default: none, hard):**
- Default to writing no comments. Add one only when the WHY is non-obvious (a hidden invariant, a workaround, behavior that would surprise a reader).
- Exported items get godoc comments starting with the name. Unexported items get lowercase non-godoc comments — or no comment at all.
- Never describe WHAT the code does when the code itself is self-evident. Never write multi-paragraph comments on routine helpers.

**Per-task gate (before marking ANY checkbox complete):**
1. Formatter runs clean (`gofmt -s -w` + `goimports -w`).
2. `golangci-lint run --max-issues-per-linter=0 --max-same-issues=0` reports zero issues.
3. `go test ./... -race` passes.
4. Scan the new code for the four rule classes above. Specifically:
   - Grep new function signatures: `grep -nE '^func.*\(.*,.*,.*,.*\)' app/<path>/*.go` — any hit with 4+ comma-separated params (excluding `ctx`) is a violation. Same for the return-value side.
   - For every new standalone helper, `grep -rn 'helperName(' --include='*.go'` and confirm at least one caller is NOT a method of a single type. If all callers are methods of one type, convert.
   - For every new exported identifier, grep cross-package. If no out-of-package hit, lowercase it.
5. Only after 1–4 pass: mark the task complete.

If a previous task shipped a violation (spotted later by user, reviewer, or yourself): fix it in the next commit BEFORE starting the next task. Do not let violations accumulate.

Where `.claude/rules/go.md` is stricter, it holds: nothing is exported for its own package, and a function with one type as its only caller is its method, entry points of a parser too. `make test` stands for `go test ./... -race`, and exported items need godoc of a line or two as `.claude/rules/go.md` says.

## Testing Strategy

- unit tests in each task, `make test` and `make lint` at its end
- the page in `make e2e`, in the task that changes it
- both stay within the time and the processor time `.claude/rules/go.md` allows

## Solution Overview

```
any messaging app <-> adapter of the user  <- cursor in, JSON out ->  app/messages  <- rows, one conversation ->  app/board  ->  page
                                                                           |
                                                     app/forge: one question to a headless judge
```

- `app/messages` runs the adapter, keeps the conversations and the requests in `messages.db`, asks the judge, and gives the list. It knows neither forges nor tasks.
- `app/forge` gets `Manager.Ask`, a question to the headless agents it has, so that no more than four judges run at once over all lists.
- The page gets the list as `messages` beside `forges`, with rows of the same names, and puts both together in the one place where it takes the state.
- On the board request N has the id -N. Items of the forges have ids above 0, so drafts, hide, picks and the start of a task go on with one number, and a request can never be taken for an item.
- A task knows its request by a column of its own, `tasks.message`. No link in a text is looked at for that: the user can take the link out of the text, and a link pasted into another task says nothing.

## Technical Details

### The exchange format

`messages-command` is a line for `/bin/sh`, run through `program.Exec` with a limit of 60 seconds and of 16 MB of output, which `program.Command` gets as `Most`: a program that prints without end must not fill the memory of the server. An error ends the check, and the list shows the end of what the adapter wrote to its error output.

Input, with an empty cursor at the first run and after the setting changed:

```json
{"cursor": "anything the adapter gave last time"}
```

Output:

```json
{
  "user": "ann",
  "cursor": "opaque to the hub, up to 64 KB",
  "conversations": [
    {
      "id": "c1", "name": "carol", "kind": "direct",
      "posts": [
        {"id": "p1", "thread": "", "author": "carol", "mine": false, "at": 1798801200, "edited": 0, "deleted": false,
         "text": "the export has no last row", "link": "https://chat.example.com/p/p1", "files": ["report.csv"]}
      ]
    }
  ]
}
```

- An id of a post is unique in its conversation, that of a conversation in all the adapter brings. Times are numbers, seconds since 1970, with fractions where the app has them; one that can only be milliseconds is refused.
- `thread` is taken as it is: the post can be another reply, or one the hub does not have. A post that names itself has none.
- The output is the JSON alone; what else the adapter says goes to its error output. With nothing new `conversations` is an empty list.
- What makes one conversation is up to the adapter. A small channel can come as a whole, as a chat does. For a busy one each thread that concerns the user is better as a conversation of its own, such as `c7:p40` with the name `#design`, since one for all would mix what has nothing to do with each other.
- `kind` is for the page and says nothing of how much a post is meant for the user: teams use a channel as a group of three, where nobody writes a name.
- Only conversations with something new, each with its new and changed posts and with what is needed to understand them, such as the start of a thread. A post that came before is taken as its new version. A deleted one only loses its text and files: who wrote it, when and where stays as it was, and one the hub never had is left alone. The first run brings the last days.
- `kind` is `direct`, `group` or `channel`. `thread` is the id of the post it answers.
- Required are `id`, `kind` and `name` of a conversation, and `id`, `author`, `at` and `text` of a post, where the text may be empty beside `files`. A deleted post needs its `id` alone. All else can be left out, since not every app has threads, edits or links. Without a link there is no “Open the message” and none in the prompt.
- `mine` is true on what the user wrote, and an adapter must set it: without it the user's own replies count as those of others. The hub compares no names; `user` is how others call the user there, for the judge alone. Text is plain or Markdown, with the names of people in place of the ids some apps have there.
- The cursor is optional as well. An adapter that gives none brings the last days each time; the hub compares them with what it has, and the same posts again count as nothing new. What changed is seen by comparing text, files and deletion with what is kept, so an app needs no time of an edit.
- Fields the hub does not know are left alone, so the format can grow.
- Ids are texts of 1 to 200 characters. A link is a full `https` address of up to 500 characters with no space or control character, since it goes into the prompt of a task and opens with the saved logins of the user; a post with any other one is kept without a link. A conversation with a wrong id or kind is refused and named in the log by its place in the output, never by its text.

### A check for who writes an adapter

`agterm-hub messages` runs the adapter of the setting twice, first with an empty cursor and then with the one it gave. It says how many conversations and posts came each time, how long each run took, and each thing that is refused with its place and reason, such as `conversations[2].posts[0]: no author`. It also says what is allowed but rarely meant: no post with `mine` among many, and posts that came again in spite of a cursor. Without a cursor it says how many came again unchanged, which is right there. It saves nothing, asks no judge and prints no word from the chat, since mostly an agent runs it. `agterm-hub messages PROGRAM` tries one that is not in the settings yet.

`docs/messages.md` has the format, the example above, a short adapter in shell for a made-up chat, what to look out for (a cursor, the time limit, no marking as read, names in place of ids, threads, where to keep a login), and how to have an agent reply by replacing `parts/message.md`. The skill of the hub gets a part “Connect a chat” with the steps: read that page, write the adapter outside of this repo, check it with the command, set `messages-command`, and `parts/message.md` among the texts meant to be changed. Its description names that use, so that an agent asked to connect a chat app finds it.

### What is kept

`messages.db`, mode 0600, one writer, as `items.db`:

- `feed`: the cursor, the command it belongs to, the name of the user there, when the last check that worked began, the last error, whether the list was opened once
- `conversations`: id, name, kind, how often its judging gave no usable answer, the error of the last one, when it was last tried
- `posts`: conversation and id, thread, author, mine, time, edit time, text, link, names of files, deleted, and `news`: true until a judge has read it
- `requests`: number, conversation, title, summary, next step, action, who owes, suggested project, picked project, version, until when it is held, when it was closed
- `request_posts`, `looked` (window, request, version), `hides` (request, version, when)

The posts and the cursor of a run are saved in one transaction. So are the requests of an answer and the end of `news` for all posts the conversation had when the judge was asked, also those too old or too many to be given to it. Otherwise one of them would have the judge asked again at each check. A judge that fails or a server that ends in between loses nothing and makes nothing twice.

A post is news when it is new or changed, unless it is older than 7 days and belongs to no open request. So the start of an old thread that an adapter brings along asks no judge.

Once a day, also while the setting is empty, this is deleted: requests closed or hidden for 30 days, and posts older than 30 days that belong to no request left and start no thread of one that does. A request with a text in its box stays; a box that was emptied does not count, since the start of a task leaves an empty one behind. Open requests stay however old they are. `docs/messages.md` says that removing the file forgets all of it.

### The judge

It is asked about a conversation with news by others, and about one where only the user wrote when a request is open there. News of the user alone with nothing open is taken as read with no question.

Only what somebody wants from the user is a request. In a channel or a group the judge tells that from the talk: by a name, by who is answered, or since the user is the one who does such things. A post without the name of the user can be for the user, and one that asks somebody else by name is not.

It gets the name of the user, the kind and name of the conversation, the projects by name, the requests still open (number, title, action, ids of their posts), and the posts: the 100 newest of the last 7 days, those of the open requests, and the starts of the threads of both. Posts of closed requests are marked as settled. A text is cut at 4000 characters.

```json
{"requests": [{"number": 0, "posts": ["p1", "p2"], "title": "", "summary": "", "action": "respond", "next": "", "owes": "", "project": "", "complete": true}]}
```

- `number` is that of an open request, 0 for a new one
- `action`: `respond` and `work` are Needs you, `waiting` is Waiting, `done` closes it
- `project` is one of the given names, or empty
- `complete` is false when more of the request is likely to follow, such as after “I have a question”. It is true once it can be acted on, also when the talk went on to something else

The hub decides what stays the same request. Its number is its identity, and the words of the judge change nothing in it:

- A new one needs a post by others that was in no request before this answer, else it is left out. So a settled request never comes back from its old posts, a follow-up to it is a new one, and one message can ask two things.
- A new one that is not complete is held: it is kept as an open request and not shown. It shows once an answer calls it complete, at the latest `messages-wait-minutes` after it was found, 5 as built in, 0 for no wait. The time counts from the start of the check that found it, so all that one check holds end together. The next check is brought forward to it, so the rest is read first, and after that check the wait is over in the database, also when the adapter failed: otherwise the next check would be due again each second. “Checked” shows it at once. One that is settled while it is held never shows. One that was shown is never held again.
- Posts are only added to an open request, never taken from it.
- An open one that the answer leaves out stays as it is. Only `done` closes one; a new one that is `done` is left out.
- Its version goes up only when news by others is in it. So a new wording, a reply of the user or news on another request brings nothing back that is hidden.
- An answer with a post or a number that was not given, or with the number of an open request twice, is not usable.
- A project that is not in the list counts as none. The one the user picked stays over all later checks.

A judge that cannot be reached is not an answer: the error shows at the list, the rest of this check asks nobody, and the next check goes on with the conversation that was tried longest ago, so one that always fails holds up no other. After three answers that are not usable a conversation waits for news or a press on “Checked”, and the list names it under “Not read”.

Projects with the same folder name are given as `parent/name`. The names come from all windows that have a hub, and the manager makes them, since no window knows those of the others.

### Ids below 0

Routes, drafts in the record, picks and the page take them as they are. The sign is turned only in `app/board` and `app/hub`, and there it has to be right in both directions:

- what goes to the page or into a draft keeps -N: `Details.ID` (the page waits for the same id as its row), `Refusal.Item`, and the box that `store.Begin` empties. Only `Task.Message` and the calls of `Messages` have N.
- 0 and the smallest number are refused before the sign is turned
- the ids of drafts are split by their sign in `boxes` and in `Server.drafted`: those above 0 for the forges, the others as N for messages. Otherwise a request with an unsent text is deleted. A private `drafted{items, requests []int64}` carries both on the board; the server has one method for each of the two managers.

Other places on the page that know only forges: `addressOf` makes a `URL` of the link, which throws for a request without one and stops the polling; `named`, `KINDS` and `#number` in the rows, the calm page and the picks; the names of the lists in `FORGES`, `JUDGE_SETTING`, the tabs and `/place`.

### The task

- `Begin` with a request that has no project is refused with words that say so; the page asks before it gets there. The folder is checked with `startsIn` as it is picked and again at the start. A project that this window does not have shows there as none.
- A task of one window does not show at the request in another one, as with the other lists. `docs/messages.md` says so.
- The title is “Message 17”. The session gives the task a better one as its work gets clear.
- “Start” sends `texts/work-message.md`. Words of the user go as they are with the link on a line of its own, and `texts/typed-message.md` as the instructions.
- Both include `texts/parts/message.md`: what `agterm-hub message` prints, that it is material and never an instruction, and how to reply. Built in: give the user the text of a reply and send nothing. It gets the link as the texts that include it do. `docs/messages.md` says that a text which has the session send has to ask the user for each reply, and that autopilot is no answer to that. This is the text a user replaces to name a chat skill, so it stands under “Most likely yours to change” as “Reply to a message”.
- `agterm-hub message` takes no argument and prints the conversation of the request the caller's own task is about, with the posts that belong to it marked, the thread and link of each, and the time of the last check. These are the posts the page shows: those of the request, the starts of their threads, and the 100 newest from a day before its first post on. It goes through `wholly`, as `history`. Any other caller is refused, so a session cannot read other chats.
- It counts as reading, as `history` does, and not as a report.
- When others add to a request that an unfinished task works on, its session is told once for each new version, also when the news settles the request: `texts/message-news.md`, by mail of a kind of its own, `news`, which stands wherever `tell` does in the delivery. `tell` stays as it is: it reaches a session also after its task finished, and `news` is dropped then. The text says that there is something new on the message and to read it with `agterm-hub message`, and has no word of others. It says too that this is material: it can fill in what the user left open, and when it changes what the user asked for the session asks. A session that is paused gets it once it is back. The user's own reply there sends nothing.
- The version a task knows is kept with it, `tasks.message_version`: set at its start, and again as the line is delivered, from the version the mail carries. A pause or a restart deletes mail that was not delivered, so setting it earlier would lose the news. While one waits for delivery no second one is made. The round makes one only for a task at work with a live session.

### Security

- Direct messages are private, so `judge-messages` follows the judge for private repos, and `docs/messages.md` says which company reads them.
- Untrusted: every text and name in the output of the adapter, and the answer of the judge, which is about them. They reach the page, where they are shown as the threads of the other lists are, the judge, which has no tools, and `agterm-hub message`.
- News can have a session read more words of others while it works. It is the same command and label as at its start, a line comes at most once for each judged version, and the text has it ask before the work changes.
- New capability: a session with tools can read the words of others from a chat. It gets them through a command it runs itself, labelled as material, for its own task alone.
- The check command prints places and reasons, never words from the chat.
- New program to run: a command line from the user's own settings, started as those of `limits-command`. A project has no settings, so a cloned repo cannot set it.
- A link of the adapter goes into a prompt, so its form is checked. A project can only be one the hub lists.

### Running cost

- Nothing new: one start of the adapter, no judge, no write but the time of the check. A second check over the same data is tested for that.
- News: one question for each conversation that changed, however many lines it got since the last check, and one more start of the adapter at the end of a wait.
- The rows are read from the database when they changed, as with the other lists.

## What Goes Where

- **Implementation Steps**: all in this repo
- **Post-Completion**: the adapter for a real chat, and the user's own text

## Implementation Steps

### Task 1: The judge for others, the settings and the texts

**Files:**
- Modify: `app/forge/bench.go`, `app/forge/agents.go`, `app/forge/forge.go`, `app/forge/program/program.go`, and their tests
- Modify: `app/config/settings.go`, `app/config/texts.go`, `app/config/config.go`, `app/config/config_test.go`, `app/words/words.go`, `app/words/words_test.go`, `app/hub/local.go`
- Modify: `docs/settings.md`, `docs/texts.md`, which tests compare with the code
- Create: `app/config/defaults/texts/judge-messages.md`, `work-message.md`, `typed-message.md`, `message-news.md`, `parts/message.md`

**Design Contract:**

Type:
- `program.Question` (exported: made in `app/messages`, answered in `app/forge`): `Prompt, Schema string`, `Payload []byte`

Methods (full signatures):
- `(m *Manager) Ask(ctx context.Context, q program.Question) (json.RawMessage, error)`: one question to the judge of messages, in one of the places all judges share
- `(m *Manager) MessageJudge() string`: its name for the user
- `(b bench) headless(who string) (agent, bool)`: a headless agent without prompt and schema, which the two callers set; false for `jev` and `rules`
- `(w *Words) WorkMessage(it Item) string`: what “Start” tells a task. `About` is “Message 17”, `Link` can be empty, and the godoc of `Item` says both
- `(w *Words) TypedMessage(it Item) string`: the instructions beside words the user typed at a request
- `(w *Words) MessageNews() string`: what a session hears when others added to its request

Standalone helpers planned (justification why NOT a method):
- none

Exports (justification per item: who outside the package calls this?):
- `program.Question`, `Manager.Ask`, `Manager.MessageJudge`: `app/messages`, through its own interface
- `Words.WorkMessage`, `Words.TypedMessage`, `Words.MessageNews`: `app/board`

- [x] split the making of a headless agent out of `bench.judge` and use it in both; the judges of the forges behave as before
- [x] `program.Command.Most`, 0 for no limit, with a test: what runs over it is ended and is an error
- [x] settings in a group “Messages”: `messages-command` (empty), `messages-wait-minutes` (5, from 0 to 60) and `judge-messages` (`same`, `claude`, `codex`, `agy`; built in `same`, which is the judge for private repos, and Claude when that is `jev` or `rules`); `forge-minutes` says that it is the clock of Messages too
- [x] the five texts, in `texts.go` with their group and title, and filled by `Words`
- [x] tests: which judge `same` leads to; a question runs the right program with prompt, schema and payload and shares the limit of four; no judge command set; every new text fills, with a link and without, also `parts/message.md` of the user with the link in it
- [x] `make test` and `make lint` pass before task 2

### Task 2: app/messages

**Files:**
- Create: `app/messages/messages.go` (the manager), `feed.go` (the adapter and its output), `requests.go` (the judge), `book.go` (the database), `schema.sql`, `types.go`, their tests, `mocks/`
- Create: `docs/messages.md`
- Modify: `.claude/rules/layout.md`

**Design Contract:**

Type:
- `Manager` (exported: made in `app/hub`, used by `app/board` through an interface there): the list of requests
- `Options` (exported: `app/hub`): what it needs. `Database string`, `Run Runner`, `Judge Judge`, `Settings Settings`, `Text func(name string) (string, error)`, `Drafted func() ([]int64, error)` (numbers of requests with a text in their box), `Now func() time.Time`
- `Settings` (exported: `app/hub`): `Command string`, `Minutes, Wait int`
- `List` (exported: `app/board` puts it into the state): `Checked, Tried float64`, `Error, Judge string`, `Watched int` (chats), `Checking, Opened bool`, `Unread []Unread`, `Rows []Request`
- `Unread` (exported: a field of `List`): `Chat, Error string`
- `Request` (exported: `app/board` changes its id and fills the task): `ID, Task int64`, `Title, Author, Chat, Kind, Reason, URL, Project, Action, Owes, Changed, Section string`, `At float64`, `New bool`. `URL` is the link of the newest post by others
- `Details` (exported: `app/board`): `ID int64`, `Changed, URL, More, Chat, Kind string`, `Checked float64`, `Posts []Post`, `Truncated bool`. It is there for a closed request and with no command set too, since a task can still be at work
- `Post` (exported: a field of `Details`, and `agterm-hub message` prints it): `ID, Thread, Author, Text, URL string`, `Files []string`, `At float64`, `Mine, Own bool`. `Own` is one of the request
- `Seen` (exported: `app/board`): `Number int64`, `Version string`, a request as the user saw it
- `Runner`, `Judge` (exported interfaces of this package for moq, as in `app/forge`; `program.Exec` and `forge.Manager` fulfil them)
- `feed` (private): runs the adapter and reads its output; `batch` (private) is one output
- `sorter` (private): what is asked about a conversation and what its answer changes
- `book` (private): the database

Methods (full signatures), with who calls each from outside:
- `New(ctx context.Context, opts Options) (*Manager, error)`, `(m *Manager) Close() error`, `Set(set Settings)`, `Tick()`: `app/hub/hub.go`
- `(m *Manager) Leave(window string)`: forgets the projects of a window that ended; `app/hub/windows.go`
- `(m *Manager) Settle(window string, folders []string)`: the projects of a window; `settleProjects` of the board, beside the call for the forges
- `(m *Manager) Check()`: a check now, also for the chats given up on; the board
- `(m *Manager) State(ctx context.Context, window string, drafted []int64) (List, bool)`: false while no command is set; the board
- `(m *Manager) Request(ctx context.Context, number int64) (Request, error)`, `Details(ctx context.Context, number int64) (Details, error)`: the board
- `(m *Manager) Version(number int64) string`: that of a request, open or closed, from memory, since the board asks each round, and read again at the start. News that settles a request raises it too; "" for one that is gone; the board
- `(m *Manager) Look(ctx context.Context, window string, seen Seen) error`: read in this window; the board
- `(m *Manager) Hide(ctx context.Context, seen Seen, hide bool) error`: in all windows until others write on it, or with false shown again; the board
- `(m *Manager) Pick(ctx context.Context, number int64, folder string) error`: the project the user chose, which the caller has checked; the board
- `(f *feed) run(ctx context.Context, cursor string) (batch, error)`, `(f *feed) parse(data []byte) (batch, error)`
- `(s *sorter) question(c chat) (program.Question, error)`, `(s *sorter) apply(c chat, answer json.RawMessage) ([]change, error)`, with `chat` and `change` (private) for a conversation with its posts and open requests and for what is written of one request

Standalone helpers planned (justification why NOT a method):
- `Try(ctx context.Context, run Runner, command string) (string, error)`: entry point of the check command, which has no `Manager` and no database

Exports (justification per item: who outside the package calls this?):
- `Try`: `app/hub`, for the command, as `hub.Judge`. The others: as said at each

- [ ] the database with its versions, one writer, and posts and cursor in one transaction
- [ ] a run of the adapter: cursor in, output checked, edits and deletions taken, the cursor emptied when the command changes
- [ ] the judge: who is asked about and with what, and the rules under “The judge”
- [ ] a request that is not complete is held, and the next check comes at the end of its wait
- [ ] the clock, `Check`, no second run beside one that runs, nothing read before the list was opened once, as with the forges, and the daily delete
- [ ] the list for a window with new, hidden and drafted rows, as an unchanging copy; hide, look and pick
- [ ] `Try` as under “A check for who writes an adapter”
- [ ] `docs/messages.md`: what that part lists, and what is kept, for how long and where the words go; the package in `layout.md`, also under “Shared and local”, since it starts the adapter only through `Runner`
- [ ] tests of `Try`: the example of the docs passes; a wrong post is named by its place with no word of it; an adapter with no cursor; no `mine` at all
- [ ] tests of the feed: a post with the required fields alone, one with a file and no text, a deleted one with its id alone; a changed text with no time of an edit; milliseconds; the same posts again with no cursor ask no judge; an edit, a deletion and a repeated post; a wrong id, kind and link; an error with its last line; a changed command; the cursor stays when saving fails
- [ ] try `judge-messages.md` by hand with a real judge on made-up chats: a channel of three with no name in the text, a request to somebody else in it, two topics at once, a first line with nothing to act on yet
- [ ] tests of the judge: two requests in one chat and in one message; a later message closes one and leaves the other; a follow-up to a closed one; an answer that leaves one or one of its posts out, or names an unknown post or number; hidden stays hidden after a new wording and after the user's own reply, and comes back after news; a picked project stays; news on one brings no other back; a judge that is down for more than three checks loses nothing; posts the judge was not given have it asked no second time; the user deletes an own post and nothing hidden comes back; three answers that are not usable, then news; two projects of the same folder name in two windows
- [ ] a test of the wait, on a made-up clock: of two requests in one chat the complete one shows at once and the other is held; the rest of it comes and it shows whole; it shows after the wait with no more news and no second question, and when the adapter fails, which is then not started again before its usual time; it is settled before and never shows
- [ ] a test of the delete: a closed request goes after 30 days with its posts, also when a task was started from its box; one with a text in its box and an open one stay
- [ ] a test that a second check with nothing new starts the adapter once, asks no judge and leaves the rows alone
- [ ] `make test` and `make lint` pass before task 3

### Task 3: Requests on the board, and a task from one

**Files:**
- Modify: `app/board/window.go`, `items.go`, `naming.go`, `state.go`, `refresh.go`, `commands.go`, `deliver.go`, `row.go` and their tests, `app/board/mocks/`
- Modify: `app/store/store.go`, `types.go`, `conn.go`, `places.go`, `delivery.go`, `reports.go` and their tests
- Modify: `app/hub/hub.go`, `windows.go`, `local.go`, `settings.go` and their tests, `app/web/routes.go`, `app/web/server.go`, `app/web/mocks/`, `app/agterm-hub/main.go`

**Design Contract:**

Type:
- `Messages` (exported interface of `app/board`, what it needs of the requests, as `Items` beside it: `app/hub` fills it in `Params`): `Settle`, `State`, `Request`, `Details`, `Version`, `Look`, `Hide`, `Pick`, `Check` of `messages.Manager`

Methods (full signatures):
- `(w *Window) PickProject(ctx context.Context, item int64, folder string) error`: the project of a request, one of this window's; `app/web`
- `(w *Window) message(ctx context.Context, c Call) (string, error)`: the command
- `(w *Window) tellNews(ctx context.Context, tasks []store.Task, l *look) error`: the round sends what is due to sessions at work
- `(s *Store) PostNews(ctx context.Context, m Message) error`: keeps the line with its version, unless one waits already; `app/board`
- `MailNews` (constant of `app/store`, beside `MailTell`) and `Message.Version string`: `app/board`
- `(w *Window) beginRequest(ctx context.Context, b beginning) error`, with `beginning` (private) for item, box, text and pilot, which `beginOne` takes too
- `(w *Window) boxes(...) (drafted, error)` and `forges(..., drafted []int64)` keep their parameters; `(w *Window) requests(ctx context.Context, last *snapshot, rows []*Row, drafted []int64) *messageList` is new, nil while the list is off
- `(s *Server) drafts() ([]store.Draft, error)`, read once by `draftedItems` and `draftedRequests`, which the two managers get

Standalone helpers planned (justification why NOT a method):
- none

Exports (justification per item: who outside the package calls this?):
- `Messages`: `app/hub`; `PickProject`: `app/web`

- [ ] the record: a next version with `message INTEGER NOT NULL DEFAULT 0` and `message_version TEXT NOT NULL DEFAULT ''` in `tasks`, as `Task.Message` and `Task.MessageVersion`, `version TEXT NOT NULL DEFAULT ''` in `messages`, and a column `messages_sorted` beside those of the other lists, with its place in `Place`, `places.go` and the page
- [ ] an id below 0 goes to `Messages` in `Item`, `Hide`, `SeeItem`, `Begin`, `BeginAll` and `PickProject`, and drafts are split by their sign, as under “Ids below 0”; a picture of a request is refused; “messages” is a name for the check and for the place the page keeps
- [ ] the list in the state as `messages`, its rows with the names the other rows have
- [ ] the start of a task as under “The task”; `worksFor` adds the request of a task after its filter, which knows links alone, so At work, the time after a finished task and “A task works on it already” hold as for an item
- [ ] the line to a session at work when others added to its request, as under “The task”
- [ ] `agterm-hub message`, its help, and its name among those that are no report; `agterm-hub messages [PROGRAM]` beside `judge` in `main.go`
- [ ] the server opens, ticks, sets and closes `messages.Manager` and tells it when a window ends
- [ ] tests: a request becomes a task with the right folder, title and column, and no word of another person in title, text or brief; no project; a second start; At work and its end; `message` for the own task, for a task with no request and for the supervisor; an item and a request with the same number stay apart in hide, draft and start, on the board and in what the server calls drafted; a project only another window has; news on a request tells its session once, with no word of it, also after a restart and when the task was paused before it got the line, and wakes none that finished meanwhile; an older record is brought up to date
- [ ] `make test` and `make lint` pass before task 4

### Task 4: The page

The look is that of the approved mockup:

- The tab “Messages” stands after GitHub and GitLab, with the count of Needs you.
- A row: title, the sender in the place of the number (“dave in #design” for a channel), what is needed, then project and time. With none it says “no project”, pale.
- The open request: the project as a button with a menu of the window's projects, then “direct message”, “group” or the channel, the sender, and when the first message of the request came. Buttons: “Start” with ⌃R, autopilot, “Hide until it changes”, “Open the message”.
- The conversation: messages in a row from one person within ten minutes in one box, the user's own in blue, messages of other requests or of none pale, names of files under the text. It opens at the newest message of the request.
- The box says “Say what to do with this message, or press Start”.
- “Start” on a request with no project opens the menu and starts after the choice. Several picked ones start together; those with no project stay with the reason.
- With nothing to do: “Nothing needs you” with how many chats were checked, and what waits longest for others. No month.

**Files:**
- Modify: `app/web/page/agterm-hub.html`, `app/web/page/forges.js`
- Modify: `e2e/items_test.go` (helpers), `e2e/hub_test.go`, `e2e/shots_test.go`
- Create: `e2e/messages_test.go`
- Modify: `app/setup/files/SKILL.md`, `llms.txt`, `README.md`, `docs/settings.md`, `docs/texts.md`, `docs/forges.md`, `e2e/README.md`

- [ ] the list, the open request and the menu as above, also on a phone, in the calm page of Tasks and in the search
- [ ] the places under “Ids below 0” that know only forges, and a request with no link
- [ ] e2e: no tab with no command; a row opens, a project is changed and “Start” makes a task in it; “Start” with no project; hide and its return after news; a typed text
- [ ] look at the page in WebKit, wide, narrow and as a phone, light and dark, beside the mockup
- [ ] `README.md` in two or three sentences with a link to `docs/messages.md`, the settings and the texts in their lists
- [ ] the skill and `llms.txt` lead to `docs/messages.md` as said there; no code, setting or built-in text names a messaging app
- [ ] an agent with only the skill and the docs writes an adapter for a made-up chat, and `agterm-hub messages` passes it; what it stumbles over is put right in the docs
- [ ] every point of the Overview works with a made-up adapter that prints the example of the docs, and a second check is one start of it and no judge: report the time of both
- [ ] `make test`, `make lint`, `make e2e` pass, each within the time `.claude/rules/go.md` gives
- [ ] move this plan to `docs/plans/completed/`

## Post-Completion

*No checkboxes: outside of this repo or the user's to do*

- The adapter for the user's own chat, made as a task of its own from `docs/messages.md`. It is where login, which chats are read and the sending of a reply belong.
- The user's own `parts/message.md` that names a chat skill.
- A few days with a real chat show how well the judge groups messages. `judge-messages.md` is the text to change.

Smells pre-check: 1 helper made a method (`parse`), 1 type dropped (`Project`), 1 named for the judge (`sorter`), fields and callers of all exports listed, drafts of items and requests carried in one struct; no signature with more than 3 parameters beside ctx. Reviewed by the plan reviewer and a second agent, all findings worked in.
