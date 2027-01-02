package agy

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/agy/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

var asked = agents.Prompt{Text: "the prompt", Input: []byte(`{"b":2}`), Schema: "{}", Model: "small", Limit: time.Minute}

func prints(out string) *mocks.RunnerMock {
	return &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return []byte(out), nil }}
}

func TestHeadless_AnswersWithoutTools(t *testing.T) {
	run := prints(`{"event":"init"}` + "\n" + `{"event":"result","result":{"structured_output":{"a":1}}}` + "\n")
	command := proc.Model{Line: "my-agy --first", Env: []string{"OWN=1"}}
	said, err := Headless{Run: run, Command: command}.Ask(t.Context(), asked)
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":1}`, string(said))
	require.Len(t, run.RunCalls(), 1)
	ran := run.RunCalls()[0].Cmd
	assert.Equal(t, command, ran.Model)
	assert.Empty(t, ran.Dir)
	assert.Subset(t, ran.Args, []string{"--sandbox", "--settings", noTools, "--json-schema", "{}", "--model", "small"})
	assert.Equal(t, 1, bytes.Count(ran.Input, []byte("\n")))
	assert.JSONEq(t, `{"event":"user","message":{"role":"user","content":"the prompt\n\nThe input as JSON:\n{\"b\":2}"}}`, string(ran.Input))
}

func TestHeadless_WithoutAnAnswerItFailsAndQuotesNothing(t *testing.T) {
	for _, out := range []string{"", "Execution error", `{"result":{"text":"a secret"}}`, `{"is_error":true,"result":{"structured_output":{"a":1}}}`, `{"result":{"structured_output":null}}`} {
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
