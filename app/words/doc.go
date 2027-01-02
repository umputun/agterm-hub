// Package words puts together what the hub tells its agents.
//
// The supervisor needs rules, a new session has to know how to report, and a message has to say who it is from. These
// are texts in config with parts in double braces, which the user can replace. Words fills in the parts: the commands
// of the hub, the name of the agent, the item, the text of another task.
//
// # How it is used
//
// The server has one Words, and For gives it for an agent, since the commands in a text depend on who reads it. The
// methods are named after the occasion: Report for a new task, Continues for one that goes on, Brief for the
// supervisor. A text of the user with an error in it is left out in favor of the built-in one, and Problems names it.
//
// The functions cut and quote: Quoted marks the words of somebody else, and Clip, Shorten and CutAtSpace cut by
// characters and never inside one.
//
// # Why it exists
//
// What a text of a stranger looks like inside an instruction is a matter of safety, so it is decided in one place.
//
// # What it leaves to others
//
// Which text a session gets, and when, is up to board/tasks, board/mail and board/supervisor.
package words
