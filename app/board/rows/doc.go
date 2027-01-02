// Package rows says where each task stands, as the page shows it.
//
// The record has what was said about a task, and live what its session does. Only together do they tell whether it
// works, waits for the user, was cut off or is done. Maker makes one Row of them, with its state, its question, its
// plan, its links and the review that is open.
//
// # Why it exists
//
// The page, the supervisor, the commands and the later parts of the board go by the same state, so it is worked out in
// one place.
//
// # How it is used
//
// Row makes the full row of a task in a round. The board adds the rest, such as the clock of autopilot. RowOf is the
// cheap one, without a look at the session. There are answers to smaller questions as well: what a project is called,
// which item of a forge a task is about, which task has an item.
//
// To make a full row can change more than the page. It keeps the last reply and the PRs of the session, and ends a question
// that the user answered there. For a task that is still starting it takes the start on, which can bind the conversation,
// or close the session and pause the task again.
//
// # What it leaves to others
//
// It sends nothing and opens no session. What was done on a day is put together by history.
package rows
