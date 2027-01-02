package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/codex/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

var asked = agents.Prompt{Text: "the prompt", Input: []byte(`{"b":2}`), Schema: "{}", Model: "small", Limit: time.Minute}

func prints(out string) *mocks.RunnerMock {
	return &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return []byte(out), nil }}
}

func TestHeadless_AnswersWithoutToolsInAFolderWithItsSchemaAlone(t *testing.T) {
	var ran proc.Command
	run := &mocks.RunnerMock{RunFunc: func(_ context.Context, cmd proc.Command) ([]byte, error) {
		ran = cmd
		files, err := os.ReadDir(cmd.Dir)
		require.NoError(t, err)
		require.Len(t, files, 1)
		schema, err := os.ReadFile(filepath.Join(cmd.Dir, files[0].Name()))
		require.NoError(t, err)
		assert.Equal(t, "{}", string(schema))
		assert.Contains(t, cmd.Args, filepath.Join(cmd.Dir, files[0].Name()))
		return []byte(`{"type":"thread.started"}` + "\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"{\"a\":1}"}}` + "\n"), nil
	}}
	command := proc.Model{Line: "my-codex --first", Env: []string{"OWN=1"}}
	said, err := Headless{Run: run, Command: command}.Ask(t.Context(), asked)
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":1}`, string(said))
	assert.Equal(t, command, ran.Model)
	assert.Subset(t, ran.Args, []string{"exec", "--ephemeral", "read-only", "shell_tool", "unified_exec", "apps", `web_search="disabled"`, "-m", "small"})
	assert.Equal(t, "the prompt", ran.Args[len(ran.Args)-1])
	assert.Equal(t, asked.Input, ran.Input)
	assert.NoDirExists(t, ran.Dir)
}

func TestHeadless_WithoutAnAnswerItFailsAndQuotesNothing(t *testing.T) {
	for _, out := range []string{"", "Execution error", `{"type":"item.completed","item":{"type":"reasoning","text":"{}"}}`, `{"type":"item.completed","item":{"type":"agent_message","text":"a secret"}}`} {
		_, err := Headless{Run: prints(out), Command: proc.Model{Line: "x"}}.Ask(t.Context(), asked)
		require.Error(t, err, out)
		assert.NotContains(t, err.Error(), "secret")
	}
	down := errors.New("down")
	run := &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return nil, down }}
	_, err := Headless{Run: run, Command: proc.Model{Line: "x"}}.Ask(t.Context(), asked)
	require.ErrorIs(t, err, down)
}

func TestHeadless_WithoutACommandNothingRuns(t *testing.T) {
	run := &mocks.RunnerMock{}
	_, err := Headless{Run: run}.Ask(t.Context(), asked)
	require.Error(t, err)
	assert.Empty(t, run.RunCalls())
}
