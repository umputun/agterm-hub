package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/umputun/agterm-hub/app/proc"
)

//go:generate moq -out mocks/runner.go -pkg mocks -skip-ensure -fmt goimports . Runner

// Runner runs a command to its end and gives what it printed. A proc.Exec is one.
type Runner interface {
	Run(ctx context.Context, cmd proc.Command) ([]byte, error)
}

// Prompt is one question to an agent that answers once and ends, with its tools off as far as it lets them be: others can
// have written the input.
type Prompt struct {
	Text   string
	Input  []byte
	Schema string // of the JSON it answers with, "" for a text
	Model  string // "" for the default of the agent
	Limit  time.Duration
}

// LastJSON is the last line of a stream of JSON that fn takes something from, nil for none.
func LastJSON[T any](out []byte, fn func(line T) json.RawMessage) json.RawMessage {
	var res json.RawMessage
	for line := range bytes.Lines(out) {
		var event T
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		if said := bytes.TrimSpace(fn(event)); len(said) > 0 && !bytes.Equal(said, []byte("null")) && json.Valid(said) {
			res = said
		}
	}
	return res
}
