// Package agy asks Antigravity one question and reads the answer.
//
// Headless runs its program once, without a terminal, and gives the last answer in JSON that it printed. Every tool is
// refused but its web search, which it has no rule against.
//
// It exists because the user can pick who judges the items of a forge, and this is one of the choices. app/hub makes a
// Headless from the command in the settings and hands it to forge. Antigravity works on no tasks here, so it is no
// agents.Agent, and what its dialogs look like in a pane beside a task is known to agents/screen.
package agy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/proc"
)

//go:generate moq -out mocks/runner.go -pkg mocks -skip-ensure -fmt goimports . Runner

// noTools denies all that Antigravity has a rule for. It has none for its web search, whose words go to Google, which
// gets the input from the question itself.
const noTools = `{"permissions":{"deny":["command(*)","read_file(*)","write_file(*)","read_url(*)","execute_url(*)","download_url(*)","mcp(*)"]}}`

// Runner runs Antigravity to its end and gives what it printed. A proc.Exec is one.
type Runner interface {
	Run(ctx context.Context, cmd proc.Command) ([]byte, error)
}

// Headless is an Antigravity that answers one question and ends.
type Headless struct {
	Run     Runner
	Command proc.Model
}

// line is one of what it prints.
type line struct {
	Failed bool            `json:"is_error"`
	Result json.RawMessage `json:"result"`
}

func (l line) answer() json.RawMessage {
	var result struct {
		Answer json.RawMessage `json:"structured_output"`
	}
	if l.Failed || json.Unmarshal(l.Result, &result) != nil {
		return nil
	}
	return result.Answer
}

// Ask gives the answer as JSON by the schema of the prompt, which has to have one. No error quotes what Antigravity said.
func (h Headless) Ask(ctx context.Context, p agents.Prompt) ([]byte, error) {
	if h.Command.Line == "" {
		return nil, errors.New("no command is set for agy")
	}
	input, err := message(p)
	if err != nil {
		return nil, err
	}
	args := []string{"--print=", "--input-format", "stream-json", "--output-format", "stream-json", "--disable-slash-commands", "--sandbox",
		"--settings", noTools, "--effort", "low", "--json-schema", p.Schema}
	if p.Model != "" {
		args = append(args, "--model", p.Model)
	}
	out, err := h.Run.Run(ctx, proc.Command{Model: h.Command, Args: args, Input: input, Limit: p.Limit})
	if err != nil {
		return nil, fmt.Errorf("run agy: %w", err)
	}
	said := agents.LastJSON(out, line.answer)
	if said == nil {
		return nil, errors.New("agy gave no answer")
	}
	return said, nil
}

// message is the one line of JSON it reads; a plain text on its input it leaves alone.
func message(p agents.Prompt) ([]byte, error) {
	type said struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	res, err := json.Marshal(struct {
		Event   string `json:"event"`
		Message said   `json:"message"`
	}{"user", said{"user", p.Text + "\n\nThe input as JSON:\n" + string(p.Input)}})
	if err != nil {
		return nil, fmt.Errorf("write the text for agy: %w", err)
	}
	return append(res, '\n'), nil
}
