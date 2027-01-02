---
worth: later
where: app/inbox/messages/messages.go:Manager
added: 2027-01-01
---
# no list for a tracker other than GitHub and GitLab

Whoever keeps his tasks in another tracker, such as Jira, Linear or a file, can type "take APP-12" and the task starts.
But no list shows what is open there, and nothing tells that a ticket has a task already. Asked for in discussion #48.

**The way to go**: a setting with one program of the user, as `limits-command`, and one tab. The name of the tab stands in
front, as in `desk=~/bin/inbox`. The program does the login and can merge several trackers. It runs by the clock of the
other lists, once the list was opened, and prints **all** open items as one JSON object. What is missing leaves the list,
and an error leaves the list as it was. No judge, no thread, and nothing is written to the tracker.

The page, the board and the record take any list by now: see `inbox.Labels` and `app/inbox/messages`, which is such a list.
What is missing is a package beside it, `app/inbox/tracker`, and its setting.

**What bounds it**, since strangers can have written what the program prints:

- The key goes into the prompt, so it has a strict form with no spaces. `plainTitle` is too wide for that.
- The title and the link stay on the page. The link is `https` alone: `OpenWeb` has the saved logins of the user and takes
  `http` and this computer too.
- The folder goes through `startsIn`. With any other one, or none, the page asks for the project.
- The output needs a limit, see `proc.Command.Most`.

What to mind:

- The session gets the name of the list and the key alone, so how it reads the ticket has to be a text the user can
  replace.
- An item is known by a number in its list, see `inbox.ID`, and a ticket by a key. So it needs a store of its own that gives
  each key a number.
- An item with no thread is never marked as seen by the page, and says that its thread comes with a later check.
- `changed`, which Hide goes by, can be left out by a program. Without it an item that was hidden never comes back.
- A command that runs the program once and says what is wrong with its output makes it far easier to write one.
