// Package local asks a model on a server of the user one question and reads the answer.
//
// Headless sends the question to a server with the API of OpenAI, as oMLX, LM Studio and llama.cpp have it, and gives
// the JSON it answered with. The request has no tools.
//
// It exists for a user whose private threads and chats are not to go to a company. app/hub makes a Headless from
// the settings and decides who is asked when the server is down, which ErrDown says. Which address is allowed is for
// config to check.
package local

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
)

// ErrDown is that of a server that cannot be reached, does not answer in time or has no room for the model now.
var ErrDown = errors.New("the local model cannot be reached")

const (
	reachLimit = 3 * time.Second
	askLimit   = time.Minute // a big model is loaded in some seconds
	answerSize = 4 << 20
)

// client takes the question nowhere but to the address of the settings: through no proxy and after no redirect. It is one
// for all, since two settings with a client of their own would never be equal.
var client = &http.Client{
	Transport: &http.Transport{
		DialContext:     (&net.Dialer{Timeout: reachLimit}).DialContext,
		IdleConnTimeout: time.Minute,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Headless is a model that answers one question.
type Headless struct {
	URL     string // of the API, such as http://127.0.0.1:8000/v1
	KeyFile string // "" for a server that wants no key
	Home    string // for a KeyFile that starts with ~/
}

type request struct {
	Model       string          `json:"model"`
	Messages    []message       `json:"messages"`
	Temperature float64         `json:"temperature"`
	Format      format          `json:"response_format"`
	Template    map[string]bool `json:"chat_template_kwargs"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type format struct {
	Type   string `json:"type"`
	Schema schema `json:"json_schema"`
}

type schema struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

// Ask gives the answer as JSON by the schema of the prompt, which has to have one. No error quotes what the server said.
func (h Headless) Ask(ctx context.Context, p agents.Prompt) ([]byte, error) {
	if h.URL == "" || p.Model == "" {
		return nil, errors.New("no address or no model is set for the local model")
	}
	key, err := h.key()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(request{
		Model:    p.Model,
		Messages: []message{{Role: "system", Content: p.Text}, {Role: "user", Content: string(p.Input)}},
		Format:   format{Type: "json_schema", Schema: schema{Name: "answer", Strict: true, Schema: json.RawMessage(p.Schema)}},
		// a model that thinks first takes ten times as long. A server that does not know the switch ignores it
		Template: map[string]bool{"enable_thinking": false},
	})
	if err != nil {
		return nil, fmt.Errorf("write a question for the local model: %w", err)
	}
	data, err := h.post(ctx, body, key)
	if err != nil {
		return nil, err
	}
	var said struct {
		Choices []struct {
			Message message `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &said) != nil || len(said.Choices) == 0 || !json.Valid([]byte(said.Choices[0].Message.Content)) {
		return nil, errors.New("the local model gave no answer")
	}
	return []byte(said.Choices[0].Message.Content), nil
}

func (h Headless) post(ctx context.Context, body []byte, key string) ([]byte, error) {
	limited, cancel := context.WithTimeout(ctx, askLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(limited, http.MethodPost, strings.TrimRight(h.URL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("ask the local model: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, unanswered(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusInternalServerError {
		return nil, fmt.Errorf("%w: it answered %d", ErrDown, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the local model answered %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, answerSize))
	if err != nil {
		return nil, unanswered(ctx, err)
	}
	return data, nil
}

// unanswered is ErrDown, but for a check that was stopped: then nobody else is to be asked.
func unanswered(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("ask the local model: %w", ctx.Err())
	}
	return fmt.Errorf("%w: %w", ErrDown, err)
}

func (h Headless) key() (string, error) {
	if h.KeyFile == "" {
		return "", nil
	}
	file := h.KeyFile
	if rest, ok := strings.CutPrefix(file, "~/"); ok {
		file = filepath.Join(h.Home, rest)
	}
	data, err := os.ReadFile(file) //nolint:gosec // the user names it in the settings
	if err != nil {
		return "", fmt.Errorf("read the key of the local model: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}
