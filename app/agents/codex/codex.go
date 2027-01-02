// Package codex asks Codex one question and reads the answer.
//
// Headless runs its program once, without a terminal and without tools, and gives the last answer in JSON that it
// printed.
//
// It exists because the user can pick who judges the items of a forge, and this is one of the choices. app/hub makes a
// Headless from the command in the settings and hands it to forge. Codex works on no tasks here, so it is no
// agents.Agent, and what its dialogs look like in a pane beside a task is known to agents/screen.
package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/proc"
)

//go:generate moq -out mocks/runner.go -pkg mocks -skip-ensure -fmt goimports . Runner

// Runner runs Codex to its end and gives what it printed. A proc.Exec is one.
type Runner interface {
	Run(ctx context.Context, cmd proc.Command) ([]byte, error)
}

// Headless is a Codex that answers one question and ends.
type Headless struct {
	Run     Runner
	Command proc.Model
}

// line is one of what it prints.
type line struct {
	Type string `json:"type"`
	Item struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`
}

func (l line) answer() json.RawMessage {
	if l.Type != "item.completed" || l.Item.Type != "agent_message" {
		return nil
	}
	return json.RawMessage(l.Item.Text)
}

// Ask gives the answer as JSON by the schema of the prompt, which has to have one. No error quotes what Codex said.
func (h Headless) Ask(ctx context.Context, p agents.Prompt) ([]byte, error) {
	if h.Command.Line == "" {
		return nil, errors.New("no command is set for codex")
	}
	// it takes the schema from a file, and its folder is the one it works in
	folder, err := os.MkdirTemp("", "agterm-hub-codex-")
	if err != nil {
		return nil, fmt.Errorf("make a folder for codex: %w", err)
	}
	defer func() { _ = os.RemoveAll(folder) }()
	schema := filepath.Join(folder, "schema.json")
	if err = os.WriteFile(schema, []byte(p.Schema), 0o600); err != nil {
		return nil, fmt.Errorf("write the schema: %w", err)
	}
	args := []string{"exec", "--ephemeral", "--ignore-user-config", "--skip-git-repo-check", "--json", "--sandbox", "read-only",
		"--disable", "shell_tool", "--disable", "unified_exec", "--disable", "multi_agent", "--disable", "apps",
		"--disable", "plugins", "-c", `web_search="disabled"`, "-c", `model_reasoning_effort="low"`,
		"--output-schema", schema, "-C", folder}
	if p.Model != "" {
		args = append(args, "-m", p.Model)
	}
	out, err := h.Run.Run(ctx, proc.Command{
		Model: h.Command,
		Args:  append(args, p.Text),
		Dir:   folder,
		Input: p.Input,
		Limit: p.Limit,
	})
	if err != nil {
		return nil, fmt.Errorf("run codex: %w", err)
	}
	said := agents.LastJSON(out, line.answer)
	if said == nil {
		return nil, errors.New("codex gave no answer")
	}
	return said, nil
}
