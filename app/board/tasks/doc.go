// Package tasks takes a task from its start to its end.
//
// Starts opens a session for a task, or adds one that was there, and follows it until its agent listens. Reports takes what
// the session says of its work, once Callers has told who speaks. Picks does what the user picked: start again, pause, stop,
// snooze and the like. Ends closes the session of a finished task when nothing of the user is left in it, and Filing takes
// the task off the list.
//
// What a session is sent is up to package mail, and what it asks the user to package questions. How a session is opened in
// agterm is known to app/sessions.
package tasks

import (
	"context"

	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
)

// Board is the window the tasks belong to. Its lock is held for a round, and by every request that changes what a round goes
// by.
type Board interface {
	Lock()
	Unlock()
	// Write is one change of the record the user made, with the lock held and a round after it.
	Write(ctx context.Context, what func() error) error
	// Again makes a round at once, and Refresh only the rows. Rows are those of the last one. All are called with the lock.
	Again(ctx context.Context)
	Refresh(ctx context.Context) error
	Rows() []*rows.Row
	// Look is what the last round read, and Projects are those that had a session in it.
	Look() *live.Look
	Projects() []string
	// Wake has the next round begin at once, and Later does what takes too long for one.
	Wake()
	Later(do func())
}
