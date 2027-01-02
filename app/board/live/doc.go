// Package live tells what each session of a window does now, and whether it can take a text.
//
// agterm knows which program runs in a pane and what it last said of itself. That is often late or wrong: a turn cut
// off with Esc still counts as running, and an open question as work. Reader puts it right with what the hooks, the log
// and the screen of an agent say.
//
// # How it is used
//
// Read gives a Look, which is the tree of agterm at one moment with these corrections. A round reads one and hands it
// to all that it does, so that they agree. The other methods answer questions about a Look: where the session of a task
// is, whether it is gone or on other work, and why it cannot take a text.
//
// # What it leaves to others
//
// It changes nothing in the record and types nothing into a session. What the state of a session means for its task is
// said by rows, and what is sent there is up to mail.
package live
