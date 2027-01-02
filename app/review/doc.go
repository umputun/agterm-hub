// Package review knows what a review of agterm says, and how it is answered from the page.
//
// A session can show the user a document or a diff in agterm, with questions pinned to it. The user answers in agterm
// or on the card of the task, and what was written in one place must not be lost in the other. This package holds the
// rules for that.
//
// # How it is used
//
// Text is what is under review with its questions, made once since it never changes. Open is a review as it stands now.
// Preview gives its card, and nil Decisions when a card could not take all the answers, so that the user opens it in
// agterm. Save, Decide, Approve and Submit give the Answers to send. Take gives those that autopilot would.
//
// Each of them compares the revision that the card showed with the present one, so an answer never goes to a review
// that has changed since.
//
// # What it leaves to others
//
// It never talks to agterm. rows reads the reviews and board/questions sends the answers.
package review
