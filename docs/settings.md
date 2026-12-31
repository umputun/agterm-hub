# Settings

The settings screen has all of them: the button at the right end of the bar, or ⌃, on the page. Each change is saved as
you make it and counts at once. A new supervisor or a new session takes what is about it at its start.

They are kept in `~/.config/agterm-hub/config`, one `name = value` on a line, and only those that differ from what is
built in. You can change that file in an editor as well. The hub reads it again within seconds, and one with an error
leaves the settings as they were: the log says what is wrong with it.

```ini
user-name = Ann
claude = claude, claude-work=~/.claude-work
file-minutes = 15
```

- A list has commas between its values. The … in its field on the screen opens it with one value on each line.
- A value stands as it is, with no quotes around it. Quotes in a command are for the shell that runs it.
- A line that starts with `#` is a comment. The settings screen leaves your comments and the order of your lines alone.
- `agterm-hub export FOLDER` writes a settings file with every setting and its built-in value commented out, and all
  texts, for you to read or to copy from.
- `AGTERM_HUB_CONFIG` names another folder than `~/.config/agterm-hub`.
- A project has no settings of its own: a repo you cloned could then change how the hub judges and acts.

What the hub tells the agents can be changed too, see [texts](texts.md).

## All settings

### You

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `user-name` | text |  | What agents call you, for example in a question or a report. Empty: “the user”. |

### Agents

How the hub starts the agents that do your tasks.

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `claude` | list | `claude` | What you type in a terminal to start Claude Code. List every command you use: the hub recognizes your Claude sessions by them. A new task takes the command its project’s session was started with, or the first one here. When a command of yours starts a second account, add the config folder of that account, as in claude2=~/.claude2, with quotes around a folder that has a space. |
| `codex` | text | `codex` | What you type in a terminal to start Codex. It can run a task on its own or beside Claude, see “Start the second agent too”, and as a judge for the lists of GitHub and GitLab when you pick it there. |
| `agy` | text | `agy` | What you type in a terminal to start the Antigravity CLI. It can run beside Claude or judge the lists of GitHub and GitLab. |
| `task-executor` | `claude`, `codex` | `claude` | Start new tasks with Claude Code or with Codex alone. The supervisor stays on Claude Code. A paused task keeps its agent. |
| `peer-agent` | `true`, `false` | `false` | For Claude tasks, when your session of a project has a second agent in its right pane, such as Codex, a new task there gets one as well. Off: a new task has Claude alone. |
| `permission-mode` | `own`, `default`, `acceptEdits`, `plan`, `auto` | `own` | What Claude may do in a new task without asking you. “own” keeps the mode of your Claude Code settings. The others are the modes of Claude Code: “default” asks, “acceptEdits” edits files without asking, “plan” only makes a plan, “auto” lets Claude Code decide what is safe. |

For `task-executor = codex` use a local Codex CLI with `--no-daemon`, `queue --thread` and
`UserPromptSubmit` hooks (tested with 0.180.0). The task opens a single pane. On the first start,
review the hook that calls `agterm-hub hook codex` in that pane. If you skipped it, trust that
hook in `/hooks` and start the task again. The hub never bypasses hook trust or changes your
global hooks. Codex uses its own approval and sandbox settings. It must be able to call the hub
command and reach its local socket for reports. If a macOS Codex permission profile blocks
`stage`, `need` or `finish` with “operation not permitted”, review its Unix socket policy.
The agterm socket and the hub socket are different. For an existing profile named `work`,
the entry under `[permissions.work.network.unix_sockets]` for the default state folder is

```toml
"/Users/USER/Library/Application Support/agterm-hub/hub.sock" = "allow"
```

