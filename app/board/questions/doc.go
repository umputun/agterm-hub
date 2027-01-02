// Package questions is what waits for an answer: the prompts and the reviews of the tasks.
//
// A session can ask in three ways: with a command of the hub, with a dialog of its agent, or with a review page of
// agterm. The user finds each as a card on the page and answers most of them there. A card that cannot take the answer
// says so, and leads to the session or the review. Autopilot can do that for them once they left the question alone
// until its clock was over: it gives the answer that the session recommends, or tells the session to decide when it
// recommends none. A review without questions it submits as it is.
//
// # How it is used
//
// Questions holds four types. The board embeds it, so the page calls the methods of the first three on the window:
//
//   - Cards answers the dialogs, and closes a question without an answer.
//   - Reviews saves the answers of a card on its review and submits it.
//   - Switch turns autopilot on and off, and takes a question over from it.
//   - Pilot runs the clocks in every round and gives the answers of autopilot.
//
// The user and autopilot can answer at the same moment, and whoever is first gives the answer. Autopilot does not try
// one again that was refused or not confirmed, and leaves it to the user.
//
// # What it leaves to others
//
// What a screen shows and which keys answer it is known to agents/screen, and what a review says to app/review. What
// the user answers to a question asked with a command is a text, which mail takes and delivers.
package questions
