// Package review knows what a review of agterm says, and how it is answered from the page.
//
// A session can show the user a document or a diff in agterm, with questions pinned to it. The user answers in agterm
// or on the card of the task, and what was written in one place must not be lost in the other. This package holds the
// rules for that.
//
// # How it is used
//
// Text is what is under review with its questions, made once since it never changes. Open is a review as it stands now.
// Preview and Decisions give what its card shows. Decisions are nil when the card cannot take answers: the user then
// opens the review in agterm, or approves a draft without questions from the card. Save, Decide, Approve and Submit
// give the Answers to send. Take gives those of autopilot.
//
// Save, Decide and Approve go by the revision that the card showed, and do nothing with a review that has changed
// since. The Answers name the revision they are for, so agterm can refuse them too.
//
// # What it leaves to others
//
// It never talks to agterm. rows reads the reviews and board/questions sends the answers.
package review
