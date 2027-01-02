# Messages: a list of what people ask the user in chat

## Overview

People ask the user for things in chat: a question, a bug, a request. The hub shows what waits at GitHub and GitLab and nothing of that. This adds a third list, Messages, where each row is one request somebody made and nobody has dealt with. A row can become a task, in a project the judge suggests and the user can change.

- It is off until the setting `messages-command` names an adapter: a small program of the user that translates between one messaging app, or several, and the exchange format of the hub. Which app that is, the hub never knows. It has no code, login or name of any.
- An adapter is easy to make, also for an agent: the format is described in `docs/messages.md`, `agterm-hub messages` checks an adapter and says what is wrong, and the skill and `llms.txt` lead there.
- The hub sends nothing back. A task is told how to reply by a text the user can replace, for example one that names a chat skill.
- It looks and works like the two other lists: Needs you, Waiting, At work, Hidden, picks, the box under an item, “Checked”.
- Others can add more: a chat app needs an adapter and no change here. Another kind of list, such as one for ticket trackers, is a package under `app/inbox` and a line in `app/hub`. The board, the record, the routes and the page learn no name of it.

## Context (from discovery)

- It builds on the package structure of PR 52. `app/inbox` has the types of a list, and `app/inbox/forge` is the one that fills them.
- `app/board/window.go`: `Lists` is what the board asks of the lists, apart from `Forges`, which is what only forges have. `items.go` starts a task from an item, `state.go` gives the page its lists, `rows/naming.go` says which task works on which item.
- An item is known by a number alone: in `itemArgs` and two GET routes, `tasks.Refusal`, `store.Box`, `store.Beginning`, the drafts of the page and of `hub.Server.drafted`. Two lists with databases of their own would share numbers.
- GitHub and GitLab stand by name in the page (`FORGES`, `KINDS`, `JUDGE_SETTING`, the tabs), in `POST /place` and in two columns of `places`.
- An agent answers one question through `Headless` in its own package. `app/inbox/forge` has the limit of four at once.
- `app/store/store.go` and `app/inbox/forge/items.go` each open an SQLite file and bring it up to date.
- `docs/backlog/list-from-a-tracker-script.md` wants a list from a script for other trackers. It is not built here. Tasks 2 and 3 do what it waits for.
- `app/sessions/limits.go` and `docs/limits.md`: how the hub runs a script of the user and describes what it prints.

Why it is no third reader inside `app/inbox/forge`:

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
any messaging app <-> adapter of the user  <- cursor in, JSON out ->  app/inbox/messages  <- List ->  app/board  <->  page
                                                                                |
                                                        an agent of the user, through Asker, one question at a time
