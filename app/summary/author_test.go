package summary

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/summary/mocks"
)

func asks(asker Asker) Settings { return Settings{On: true, Asker: asker, Model: "sonnet"} }

func TestAuthor_AsksForAText(t *testing.T) {
	asker := &mocks.AskerMock{AskFunc: says(" fine \n")}
	got, err := author{texts: prompts()}.ask(t.Context(), asks(asker), ReviewText, map[string]string{"text": "a < b"}, 100)
	require.NoError(t, err)
	assert.Equal(t, "fine", got)
	require.Len(t, asker.AskCalls(), 1)
	assert.Equal(t, agents.Prompt{Text: "prompt of " + ReviewText, Input: []byte("{\"text\":\"a < b\"}\n"), Model: "sonnet", Limit: callTime}, asker.AskCalls()[0].P)
}

func TestAuthor_AnAgentThatFailedGivesNoText(t *testing.T) {
	asker := &mocks.AskerMock{AskFunc: func(context.Context, agents.Prompt) ([]byte, error) { return nil, errors.New("not found") }}
	_, err := author{texts: prompts()}.ask(t.Context(), asks(asker), ReviewText, nil, 100)
	require.Error(t, err)
}

func TestAuthor_WithoutAPromptNothingIsAsked(t *testing.T) {
	for name, text := range map[string]func(string) (string, error){
		"it cannot be read": func(string) (string, error) { return "", errors.New("no such text") },
		"it is empty":       func(string) (string, error) { return " \n", nil },
	} {
		t.Run(name, func(t *testing.T) {
			asker := &mocks.AskerMock{}
			_, err := author{texts: &mocks.TextsMock{TextFunc: text}}.ask(t.Context(), asks(asker), ReviewText, nil, 100)
			require.Error(t, err)
			assert.Empty(t, asker.AskCalls())
		})
	}
}

func TestCutTo_CutsBetweenWords(t *testing.T) {
	assert.Equal(t, "short", cutTo("short", 10))
	assert.Equal(t, "one two\u2026", cutTo("one two three", 10))
	assert.Equal(t, strings.Repeat("é", 10)+"\u2026", cutTo(strings.Repeat("é", 20), 10))
}
