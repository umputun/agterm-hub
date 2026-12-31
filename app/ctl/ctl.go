// Package ctl is the Unix socket that the commands and the hooks of the sessions reach the server through. Only the user
// of this Mac can open it.
//
// A connection has one request, a line of JSON, and gets one reply. That of a hook then belongs to package hooks, which
// can hold it for days.
package ctl

import (
	"encoding/json"

	"github.com/umputun/agterm-hub/app/hooks"
	"github.com/umputun/agterm-hub/app/store"
)

// Request is one command as a terminal ran it. What the terminal does not know is empty.
type Request struct {
	Codex      bool         `json:"codex,omitempty"` // conversation comes from CODEX_THREAD_ID
	Name       string       `json:"name"`
	Args       []string     `json:"args,omitempty"`
	Caller     store.Caller `json:"caller"`
	Entrypoint string       `json:"entrypoint,omitempty"` // CLAUDE_CODE_ENTRYPOINT
	Socket     string       `json:"socket,omitempty"`     // of the agterm it ran in
}

// message is what a client sends: either a hook or a command.
type message struct {
	Hook    *hooks.Event `json:"hook,omitempty"`
	Command *Request     `json:"command,omitempty"`
}

// reply is what a command prints, or why it did not work. Refused is for a reason that was written for whoever ran it.
// Away is a server that ends and did nothing, so the next one can be asked.
type reply struct {
	Text    string `json:"text,omitempty"`
	Error   string `json:"error,omitempty"`
	Refused bool   `json:"refused,omitempty"`
	Away    bool   `json:"away,omitempty"`
}

func encode(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	return append(data, '\n'), err
}
