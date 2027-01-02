// Package mail brings texts to the sessions.
//
// Delivery lets each waiting message out to its session when that can read it, and gives up one that nobody can read. Before
// a text goes there it keeps what the session said so far, and it answers the questions of the supervisor for a session
// that ended without doing so. Box takes what the user typed to the task it was typed at, or to the supervisor. Unsent keeps
// what is not sent yet and the pictures that texts name, and Talk reads what the user and the supervisor said to each other.
//
// Messages wait in the record and the hooks of a session take them there, so nothing here types into a terminal. Which
// task a text starts and when a session opens is up to package tasks, and what the supervisor does to package supervisor.
package mail

import (
	"context"

	"github.com/umputun/agterm-hub/app/board/rows"
)

// Board is the window the texts belong to. Its lock is held for a round, and by every request that changes what a round goes
// by.
type Board interface {
	Lock()
	Unlock()
	// Again makes a round at once, and Rows are those of the last one. Both are called with the lock.
	Again(ctx context.Context)
	Rows() []*rows.Row
	// ShowLight brings the hub's own row in the sidebar in line with what waits. It is called with the lock.
	ShowLight(ctx context.Context) error
}
