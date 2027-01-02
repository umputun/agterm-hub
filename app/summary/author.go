package summary

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/umputun/agterm-hub/app/agents"
)

const callTime = 20 * time.Second

// errOff is a call that was not made, since the user turned these texts off meanwhile.
var errOff = errors.New("turned off")

//go:generate moq -out mocks/asker.go -pkg mocks -skip-ensure -fmt goimports . Asker
//go:generate moq -out mocks/texts.go -pkg mocks -skip-ensure -fmt goimports . Texts

// Asker is an agent that answers one question without tools.
type Asker interface {
	// Ask gives the answer as a text, for a prompt without a schema.
	Ask(ctx context.Context, p agents.Prompt) ([]byte, error)
}

// author has an agent answer one prompt about a payload.
type author struct {
	texts Texts
}

// ask has the agent answer the prompt of that name about an input, in one line of at most size runes.
func (a author) ask(ctx context.Context, s Settings, name string, input any, size int) (string, error) {
	if !s.On {
		return "", errOff
	}
	prompt, err := a.texts.Text(name)
	if err != nil {
		return "", fmt.Errorf("read the prompt: %w", err)
	}
	if prompt = strings.TrimSpace(prompt); prompt == "" {
		return "", errors.New("the prompt is empty")
	}
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err = enc.Encode(input); err != nil {
		return "", fmt.Errorf("encode the input: %w", err)
	}
	reply, err := s.Asker.Ask(ctx, agents.Prompt{Text: prompt, Input: data.Bytes(), Model: s.Model, Limit: callTime})
	if err != nil {
		return "", fmt.Errorf("ask for a text: %w", err)
	}
	return cutTo(strings.Join(strings.Fields(strings.ReplaceAll(string(reply), "`", "")), " "), size), nil
}

// cutTo shortens a text to a number of runes, at the end of a word where it has one.
func cutTo(text string, size int) string {
	if utf8.RuneCountInString(text) <= size {
		return text
	}
	res := head(text, size)
	if i := strings.LastIndexFunc(res, unicode.IsSpace); i >= 0 {
		res = strings.TrimRightFunc(res[:i], unicode.IsSpace)
	}
	return res + "\u2026"
}
