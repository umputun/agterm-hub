// Package board has the tasks of each agterm window: what the page shows of them, what is delivered to their sessions,
// and what the user, the supervisor and the sessions do to them.
//
// A Window is looked over in rounds. A round reads agterm's tree once, and makes rows from the record, the logs of the
// sessions and what the hooks said. The page gets a snapshot of the last round, which is never changed.
package board
