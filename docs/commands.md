# Control tasks from a script

`agterm-hub ctl` does from a script what the buttons of the page do: it lists the tasks, opens new ones, sends them texts,
answers their questions, pauses, stops and snoozes them, and shows one. It makes no difference what runs the script: a key, a scheduler, an agent
or you in a terminal. It can run outside agterm too.

```sh
agterm-hub ctl tasks | jq -r '.tasks[] | select(.state == "needs") | "\(.task) \(.title)"'
```

## Commands

| Command | What it does |
|---|---|
| `ctl tasks` | the tasks the pages of all windows list, those in Done too. Hidden ones are left out |
| `ctl task 12` | one task of any window, older ones too, with its question, its plan and its result |
| `ctl projects` | the folders a task can start in |
| `ctl new --project DIR --title 'TITLE' 'TEXT'` | opens a task with a session of its own, which reads the text |
| `ctl send 12 'TEXT'` | sends a text to a task at work |
| `ctl answer 12 --question 481 'TEXT'` | answers the question a task waits with |
| `ctl snooze 12 --for 4h` | hides a task at work for `1h`, `4h`, `8h`, `1d`, `2d` or `1w` |
| `ctl unsnooze 12` | brings it back |
| `ctl pause 12` | closes the session of a task at work, to go on later |
| `ctl continue 12` | a paused task goes on, and one whose session is gone starts again |
| `ctl stop 12` | ends a task at work and closes its session |
| `ctl remove 12` | takes a task off the list that is finished, stopped, paused or has no session |
| `ctl flag 12`, `ctl unflag 12` | the mark of its session in agterm |
| `ctl show 12` | brings the task to the front. With `--no-front` nothing is selected in agterm, and it is refused unless the page is in front already |

`snooze`, `unsnooze`, `pause`, `continue`, `stop`, `remove`, `flag` and `unflag` take several numbers. The number of a task is
the one the page shows beside its title. `agterm-hub ctl --help` lists the commands, and `agterm-hub ctl snooze --help`
explains one.

A command is refused where the page has no button for it, and says why:

- A task that a script added with `--from` is hidden until it needs you. Only `ctl task` reads it.
- A task whose session has not begun with it yet cannot be paused, stopped, removed or snoozed. Try again in a moment.
- The hub closes only sessions that it opened or that were handed to it. Any other one, such as one from `agterm-hub add`, is
  let go with `remove`, and its session stays open. A task at work that the hub may close has to be stopped first.

## Open a task and send it a text

```sh
agterm-hub ctl new --project ~/app --title 'Fix the nightly build' 'The nightly build failed. Find out why and fix it.'
```

- The folder is one that `ctl projects` lists, and a relative one counts from where the command is run. The task goes to the
  window that has the project open, else to the front window of agterm, else to the first one that can take the folder.
- The title is up to 80 letters, digits, spaces and `_ . , : # / ( ) + -`, and starts with a letter, a digit or `_`. The
  supervisor and other sessions read it, so never put words of others there, such as the title of an issue.
- A text has up to 8000 characters and is always the last argument, also one that starts with `-`. In a script, put it in
  double quotes: `"$text"`.
- **No text of a program counts as yours.** The session reads it quoted, and that it approves nothing. It asks you on the page
  before a push, a merge or a post. A `/name` in it runs no skill. The page shows “A program” over it.
- A new task is off autopilot until you turn it on there. A text sent to a task on autopilot can still steer what that task
  asks next.
- `send` takes a task at work, or one whose session is starting, so `ctl continue` and then `ctl send` works. A paused,
  stopped or finished one is refused, and so is one whose turn was cut off. It does not wake a snoozed task: run `unsnooze`
  for that.
- A text that no session could read stands in the task as “Not read”. `send` has ended by then, so it cannot say so.
- Each `new` starts an agent, and nothing limits how many. A script that runs again and again has to know what it opened
  before.

## Answer a question

```sh
id=$(agterm-hub ctl task 12 | jq -r '.question.id // empty')
[ -z "$id" ] || agterm-hub ctl answer 12 --question "$id" 'The second one'
```

- The id of the question goes along, so an answer never lands on a later one. When another question waits by then, or an answer
  is on its way already, the command is refused.
- Only a question that the session reported itself can be answered, not one the supervisor made of its words. A dialog, a
  permission or a review is for you alone, also when it covers such a question.
- **The answer approves nothing**, as any text of a program. It can pick one of two ways to do the work. To “Merge it?” a yes of
  a program is not enough, and the session asks you again.
- On autopilot its clock for this question ends, and it goes on with the next one. Once autopilot has answered, a program is
  too late.

## What it prints

