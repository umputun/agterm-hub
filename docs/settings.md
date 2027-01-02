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
| `worker-agent` | `claude` | `claude` | The agent that works on a new task. A task that is there keeps the one it began with, also after a pause. |
| `claude` | list | `claude` | What you type in a terminal to start Claude Code. List every command you use: the hub recognizes your Claude sessions by them. A new task takes the command its project’s session was started with, or the first one here. When a command of yours starts a second account, add the config folder of that account, as in claude2=~/.claude2, with quotes around a folder that has a space. |
| `codex` | text | `codex` | What you type in a terminal to start Codex. The hub starts it beside the agent of a task, see “Start the second agent too”, and as a judge for the lists of GitHub and GitLab when you pick it there. |
| `agy` | text | `agy` | What you type in a terminal to start the Antigravity CLI. The hub uses it for the same two things as Codex. |
| `peer-agent` | `true`, `false` | `false` | When your session of a project has a second agent in its right pane, such as Codex, a new task there gets one as well. Off: a new task has one agent alone. |
| `permission-mode` | `own`, `default`, `acceptEdits`, `plan`, `auto` | `own` | What Claude may do in a new task without asking you. “own” keeps the mode of your Claude Code settings. The others are the modes of Claude Code: “default” asks, “acceptEdits” edits files without asking, “plan” only makes a plan, “auto” lets Claude Code decide what is safe. |

### Supervisor

The supervisor is an agent that runs behind this page. It reads what you type, starts a task for it or passes it to the task it belongs to, and answers your questions. It does none of the work itself.

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `supervisor-agent` | `claude` | `claude` | The agent that supervises a window whose hub you open for the first time. A hub that is there keeps the one it has. |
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
| `open-new-task` | `true`, `false` | `true` | Once a text you typed in Tasks has become a task with a session, the hub opens that task. It stays where it is when you went to something else or began another text meanwhile. What you start from the lists of GitHub and GitLab does not open by itself. Off: no new task does. |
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
| `forge-minutes` | 2 to 1440 m | `10` | How often GitHub and GitLab are asked for news, and the program of “Messages” with them. A press on “Checked” at the list does it at once. |
| `judge` | `claude`, `codex`, `agy`, `local`, `jev`, `rules` | `claude` | Each time a PR, issue or discussion changes, the judge decides whether it needs you or waits for others. “claude”, “codex” and “agy” read it on your own subscription, “local” is a model on a server of yours. “rules” only looks at who wrote last and sends nothing anywhere. “jev” sends the text to typesafe.ai, an outside service that needs a key. |
| `judge-private` | `same`, `claude`, `codex`, `agy`, `local`, `jev`, `rules` | `same` | The same for your private repos at GitHub. “same” takes the judge for public repos, but “claude” when that is “jev”: private text goes to typesafe.ai only if you pick “jev” here. |
| `judge-gitlab` | `same`, `claude`, `codex`, `agy`, `local`, `jev`, `rules` | `same` | The same for issues at GitLab. “same” takes the judge for public repos, but “claude” when that is “jev”. |
| `judge-models` | list | `claude=haiku` | Which model a judge uses, as in claude=haiku. A judge that is not listed uses the model its own program is set to. “local” has to be listed. |
| `local-url` | text |  | Only for the judge “local”: a server with the API of OpenAI, such as oMLX, LM Studio or llama.cpp, on this Mac or in your network. “local” can be picked once this is set and “Models of the judges” has its model, as in local=qwen. An address with http has to be a number of your own network, such as 10.0.0.5, others need https. “same” at the other judges keeps private text with it. |
| `local-key-file` | text |  | The path of a file that has the key of that server and nothing else. Empty: it wants none. |
| `local-fallback` | `none`, `claude`, `codex`, `agy` | `none` | Who judges, chats too, while that server cannot be reached, fails or takes too long. The text then goes to the company of that agent. “none”: what is new stays without a judgment until the server is back. |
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

### Messages

A list of what people ask you for in chat, beside GitHub and GitLab. A program of yours brings the messages, and a judge finds the requests in them.

| Setting | Takes | Built in | What it is for |
|---|---|---|---|
| `messages-command` | text |  | The command of a program that reads your chats and prints what is new. An agent can write it for the messaging app you use. What it has to print: docs/messages.md. “agterm-hub messages” tries it. Empty: no such list. |
| `messages-wait-minutes` | 0 to 60 m | `5` | The judge tells when more of a request is likely to follow, such as after “I have a question”. Such a one waits this long at most before the list shows it, and a press on “Checked” shows it at once. 0: everything shows as it is found. |
| `judge-messages` | `same`, `claude`, `codex`, `agy`, `local` | `same` | Who reads the chats and finds what people want from you: an agent on your own subscription, or your local model. “same” takes the judge for private repos, but “claude” when that is “jev” or “rules”. Which model it uses is set under “Models of the judges”. |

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
