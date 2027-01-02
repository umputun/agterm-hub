# Packages

One program. It is the server, and with other arguments the command that sessions and hooks run.

| Package | What it does |
|---|---|
| `app/agterm-hub` | flags, commands, wiring. No logic |
| `app/config` | settings, and the built-in texts the user can replace |
| `app/words` | fills the texts for the supervisor and the sessions, and says how a text is shown to one |
| `app/store` | the record in SQLite. The server is its only writer |
| `app/sqlite` | opens a database with one writer and brings its tables up to date |
| `app/board` | the tasks of each window: the round, and what the user, the sessions and programs do to a task |
| `app/board/live` | what the sessions of a window do right now, by agterm's tree, their logs and their screens |
| `app/board/rows` | where each task stands, as the page shows it: its state, its names and links, the review that is open there |
| `app/board/history` | what was done, told from the record: the lookup of tasks, how the work on each went, the events and the page about the day |
| `app/board/mail` | texts to a session: lets them out, holds them back, gives them up; what the user typed, what is unsent, and the talk with the supervisor |
| `app/board/tasks` | a task from its start to its end: opens its session or adds one, takes what that reports, does what the user picked, closes the session and files the task |
| `app/board/questions` | what waits for an answer: the prompts and reviews of the tasks, which the user answers on their cards, or autopilot once the clock of a question is over |
| `app/board/supervisor` | what the supervisor is told, what it may do, and what goes back to the user when it did nothing |
| `app/review` | what an agterm review says, and which of its questions a card can take |
| `app/inbox` | the types of a list of what needs the user elsewhere. Each place with such a list has a package under it |
| `app/inbox/forge` | what needs the user at GitHub and GitLab, and the names of the items a task is about, at Gitea too |
| `app/inbox/forge/activity` | counts what was done: the month and the year of a forge, and the code of a day |
| `app/inbox/messages` | what people want from the user in their chats: what the user’s own program brings, and the requests a judge finds in it |
| `app/summary` | short texts an agent writes for a card |
| `app/web` | the HTTP server, the page |
| `app/agterm` | the client of agterm's control socket; `agtermtest` is the stand-in for tests |
| `app/agents` | what the hub wants of a coding agent, whichever it is: the `Agent` interface, its types, and the `Registry` that looks up the agents. No logic of a particular agent. Each agent has a package under it |
| `app/agents/claude` | Claude Code as an `agents.Agent`: its commands and logins, its first screens, what is added to its prompts |
| `app/agents/claude/internal/transcript` | reads the logs Claude Code writes |
| `app/agents/claude/internal/hooks` | what the hooks of its sessions report, mail to a session, questions held for the page, reviews stopped beside a question |
| `app/agents/claude/plugin` | the setup of Claude Code: its plugin with the hooks, its accounts, and what is wrong with them |
| `app/agents/codex` | Codex: answers one question without tools |
| `app/agents/agy` | Antigravity: answers one question, with no tool but its web search, which it has no rule against |
| `app/agents/local` | a model on a server of the user: answers one question over HTTP, without tools |
| `app/agents/screen` | dialogs no hook tells of, read from a terminal's screen and answered with keys. The question dialog and the Bash permission of Claude Code are in `dialog.go` and `answer.go`, most else that is about one agent alone is in the file named after it |
| `app/sessions` | opens, pauses and closes sessions, the supervisor, the page in agterm |
| `app/images` | pasted and copied pictures |
| `app/proc` | runs a program to its end with a time limit. Knows no program by name |
| `app/ctl` | the Unix socket the commands and the hooks use, and the command lines of `add` and `ctl` |
| `app/updates` | looks for a newer release and installs it with Homebrew |
| `app/hub` | the running server that holds all windows and puts the other packages together |
| `app/setup` | plans, writes, checks and removes what the hub needs in agterm, the skills, and what each `setup.Agent` asks for. The only agents it names are Codex and Antigravity, for the folders of their skills |

## Rules

- **Each package is documented**: what it does, why it exists, how it is used, and what it leaves to others. Where that
  stands is in `go.md`. A change of what a package does changes this text too.
- **Shared and local.** `store`, `board`, `review`, `forge`, `messages`, `summary` and `web` know nothing of this Mac:
  they start no program, read no transcript and do not talk to agterm by themselves. They get that through interfaces
  that they define and the local packages fulfil. `forge` is the exception for `gh`, `glab` and `git`.
- **The linters hold part of this**: `depguard` in `.golangci.yml` has who may import whom, so a new package that must
  not know another gets its line there. `iface` reports an interface method its package never calls.
- **Interfaces stand where they are used**, never beside the type that fulfils them. `agents.Agent` is the
  exception: several packages use it whole, so it has a package of its own. It says what the hub wants and never how an
  agent does it: no config folder, no key of a hook. `Record` gives the path of the log of a conversation, or "" for
  none, and how that is found is known to the agent alone. `app/hub` puts the agents together. Beside it only
  `app/agents/claude/plugin` imports `app/agents/claude`, for its name. What is under `app/agents/claude/internal` stays
  inside `app/agents/claude`.
- **A question an agent answers once** is its `Headless`, with its tools off as far as it lets them be. Only its package
  knows how it is asked. `forge`, `messages` and `summary` ask through an interface of their own, and `app/hub` decides which agent is
  behind it.
- **The parts of the board** know the parts before them and never the board: `live`, `rows`, `history`, `mail`, `tasks`,
  `questions`, `supervisor`. A part says with interfaces of its own what it needs of the record, of agterm and of the forges, and takes an earlier part as it is.
  `board` alone has the lock of a window and the round. What a part needs of these it names in its interface `Board`, which
  `shared` in `board` fulfils for all of them.
- **The types of the record** (`store.Task`, `store.Entry` and so on) are used everywhere. No package has a copy of them.
- **No call to agterm, a program or the network inside a write transaction.**
- **agterm's tree is read once a round** for its rows, and more often only for a reason: before it sends, for a session that is missing then, and after it filed a task. One read holds the thread that draws its windows for about 50 ms.
- **Locks, from outside in**: a request, the placing of the page, the round of a window, the small locks in memory, the
  record. Never the other way.
- **The state the page polls is a snapshot that is never changed after it was published.**
- **Nothing is taken from the environment but at the start** of the program. Window, session and pane are arguments.
- Times in the record and in JSON are seconds since 1970 as `float64`, unrounded.
