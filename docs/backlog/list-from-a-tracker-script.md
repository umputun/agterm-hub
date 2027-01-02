---
worth: later
where: app/inbox/forge/forge.go:Manager
added: 2027-01-01
---
# no list for a tracker other than GitHub and GitLab

Whoever keeps his tasks in another tracker, such as Jira, Linear or a file, can type "take APP-12" and the task starts.
But no list shows what is open there, and nothing tells that a ticket has a task already. Asked for in discussion #48.

**The way to go**: a setting with one program of the user, as `limits-command`, and one tab. The name of the tab stands in
front, as in `desk=~/bin/inbox`. The program does the login and can merge several trackers. It runs by the clock of the
other lists, once the list was opened, and prints **all** open items as one JSON object. What is missing leaves the list,
and an error leaves the list as it was. No judge, no thread, and nothing is written to the tracker.

It waits until the page is no longer made for two lists: the tabs and their layout in the header, `FORGES`, `KINDS`,
`addressOf`, which throws for an item with no link, and the columns for the order of each list.

**What bounds it**, since strangers can have written what the program prints:

- The key goes into the prompt, so it has a strict form with no spaces. `plainTitle` is too wide for that.
- The title and the link stay on the page. The link is `https` alone: `OpenWeb` has the saved logins of the user and takes
  `http` and this computer too.
- The folder goes through `startsIn`. With any other one, or none, the page asks for the project.
- The output needs a limit: `proc.Exec` keeps all that a program prints.

What to mind:

- The session gets the name of the list and the key alone, so how it reads the ticket has to be a text the user can
  replace.
- A task has to remember its item in the record. At work and the check for a second task go by links of PRs, issues and
  discussions, which a ticket of another tracker never has.
- `items` in `app/inbox/forge/schema.sql` goes by repo and number, so it needs to be rebuilt for a key. A store of its own would
  have ids of its own, which the page and the drafts then have to tell from those of `items`.
- In `app/inbox/forge` the month, the clocks and `readable` know only the two forges.
- An item with no thread is never marked as seen by the page, and says that its thread comes with a later check.
- `changed`, which Hide goes by, can be left out by a program. Without it an item that was hidden never comes back.
- A command that runs the program once and says what is wrong with its output makes it far easier to write one.