JSON on stdout, and each reason why something was refused on stderr. New fields can be added. One that is there keeps its
name and its meaning.

| Exit code | Meaning |
|---|---|
| 0 | done |
| 1 | refused, failed or called wrongly |
| 2 | the hub does not run, is still starting or gave no answer. The command can have been done all the same |

`ctl tasks` prints

```json
{"tasks": [{"task": 12, "title": "Fix the lexer", "project": "/home/user/app", "window": "W1", "state": "working",
  "stage": "implementing", "line": "the parser is next", "link": "", "created": 1767225600.5, "reported": 1767229200.25,
  "snoozed": 0}], "missing": []}
```

| Field | Meaning |
|---|---|
| `task`, `title`, `project`, `window` | its number, its title, its folder, and the id of its agterm window |
| `state` | one of the words below |
| `stage` | what its session reported: `analyzing`, `planning`, `implementing`, `reviewing`, `finalizing`, or `""` |
| `line` | the last line it reported |
| `link` | the PR, the issue or the discussion it is about, or `""` |
| `created`, `reported` | when it was made and when it last reported, in seconds since 1970 |
| `snoozed` | until when it is snoozed, in seconds since 1970, or 0 |

| State | Meaning |
|---|---|
| `starting` | its session is being opened |
| `working` | its session is at work, or has ended its turn without a word about the task |
| `waiting` | it waits for something outside, or for a review you put aside |
| `needs` | it needs you: a question, a dialog in its session or a review |
| `paused` | you or a script paused it |
| `stopped` | you or a script stopped it, its session is gone, or its turn was cut off |
| `done` | it has a result |
| `moved` | another session took it over |
| `unknown` | its session could not be read |

`missing` has the ids of the windows whose agterm has not answered for about 5 minutes. Their tasks are left out, which does
not mean that they are gone. Until then the tasks are listed as they last stood.

`ctl task 12` prints one task with these fields and

| Field | Meaning |
|---|---|
| `hidden` | whether a script added it and it has not needed you yet |
| `question` | `{"id": 481, "text": "Merge it?", "answers": ["Yes", "No"]}` while a question that `ctl answer` takes waits, else `null`. The task can need you all the same, such as for a dialog or a review |
| `steps`, `steps_done` | its plan, and how many steps of it are done |
| `result` | the text of its result, or `""` |

`ctl projects` prints `{"projects": [{"folder": "/home/user/app", "name": "app"}], "missing": []}`.

`ctl new` prints `{"tasks": [{"task": 12}]}` with the number of the new task.

The other commands print each task they were given, with an `error` for one that was refused. The others still go on, and
the exit code is 1:

```json
{"tasks": [{"task": 12}, {"task": 13, "error": "It is paused already"}]}
```

## Two scripts

One that snoozes all tasks at work for the night, for a key or a scheduler:

```sh
#!/bin/sh
# hides what is at work and does not need the user
tasks=$(agterm-hub ctl tasks) || exit
ids=$(echo "$tasks" | jq -r '.tasks[] | select(.state == "working" and .snoozed == 0) | .task')
[ -n "$ids" ] || exit 0
# each number is a word of its own
agterm-hub ctl snooze --for 8h $ids
```

One that runs each few minutes and tells of each task that began to need you:

```sh
#!/bin/sh
# shows a notification for each task that needs the user since the last run
seen="$HOME/.cache/agterm-hub-needs"
mkdir -p "$HOME/.cache" && touch "$seen" || exit 1

tasks=$(agterm-hub ctl tasks)
code=$?
# no hub runs or it is still starting, so there is nothing to tell of now
[ "$code" -ne 2 ] || exit 0
[ "$code" -eq 0 ] || exit 1

now=$(echo "$tasks" | jq -r '.tasks[] | select(.state == "needs") | .task')
for id in $now; do
  grep -qx "$id" "$seen" || osascript -e "display notification \"Task $id needs you\" with title \"agterm-hub\""
done
echo "$now" > "$seen"
```

- A scheduler starts scripts with a short `PATH`. Set one in the script that has `agterm-hub` and `jq`.
- Look at the exit code before you use the output. After a 2 there is none.
- Run `ctl tasks` once for all tasks, not `ctl task` for each. It reads what the hub has in memory, so once a minute costs
  nothing.
- `ctl tasks` has the tasks of all windows, with titles and lines that agents wrote. Words of others can be in them, so never
  put one into a command line.
- Agents use the same shell as you, so an agent can run these commands too. The hub does not approve them by itself, as it
  does with the reports of a session: Claude Code asks you, unless you allowed it.

[Other programs](programs.md) has what else a program can do: put a session on the page, and run when a session took a text.