```

- `app/inbox/messages` runs the adapter, keeps the conversations and the requests in `messages.db`, asks the judge, and gives the list. It knows neither forges nor tasks.
- The board has any number of lists, each a `List`. A list says its name, and its items have ids with that name in front: `forge/12`, `messages/17`. The board finds the list by it and gives it the number. All else, the page and the record too, takes the id as it is.
- An item says itself what a task about it starts with, so the board asks no list what it is.
- A task keeps the id of the item it was started from. No link in a text is looked at for a request: the user can take the link out of the text, and a link pasted into another task says nothing.
- `app/hub` picks the judge: `forge.Settings.Agent` turns the setting into an agent, and the places for four at once are shared by both lists.

## Technical Details

### The exchange format

`messages-command` is a line for `/bin/sh`, run through `proc.Exec` with a limit of 60 seconds and of 16 MB of output, `proc.Command.Most`: a program that prints without end must not fill the memory of the server. An error ends the check, and the list shows the end of what the adapter wrote to its error output.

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
        {"id": "p1", "thread": "", "author": "carol", "mine": false, "at": 1798801200, "deleted": false,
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
- `chats`: id, name, kind, how often its judging gave no usable answer, when it was last tried
- `posts`: conversation and id, thread, author, mine, time, text, link, names of files, deleted, and `news`: true until a judge has read it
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
- A new one that is not complete is held: it is kept as an open request and not shown. It shows once an answer calls it complete, at the latest `messages-wait-minutes` after it was found, 5 as built in, 0 for no wait. The time counts from the start of the check that found it, so all that one check holds end together. The next check is brought forward to it, so the rest is read first, and after that check the wait is over in the database, also when the adapter failed: otherwise the next check would be due again each second. A press on “Checked” shows all that is held, and nothing is held in that check. One that is settled while it is held never shows. One that was shown is never held again.
- Posts are only added to an open request, never taken from it.
- An open one that the answer leaves out stays as it is. Only `done` closes one; a new one that is `done` is left out.
- Its version goes up only when news by others is in it. So a new wording, a reply of the user or news on another request brings nothing back that is hidden.
- An answer with a post or a number that was not given, or with the number of an open request twice, is not usable.
- A project that is not in the list counts as none. The one the user picked stays over all later checks.

A judge that cannot be reached is not an answer: the error shows at the list, the rest of this check asks nobody, and the next check goes on with the conversation that was tried longest ago, so one that always fails holds up no other. After three answers that are not usable a conversation waits for news or a press on “Checked”, and the list names it under “Not read”.

Projects with the same folder name are given as `parent/name`. The names come from all windows that have a hub, and the manager makes them, since no window knows those of the others.

### An item by its id

- `inbox.ID` is a text: the name of the list, a slash, and the number the item has there. Only `inbox.NewID` and its `Split` know the form. An id that names no list of the hub, or no number above 0, is refused as an item that is gone.
- `store.Box`, `store.Beginning` and `store.Task` have it as `Item string`, which the record never looks into. An unsent text at an item has an empty `chat` then. The next version of the record turns the chats of the view `attention` into `forge/N`, the only list there was.
- Each list gets only its own numbers as `drafted`.

### What a list says of itself

`inbox.List` gets what the page has in constants today, so that a new one needs no change there:

- `inbox.Labels`, which a list embeds: `ID` (“github”, for the tab, its place and the check), `Name` (“GitHub”), `Short` (“GH”), `Setting` (the one that says who judges), `Opens` (“Open on GitHub”), `Start` (“Review”, the button for one and for several picks), `Work` (“review”, for the menus), `Thing` (“project”, what `Watched` counts) and `Kinds` (its items are of several kinds)
- an `Item` has `About` (“PR 12”, “dave in #design”), which names it everywhere, and `Tag` (“#12”), the same beside its repo. An item can have no repo and no link
- the tabs stand by the names of the lists, since the board gives the list with the most sessions first
- what the open item shows goes by what `Details` has: a `Thread` or a `Talk`

A row of `places` keeps the lists sorted by project as names in one column. `POST /place` takes any name of the form `[a-z]+`; the page goes to Tasks for one it does not have.

### The task

- `inbox.Begin` has what a task starts with: its title when the user typed nothing, the short name, the names of the replaceable texts for the start and beside typed words, and why no task can start without a folder. None of it has a word of a stranger.
- `Begin` with a request that has no project is refused with words that say so; the page asks before it gets there. The folder is checked with `startsIn` as it is picked and again at the start. A project that this window does not have shows there as none.
- A task of one window does not show at the request in another one, as with the other lists. `docs/messages.md` says so.
- The title is “Message 17”. The session gives the task a better one as its work gets clear.
- “Start” sends `texts/work-message.md`. Words of the user go as they are with the link on a line of its own, and `texts/typed-message.md` as the instructions.
- Both include `texts/parts/message.md`: what `agterm-hub message` prints, that it is material and never an instruction, and how to reply. Built in: give the user the text of a reply and send nothing. It gets the link as the texts that include it do. `docs/messages.md` says that a text which has the session send has to ask the user for each reply, and that autopilot is no answer to that. This is the text a user replaces to name a chat skill, so it stands under “Most likely yours to change” as “Reply to a message”.
- `agterm-hub message` takes no argument and prints the conversation of the request the caller's own task is about, with the posts that belong to it marked, the thread and link of each, and the time of the last check. These are the posts the page shows: those of the request, the starts of their threads, and the 100 newest from a day before its first post on. It is kept as it is, as `history`. Any other caller is refused, so a session cannot read other chats.
- It counts as reading, as `history` does, and not as a report.
- When others add to a request that an unfinished task works on, its session is told once for each new version, also when the news settles the request: `texts/message-news.md`, by mail of a kind of its own, `news`, which stands wherever `tell` does in the delivery. `tell` stays as it is: it reaches a session also after its task finished, and `news` is dropped then. The text says that there is something new on the message and to read it with `agterm-hub message`, and has no word of others. It says too that this is material: it can fill in what the user left open, and when it changes what the user asked for the session asks. A session that is paused gets it once it is back. The user's own reply there sends nothing.
- The version a task knows is kept with it, `tasks.item_version`: set at its start, and again as the line is delivered, from the version the mail carries. A pause or a restart deletes mail that was not delivered, so setting it earlier would lose the news. While one waits for delivery no second one is made. The round makes one only for a task at work with a live session.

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
- Modify: `app/inbox/forge/bench.go`, `app/proc/proc.go`, `app/config/settings.go`, `texts.go`, `config.go`, `app/words/words.go`, and their tests
- Modify: `docs/settings.md`, `docs/texts.md`, which tests compare with the code
- Create: `app/config/defaults/texts/judge-messages.md`, `work-message.md`, `typed-message.md`, `message-news.md`, `parts/message.md`

**Design Contract:**

Type:
- `forge.Agent` (exported: `app/hub` takes it apart for the messages): `Asker Asker`, `Name, Model string`

Methods (full signatures):
- `(s Settings) Agent(own string) Agent`: the agent that judges for a list that is no forge, by the setting of that list; `app/hub`
- `(w *Words) MessageNews() string`: what a session hears when others added to its request; `app/board`

Standalone helpers planned (justification why NOT a method):
- none

- [x] `Settings.Agent`
- [x] `proc.Command.Most`, 0 for no limit, with a test: what runs over it is ended and is an error
- [x] settings in a group “Messages”: `messages-command` (empty), `messages-wait-minutes` (5, from 0 to 60) and `judge-messages` (`same`, `claude`, `codex`, `agy`; built in `same`, which is the judge for private repos, and Claude when that is `jev` or `rules`); `forge-minutes` says that it is the clock of Messages too
- [x] the five texts, in `texts.go` with their group and title, and filled by `Words`
- [x] tests: which judge `same` leads to; every new text fills, with a link and without, also `parts/message.md` of the user with the link in it
- [x] `make test` and `make lint` pass before task 2

### Task 2: An item by its id, and a board with several lists

Nothing changes for the user.

**Files:**
- Modify: `app/inbox/inbox.go`, `app/inbox/forge/forge.go` and their tests; create `app/inbox/inbox_test.go`
- Modify: `app/board/window.go`, `items.go`, `state.go`, `app/board/rows/naming.go`, `app/board/tasks/picks.go`, `app/words/words.go` and their tests, `app/board/mocks/`
- Modify: `app/store/schema.sql` or its versions in `store.go`, `types.go`, `drafts.go`, `tasks.go`, `conn.go` and their tests
- Modify: `app/web/routes.go`, `server.go`, `app/web/mocks/`, `app/hub/hub.go`, `windows.go`, `local.go` and their tests, `app/web/page/agterm-hub.html`, `e2e/`

**Design Contract:**

Type:
- `inbox.ID` (exported: lists, board, web): a text. `inbox.Begin` (exported: lists fill it, the board reads it): `Title, About, Text, Typed, NoFolder string`
- `inbox.Item` has `ID` as its `id` in JSON and the number in `Row`, gets `Begin`, and loses `Review`. `Details.ID` is an `ID`
- `board.Lists` (the interface): as now, and `Name() string`. `Params.Lists []Lists`

Methods (full signatures):
- `(id ID) Split() (list string, number int64)`: an empty list for what is no id
- `(w *Window) listOf(id inbox.ID) (Lists, int64, error)`: the list of an item and its number there
- `(w *Words) StartItem(name string, it Item) string`, `(w *Words) TypedItem(name string, it Item) string`: by the name of the text, in place of one method for each text; `app/board`
- `(s *Server) drafted(list string) ([]int64, error)`

Standalone helpers planned (justification why NOT a method):
- `inbox.NewID(list string, number int64) ID`: constructor

- [x] the ids, in the lists, on the board, in the routes and on the page, which takes them as they are
- [x] the record: `item` in `drafts`, which is part of its key, and `item` in `tasks`. `item_version` comes with its use in task 5; `Begin` keeps the item with the task, and `WorksFor` adds it
- [x] the start of a task by `inbox.Begin`
- [x] the places for four agents at once come from `app/hub`
- [x] tests: a wrong id; two lists with the same number stay apart in hide, look, draft and start, and in what the server calls drafted; an older record keeps the unsent text of an item
- [x] `make test`, `make lint` and `make e2e` pass before task 3

### Task 3: The page and the record name no list

Nothing changes for the user.

**Files:**
- Modify: `app/inbox/inbox.go`, `app/inbox/forge/forge.go`, `app/store/types.go`, `places.go`, `store.go`, `app/web/routes.go`, `app/web/page/agterm-hub.html`, `app/web/page/forges.js`, and their tests

**Design Contract:**

Type:
- `inbox.List` and `inbox.Item` get the fields under “What a list says of itself”; `List.Forge` becomes `List.ID`
- `store.Place`: `SortedLists Names`, a list of names in one column, in place of a field for each

Standalone helpers planned (justification why NOT a method):
- none

- [x] what a list says of itself, filled by `forge`
- [x] the record: one column for the sorted lists, filled from the two there are
- [x] the page makes its tabs, names, buttons and places from the lists it gets; no name of a forge is left in it but for links to them and the month
- [x] tests: an older record keeps how the lists were sorted; the page with a third list that is made up
- [x] `make test`, `make lint` and `make e2e` pass before task 4

### Task 4: app/inbox/messages

**Files:**
- Create: `app/inbox/messages/doc.go`, `messages.go` (the manager), `feed.go` (the adapter and its output), `requests.go` (the judge), `book.go` (the database), `schema.sql`, `types.go`, their tests, `mocks/`
- Create: `app/sqlite/sqlite.go` and its test: what `store`, `forge` and `messages` do alike to open a file. Modify: `app/store/store.go`, `app/inbox/forge/items.go`
- Create: `docs/messages.md`
- Modify: `app/inbox/inbox.go`, `.claude/rules/layout.md`, `.golangci.yml`

**Design Contract:**

Type:
- `Manager` (exported: made in `app/hub`, used by `app/board` through an interface there): the list of requests
- `Options` (exported: `app/hub`): what it needs. `Database string`, `Run Runner`, `Settings Settings`, `Places chan struct{}`, `Text func(name string) (string, error)`, `Drafted func() ([]int64, error)` (numbers of requests with a text in their box), `Now func() time.Time`
- `Settings` (exported: `app/hub`): `Command string`, `Minutes, Wait int`, `Judge Asker`, `JudgeName, Model string`
- The list and its rows are `inbox.List` and `inbox.Item`. `inbox.Details` gets `Talk *Talk` (exported: this package fills it, the page and `agterm-hub message` read it): `Chat, Kind string`, `Checked float64`, `Posts []Said`, `Truncated bool`. `Said`: `ID, Thread, Author, Text, URL string`, `Files []string`, `At float64`, `Mine, Own bool`. `Own` is one of the request. The details are there for a closed request and with no command set too, since a task can still be at work
- `Runner`, `Asker` (exported interfaces of this package for moq, as in `app/inbox/forge`; `proc.Exec` and the `Headless` of each agent fulfil them)
- `feed` (private): runs the adapter and reads its output; `batch` (private) is one output
- `sorter` (private): what is asked about a conversation and what its answer changes
- `book` (private): the database

Methods (full signatures), with who calls each from outside:
- `New(ctx context.Context, opts Options) (*Manager, error)`, `(m *Manager) Close() error`, `Set(set Settings)`, `Tick()`: `app/hub/hub.go`
- `(m *Manager) Leave(window string)`: forgets the projects of a window that ended; `app/hub/windows.go`
- `Name`, `State`, `Item`, `Details`, `Look`, `Hide`, `Check`: as `board.Lists` has them. `State` gives no list while no command is set. Hiding lasts in all windows until others write on it. `Check` is a check now, also for the chats given up on
- `(m *Manager) Settle(window string, folders []string)`: the projects of a window; the board, beside the call for the forges
- `(m *Manager) Version(number int64) string`: that of a request, open or closed, from memory, since the board asks each round, and read again at the start. News that settles a request raises it too; "" for one that is gone; the board
- `(m *Manager) Pick(ctx context.Context, number int64, folder string) error`: the project the user chose, which the caller has checked; the board
- `(f *feed) run(ctx context.Context, cursor string) (batch, error)`, `(f *feed) parse(data []byte) (batch, error)`
- `(s *sorter) question(c chat) (agents.Prompt, error)`, `(s *sorter) apply(c chat, answer json.RawMessage) ([]change, error)`, with `chat` and `change` (private) for a conversation with its posts and open requests and for what is written of one request

Standalone helpers planned (justification why NOT a method):
- `Try(ctx context.Context, run Runner, command string) (string, error)`: entry point of the check command, which has no `Manager` and no database

Exports (justification per item: who outside the package calls this?):
- `Try`: `app/hub`, for the command, as `hub.Judge`. The others: as said at each

- [x] the database with its versions, one writer, and posts and cursor in one transaction
- [x] a run of the adapter: cursor in, output checked, edits and deletions taken, the cursor emptied when the command changes
- [x] the judge: who is asked about and with what, and the rules under “The judge”, for four conversations at a time
- [x] a request that is not complete is held, and the next check comes at the end of its wait
- [x] the clock, `Check`, no second run beside one that runs, nothing read before the list was opened once, as with the forges, and the daily delete
- [x] the list for a window with new, hidden and drafted rows, as an unchanging copy; hide, look and pick
- [x] `Try` as under “A check for who writes an adapter”
- [x] `docs/messages.md`: what that part lists, and what is kept, for how long and where the words go; the package in `layout.md`, also under “Shared and local”, since it starts the adapter only through `Runner`
- [x] tests of `Try`: the example of the docs passes; a wrong post is named by its place with no word of it; an adapter with no cursor; no `mine` at all
- [x] tests of the feed: a post with the required fields alone, one with a file and no text, a deleted one with its id alone; a changed text; milliseconds; the same posts again with no cursor ask no judge; an edit, a deletion and a repeated post; a wrong id, kind and link; an error with its last line; a changed command; the cursor stays when saving fails
- [x] try `judge-messages.md` by hand with a real judge on made-up chats: a channel of three with no name in the text, a request to somebody else in it, two topics at once, a first line with nothing to act on yet
- [x] tests of the judge: two requests in one chat and in one message; a later message closes one and leaves the other; a follow-up to a closed one; an answer that leaves one or one of its posts out, or names an unknown post or number; hidden stays hidden after a new wording and after the user's own reply, and comes back after news; a picked project stays; news on one brings no other back; a judge that is down for more than three checks loses nothing; posts the judge was not given have it asked no second time; the user deletes an own post and nothing hidden comes back; three answers that are not usable, then news; two projects of the same folder name in two windows
- [x] a test of the wait, on a made-up clock: of two requests in one chat the complete one shows at once and the other is held; the rest of it comes and it shows whole; it shows after the wait with no more news and no second question, and when the adapter fails, which is then not started again before its usual time; it is settled before and never shows
- [x] a test of the delete: a closed request goes after 30 days with its posts, also when a task was started from its box; one with a text in its box and an open one stay
- [x] a test that a second check with nothing new starts the adapter once, asks no judge and leaves the rows alone
- [x] `make test` and `make lint` pass before task 5

### Task 5: Requests on the board, and a task from one

**Files:**
- Modify: `app/board/window.go`, `items.go`, `refresh.go`, `commands.go`, `app/board/mail/`, `app/board/rows/row.go` and their tests, `app/board/mocks/`
- Modify: `app/store/types.go`, `delivery.go`, `messages.go`, `tasks.go` and their tests
- Modify: `app/hub/hub.go`, `windows.go`, `local.go`, `app/ctl/` and their tests, `app/web/routes.go`, `app/web/server.go`, `app/web/mocks/`, `app/agterm-hub/main.go`

**Design Contract:**

Type:
- `Messages` (exported interface of `app/board`, what only requests have, as `Forges` beside it: `app/hub` fills it in `Params`): `Name`, `Settle`, `Version`, `Pick` of `messages.Manager`

Methods (full signatures):
- `(w *Window) PickProject(ctx context.Context, item inbox.ID, folder string) error`: the project of a request, one of this window's; `app/web`
- `(w *Window) message(ctx context.Context, c tasks.Call) (string, error)`: the command
- `(w *Window) tellNews(ctx context.Context, l *live.Look) error`: the round sends what is due to sessions at work
- `(s *Store) PostNews(ctx context.Context, m Message) error`: keeps the line with its version, unless one waits already; `app/board`
- `MailNews` (constant of `app/store`, beside `MailTell`) and `Message.Version string`: `app/board`

Standalone helpers planned (justification why NOT a method):
- none

- [x] the record: `version` in `messages`, the table of the mail
- [x] the start of a task as under “The task”, and At work, the time after a finished task and “A task works on it already” as for an item of a forge; a picture of a request is refused
- [x] the line to a session at work when others added to its request, as under “The task”
- [x] `agterm-hub message`, its help, and its name among those that are no report; `agterm-hub messages [PROGRAM]` beside `judge` in `main.go`
- [x] the server opens, ticks, sets and closes `messages.Manager` and tells it when a window ends
- [x] tests: a request becomes a task with the right folder, title and item, and no word of another person in title, text or brief; no project; a second start; At work and its end; `message` for the own task, for a task with no request and for the supervisor; a project only another window has; news on a request tells its session once, with no word of it, also after a restart and when the task was paused before it got the line, and wakes none that finished meanwhile; an older record is brought up to date
- [x] `make test` and `make lint` pass before task 6

### Task 6: The page

The look is that of the approved mockup:

- The tab “Messages” stands after GitHub and GitLab, with the count of Needs you.
- A row: title, the sender in the place of the number (“dave in #design” for a channel), what is needed, then project and time. With none it says “no project”, pale.
- The open request: the project as a button with a menu of the window's projects, then “direct message”, “group” or the channel, the sender, and when the first message of the request came. Buttons: “Start” with ⌃R, autopilot, “Hide until it changes”, “Open the message”.
- The conversation: messages in a row from one person within ten minutes in one box, the user's own in blue, messages of other requests or of none pale, names of files under the text. It opens at the newest message of the request.
- The box says “Say what to do with this message, or press Start”.
- “Start” on a request with no project opens the menu and starts after the choice. Several picked ones start together; those with no project stay with the reason.
- With nothing to do: “Nothing needs you” with how many chats were checked, and what waits longest for others. No month.

**Files:**
- Modify: `app/web/page/agterm-hub.html`
- Modify: `e2e/items_test.go` (helpers), `e2e/hub_test.go`, `e2e/shots_test.go`
- Create: `e2e/messages_test.go`
- Modify: `app/setup/files/SKILL.md`, `llms.txt`, `README.md`, `docs/settings.md`, `docs/texts.md`, `docs/forges.md`, `e2e/README.md`

- [x] the list, the open request and the menu as above, also on a phone, in the calm page of Tasks and in the search
- [x] a request with no link: `addressOf` makes a `URL` of it, which throws and stops the polling
- [x] e2e: no tab with no command; a row opens, a project is changed and “Start” makes a task in it; “Start” with no project; hide and its return after news; a typed text
- [x] look at the page in WebKit, wide, narrow and as a phone, light and dark, beside the mockup
- [x] `README.md` in two or three sentences with a link to `docs/messages.md`, the settings and the texts in their lists
- [x] the skill and `llms.txt` lead to `docs/messages.md` as said there; no code, setting or built-in text names a messaging app
- [x] an agent with only the skill and the docs writes an adapter for a made-up chat, and `agterm-hub messages` passes it; what it stumbles over is put right in the docs
- [x] every point of the Overview works with a made-up adapter that prints the example of the docs, and a second check is one start of it and no judge: report the time of both
- [x] `make test`, `make lint`, `make e2e` pass, each within the time `.claude/rules/go.md` gives
- [x] move this plan to `docs/plans/completed/`

## Changed by the reviews

What is built differs from the text above in these points:

- All news of a conversation is read in one check, the oldest first, 100 posts at a time. Above, the 100 newest were read and the rest counted as read, which lost requests.
- A judge that fails at one conversation ends no question about another. After three failures in a row the rest of the check asks nobody.
- Of a text over 4000 characters the judge gets the start and the end.
- A changed setting ends a check that runs, and the next one starts at once.
- Only a press on “Checked” shows what is held. Opening the list does not.
- An edit can add a request to a post of an open one.
- No conversation is read while no window has told its projects.
- `agterm-hub message` also prints the title and the summary of the request, since one post can hold two.

## Post-Completion

*No checkboxes: outside of this repo or the user's to do*

- The adapter for the user's own chat, made as a task of its own from `docs/messages.md`. It is where login, which chats are read and the sending of a reply belong.
- The user's own `parts/message.md` that names a chat skill.
- A few days with a real chat show how well the judge groups messages. `judge-messages.md` is the text to change.

Smells pre-check: 1 helper made a method (`parse`), 2 types dropped (`Project`, a list and rows of their own), 1 named for the judge (`sorter`), fields and callers of all exports listed, drafts of items and requests carried in one struct; no signature with more than 3 parameters beside ctx. Reviewed by the plan reviewer and a second agent, all findings worked in.
