// Package tasks takes a task from its start to its end.
//
// A task begins with a text of the user, the supervisor, another task or a program. It gets a session, or is given one
// that is there. That session reports how the work goes, and the user can pause, stop or start it again. At the end the
// session is closed, when the hub opened it for the task and the user does not go on in it. The task is then filed, but
// for one that never showed on the page, which is forgotten. A step can be cut short, by a restart of the hub or by a
// user who closes the session. A later round goes on with it, or tells the user when nobody can know how far it came.
//
// # How it is used
//
// Each step has a type of its own, which the board makes for its window:
//
//   - Starts opens a session for a task, or adds one that was there before, and follows it until the conversation in it
//     is known.
//   - Callers checks that a command comes from the agent and the conversation it names.
//   - Reports takes what a session says with commands such as stage, need and finish, and keeps it in the record.
//   - Picks does what the user picked in the menu of a task: pause, stop, continue, start again, snooze, flag.
//   - Ends closes the session of a finished task when the hub opened it for that task and nothing of the user is left
//     in it.
//   - Filing takes finished tasks off the list, and those whose session the user closed.
//
// The functions in args.go read the arguments of these commands, and the supervisor uses them for its own.
//
// # Why it exists
//
// The life of a task is the one thing that most changes of the hub touch. Here it stands apart from how a task looks,
// which is in rows, and from what is sent to its session, which is in mail.
//
// # What it leaves to others
//
// Dialogs, reviews and autopilot are in questions, and a reply of the user is a text, which mail takes. How a session
// is opened in agterm is known to app/sessions, and what the record keeps of a task to store.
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
