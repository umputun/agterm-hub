// Package mail brings texts to the sessions.
//
// A text that the user types on the page cannot always be read at once: its session can be in the middle of a question,
// start only now, or be gone. So a text that was taken is kept in the record and waits there until it can go out. The
// hooks of a session take it from there, so nothing here types into a terminal.
//
// # How it is used
//
// It has four parts, which the board makes for its window:
//
//   - Box takes what the user typed, to the task it was typed at or to the supervisor. It refuses a text that the
//     session could not get, and says why.
//   - Delivery goes over the waiting messages. It lets out what can be read now, and gives up what nobody can read any
//     more. A text of the user is then shown as not delivered, and one of the hub is dropped when it means nothing any
//     more. Before a text goes out it keeps what the session said so far. It also closes the questions of the
//     supervisor that a session ended without answering.
//   - Unsent keeps what is typed and not sent yet, and the pictures that texts name.
//   - Talk reads what the user and the supervisor said to each other.
//
// # What it leaves to others
//
// Which task a text starts, and when its session opens, is up to tasks. What the supervisor makes of a text is up to
// supervisor.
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
