# Other programs

A program on your Mac can open a task on the page, for example a dictation tool that then types into its box.

## Find the page

`agtermctl tree --json` lists the open pages of each session in `htmlOverlays`. That of the hub has the title
`agterm-hub` and an address at `http://127.0.0.1`. The part `t=` of this address is a secret, and each window of agterm
has its own. Keep the host, the port and `t`, and change the path. The address is a new one after each start of the hub.

## Open a task

```sh
curl -s -X POST -H 'Content-Type: application/json' -d '{"task": 12}' 'http://127.0.0.1:PORT/api/open-task?t=SECRET'
```

`task` is the number the page shows beside the title. The answer comes once the task is open and its box can take a
text, after 3 seconds at most. The request carries no text.

With `"front": false` nothing is selected in agterm, and the request is refused unless the page is in front already.

| Status | Meaning |
|---|---|
| 200 | the task is open and the cursor is in its box |
| 404 | no list of this window has a task with this number |
| 409 | the task cannot be shown now. `error` says why |

## Run a command when a session took a text

The setting `delivered-command` names a command that runs each time a session has taken a text you typed on the page. It
runs in `/bin/sh` and has these variables:

| Variable | Meaning |
|---|---|
| `AGTERM_HUB_SESSION` | the session in agterm that took it |
| `AGTERM_HUB_PANE` | its pane |
| `AGTERM_HUB_CONVERSATION` | the Claude conversation or the Codex thread of the task |
| `AGTERM_HUB_TASK` | the number of the task, not there for a text that belongs to none |

The words of the text are not passed on. An error of the command is written to the log and changes nothing else.
