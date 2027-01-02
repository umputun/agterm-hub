// Package board has the tasks of a window of agterm: it follows them, and does what the user, the sessions and programs
// want with them.
//
// A task is a piece of work in a session of its own. For each window with a hub there is one Window. It says what the
// page shows, and everything that happens to a task goes through it.
//
// # How it works
//
// A Window goes round every few moments. A round reads the tree of agterm once, makes the row of each task, lets out
// the texts that can be delivered, goes on with starts and closings, and ends the clocks of autopilot. Then it
// publishes a snapshot. The page gets that and nobody changes it afterwards.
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
// app/hub makes a Window with New, calls Run for as long as the window is open, and passes commands on to Command. The
// page reaches it through the interface Window of app/web. Control and OpenTask are for programs.
//
// # What it leaves to others
//
// It talks to agterm, the forges and the agents only through interfaces, which are here or in its parts. What is kept
// over a restart is in store.
package board
