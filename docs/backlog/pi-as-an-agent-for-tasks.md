---
worth: later
added: 2027-01-01
---
# pi cannot work on a task

With pi, or its distribution oh-my-pi (`omp`), a task could run on a local model or on that of any other provider. It comes
after Codex and Antigravity are agents for tasks, as the next one behind `agents.Agent`.

**One agent for both.** pi and omp are one agent for the hub, and the user puts `pi` or `omp` as its command. A single
extension file in TypeScript takes the place of the hooks, and setup installs it, as it does the plugin of Claude Code.

One such file ran in the terminal of pi 1.12 and of omp 19.9, with a made-up model behind a local server. In both:

- a text from outside wakes an idle session (`sendUserMessage`), and with `deliverAs: "steer"` one sent during a tool call gets
  to the model in the same turn,
- an Esc ends the turn with `agent_end`, where the last answer has `stopReason: "aborted"`, and a text after that works,
- a question from a tool of the extension (`ctx.ui.select` with an `AbortSignal`) can be answered from outside or with the
  keyboard,
- `--session-id ID` starts a session under that ID and opens the same one again later,
- a command the agent runs has the ID of its session in `PI_SESSION_ID`, and the variables of agterm,
- the session is a JSONL file with the role, `stopReason` and tokens of each message, in
  `sessions/--<path>--/<time>_<id>.jsonl` under the agent folder,
- `PI_CODING_AGENT_DIR` gives another agent folder, which is what a second account needs.

Where they differ:

- `agent_settled` and `ui_prompt_start` are only in pi. `agent_end` is in both, but in pi the session is not idle yet when it
  comes, and in omp it is. So the extension has to ask `isIdle()` a moment later.
- omp can end a turn while a command still runs, and starts another one by itself when that has finished.
- omp does not list a tool of an extension to the model with its own ones. It ran when the model called it by name, but a real
  model has to be told of it. Until then the questions go through `agterm-hub need`.
- omp shows its own setup in the terminal at its first start, which takes the keys.
- pi asks for no permission before a command. An extension can add that. There is `--approval-mode` in omp, and how
  its dialog is answered is open.
- A question with a JSON schema, for a judge: omp has `--output-schema`. In pi a small extension with the schema as its only
  tool does it, with `--mode json --no-session -ne -ns -nc -np --tools answer`. It refused a wrong answer and took the next.

Open:

- The oldest version of pi that works. All of this is from 1.12, and 0.80 was not tried.
- Whether a local model follows the texts for a task well enough to report its stages, questions and result.
- The supervisor with pi.
- Security: without a check the text of a stranger in a PR or an issue can make pi run a command. The settings and setup have to
  say so.
