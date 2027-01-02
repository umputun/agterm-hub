package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/proc"
)

const agentLimit = 3 * time.Minute

// agent is a headless Claude, codex or Antigravity on the user's own account. It gets no tools and answers by a schema.
type agent struct {
	run     Runner
	name    string
	command proc.Model
	model   string // "" for its default
	prompt  string
	schema  string
}

func (a agent) goesBy() string {
	return strings.Join([]string{a.name, a.model, a.prompt, a.schema}, "\x00")
}

func (a agent) ask(ctx context.Context, payload []byte) (json.RawMessage, error) {
	if a.command.Line == "" {
		return nil, fmt.Errorf("no command is set for %s", a.name)
	}
	// it lists all files of the folder it starts in, which for the shared temporary one takes seconds
	folder, err := os.MkdirTemp("", "agterm-hub-judge-")
	if err != nil {
		return nil, fmt.Errorf("make a folder for the judge: %w", err)
	}
	defer func() { _ = os.RemoveAll(folder) }()

	args, input, err := a.claude(), payload, error(nil)
	switch a.name {
	case judgeCodex:
		args, err = a.codex(folder)
	case judgeAgy:
		args = a.agy()
		input, err = a.message(payload)
	}
	if err != nil {
		return nil, err
	}
	out, err := a.run.Run(ctx, proc.Command{Model: a.command, Args: args, Dir: folder, Input: input, Limit: agentLimit})
	if err != nil {
		return nil, fmt.Errorf("run %s: %w", a.name, err)
	}
	// what it printed can quote a private item, so it is never part of an error
	said := lastJSON(out, agentLine.answer)
	if said == nil {
		return nil, errors.New("it gave no answer")
	}
	return said, nil
}

// claude in safe mode has no hooks, plugins, MCP servers and CLAUDE.md.
func (a agent) claude() []string {
	args := []string{"-p", "--safe-mode", "--effort", "low", "--tools", "", "--no-session-persistence", "--system-prompt", a.prompt,
		"--output-format", "json", "--json-schema", a.schema}
	return a.withModel(args, "--model")
}

func (a agent) codex(folder string) ([]string, error) {
	file := filepath.Join(folder, "schema.json")
	if err := os.WriteFile(file, []byte(a.schema), 0o600); err != nil {
		return nil, fmt.Errorf("write the schema: %w", err)
	}
	args := []string{"exec", "--ephemeral", "--ignore-user-config", "--skip-git-repo-check", "--json", "--sandbox", "read-only",
		"--disable", "shell_tool", "--disable", "unified_exec", "--disable", "multi_agent", "--disable", "apps",
		"--disable", "plugins", "-c", `web_search="disabled"`, "-c", `model_reasoning_effort="low"`,
		"--output-schema", file, "-C", folder}
	return append(a.withModel(args, "-m"), a.prompt), nil
}

// noTools denies all that Antigravity has a rule for. It has none for its web search, whose words go to Google, which
// gets the item from the judge itself.
const noTools = `{"permissions":{"deny":["command(*)","read_file(*)","write_file(*)","read_url(*)","execute_url(*)","download_url(*)","mcp(*)"]}}`

func (a agent) agy() []string {
	args := []string{"--print=", "--input-format", "stream-json", "--output-format", "stream-json", "--disable-slash-commands", "--sandbox",
		"--settings", noTools, "--effort", "low", "--json-schema", a.schema}
	return a.withModel(args, "--model")
}

// message is the one line of JSON Antigravity reads; a plain text on its input it leaves alone.
func (a agent) message(payload []byte) ([]byte, error) {
	type said struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	line, err := json.Marshal(struct {
		Event   string `json:"event"`
		Message said   `json:"message"`
	}{"user", said{"user", a.prompt + "\n\nThe input as JSON:\n" + string(payload)}})
	if err != nil {
		return nil, fmt.Errorf("write the text for the judge: %w", err)
	}
	return append(line, '\n'), nil
}

func (a agent) withModel(args []string, flag string) []string {
	if a.model == "" {
		return args
	}
	return append(args, flag, a.model)
}

// agentLine is a line of what one of them prints, with the answer where each has it.
type agentLine struct {
	Failed bool            `json:"is_error"`
	Answer json.RawMessage `json:"structured_output"` // claude
	Type   string          `json:"type"`
	Item   struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"` // codex
	Result json.RawMessage `json:"result"` // agy, while that of claude is a text
}

func (l agentLine) answer() json.RawMessage {
	if l.Failed {
		return nil
	}
	if l.Type == "item.completed" && l.Item.Type == "agent_message" {
		return json.RawMessage(l.Item.Text)
	}
	if len(l.Answer) > 0 {
		return l.Answer
	}
	var result struct {
		Answer json.RawMessage `json:"structured_output"`
	}
	if json.Unmarshal(l.Result, &result) != nil {
		return nil
	}
	return result.Answer
}
