// Package history tells from the record what was done.
//
// Records finds tasks by words or by the link of an item and prints them, for an agent that asks what was done before.
// Facts keeps how the work on each finished task went: its time, its edits, its PRs. Days makes the page about a day,
// and NewestEvents the list of what happened last.
//
// It exists because the past is asked for in another way than the present. It reads many tasks at once and looks at no
// session.
//
// The board makes one Facts and one Days for its window. Facts reads the logs of finished work a little at a time, in
// the rounds, and keeps the result, so that no log is read twice. Records works without the server too: a command in a
// terminal opens the record by itself to read it.
//
// It changes nothing but the facts it keeps. Where a task stands now is said by rows.
package history
