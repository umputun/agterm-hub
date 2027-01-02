// Package board has the tasks of a window of agterm: it follows them, and does what the user, the sessions and programs
// want with them.
//
// A task is a piece of work that a session does: one opened for it, or one that was there and was added. For each
// window with a hub there is one Window. It says what the page shows, and everything that happens to a task goes
// through it.
//
// # How it works
//
// A Window goes round every few moments. Each round reads the tree of agterm, makes the row of each task, moves the
// clocks of autopilot, and publishes all of this as a snapshot, which is what the page gets. With the same tree it then
// tells the supervisor what is open, closes sessions and files tasks. When something has to go out, a pass with a tree
// of its own comes first: it begins to open the sessions of new tasks and delivers texts.
//
// The work is done by the parts under this package. Each knows the parts before it and never the board:
//
//   - live: what each session does now
//   - rows: where each task stands
//   - history: what was done
//   - mail: texts to the sessions
//   - tasks: a task from its start to its end
//   - questions: what waits for an answer
//   - supervisor: the agent that sorts what the user types
//
// What is left here is what belongs to all of them: the round and its lock, the state for the page, the commands that
// concern several windows, such as a task for another project, and where the user is on the page. What a part needs of
// its window it names in an interface Board, which shared fulfills.
//
// # How it is used
//
// app/hub makes a Window with New, calls Run, which goes round until the hub of the window is gone, and passes commands
// on to Command. The page reaches it through the interface Window of app/web. Control and OpenTask are for programs.
//
// # What it leaves to others
//
// It talks to agterm, the forges and the agents only through interfaces, which are here or in its parts. What is kept
// over a restart is in store.
package board
