package questions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	errNotAsked = store.RefusedError("That question was already answered or withdrawn")
	errGiven    = store.RefusedError("An answer was already given there. Check the session")
	errOnePick  = store.RefusedError("Each question needs one answer")
	errPicks    = store.RefusedError("An answer names an option the question does not have")

	contextShown = 12000                  // how much of what was said before a question goes with it
	takenWait    = 6 * time.Second        // how long a session gets to go on with an answer
	takenLook    = 200 * time.Millisecond // between two looks at whether it did
)

// held is the question dialog of a task that waits for an answer from here. It takes an answer without its screen.
type held struct {
	agent agents.Agent
	id    string // for its agent
	call  string // its id in the log
	ask   screen.Ask
}

// heldIn is the question a hook holds for the agent of a pane, nil for none. One that its log knows to be over is let
// go: no hook tells of an answer that was given in the terminal.
func (c *Cards) heldIn(ctx context.Context, at screen.Look) *held {
	if at.Pane.Slot != agterm.Left || at.Conversation == "" {
		return nil
	}
	// before the log, which then knows at least as much of it
	a := c.p.Agents.Of(at.Pane.Agent)
	h, ok := a.Pending(at.Conversation)
	if !ok {
		return nil
	}
	turn, err := c.p.Live.Turn(a, at.Conversation, false)
	if err != nil {
		return nil
	}
	if live.IsOver(h, turn) {
		a.Drop(h.ID)
		return nil
	}
	if !live.OpenIn(h, turn) || c.p.Dialogs.Fronted(ctx, at.Pane) {
		return nil
	}
	res := &held{agent: a, id: h.ID, call: turn.Ask.ID, ask: screen.Ask{Kind: "ask", Context: turn.Ask.Context}}
	if long := []rune(res.ask.Context); len(long) > contextShown {
		res.ask.Context = string(long[len(long)-contextShown:])
	}
	res.ask.Questions = live.ScreenTurn("", agents.Turn{Ask: &agents.Ask{Questions: h.Questions}}).Questions
	for i := range res.ask.Questions {
		if q := &res.ask.Questions[i]; q.Options == nil {
			q.Options, q.Notes = []string{}, []string{}
		}
	}
	// with the options and what is said of them, so that a pick is never one of a list the user did not see
	sum := sha256.Sum256(fmt.Appendf(nil, "held\n%q\n%q\n%q\n%q", at.Pane.ID, at.Conversation, h.ID, fmt.Sprintf("%#v", h.Questions)))
	res.ask.Key = hex.EncodeToString(sum[:16])
	return res
}

// keyOnScreen is the key of a held question as its dialog has it, which is closed there. One that the pane does not show
// in full has the key of what is on the screen.
func (c *Cards) keyOnScreen(ctx context.Context, at screen.Look, h *held) (string, error) {
	now, err := c.p.Dialogs.Read(ctx, at)
	if err != nil {
		return "", err
	}
	same := func(x, y screen.Question) bool { return x.Text == y.Text }
	switch {
	case now.Ask != nil && slices.EqualFunc(now.Ask.Questions, h.ask.Questions, same):
		return now.Ask.Key, nil
	// the prompt of an agent can have come before it meanwhile
	case now.Keys != nil && !c.p.Dialogs.Fronted(ctx, at.Pane):
		return now.Keys.Key, nil
	}
	return "", errNotClosed
}

// readPrompt is what a pane asks: a question its hook holds, else what its screen shows.
func (c *Cards) readPrompt(ctx context.Context, at screen.Look) (screen.Prompt, error) {
	if h := c.heldIn(ctx, at); h != nil {
		return screen.Prompt{Ask: &h.ask}, nil
	}
	return c.p.Dialogs.Read(ctx, at)
}

// answerAsk answers a question dialog, through the hook that holds it or else with keys. The key names the very question
// the picks are for.
func (c *Cards) answerAsk(ctx context.Context, at screen.Look, key string, picks []screen.Pick) (screen.Result, error) {
	h := c.heldIn(ctx, at)
	if h == nil {
		if err := c.notGiven(at); err != nil {
			return "", err
		}
		return c.p.Dialogs.Answer(ctx, at, key, picks)
	}
	if h.ask.Key != key {
		return "", errNotAsked
	}
	answers, err := h.answers(picks)
	if err != nil {
		return "", err
	}
	if err := h.agent.Answer(h.id, answers); err != nil {
		if errors.Is(err, agents.ErrNotHeld) {
			return "", errNotAsked
		}
		return "", fmt.Errorf("answer the question: %w", err)
	}
	c.mu.Lock()
	c.given[at.Conversation] = h.call
	c.mu.Unlock()
	// its log has the answer a moment later, and until then the question would show again
	for end := c.p.Now().Add(takenWait); c.p.Now().Before(end); time.Sleep(takenLook) {
		if turn, err := c.p.Live.Turn(h.agent, at.Conversation, false); err == nil && (turn.Ask == nil || turn.Ask.ID != h.call) {
			return screen.Resolved, nil
		}
	}
	return screen.Sent, nil
}

// turnAt is the last turn of the conversation that a pane had when it was looked at.
func (c *Cards) turnAt(at screen.Look) (agents.Turn, error) {
	return c.p.Live.Turn(c.p.Agents.Of(at.Pane.Agent), at.Conversation, false)
}

// notGiven refuses keys for a question that has its answer through its hook, while its dialog can still be on screen.
func (c *Cards) notGiven(at screen.Look) error {
	c.mu.Lock()
	call := c.given[at.Conversation]
	c.mu.Unlock()
	if call == "" {
		return nil
	}
	turn, err := c.turnAt(at)
	if err != nil {
		return err
	}
	if turn.Ask != nil && turn.Ask.ID == call {
		return errGiven
	}
	return nil
}

// answers are the picks once each question has what it takes, with the choices in the order of the options.
func (h *held) answers(picks []screen.Pick) ([]agents.Answer, error) {
	if len(picks) != len(h.ask.Questions) {
		return nil, errOnePick
	}
	res := make([]agents.Answer, 0, len(picks))
	for i, q := range h.ask.Questions {
		a := agents.Answer{Text: strings.TrimSpace(picks[i].Text)}
		if q.Multi || a.Text == "" {
			a.Choices = slices.Compact(slices.Sorted(slices.Values(picks[i].Choices)))
		}
		if slices.ContainsFunc(a.Choices, func(c int) bool { return c < 0 || c >= len(q.Options) }) {
			return nil, errPicks
		}
		if len(a.Choices) == 0 && a.Text == "" || !q.Multi && len(a.Choices) > 1 {
			return nil, errOnePick
		}
		if a.Text != "" {
			if err := mail.CheckText(a.Text); err != nil {
				return nil, err
			}
		}
		res = append(res, a)
	}
	return res, nil
}
