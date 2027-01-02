# Packages

One program. It is the server, and with other arguments the command that sessions and hooks run.

| Package | What it does |
|---|---|
| `app/agterm-hub` | flags, commands, wiring. No logic |
| `app/config` | settings, and the built-in texts the user can replace |
| `app/words` | fills the texts for the supervisor and the sessions, and says how a text is shown to one |
| `app/store` | the record in SQLite. The server is its only writer |
| `app/board` | the tasks of each window: the round, the rows, what the user, the sessions and programs do to a task |
| `app/autopilot` | the clock that gives the recommended answer |
| `app/review` | what an agterm review says, and which of its questions a card can take |
| `app/forge` | GitHub, GitLab and Gitea: what needs the user there |
| `app/summary` | short texts a headless Claude writes for a card |
| `app/web` | the HTTP server, the page |
| `app/agterm` | the client of agterm's control socket; `agtermtest` is the stand-in for tests |
| `app/transcript` | reads the logs Claude Code writes |
| `app/screen` | dialogs no hook tells of, read from a terminal's screen and answered with keys |
| `app/hooks` | what the hooks of the sessions report, mail to a session, questions held for the page, reviews stopped beside a question |
| `app/sessions` | opens, pauses and closes sessions, the supervisor, the page in agterm |
| `app/images` | pasted and copied pictures |
| `app/ctl` | the Unix socket the commands and the hooks use |
| `app/updates` | looks for a newer release and installs it with Homebrew |
| `app/hub` | the running server that holds all windows and puts the other packages together, and the command line of `ctl` |
| `app/setup` | installs the plugin, the skills and the key, and checks them |

## Rules

- **Shared and local.** `store`, `board`, `autopilot`, `review`, `forge`, `summary` and `web` know nothing of this Mac:
  they start no program, read no transcript and do not talk to agterm by themselves. They get that through interfaces
  that they define and the local packages fulfil. `forge` is the exception for `gh`, `glab` and `git`.
- **Interfaces stand where they are used**, never beside the type that fulfils them.
- **The types of the record** (`store.Task`, `store.Entry` and so on) are used everywhere. No package has a copy of them.
- **No call to agterm, a program or the network inside a write transaction.**
- **agterm's tree is read once a round.** One read holds the thread that draws its windows for about 50 ms.
- **Locks, from outside in**: a request, the placing of the page, the round of a window, the small locks in memory, the
  record. Never the other way.
- **The state the page polls is a snapshot that is never changed after it was published.**
- **Nothing is taken from the environment but at the start** of the program. Window, session and pane are arguments.
- Times in the record and in JSON are seconds since 1970 as `float64`, unrounded.
