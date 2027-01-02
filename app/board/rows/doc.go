// Package rows says where each task stands, as the page shows it.
//
// The record has what was said about a task, and live what its session does. Only together do they tell whether it
// works, waits for the user, was cut off or is done. Maker makes one Row of them, with its state, its question, its
// plan, its links and the review that is open.
//
// # Why it exists
//
// The page, the supervisor, the commands and every later part of the board go by the same state. It is worked out here
// and nowhere else.
//
// # How it is used
//
// Row makes the full row of a task in a round. RowOf is the cheap one, without a look at the session. There are answers
// to smaller questions as well: what a project is called, which item of a forge a task is about, which task has an
// item.
//
// To make a full row can change the record: it keeps the last reply of the session, and ends a question that the user
// answered there.
//
// # What it leaves to others
//
// It sends nothing and opens no session. Rows of the past, such as the page about a day, are told by history.
package rows
