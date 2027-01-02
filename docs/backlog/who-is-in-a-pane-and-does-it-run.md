---
worth: later
where: app/board/live/session.go:agentIn
added: 2027-01-02
---
# separate pane identity from agent liveness and readiness

`agentIn` tells which agent is in a pane by the program that runs there. While agterm names neither a program nor a
shell, as in the first seconds after its start, it says that nobody is there, though the hub still knows the agent and
its conversation from before. So "not known yet" looks the same as "gone", and each caller has to tell them apart by
itself.

`joins` in `app/board/tasks/add.go` does so for a session that is added again, which got a second task without it. It is a fix
for that one place. `ready` in `app/board/mail/delivery.go` still has the gap, see
[a waiting text is given up](waiting-text-given-up-while-program-is-unknown.md).

**The way to go** is three answers in place of one, the same for every agent behind `agents.Agent`.

- **Identity** is the agent and its conversation, from the program or from what the agent itself told of the pane.
- **Liveness** is whether the agent runs in front, a shell has the pane, or nobody knows yet.
- **Readiness** is whether it takes a text, as `Listens` and `Takes` say. An agent that runs can still be starting.

`connected`, `live`, `left`, `unheard`, `ready` and `joins` then ask for what they need. To add a session, identity is
enough. To type into a pane, the agent has to run in front.

What to mind:

- A shell in the pane does not mean that the agent ended. Ctrl-Z suspends it, and `fg` brings it back with the same
  conversation. The shell only says that what is typed now goes to the shell, so the hub must not send input there on
  the strength of an identity it remembers.
- What the hub remembers of a pane can be old, since another agent can have started there. A program that agterm names
  counts more, and a remembered conversation is never proof that something runs.
- `left` takes a pane with no program as neither gone nor on another conversation. That has to stay.
- A session that is added again while a shell has its pane gets the task it had, since its agent can be suspended. One
  that was killed leaves its conversation behind too, so that alone does not say that it still runs.
- A session added for the first time before its program is known has its conversation at once, but no agent that runs.
  Whether the tasks beside it are still told of it was not tried.
- The tests need each state of liveness for more than one agent, the change from not known to each of the others, and an
  agent that is suspended and comes back. The stand-in in `app/agterm/agtermtest` gives a pane with no program a shell,
  so it cannot show the unknown state yet.