Use the absolute path for your user. Any command under this profile can act as another session or as
the supervisor, send messages to other tasks and stop the hub. While a user request is open,
it can even start a task outside the sandbox. Only grant this access to a profile you trust.
The hub does not change your permission profile.
Use `codex`, its absolute path or `node /path/to/codex.js` with flags. Package launchers such as
`npx` are not supported for tasks. Executable and script paths must be absolute or start with `~/`.
For another home, set it in the command, for example `codex = CODEX_HOME=/home/user/work codex`.
Use an absolute path or `~/` for that folder. The hub does not expand `$HOME` when finding logs.
For an unusual launcher, set a single absolute wrapper path without arguments. It must accept
`queue` and pass those arguments unchanged to the same Codex CLI. Avoid interactive flags for `queue`.
After the hub restarts, it leaves a Codex session open until a prompt or a report from the same
thread confirms it. Check the pane before pausing or stopping a task if the hub warns that the
conversation may have changed. A prompt that restores a skipped hook does not answer a pending question.
Only tasks the hub starts get this hook. A separate Codex session cannot be added as a running task.
The supervisor can ask other Claude sessions for help. It cannot ask a Codex session that way.

The launch command and later queue calls carry a fixed prompt. The hook gets the waiting text
for its session, pane and thread from the hub. New messages can wait for the current turn to end.
A queue receipt alone does not mark a message delivered. Keep the same Codex account and home
when resuming. The supervisor, summaries and tasks already running keep their agents.

### Supervisor

The supervisor is a Claude that runs behind this page. It reads what you type, starts a task for it or passes it to the task it belongs to, and answers your questions. It does none of the work itself.

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `supervisor-command` | text |  | The command that starts the supervisor, for example one of another account. Empty: the one of the session you opened the page from, or the first of your Claude Code commands. |
| `supervisor-model` | text | `opus` | The model the supervisor uses: opus, sonnet, haiku or the full name of a model. While your account cannot use it, sonnet takes over. Empty: the model Claude Code itself is set to. |
| `supervisor-effort` | `low`, `medium`, `high` | `low` | How long the supervisor thinks before it acts. It only sorts your texts and looks things up, so low is enough, and it answers sooner. |

### Projects

A project is a git checkout. Those with a session open in agterm can get tasks, and so can the checkouts next to them.

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `new-projects` | text | `hub` | A task can be for a project that has no session open. The hub then opens one for it in this workspace of agterm. |
| `skip-workspaces` | list |  | Workspaces of agterm whose sessions the hub leaves alone: no task starts under them, and they bring up no list of GitHub or GitLab. For example one where a script opens sessions of its own. |
| `project-folders` | list |  | Folders whose projects can get tasks with no session open. The hub takes the folder itself when it is a git checkout, and each checkout directly in it, as in ~/code. |

