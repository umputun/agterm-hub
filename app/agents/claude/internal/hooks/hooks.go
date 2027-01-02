// Package hooks is the talk between the hub and the Claude Code sessions that run.
//
// Claude Code runs a command at certain points, such as the start of a session, the end of a turn or a question. Those
// commands are hooks, and the hub's plugin sets them up. From them the hub learns which conversation is in which pane
// and what it does, and through their replies a session gets its mail and its answers. Nothing is typed into the
// terminal for that.
//
// # How it is used
//
// It has both ends of the connection:
//
//   - Run is the process that Claude Code starts. It sends what the server has to know and prints the reply in the form
//     that Claude Code wants. It allows most commands of the hub without asking the server. When no server runs, the
//     session goes on without it.
//   - Broker is in the server. Serve takes each event, and the other methods tell what is known from all of them: who
//     is in a pane, whether it takes mail, and which question is open.
//
// A hook can wait for hours: one holds a question until it is answered, on the page or in the terminal, and one waits
// beside an idle session to wake it when there is mail.
//
// # What it leaves to others
//
// Broker takes the messages that were let out from the record, as many as fit into a reply, and notes that they
// arrived. Which message goes to which session, and when, was decided before by board/mail or board/supervisor. What a
// turn said is read from the log, by internal/transcript.
package hooks
