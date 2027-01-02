package claude

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/claude/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

var asked = agents.Prompt{Text: "the prompt", Input: []byte(`{"b":2}`), Schema: "{}", Model: "small", Limit: time.Minute}

func prints(out string) *mocks.RunnerMock {
	return &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return []byte(out), nil }}
}

func TestHeadless_AnswersWithoutToolsOrSettingsOfTheUser(t *testing.T) {
	for name, tc := range map[string]struct{ schema, out, want string }{
		"JSON":   {"{}", "a warning\n" + `{"type":"result","result":"","structured_output":{"a":1}}`, `{"a":1}`},
		"a text": {"", `{"type":"result","result":" fine"}`, " fine"},
	} {
		t.Run(name, func(t *testing.T) {
			run, p := prints(tc.out), asked
			p.Schema = tc.schema
			command := proc.Model{Line: "my-claude --first", Env: []string{"OWN=1"}}
			said, err := Headless{Run: run, Command: command}.Ask(t.Context(), p)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(said))
			require.Len(t, run.RunCalls(), 1)
			args := []string{"-p", "--safe-mode", "--effort", "low", "--tools", "", "--no-session-persistence", "--system-prompt", "the prompt", "--output-format", "json"}
			if tc.schema != "" {
				args = append(args, "--json-schema", "{}")
			}
			assert.Equal(t, proc.Command{Model: command, Args: append(args, "--model", "small"), Input: p.Input, Limit: time.Minute}, run.RunCalls()[0].Cmd)
		})
	}
	run := prints(`{"result":"x"}`)
	_, err := Headless{Run: run, Command: proc.Model{Line: "claude"}}.Ask(t.Context(), agents.Prompt{Text: "x"})
	require.NoError(t, err)
	assert.NotContains(t, run.RunCalls()[0].Cmd.Args, "--model")
}

func TestHeadless_WithoutAnAnswerItFailsAndQuotesNothing(t *testing.T) {
	for _, out := range []string{"", "Execution error", `{"result":"a secret"}`, `{"is_error":true,"structured_output":{"a":1}}`, `{"structured_output":null}`} {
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

func TestHeadless_ATextThatCannotBeReadIsAFailure(t *testing.T) {
	for _, out := range []string{"", "x", `{"result":null}`, `{"is_error":true,"result":"a secret"}`} {
		_, err := Headless{Run: prints(out), Command: proc.Model{Line: "x"}}.Ask(t.Context(), agents.Prompt{Text: "the prompt"})
		require.Error(t, err, out)
		assert.NotContains(t, err.Error(), "secret")
	}
}
