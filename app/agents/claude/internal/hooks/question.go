package hooks

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/claude/internal/transcript"
)

type held struct {
	agents.Pending
	input  json.RawMessage
	answer chan picked   // has room for the one answer
	over   chan struct{} // closed when the question ends without an answer from here
	left   chan struct{} // closed when its hook ended without taking one
}

// picked is an answer on its way, and what says whether the session got it.
type picked struct {
	decision string
	got      chan bool
}

// Asked is the question the Claude of a conversation is about to ask, nil for none. It is here before its dialog is
// drawn, and also when no hook holds it.
func (b *Broker) Asked(conversation string) *transcript.Asked {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.of(conversation)
	if p == nil || p.Asked == nil {
		return nil
	}
	return new(*p.Asked)
}

// Pending is the question of a conversation that a hook holds.
func (b *Broker) Pending(conversation string) (agents.Pending, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.of(conversation)
	if p == nil || p.held == nil {
		return agents.Pending{}, false
	}
	return p.held.Pending, true
}

// Drop lets go of a held question that is known to be over by other means, such as the log.
func (b *Broker) Drop(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.holding(id); p != nil {
		p.letGo()
	}
}

// Answer answers a held question, with one answer for each of its questions in their order. It returns once the session has the answer, and with agents.ErrNotHeld when it will not get it.
func (b *Broker) Answer(id string, answers []agents.Answer) error {
	b.mu.Lock()
	p := b.holding(id)
	if p == nil {
		b.mu.Unlock()
		return agents.ErrNotHeld
	}
	h := p.held
	decision, err := h.decision(answers)
	if err != nil {
		b.mu.Unlock()
		return err
	}
	// an answer goes out once
	p.held = nil
	b.mu.Unlock()

	a := picked{decision: decision, got: make(chan bool, 1)}
	h.answer <- a
	select {
	case got := <-a.got:
		if got {
			return nil
		}
	case <-h.left:
	}
	return agents.ErrNotHeld
}

func (b *Broker) holding(id string) *pane {
	for _, p := range b.panes {
		if p.held != nil && p.held.ID == id {
			return p
		}
	}
	return nil
}

// hold keeps the hook of a question dialog until there is an answer from here or the question is over. No hook tells of
// an answer in the terminal, only the next event of the session does.
func (b *Broker) hold(ctx context.Context, e Event, in payload) (reply Reply, settle func(got bool)) {
	questions := transcript.Questions(in.Input)
	h := &held{
		At:        e.At,
		Questions: questions,
		input:     in.Input,
		answer:    make(chan picked, 1),
		over:      make(chan struct{}),
		left:      make(chan struct{}),
	}
	if len(in.Input) > textMax || !answerable(questions) {
		return Reply{}, nil
	}
	b.mu.Lock()
	p := b.panes[e.PaneID]
	now := b.now()
	// it can be over already, or a newer one is held
	if p == nil || p.Conversation != in.Conversation || before(e.At, p.Over, now) || p.held != nil && before(e.At, p.held.At, now) {
		b.mu.Unlock()
		return Reply{}, nil
	}
	p.letGo()
	p.held = h
	p.named()
	h.ID = cmp.Or(h.Call, rand.Text())
	b.mu.Unlock()

	select {
	case a := <-h.answer:
		return Reply{Stdout: a.decision}, func(got bool) { a.got <- got }
	case <-h.over:
	case <-ctx.Done():
	}
	b.mu.Lock()
	if p.held == h {
		p.held = nil
	}
	b.mu.Unlock()
	close(h.left)
	return Reply{}, nil
}

// named gives a held question the id of its call, which only the hook before its dialog knows. That one can come last,
// when an answer is on its way already, so the question keeps its own id.
func (p *pane) named() {
	if p.held != nil && p.Asked != nil && p.Asked.At <= p.held.At && slices.EqualFunc(transcript.Questions(p.Asked.Input), p.held.Questions, sameText) {
		p.held.Call = p.Asked.ID
	}
}

func sameText(a, b agents.Question) bool { return a.Text == b.Text }

// answerable tells whether each question can get an answer of its own: Claude Code takes them by the words of the
// question, so of two alike only the terminal can tell which is which.
func answerable(questions []agents.Question) bool {
	seen := map[string]bool{}
	for _, q := range questions {
		if seen[q.Text] {
			return false
		}
		seen[q.Text] = true
	}
	return len(questions) > 0
}

// decision is what the hook prints for an answer: the input of the call as it was, with the answers in it. Claude Code
// takes several picks as one text with ", " between them.
func (h *held) decision(answers []agents.Answer) (string, error) {
	if len(answers) != len(h.Questions) {
		return "", fmt.Errorf("%d answers to %d questions", len(answers), len(h.Questions))
	}
	texts := make(map[string]string, len(answers))
	for i, q := range h.Questions {
		var parts []string
		for _, c := range answers[i].Choices {
			if c < 0 || c >= len(q.Options) {
				return "", fmt.Errorf("%q has no option %d", q.Text, c)
			}
			parts = append(parts, q.Options[c].Label)
		}
		if answers[i].Text != "" {
			parts = append(parts, answers[i].Text)
		}
		if texts[q.Text] = strings.Join(parts, ", "); texts[q.Text] == "" {
			return "", fmt.Errorf("no answer to %q", q.Text)
		}
	}
	input := map[string]json.RawMessage{}
	if err := json.Unmarshal(h.input, &input); err != nil {
		return "", fmt.Errorf("read the question: %w", err)
	}
	data, err := json.Marshal(texts)
	if err != nil {
		return "", fmt.Errorf("write the answers: %w", err)
	}
	input["answers"] = data
	return output("PermissionRequest", map[string]any{"decision": map[string]any{"behavior": "allow", "updatedInput": input}})
}

// output is the JSON a hook prints for one event of Claude Code.
func output(event string, fields map[string]any) (string, error) {
	fields["hookEventName"] = event
	data, err := json.Marshal(map[string]any{"hookSpecificOutput": fields})
	if err != nil {
		return "", fmt.Errorf("write the output of a hook: %w", err)
	}
	return string(data), nil
}
