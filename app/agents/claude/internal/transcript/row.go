package transcript

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
)

// kinds of rows and blocks, as Claude Code names them
const (
	rowUser        = "user"
	rowAssistant   = "assistant"
	rowSystem      = "system"
	rowAttachment  = "attachment"
	rowCallStarted = "call-started" // written as a call starts; the call itself often comes only with its result
	rowPRLink      = "pr-link"      // a PR the session opened or wrote to; one it only read has none
	turnDuration   = "turn_duration"

	blockText   = "text"
	blockCall   = "tool_use"
	blockResult = "tool_result"

	toolAsk   = "AskUserQuestion"
	toolBash  = "Bash"
	toolAgent = "Agent"
	toolPlan  = "ExitPlanMode"

	planAsks = "Would you like to proceed?" // the question under a plan
)

// valueMax is how much of a call's text is kept. What Write puts into a file would only take memory.
const valueMax = 8000

// row is one line of a log with the keys this package reads. All others, pictures among them, are never kept.
type row struct {
	Type         string      `json:"type"`
	Subtype      string      `json:"subtype"`
	Timestamp    stamp       `json:"timestamp"`
	Meta         bool        `json:"isMeta"`
	Summary      bool        `json:"isCompactSummary"`
	APIError     bool        `json:"isApiErrorMessage"`
	NoteOnly     bool        `json:"queueTranscriptOnly"`
	PromptSource string      `json:"promptSource"`
	PRURL        string      `json:"prUrl"`
	Message      message     `json:"message"`
	Attachment   *attachment `json:"attachment"`

	// of a row call-started
	CallID string `json:"toolUseId"`
	Name   string `json:"name"`
	Input  input  `json:"input"`
}

type message struct {
	Content content `json:"content"`
}

type attachment struct {
	Type        string `json:"type"`
	CommandMode string `json:"commandMode"`
	Origin      struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Prompt  content         `json:"prompt"`
	Content json.RawMessage `json:"content"`
}

// parts are the texts that hooks added, none for an attachment whose content is something else.
func (a *attachment) parts() []string {
	if a == nil || len(a.Content) == 0 || a.Content[0] != '[' {
		return nil
	}
	var res []string
	if err := json.Unmarshal(a.Content, &res); err != nil && !onlyTypes(err) {
		return nil
	}
	return res
}

type block struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Input  input  `json:"input"`
	CallID string `json:"tool_use_id"`
	Failed bool   `json:"is_error"`
}

// content is either one text or a list of blocks.
type content struct {
	plain  bool
	text   string
	blocks []block
}

// UnmarshalJSON reads both forms and leaves anything else empty.
func (c *content) UnmarshalJSON(data []byte) error {
	*c = content{}
	switch {
	case len(data) == 0:
	case data[0] == '"':
		c.plain = json.Unmarshal(data, &c.text) == nil
	case data[0] == '[':
		lenient(data, &c.blocks)
	}
	return nil
}

// input is what a call was given. It is kept as it came until somebody asks for it.
type input json.RawMessage

// UnmarshalJSON keeps an object and nothing else.
func (in *input) UnmarshalJSON(data []byte) error {
	*in = nil
	if len(data) > 0 && data[0] == '{' {
		*in = bytes.Clone(data)
	}
	return nil
}

// call is a call as the log has it.
type call struct {
	ID    string
	Name  string
	At    float64        // when it began
	Input map[string]any // long texts are cut, but for a command
}

func (c call) command() string {
	res, _ := c.Input["command"].(string)
	return res
}

// pending is the call as the hub knows it. Another tool can have a field of that name too, which is no shell command.
func (c call) pending() agents.Call {
	res := agents.Call{ID: c.ID, At: c.At}
	switch c.Name {
	case toolBash:
		res.Command = c.command()
	case toolAgent:
		res.About = "An agent that Claude started asks this."
	case toolPlan:
		res.About, res.Asks = "Claude wrote a plan and asks whether to start on it.", planAsks
	}
	return res
}

// call is the input as a call has it, with long texts cut but for a command, which is shown and searched whole.
func (in input) call(id, name string) *call {
	res := &call{ID: id, Name: name, Input: map[string]any{}}
	if len(in) == 0 {
		return res
	}
	if err := json.Unmarshal(in, &res.Input); err != nil {
		res.Input = map[string]any{}
	}
	if name == toolAsk {
		return res
	}
	for key, value := range res.Input {
		if key != "command" {
			res.Input[key] = shorter(value)
		}
	}
	return res
}

// shorter cuts every text in a value.
func shorter(value any) any {
	switch v := value.(type) {
	case string:
		if len(v) <= valueMax {
			return v
		}
		if r := []rune(v); len(r) > valueMax {
			// a slice of the old text would keep all of it in memory
			return string(r[:valueMax])
		}
		return v
	case []any:
		for i := range v {
			v[i] = shorter(v[i])
		}
	case map[string]any:
		for key := range v {
			v[key] = shorter(v[key])
		}
	}
	return value
}

// stamp is a time in seconds since 1970, 0 when it is not known.
type stamp float64

// UnmarshalJSON reads an ISO time or a number of seconds.
func (s *stamp) UnmarshalJSON(data []byte) error {
	*s = 0
	if len(data) == 0 {
		return nil
	}
	if data[0] != '"' {
		var seconds float64
		if err := json.Unmarshal(data, &seconds); err == nil {
			*s = stamp(seconds)
		}
		return nil
	}
	if at, err := time.Parse(time.RFC3339Nano, strings.Trim(string(data), `"`)); err == nil {
		*s = stamp(float64(at.UnixMicro()) / 1e6)
	}
	return nil
}

// decode reads a line into v, and says whether it holds a whole object. A value of an unexpected type is left out,
// so that a changed key of Claude Code loses no more than itself.
func decode(line []byte, v any) bool {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return false
	}
	return lenient(line, v)
}

// lenient reads data into v and leaves out what has an unexpected type.
func lenient(data []byte, v any) bool {
	err := json.Unmarshal(data, v)
	return err == nil || onlyTypes(err)
}

func onlyTypes(err error) bool {
	var wrong *json.UnmarshalTypeError
	return errors.As(err, &wrong)
}
