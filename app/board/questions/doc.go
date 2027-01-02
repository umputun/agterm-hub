// Package questions is what waits for an answer: the prompts and the reviews of the tasks.
//
// A session can ask in three ways: with a command of the hub, with a dialog of its agent, or with a review page of
// agterm. The user finds each as a card on the page and answers it there. Autopilot can do that for them once they left
// the question alone until its clock was over: it gives the answer that the session recommends, or tells the session to
// decide when it recommends none.
//
// # How it is used
//
// Questions holds four types, and the board embeds it, so the page calls their methods on the window:
//
//   - Cards answers the dialogs, and what is asked with a command.
//   - Reviews answers and submits the reviews.
//   - Switch turns autopilot on and off, and takes a question over from it.
//   - Pilot runs the clocks in every round and gives the answers of autopilot.
//
// The user and autopilot can answer at the same moment, and whoever is first gives the answer. Autopilot tries each one
// once: what was refused or not confirmed is left to the user.
//
// # What it leaves to others
//
// What a screen shows and which keys answer it is known to agents/screen, and what a review says to app/review. The
// answer to a question asked with a command is a text, which mail delivers.
package questions
