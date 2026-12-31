// Package hooks knows the running agents from what their hooks report. It hands them their mail and holds their
// questions for the page. It has both ends: Broker is in the server, and Run is the hook process that Claude Code starts.
package hooks

import (
	"encoding/json"
	"errors"
	"slices"
)

// what the hooks of the plugin are called
const (
	SessionStart = "session-start"
	Prompt       = "prompt"
	Wait         = "wait"      // lives until there is mail for an idle session, and wakes it
	Tool         = "tool"      // before a tool call
	ToolDone     = "tool-done" // brings mail to a session at work
	ToolFailed   = "tool-failed"
	Permission   = "permission"
	Interrupt    = "interrupt"
	Stop         = "stop"
	SessionEnd   = "session-end"
)

const (
	toolAsk  = "AskUserQuestion"
	toolBash = "Bash"

	left      = "left"    // the pane of a session that the hub mails to
	compact   = "compact" // the source of a session start in the middle of a turn
	wakesCode = 2         // the exit code of a waiter that starts a turn with what it wrote to stderr
)

// Event is one call of a hook. Its process can be older or newer than the server, so what is missing in it is empty and
// what is unknown is left out.
type Event struct {
	Hook    string          `json:"hook"`
	Window  string          `json:"window"`
	Session string          `json:"session"`
	PaneID  string          `json:"pane"`
	Slot    string          `json:"slot"` // left or right
	At      float64         `json:"at"`   // when the hook began, also when it asks again
	Payload json.RawMessage `json:"payload"`
}

// Reply is what the hook process prints and exits with. The empty one says nothing to Claude Code.
type Reply struct {
	Stdout string `json:"stdout,omitempty"`
	Stderr string `json:"stderr,omitempty"`
	Code   int    `json:"code,omitempty"`
}

// ack is what a hook process sends once Claude Code has the text of its reply.
type ack struct {
	Got bool `json:"got"`
}

// payload is the part of what Claude Code gives a hook that is used here.
type payload struct {
	TurnID       string          `json:"turn_id"`
	Prompt       string          `json:"prompt"`
	Event        string          `json:"hook_event_name"`
	Conversation string          `json:"session_id"`
	Log          string          `json:"transcript_path"`
	Agent        string          `json:"agent_id"` // of a subagent, "" for the Claude of the session itself
	Source       string          `json:"source"`   // of a session start
	Reason       string          `json:"reason"`   // of a session end
	Folder       string          `json:"cwd"`
	Tool         string          `json:"tool_name"`
	Call         string          `json:"tool_use_id"`
	Input        json.RawMessage `json:"tool_input"`
	Interrupted  bool            `json:"is_interrupt"` // of a call that the user ended with Esc
	Background   []task          `json:"background_tasks"`
}

// task is something that a session has in the background as a turn ends.
type task struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}

// works is whether the task is work of the session. A monitor only waits for something.
func (t task) works() bool {
	return t.Status == "running" && slices.Contains([]string{"subagent", "workflow", "shell"}, t.Type)
}

// read tells whether data is an object at all. A field of another type than here is as one that is missing.
func read(data []byte) (payload, bool) {
	var res payload
	err := json.Unmarshal(data, &res)
	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return res, true
	}
	return res, err == nil
}

// command is that of a shell call, "" for any other.
func (p payload) command() string {
	// a struct would take a Command as well, and this one decides what runs without a question
	var in map[string]any
	if p.Tool != toolBash || json.Unmarshal(p.Input, &in) != nil {
		return ""
	}
	res, _ := in["command"].(string)
	return res
}

// change is what an event says about the turn of its session.
type change int

const (
	nothing change = iota
	begins
	runs // it began before
	ends
)

// cause is the hook itself, and for a waiter the one that Claude Code starts beside it.
func (e Event) cause(in payload) string {
	if e.Hook != Wait {
		return e.Hook
	}
	return map[string]string{"SessionStart": SessionStart, "UserPromptSubmit": Prompt, "Stop": Stop}[in.Event]
}

func (e Event) change(in payload) change {
	switch e.cause(in) {
	case Prompt:
		return begins
	case ToolFailed:
		// the hook of an interrupt can come before that of the call it ended
		if !in.Interrupted {
			return runs
		}
	case Tool, ToolDone, Permission:
		return runs
	case Stop:
		return ends
	case codexPrompt:
		// the prompt can collect mail after the previous turn, which has no stop hook.
		return ends
	case SessionStart:
		if in.Source != compact {
			return ends
		}
	}
	return nothing
}
