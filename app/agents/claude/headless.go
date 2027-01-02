package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/proc"
)

//go:generate moq -out mocks/runner.go -pkg mocks -skip-ensure -fmt goimports . Runner

// Runner runs Claude Code to its end and gives what it printed. A proc.Exec is one.
type Runner interface {
	Run(ctx context.Context, cmd proc.Command) ([]byte, error)
}

// Headless is a Claude Code that answers one question and ends.
type Headless struct {
	Run     Runner
	Command proc.Model
}

// reply is what it prints at its end.
type reply struct {
	Failed bool            `json:"is_error"`
	Text   *string         `json:"result"`
	Answer json.RawMessage `json:"structured_output"`
}

// Ask gives the answer: JSON for a prompt with a schema, else a text. No error quotes what Claude said.
func (h Headless) Ask(ctx context.Context, p agents.Prompt) ([]byte, error) {
	if h.Command.Line == "" {
		return nil, errors.New("no command is set for claude")
	}
	// safe mode drops hooks, plugins, MCP and CLAUDE.md
	args := []string{"-p", "--safe-mode", "--effort", "low", "--tools", "", "--no-session-persistence", "--system-prompt", p.Text, "--output-format", "json"}
	if p.Schema != "" {
		args = append(args, "--json-schema", p.Schema)
	}
	if p.Model != "" {
		args = append(args, "--model", p.Model)
	}
	out, err := h.Run.Run(ctx, proc.Command{Model: h.Command, Args: args, Input: p.Input, Limit: p.Limit})
	if err != nil {
		return nil, fmt.Errorf("run claude: %w", err)
	}
	if p.Schema == "" {
		return textIn(out)
	}
	said := agents.LastJSON(out, func(r reply) json.RawMessage {
		if r.Failed {
			return nil
		}
		return r.Answer
	})
	if said == nil {
		return nil, errors.New("claude gave no answer")
	}
	return said, nil
}

func textIn(out []byte) ([]byte, error) {
	var r reply
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, fmt.Errorf("read the reply of claude: %w", err)
	}
	if r.Failed {
		return nil, errors.New("claude reported an error")
	}
	if r.Text == nil {
		return nil, errors.New("the reply of claude has no text")
	}
	return []byte(*r.Text), nil
}
