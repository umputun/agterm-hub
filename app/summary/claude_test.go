package summary

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/summary/mocks"
)

func TestClaude_AsksWithoutToolsOrSettingsOfTheUser(t *testing.T) {
	runner := &mocks.RunnerMock{RunFunc: says(" fine \n")}
	got, err := claude{runner: runner, texts: prompts()}.ask(t.Context(), *on(), ReviewText, map[string]string{"text": "a < b"}, 100)
	require.NoError(t, err)
	assert.Equal(t, "fine", got)

	require.Len(t, runner.RunCalls(), 1)
	call := runner.RunCalls()[0]
	assert.Equal(t, on().Claude, call.Cmd.Model)
	assert.Equal(t, callTime, call.Cmd.Limit)
	assert.Empty(t, call.Cmd.Dir)
	assert.Contains(t, call.Cmd.Args, "-p")
	assert.Contains(t, call.Cmd.Args, "--safe-mode")
	assert.Contains(t, call.Cmd.Args, "--no-session-persistence")
	for flag, want := range map[string]string{"--tools": "", "--model": "sonnet", "--effort": "low", "--output-format": "json", "--system-prompt": "prompt of " + ReviewText} {
		i := slices.Index(call.Cmd.Args, flag)
		require.GreaterOrEqual(t, i, 0, flag)
		assert.Equal(t, want, call.Cmd.Args[i+1])
	}
	assert.Contains(t, string(call.Cmd.Input), "a < b")
}

func TestClaude_NoModelIsTheDefaultOfTheCommand(t *testing.T) {
	assert.NotContains(t, headless("prompt", ""), "--model")
}

func TestClaude_WhatCannotBeReadIsAFailure(t *testing.T) {
	for name, tt := range map[string]struct {
		out string
		err error
	}{
		"no claude": {"", errors.New("not found")},
		"no JSON":   {"x", nil},
		"no text":   {`{"result": null}`, nil},
		"an error":  {`{"is_error": true, "result": "limit reached"}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return []byte(tt.out), tt.err }}
			_, err := claude{runner: runner, texts: prompts()}.ask(t.Context(), *on(), ReviewText, nil, 100)
			assert.Error(t, err)
		})
	}
}

func TestClaude_WithoutAPromptNothingIsAsked(t *testing.T) {
	for name, text := range map[string]func(string) (string, error){
		"it cannot be read": func(string) (string, error) { return "", errors.New("no such text") },
		"it is empty":       func(string) (string, error) { return " \n", nil },
	} {
		t.Run(name, func(t *testing.T) {
			runner := &mocks.RunnerMock{RunFunc: says("x")}
			_, err := claude{runner: runner, texts: &mocks.TextsMock{TextFunc: text}}.ask(t.Context(), *on(), ReviewText, nil, 100)
			require.Error(t, err)
			assert.Empty(t, runner.RunCalls())
		})
	}
}

func TestClaude_WithoutACommandNothingIsAsked(t *testing.T) {
	runner := &mocks.RunnerMock{RunFunc: says("x")}
	_, err := claude{runner: runner, texts: prompts()}.ask(t.Context(), Settings{On: true}, ReviewText, nil, 100)
	require.Error(t, err)
	assert.Empty(t, runner.RunCalls())
}

func TestCutTo_CutsBetweenWords(t *testing.T) {
	assert.Equal(t, "short", cutTo("short", 10))
	assert.Equal(t, "one two\u2026", cutTo("one two three", 10))
	assert.Equal(t, strings.Repeat("é", 10)+"\u2026", cutTo(strings.Repeat("é", 20), 10))
}