### Tasks

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `autopilot-seconds` | 3 to 600 s | `10` | When a task on autopilot asks you something, you have this long to step in. Then it gets the answer its agent recommends. |
| `file-minutes` | 1 to 1440 m | `5` | A completed task you have not opened moves from Tasks to Done after this time. One you have read moves as you leave it. |
| `completed-hours` | 1 to 720 h | `24` | How old the tasks in Done can be. The clock in the bar shows all older ones too. |
| `chat-agents` | 1 to 30 | `8` | Each chat has an agent of its own that remembers it. The chats you wrote in last keep theirs, this many of them. In an older one you can go on as well: a new agent reads the chat first. |
| `panel-size` | 20 to 100 % | `95` | How much of the hub a panel over it takes when you open a session, files or a web page from here. At 100 it covers all of the hub. |
| `terminal-button` | `true`, `false` | `true` | The button at the right end of a task in the list that opens its session. Off: “Open session” in the open task, the menu of a task and ⌃↵ still open it. |
| `files-button` | `true`, `false` | `false` | A button on each task in the list and in the open task that opens the files it works on. It needs agterm 0.51.0. Off: the menu of a task and ⌃⇧↵ still open them. |
| `switch-tasks` | `true`, `false` | `false` | Hold ⌃ and press ⇥ in the hub to step through up to ten of your open tasks, the ones you looked at last first. ⇧ goes back, letting go of ⌃ opens the task, Esc leaves you where you are. agterm has these keys for its sessions: with this on they no longer lead from the hub to another session. ⌘[ takes you back to the last session you went to yourself, and in every terminal the keys stay as they are. It needs an agterm newer than 0.51.0. Off: agterm keeps the keys. |

### GitHub and GitLab

The lists of what needs you there. The hub reads them with gh and glab, so log in with these programs first.

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `github-repos` | list |  | The repos whose PRs, issues and discussions the list looks at, as owner/name. Empty: the repos of your open sessions. |
| `gitlab-hosts` | list | `gitlab.com` | The GitLab servers you use, such as gitlab.example.com. The list has the open issues assigned to you there. It needs a session open in a checkout from that server. |
| `gitea-hosts` | list |  | The Gitea or Forgejo servers you use. There is no list for them, but a task about a PR or issue there shows its title. |
| `checkout-folders` | list |  | To work on an item of the lists, the hub needs its repo on this Mac. It looks in your open sessions and in these folders, up to 5 levels down, as in ~/code. Tasks you type yourself do not use them, see “More project folders”. |
| `forge-minutes` | 2 to 1440 m | `10` | How often GitHub and GitLab are asked for news. A press on “Checked” at the list does it at once. |
| `judge` | `claude`, `codex`, `agy`, `jev`, `rules` | `claude` | Each time a PR, issue or discussion changes, the judge decides whether it needs you or waits for others. “claude”, “codex” and “agy” read it on your own subscription. “rules” only looks at who wrote last and sends nothing anywhere. “jev” sends the text to typesafe.ai, an outside service that needs a key. |
| `judge-private` | `same`, `claude`, `codex`, `agy`, `jev`, `rules` | `same` | The same for your private repos at GitHub. “same” takes the judge for public repos, but “claude” when that is “jev”: private text goes to typesafe.ai only if you pick “jev” here. |
| `judge-gitlab` | `same`, `claude`, `codex`, `agy`, `jev`, `rules` | `same` | The same for issues at GitLab. “same” takes the judge for public repos, but “claude” when that is “jev”. |
| `judge-models` | list | `claude=haiku` | Which model a judge uses, as in claude=haiku. A judge that is not listed uses the model its own program is set to. |
| `jev-key-file` | text |  | Only for the judge “jev”: the path of a file that has your key from typesafe.ai and nothing else. Without it “jev” cannot be picked. |
| `hidden-folder` | text |  | Only for sharing with another tool: the path of a folder where the hub keeps what you hide in the GitHub list. How the files look: docs/settings.md. Empty: the hub keeps it to itself. |

With `hidden-folder` the file of a repo is `github.com/OWNER/REPO.json` in that folder. Its object `hidden` has what is
hidden there, and the hub leaves everything else in the file as it is:

```json
{
  "hidden": {
    "issue:12": {
      "hiddenAt": "2026-01-02T15:04:05Z"
    }
  }
}
```

The kinds are `pr`, `issue` and `discussion`, and the time is that of the last change of the item as you saw it. An item
that changed later shows again. The files alone count then: what you hid at GitHub before you named the folder shows
again. What you hide at GitLab always stays in the hub.

### Updates

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `look-for-updates` | `true`, `false` | `true` | Once a day the hub asks GitHub for its latest version. The request says nothing about you or this Mac. |

### Reviews

When an agent opens a review in agterm, such as a draft or a diff, the page shows a card for it.

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `summaries` | `true`, `false` | `true` | Claude reads each review and each long command, and its card on the page starts with one or two sentences about it. Off: a text an agent wants to post can be approved only in the review itself, not on its card. |
| `summary-model` | text | `sonnet` | The model that writes them: sonnet, haiku, opus or the full name of a model. Empty: the model Claude Code itself is set to. |

### Your scripts

For scripts you write yourself. Most people have none and leave all of this as it is: the hub works the same without it.

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `limits-command` | text |  | A script of yours that prints how much of its week each account has used. With it the bar of the page gets a gauge that shows them. What it has to print: docs/limits.md. Empty: no gauge. |
| `account-full` | 0 to 100 % | `0` | Once the account of a project has used this much of its week, a new task starts on another one of your Claude Code commands. It needs the weekly limits script and two commands or more. 0: never switch. |
| `delivered-command` | text |  | Runs a script of yours when you typed a text to a session on the page and the session has read it. For example to make a sound, or to end a mode of your own in that session. What the script gets: docs/programs.md. Empty: nothing runs. |
| `shown-sources` | list |  | A script can put a session on the page with “agterm-hub add --from NAME”. Such a task stays hidden until it needs you. For the names listed here it shows from the start. |
