// Package live tells what each session of a window does now, and whether it can take a text.
//
// agterm knows which program runs in a pane and what it last said of itself. That is often late or wrong: a turn cut
// off with Esc still counts as running, and an open question as work. Reader puts it right with what the hooks, the log
// and the screen of an agent say.
//
// # How it is used
//
// Read gives a Look, which is the tree of agterm at one moment. Those who work with one Look agree on what is there.
// The other methods answer questions about it: where the session of a task is, how it stands, whether it is gone or on
// other work, and why it cannot take a text. Hold is for a status that agterm drops too early: a session still counts
// as blocked while the dialog that just got a key is open.
//
// # What it leaves to others
//
// It changes nothing in the record and types nothing into a session. What the state of a session means for its task is
// said by rows, and what is sent there is up to mail.
package live
