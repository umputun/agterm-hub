// Package web serves the page and answers what it asks for.
//
// The page is one file of HTML and scripts that is built in. It polls the state of its window and sends what the user
// does as requests. This package checks them, turns each into a call of a Window, and gives the answer as JSON.
//
// # How it is used
//
// app/hub makes a Server with New and runs it on a port of 127.0.0.1. Windows finds the window for the token of a
// request. Window lists all that the page can ask of it, and board.Window fulfills that.
//
// # Limits
//
// Any website in a browser of this Mac can send a request to the port. So a request needs the token, which only the
// page knows, and has to name 127.0.0.1 as its host.
//
// # What it leaves to others
//
// It decides nothing about a task and keeps no state of one. What the user may do is refused by the board or the
// record, whose words it passes on.
package web
