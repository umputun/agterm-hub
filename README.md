# agterm-hub

agterm-hub is a session in the terminal [agterm](https://github.com/umputun/agterm) where you work with tasks, and it
takes care of the agents. You write what you want done, answer the questions that come up and read the result. The hub
finds the project, starts Claude Code there in a session of its own, and shows how far each task is.

The agent that leads a task is Claude Code today. Codex, Antigravity or a second Claude can work beside it, for example
to argue about the plan and to check the result. The idea is not tied to Claude Code, and later other agents will be able
to lead a task too.

The hub works only with agterm, which does much of its work behind the scenes: [what it uses](#what-it-uses-of-agterm).

![The hub in agterm: the sessions in the sidebar, the open tasks by project, and the journal of the day](docs/images/window.png)

[Why](#why) · [Install](#install) · [The way of a task](#the-way-of-a-task) · [Autopilot](#autopilot) ·
[Done, GitHub and Chat](#done-github-and-chat) · [How it works](#how-it-works) · [Make it yours](#make-it-yours) ·
[Good to know](#good-to-know)

## Why

You think in tasks: fix the search, speed up the build, look at a PR. A terminal with agents shows sessions, panes and
conversations. With one task there is no difference. With ten of them you have to remember what runs where and walk
from session to session: one asked something and waits, one was done an hour ago, one is only running its tests.

In the hub the unit of work is the task. It has a number, a title, a stage, steps, a conversation and a result. Which
agent does it, and in which session, is a detail you can look up when you want to watch it at work.

A task also outlives its session. You can come back to a finished one days later and write to it: it goes on in a new
session, which reads what was said and decided before.

## Install

You need:

- a Mac with Apple Silicon and macOS 14 or later, as [agterm](https://github.com/umputun/agterm) does, and agterm 0.50.0
  or later
- [Claude Code](https://claude.com/claude-code), up to date and logged in. Codex and the Antigravity CLI are optional
- Live sessions in agterm: in Settings ▸ General set “Restore sessions” to “Live sessions”, then restart agterm. The hub
  starts no Claude without them
- the status hooks of agterm, in its menu Help ▸ Install Agent Status Hooks…: from them the hub knows whether a session
  is at work or waits
- `gh` or `glab`, logged in, only for the lists of GitHub and GitLab

```sh
brew install umputun/apps/agterm-hub
agterm-hub open
```

Run `open` in a terminal of agterm. The hub says what is missing and what setup adds, and changes nothing before you
press the button. `agterm-hub setup` does the same in the terminal. Setup is a plugin for Claude Code, a skill for
Codex and Antigravity where these are installed, and in agterm a key and a hook that brings the hub back after a
restart. Sessions of Claude that are open have to be started again, or they do not get the plugin.

After that ⌘⇧H in agterm opens the hub. Another key is `agterm-hub setup --key ctrl+a>h`. When something does not
work, `agterm-hub doctor` checks all that the hub needs and says what to do.

Without Homebrew, take the binary from the [releases](https://github.com/umputun/agterm-hub/releases) or build it with
`make build`, and put it into a folder of your `PATH` before you run `open`. The binary has no Apple signature, so macOS
stops one that a browser downloaded. `xattr -d com.apple.quarantine agterm-hub` lets it run, and the cask of Homebrew
does the same.

## The way of a task

**1. You write what you want.** Open a session in agterm in a git checkout of yours, or add its folder in the hub.
Press ⌘⇧H and type, for example, “the search in app is slow, find out why”. There is no project to pick: name it in
your words. You can paste a picture and call a skill with `/`. Enter sends it.

**2. The supervisor passes it on.** The supervisor is a router, a Claude in the session of the hub. It reads your text
and decides where it belongs: a new task in one of your projects, a remark to a task that is there already, or a question
it can answer. It does none of the work itself. A text you type in a task whose session is open skips it and goes
straight to the agent there.

**3. The task gets a session.** It is a companion, which agterm lists under the session of the project. Claude Code
starts there with your words. When the session of the project has a second agent beside it, such as Codex, the task can
get one too. The hub then opens the task you typed, unless you are at something else by now or have that turned off in
the settings.

**4. The hub shows how it goes.** Tool calls, diffs and logs stay in the terminal. What reaches the hub is the stage,
the steps, what the agent says and how much is left. Finished steps stay in the conversation. To watch the agent itself,
press the terminal button of the task or ⌃↵: its session opens in a panel over the hub, both panes of a split included,
and ⌘W closes it. When agterm cannot show it there, as with a panel open in that session, it goes to the session
instead, or says why when you have the hub on another Mac. “Open files” in the menu of a task, or ⌃⇧↵, opens the files
it works on, with what it changed marked. That needs agterm 0.51.0. The settings can put a button for it on each task
too, and take the terminal button off the list.

**5. When it needs you, its row turns orange.** A question comes with likely answers, one of them recommended, and with
pictures when there is something to see. Pick one or write your own. Permissions, question dialogs and plans of Claude
Code show in the same way, and your answer goes into the real dialog of the session. A panel open over a session at work,
such as a script that asks for a password, turns the row orange too once it is out of your sight for 5 seconds, also when
you opened it yourself. A web page does so at once, when the script that opened it marked the pane under it as blocked.
“Answer in its session” takes you there. “2 need you” in the bar leads from one to the next.

![An open task that asks how the sign-in error should look, with a picture of before and after and three answers](docs/images/question.png)

**6. Larger decisions are made in the document.** An agent can open a plan, a diff or a draft in the review of agterm
and pin its questions to the lines they are about. The hub shows that review over itself, where you answer the
questions and add notes of your own. For a simple one the card in the hub is enough: it has the same questions, each
with the text it belongs to. The page of agterm's older recipe
[annotate-document](https://github.com/umputun/agterm/tree/master/cookbook/annotate-document#moving-to-the-built-in-reviews)
is no such review. You answer it in its session, and the recipe says how to move to the reviews.

![A review over the hub: the agent looked at a PR and asks two questions, each under the paragraph it is about](docs/images/review.png)

**7. The result stays, the session closes.** You read what came out, with its links, and the task moves to Done. One you
do not open moves there after five minutes, but the answer to a question of yours waits until you have read it. The hub
closes the session it opened, but not while it is on your screen, still at work or has a text of yours in its input.

## Autopilot

Much of the time you would take the answer the agent recommends. Autopilot does that for one task or for all of them.
The agent asks as usual, and the card gets a clock of ten seconds. When it runs out, the recommended answer is sent. As
soon as you touch the card, the task is yours again: its autopilot is off until you switch it back on. The conversation
marks each answer autopilot gave.

![A question on autopilot, which takes the recommended answer in eight seconds](docs/images/autopilot.png)

**It takes whatever the agent recommends, also a merge, a push or a delete.** A review with no question in it, such as
the draft of a comment, is submitted as it is. When the agent recommended nothing, it is told to decide by itself, which
approves none of these. Permission prompts and plans of Claude Code always wait for you. Autopilot is off until you
switch it on, so what protects you is where you do that.

**It can tell the agent too.** Write a prompt of your own for autopilot going on and one for it going off, such as
`/my-skill`, in the settings under “Autopilot answers after”. The session gets it with its next step. Both are empty at
first.

## Done, GitHub and Chat

**Done** has the tasks of the last day and what came out of them, by project. All older ones are one press away and can
be searched, by you and by your agents.

**GitHub** lists the PRs, issues and discussions that need you, with the reason, and **GitLab** the issues assigned to
you. One press on Review starts a task about an item. Pick several, and each gets a task of its own. The hub itself
writes nothing there. [GitHub and GitLab](docs/forges.md) says how to set up the lists.

**Messages** does the same for your chats: it lists what people want from you there, and one press on Start makes a task
of it. The hub knows no messaging app. A small program brings your messages, and your agent can write it from
[Messages](docs/messages.md) for the app you use.

![The GitHub tab: two of four items are picked, and an open PR shows its thread](docs/images/github.png)

**Chat** is for questions: “what did we change in app today?”, “why does this take so long?”. The answer comes from your
tasks, the code and the history of git, and nothing is changed for it. Ask for work there, and it becomes a task.

![A chat with a question about the changes of the day and its answer](docs/images/chat.png)

## How it works

What you see in the hub is a web page that agterm shows over the session. The hub is one Go program: the server of that
page, and with other arguments the command that sessions and hooks run. The work is split in three:

| Part | What it does |
|---|---|
| The supervisor, a Claude | what needs a model: where a text belongs, what an unclear ending of an agent means |
| The sessions, a Claude each | the work, and the reports about it |
| The server | everything else: it keeps the record, delivers texts, opens and closes sessions, runs the clock of autopilot |

**Agents report by themselves.** With its first text a session gets a short instruction with a few commands, and runs
them as it goes:

```sh
agterm-hub stage implementing 'An index takes the place of reading every note' --left 25
agterm-hub plan 2 'find what is slow' 'search in an index' 'keep it up to date' 'pull request'
agterm-hub need 'Is this how it should look?' 'Yes, open the pull request (Recommended)' 'Keep the longer text'
agterm-hub finish 'A search takes 20 ms in place of 3 s: https://github.com/owner/app/pull/45' --good
```

None of these names the task: the hub knows it by the session the command runs in. An agent that ends its turn without a
report is not taken for done. The supervisor reads its last words and says whether they are a question, a result or a
stop on the way.

**Texts are handed over, never typed.** The input of a session can hold a half-written text or an open dialog. So the
plugin gives Claude Code hooks that ask the hub for mail: one wakes an idle session, another one adds the text to a
running turn. A text that could not be delivered stays in the hub as not sent, with the reason. Only permissions and
plans are answered with keys in the session, as you would press them.

**The server compares.** Every 1.5 seconds it puts together what the agents reported, what is open in agterm and what
Claude Code wrote to its log. That is how it sees an open dialog, a closed session or a turn that ended. No model takes
part in it. The record is in SQLite, so the hub and agterm can be restarted in the middle of the work.

### What it uses of agterm

The hub has no terminal, no windows and no review screen of its own. It takes all of that from agterm, over the same
control socket that `agtermctl` uses. Nothing in agterm is made for the hub alone, so a script of yours can do the same.

| In agterm | What the hub does with it |
|---|---|
| Companions, sessions listed under another one | each task gets one under the session of its project, and it closes after the result |
| Panes | the second agent of a task starts in the pane beside the first |
| A web page over a session | the hub itself, in the colors of your terminal theme, and files and links from a conversation |
| Reviews | a plan, a diff or a draft opens over the hub, and your answers go back to the agent |
| The list of all sessions and what runs in them | one read shows which agents are there and what is open on screen |
| The text of a pane, and keys typed into it | a permission shows as a card, and your answer is pressed in the session |
| The dot beside a session | the one of the hub sums up all tasks, so you see that you are needed while you work elsewhere |
| Keys and event hooks | ⌘⇧H opens the hub, and it comes back after agterm restarts |

## Make it yours

It works as it comes. What you can change is of three kinds: settings, prompts and scripts. Settings and prompts are
plain files in `~/.config/agterm-hub`, and the settings screen of the hub, ⌃, has all of them.

![The settings screen with the prompts that are meant to be changed](docs/images/settings-prompts.png)

**Settings** are lines of `name = value`. The file has only what differs from the built-in values. A change counts within
seconds, and one about an agent from its next start:

```ini
claude = claude, claude-work=~/.claude-work
peer-agent = true
autopilot-seconds = 20
github-repos = owner/app, owner/site
```

| What | Settings |
|---|---|
| Your agents: the commands that start them, several accounts of Claude, a second agent beside it, what Claude may do without asking | `claude`, `codex`, `agy`, `peer-agent`, `permission-mode` |
| The supervisor: its command, its model and how long it thinks | `supervisor-command`, `supervisor-model`, `supervisor-effort` |
| Where tasks can start | `project-folders`, `new-projects`, `skip-workspaces` |
| How long autopilot waits, and when a result moves to Done | `autopilot-seconds`, `file-minutes` |
| Which repos and servers are looked at, and who judges what needs you: Claude, Codex, Antigravity, a local model, an outside service or plain rules | `github-repos`, `gitlab-hosts`, `judge`, `judge-private`, `judge-gitlab`, `judge-models` |
| The list of what people want from you in chat: the program that brings your messages, and who reads them | `messages-command`, `messages-wait-minutes`, `judge-messages` |

[Settings](docs/settings.md) explains each one. There are none for a single project, on purpose: a repo you cloned could
then change how the hub acts.

**Prompts** are all the texts the hub tells the agents. A file of the same name in `~/.config/agterm-hub/texts` takes the
place of a built-in one. Nine are meant to be changed:

| Prompt | What it decides |
|---|---|
| `review-item.md` | what the button Review tells a new task. With `/my-review {{.Link}}` it runs a review skill of yours |
| `work-item.md` | the same for an issue at GitLab |
| `judge-github.md`, `judge-gitlab.md` | what counts as “needs you” in the lists. `agterm-hub judge LINK` tries it on one item |
| `judge-messages.md` | what counts as a request in your chats |
| `parts/message.md` | how a task about a message replies. It can name a skill of yours that sends the reply |
| `decide.md` | what autopilot says when the agent recommended nothing |
| `autopilot-on.md`, `autopilot-off.md` | what a session is told when its task goes on autopilot, and off it again when it got the first one. Empty until you write them |

You can replace the others as well, but the hub counts on what they say. When a new version has a better text than the
one you replaced, the hub shows what is new in it. See [texts](docs/texts.md).

**Scripts** connect the hub with what you have. `agterm-hub ctl` does from a script what the buttons of the page do: it
lists the tasks as JSON, opens new ones, sends a text to one at work, answers its question, and snoozes, pauses, continues
and stops them. This one hides all tasks at work for the night:

```sh
agterm-hub ctl tasks | jq -r '.tasks[] | select(.state == "working" and .snoozed == 0) | .task' | xargs agterm-hub ctl snooze --for 8h
```

[Control tasks from a script](docs/commands.md) has all commands, what they print and longer examples.
Another program can also [put a session it started](docs/programs.md) into the hub with `agterm-hub add`. A command of yours
can run each time a session has taken your text. Another one can report the [weekly limits](docs/limits.md) of your
accounts, and new tasks can then go to one that has room.

You can leave all of this to an agent. Setup installs a skill, so “add my second Claude account to agterm-hub” in any
session of Claude Code is enough: the agent finds the setting, changes it and checks the result.

## Keys

| Key | What it does |
|---|---|
| ↑ ↓, ← → | with an empty box: from task to task, from view to view |
| Tab | the next task that waits for you |
| ⌃⇥ | the tasks you looked at last, once “Control-Tab switches tasks” is on in the settings |
| ⌃N | a new task, or a new chat |
| ⌃F | search |
| ⌃O | autopilot for the open task |
| ⌃C | pause, stop or remove it |
| ⌃Z | snooze it |
| ⌃, | settings |

## Good to know

- **Cost.** The supervisor, each task and each chat run on your Claude subscription, and so do the summaries and the
  judge of the lists. The supervisor adds little: in daily use it takes less than 3% of all tokens.
- **Approvals.** The agents ask before what your own rules and settings make them ask for, and you answer, or autopilot
  does where you switched it on. The hub allows two things by itself: a session runs the commands of `agterm-hub` that
  report to the page, and the supervisor reads and searches files, both without asking you.
- **What leaves your Mac.** There is no service behind the hub that gets your data. Your agents send what they always
  send. Beside them the hub starts Claude by itself for two things: to judge the threads and chats of the lists, and to sum
  up reviews and long commands. `judge = rules` and `summaries = false` switch these off, but for your chats: an agent reads
  them for as long as `messages-command` is set. With the judge `local` the threads and chats go to your
  own server instead, and to an agent only while that is down and you have set `local-fallback`. With `gh` and `glab` it
  checks that you are logged in, reads the title of a PR or an issue a task is about, and reads the lists once you have
  opened them. Once a day it asks GitHub for a new version of itself, which a [setting](docs/updates.md) switches off.
- **Access.** The page is served on `127.0.0.1` only, with a secret in its address. A program that runs as you could
  read it, as it could read everything else of yours.
- **Agents.** The hub hears of a task from hooks and logs of Claude Code, so only a Claude can lead one for now. The
  hub starts Codex, Antigravity or a second Claude beside it and shows their dialogs. Any other agent, such as pi, you
  can run in that pane yourself, and the hub leaves it alone.
- **Your data.** The tasks are in `~/Library/Application Support/agterm-hub`.

## Remove it

```sh
agterm-hub setup remove
brew uninstall agterm-hub
```

Your tasks and settings stay in the two folders above until you delete them.

## For developers

[CONTRIBUTING.md](CONTRIBUTING.md) says how to propose a change, how to build and test, and which rules the code follows.
The pictures here show made-up tasks, and `e2e/pictures.sh` takes them again.

Ideas and questions go to [Discussions](https://github.com/umputun/agterm-hub/discussions), bugs to
[Issues](https://github.com/umputun/agterm-hub/issues).

## License

MIT
