// Package ctl is the connection between the running server and the commands of the hub.
//
// A command in a terminal and a hook of a session are processes of their own, and most of them have to reach the one
// server. They talk over a Unix socket in the state folder, which only the user of this Mac can open.
//
// # How it is used
//
// The server opens the socket with Listen and answers with Serve, which hands each request to a Handler. A command
// calls Run with a Request and gets what it has to print. Its errors say what the caller can do: ErrNoServer means that
// nothing was done, so the next server can be asked. After ErrNoAnswer nobody knows. ErrStarting asks for a moment.
//
// Two commands have a command line of their own: add, with which a script puts a session on the page, and ctl, with
// which a program controls the hub. ParseAdding and ParseControl read these. The process in the terminal does so to say
// at once what is wrong, and the server does so again, since anything can come through the socket. Most commands of ctl
// print Outcomes, and Refusals takes the reasons out of that again.
//
// The connection of a command has one request, a line of JSON, and gets one reply. That of a hook is handed to the
// agent it is from, which can hold it for days.
//
// # What it leaves to others
//
// What a command does is up to app/hub and the board, and what is in a hook is known to the package of its agent.
package ctl

import (
	"encoding/json"

	"github.com/umputun/agterm-hub/app/store"
)

// the names of a request beside those of the sessions, which board.Commands lists.
const (
	Open    = "open"    // makes or shows the hub of the window
	Restore = "restore" // puts the pages back after a start of agterm
	Add     = "add"     // puts a session on the page
	Asks    = "asks"    // the question that is open in the calling session
	Control = "ctl"     // what programs control the hub with
)

// Request is one command as a terminal ran it. What the terminal does not know is empty.
type Request struct {
	Name       string       `json:"name"`
	Args       []string     `json:"args,omitempty"`
	Caller     store.Caller `json:"caller"`
	Agent      string       `json:"agent,omitempty"`      // the name of the one that ran it. An older client names none
	Entrypoint string       `json:"entrypoint,omitempty"` // how that agent was started, as it says itself
	Socket     string       `json:"socket,omitempty"`     // of the agterm it ran in
}

// message is what a client sends: either a hook or a command.
type message struct {
	Hook    json.RawMessage `json:"hook,omitempty"` // of a coding agent, which alone knows what is in it
	Command *Request        `json:"command,omitempty"`
}

// reply is what a command prints, or why it did not work. Refused is for a reason that was written for whoever ran it.
// Away is a server that ends and did nothing, so the next one can be asked. Starting is one that cannot answer yet.
type reply struct {
	Text     string `json:"text,omitempty"`
	Error    string `json:"error,omitempty"`
	Refused  bool   `json:"refused,omitempty"`
	Away     bool   `json:"away,omitempty"`
	Starting bool   `json:"starting,omitempty"`
}

func encode(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	return append(data, '\n'), err
}
