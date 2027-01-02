// Package store is the record: a SQLite file with the tasks and all that was said about them.
//
// It has the windows with a hub, the tasks, and one log of everything that was said or reported. Beside those are the
// messages on their way to a session, the texts not sent yet, the chats, and how finished work went. An entry of the
// log has a state that says whether it is still open, and where a task stands is mostly read from that.
//
// # How it is used
//
// The server opens it with Open and is its only writer. OpenReadOnly is for commands that look up tasks without the
// server.
//
// A method that changes something does one whole step, in one transaction: to report a result, for example, ends the
// open question, settles the turn and takes back mail that is out of date. So a caller never sees half a step, and a
// stop in the middle leaves none. No method calls agterm, a program or the network.
//
// A RefusedError says why something cannot be done in words for the user or the session. ErrNotFound is for what is not
// there. Any other error is a fault.
//
// # What it leaves to others
//
// Its types, such as Task, Entry and Message, are used everywhere, and no package has a copy of them. It knows the
// rules of the record and not what a session does now, which is for board/live and board/rows to say.
package store
