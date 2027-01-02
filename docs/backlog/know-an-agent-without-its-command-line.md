---
worth: later
where: app/config/program.go:Program
added: 2027-01-02
---
# start agents by a named profile and stop guessing from the command line

The hub tells which agent runs in a pane by the name of the program there, and by the side of the pane where one command
starts two agents. Of two accounts with one program it takes the one whose arguments the process begins with. By the
command line alone they look the same when they differ only in their environment, or when the process does not show these
arguments, and so do Claude Code and Codex behind one wrapper in the same pane.

A shell or a runtime such as node is known by the script it runs. The list of these is in `app/config/program.go`. Behind
any other program Claude Code is only known once its hooks report, and Codex and agy are not known at all.

**The way to go** is a built-in launcher, `agterm-hub run PROFILE`, and it is the one way to start an agent the hub
manages.

- **A profile** is a name in the settings with the kind of agent and the command that starts it. Two accounts are two
  profiles, and so are Codex and Claude Code behind one wrapper.
- **Registration** comes before the agent. `run` tells the hub over the local control socket it has already which pane
  it is in, which profile it starts and a launch ID that no other start has. Then it replaces itself with the command,
  so no process stays between the pane and the agent.
- **A new launch takes the place of the one before in its pane.** What still comes in with an older launch ID is
  dropped.
- **The agent behind `agents.Agent` owns the rest**, which is whether it runs, whether it is ready and how a text gets
  to it. Hooks can be how one of them does that, but none are required for the hub to know who is in a pane.
- **No guessing for these launches.** The arguments of the process no longer count for a pane that is registered, and
  the matching in `app/config/program.go` can go once nothing else needs it.

This says where the identity of a pane comes from. How to keep it apart from whether the agent runs is in
[who is in a pane](who-is-in-a-pane-and-does-it-run.md).

What to mind:

- A registration can be old. The command can fail to start, the agent can end or be suspended, and something else can
  be started in the pane by hand. A registration alone is never proof that the agent runs.
- The hub can be down or start again while an agent is launched. To decide is whether `run` waits, refuses or starts
  the agent and registers later.
- The settings of today have commands and no profiles, and tasks in the record name none. Both need a way over.
- A session the user starts by hand without `run` is not managed. To decide is what the page still shows of it.
- The tests need two launches in one pane, a late message of the first one, a command that does not start, and a
  restart of the hub between the registration and the first sign of the agent.
