# Prompts for the agents

What the hub tells the supervisor and the sessions, “Prompts for the agents” in the settings screen, stands in text files that are built into the program. A file of the
same name in the `texts` folder of your settings takes the place of the built-in one. A change counts from the next text
on; the supervisor reads its rules when it starts.

An agent may append instructions for its role to some prompts, even when you supply your own text.

A text of yours that has an error is left out: the log says why, and the built-in one is used. The three
`judge-` texts for GitHub and GitLab are the exception.

A text of yours stays in use when a new version of the hub has a better one. The page and `agterm-hub doctor` then say
so and show what is new in the built-in text. Take over what you want of it and save yours in the settings screen, also
unchanged: that ends the note. The hub counts from the built-in text at the time you last saved yours there. Of a file
you wrote in an editor it cannot know what you started from, so it counts from when it first saw the file.

## How they are written

They are Markdown or plain text with [placeholders of Go templates](https://pkg.go.dev/text/template). These work in
every text but the two `summary-` and the four `judge-` ones:

| Placeholder | What it gives |
|---|---|
| `{{.User}}` | the setting `user-name`, or “the user” |
| `{{cap .User}}` | the same with a capital, for the start of a sentence |
| `{{.Hub}}` | the hub’s program, ready for a command. Put no quotes around it: a path that needs them has them, and for another agent than Claude Code `--caller` and its name follow |
| `{{.Typed}}` | the label on a text that was typed to a session |
| `{{template "NAME" .}}` | another text of this list, by its name without `.md` |

Two limits to know:

- A session gets most of these by a hook, and Claude Code shows it 10,000 characters of what all its hooks add at once.
  A text that is much longer than the built-in one can push another one out of sight.
- The labels that start a mail, such as “From the user, typed in agterm-hub:”, are no texts of this list. The hub finds
  its own mail in the transcripts by them.

## Most likely yours to change

These are a matter of taste. The settings screen has them on top, by a plain name. Some also stand under a setting: the
first two under those of their lists in “GitHub and GitLab”, `parts/message.md` in “Messages”, the last two under
“Autopilot answers after”. A text you changed yourself stands with them.

| Text | What it is for |
|---|---|
| `review-item.md` | what the button Review tells a new task. It can call a skill of yours: `/my-review {{.Link}}` |
| `work-item.md` | what the button Review tells a new task about an issue at GitLab |
| `judge-github.md` | how an agent decides which PRs, issues and discussions are listed under “Needs you” |
| `judge-gitlab.md` | how it decides that for the issues at GitLab |
| `judge-messages.md` | how it finds in your chats what people want from you |
| `parts/message.md` | what a task about a message is told of the reply. It can name a skill that sends it |
| `decide.md` | what autopilot answers when the agent recommended nothing |
| `autopilot-on.md` | what a session is told when its task goes on autopilot, such as `/my-skill`. Empty: nothing |
| `autopilot-off.md` | what it is told when autopilot ends or you step in, if it got the text above. Empty: nothing |

The two for autopilot are empty until you write something there. A session at work reads such a text after its next
command. One that asked you something gets it with the answer, and one that waits for something else when it goes on: it
is never woken for it. Turned on and off again before that, it reads neither. A new task on autopilot gets the text with
its first words. An open review does not hold the text back: a session that runs a command beside it reads it then.

All others below are the inner workings: how the agents report to the page and to each other. The hub counts on them, and
most people never change one.

## The supervisor

| Text | What it is for |
|---|---|
| `supervisor.md` | the rules of the supervisor, the agent under the page: its commands, what is work and what is a question |
| `chat.md` | the subagent that answers questions in one chat. Claude Code keeps your header if you provide one. Otherwise, it adds the default header |

## A session at work

| Text | What it is for |
|---|---|
| `report.md` | a new task: the commands that say where it stands, how to ask, how to finish |
| `followed.md` | a session that was at work already and was added to the page |
| `joined.md` | a session another program opened and added: it is asked for its result alone |
| `program.md` | a new task that a program opened with `ctl new`. Ends with `report.md` |
| `continues.md` | a completed task that goes on in a new session. Ends with `report.md` |
| `passed-on.md` | the same, for a text the supervisor passed on. Ends with `continues.md` |
| `resumed.md` | a paused task that goes on in the same conversation |
| `past.md` | stands before the record of another task that a session looks up |
| `read-all.md` | stands before a record too long to be shown at once |

## With a text you type

| Text | What it is for |
|---|---|
| `answer-first.md` | asks for an answer on the page before the work |
| `own-task.md` | when such a text is a task of its own |
| `skill.md` | added when the text has a `/name` |
| `forwarded.md` | what a text is that the supervisor passed on, right after its label |

## Tasks at the same time

| Text | What it is for |
|---|---|
| `neighbor.md` | tells two tasks of each other, and how they settle who goes first |
| `neighbor-again.md` | stands after the first line of `neighbor.md` for each further task in one mail |
| `tell.md` | brings what the session of one task writes to that of another one |
| `handed.md` | a new task that the session of another one opened, since you asked for it there. Ends with `report.md` |

`tell.md` and `handed.md` have `{{.Task}}` and `{{.Title}}` of the task it comes from, `tell.md` also `{{.Text}}`.
In `handed.md` both are empty, `{{.Task}}` as 0, for a task that a session of another window opened.
`neighbor.md` has more placeholders: `{{.Joins}}` is whether the other task just started, `{{.Project}}` its project,
empty when it is the same one, `{{.Title}}`, `{{.Task}}` its number, `{{.Session}}`, and `{{.Own}}` the number of the task
that reads it. Its first line has to say which task it is about. Blank lines in it are left out.

## A task from GitHub, GitLab or Gitea

This one, `review-item.md` and `work-item.md` have two more placeholders: `{{.Link}}` is the address of the item,
`{{.About}}` its short name, such as “app PR 5”.

| Text | What it is for |
|---|---|
| `typed-item.md` | goes with words you typed at an item. Ends with `report.md` |

What the other two say stands at the start of the task as your words. Keep `{{.Link}}` in them, since the session gets
the address from nowhere else.

## A task from a message

| Text | What it is for |
|---|---|
| `work-message.md` | what the button Start tells a new task about a message. Has `parts/message.md` in it |
| `typed-message.md` | goes with words you typed at a message. Has `parts/message.md` in it and ends with `report.md` |
| `message-news.md` | tells a session at work on a message that others wrote more on it |

The first two and `parts/message.md` have `{{.Link}}`, the address of the message, which is empty when the chat gives
none, and `{{.About}}`, its short name, such as “message 17”. What `work-message.md` says stands at the start of the task
as your words. [Messages](messages.md) has more about the list.

## The card of a review and of a long command

| Text | What it is for |
|---|---|
| `summary-review.md` | how a model without tools says what a review is about |
| `summary-command.md` | how it says what a command does that waits for your yes |

These two are used as they are, with no placeholders. One without a word counts as none: the settings screen refuses it,
and for a file you emptied yourself the built-in one is used.

## What needs you on GitHub and GitLab

| Text | What it is for |
|---|---|
| `judge-jev.yaml` | the questions the service jev answers in place of an agent |

The general placeholders do not work in this one, `judge-github.md` and `judge-gitlab.md`. These do, and no others:

| Placeholder | Where | What it gives |
|---|---|---|
| `{{.Login}}` | both `.md` files | your login at that forge |
| `{{.Entry}}` | `instructions` in `judge-jev.yaml` | the entry that the question is about |
| `{{.After}}` | the same | the entries of people after it |
| `{{.By}}` | the same | who dealt with it |

In `judge-jev.yaml` only `instructions` are filled, and a value that a question has no use for is empty. The names of
its questions and criteria are fixed.

An error in one of these three, such as another placeholder or a `{{` that is meant as text, does not bring the
built-in one back. Until it is mended the check of that forge fails, and the page says that the text for the judge
cannot be read. With a wrong placeholder in `judge-jev.yaml` the items are read and stay unjudged.

To see what your own rules make of an item, try them on one:

```sh
agterm-hub judge https://github.com/owner/app/pull/5
```

It reads the item as a check does, with your settings and texts, and prints who judged, whether the item needs you, waits
for others or neither, and why. It takes the link of an open PR, issue or discussion at GitHub, or of an issue assigned
to you at a host of `gitlab-hosts`. It changes nothing, on the page or at the forge, and the hub need not run. Each try
asks the judge anew, which an agent answers on your subscription.

`judge-messages.md` is used as it is, with no placeholders, and one without a word counts as none. All it reads comes with
it as JSON, your name there too.

## Parts

Pieces that several of the texts above share, in `texts/parts`. Change one there and it changes in all of them.

| Text | What it is for |
|---|---|
| `parts/stage.md` | the command `stage` |
| `parts/plan.md` | the command `plan` |
| `parts/left.md` | what `--left` means |
| `parts/moved.md` | the command `moved` |
| `parts/outcome.md` | when a result is `--good` or `--bad` |
| `parts/complete.md` | what keeps a task open and what does not |
| `parts/answer.md` | when a result is an `--answer` |
| `parts/confirm.md` | how to ask for an approval |
| `parts/new-task.md` | that a later text can be a task of its own |
| `parts/other-work.md` | how to tell such a text, and the command that opens the task |
| `parts/commands.md` | commands in a text are marked as code |
| `parts/pictures.md` | how to show a picture on the page |
