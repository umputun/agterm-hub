// Package ctl is the Unix socket that the commands and the hooks of the sessions reach the server through. Only the user
// of this Mac can open it.
//
// A connection has one request, a line of JSON, and gets one reply. That of a hook then belongs to the agent it is from,
// which can hold it for days.
package ctl

import (
	"encoding/json"

	"github.com/umputun/agterm-hub/app/store"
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
