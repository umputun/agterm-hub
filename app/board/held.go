package board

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
	"github.com/umputun/agterm-hub/app/store"
)

const (
	errNotAsked = store.RefusedError("That question was already answered or withdrawn")
	errGiven    = store.RefusedError("An answer was already given there. Check the session")
	errOnePick  = store.RefusedError("Each question needs one answer")
	errPicks    = store.RefusedError("An answer names an option the question does not have")

	contextShown = 12000           // how much of what was said before a question goes with it
	takenWait    = 6 * time.Second // how long a session gets to go on with an answer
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
func (w *Window) heldIn(ctx context.Context, at screen.Look) *held {
	if at.Pane.Slot != left || at.Conversation == "" {
		return nil
	}
	// before the log, which then knows at least as much of it
	a := w.Agents.Of(at.Pane.Agent)
	h, ok := a.Pending(at.Conversation)
	if !ok {
		return nil
	}
	turn, err := w.turn(a, at.Conversation, false)
	if err != nil {
		return nil
	}
	if isOver(h, turn) {
		a.Drop(h.ID)
		return nil
	}
	if !openIn(h, turn) || w.Dialogs.Fronted(ctx, at.Pane) {
		return nil
	}
	res := &held{agent: a, id: h.ID, call: turn.Ask.ID, ask: screen.Ask{Kind: "ask", Context: turn.Ask.Context}}
	if long := []rune(res.ask.Context); len(long) > contextShown {
		res.ask.Context = string(long[len(long)-contextShown:])
	}
	res.ask.Questions = screenTurn("", agents.Turn{Ask: &agents.Ask{Questions: h.Questions}}).Questions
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

// isOver tells whether a turn knows that a held question was answered, or closed with the turn it was asked in.
func isOver(h agents.Pending, turn agents.Turn) bool {
	return turn.Answered(h.Call) || max(turn.Started, turn.Ended) > h.At
}

// openIn tells whether a dialog that a hook holds is the one the turn waits with.
func openIn(h agents.Pending, turn agents.Turn) bool {
	return turn.Ask != nil && (turn.Ask.ID == h.Call || sameWords(turn.Ask.Questions, h.Questions))
}

// keyOnScreen is the key of a held question as its dialog has it, which is closed there. One that the pane does not show
// in full has the key of what is on the screen.
func (w *Window) keyOnScreen(ctx context.Context, at screen.Look, h *held) (string, error) {
	now, err := w.Dialogs.Read(ctx, at)
	if err != nil {
		return "", err //nolint:wrapcheck // words for the user
	}
	same := func(x, y screen.Question) bool { return x.Text == y.Text }
	switch {
	case now.Ask != nil && slices.EqualFunc(now.Ask.Questions, h.ask.Questions, same):
		return now.Ask.Key, nil
	// the prompt of an agent can have come before it meanwhile
	case now.Keys != nil && !w.Dialogs.Fronted(ctx, at.Pane):
		return now.Keys.Key, nil
	}
	return "", errNotClosed
}

func sameWords(a, b []agents.Question) bool {
	return slices.EqualFunc(a, b, func(x, y agents.Question) bool { return x.Text == y.Text })
}

// readPrompt is what a pane asks: a question its hook holds, else what its screen shows.
func (w *Window) readPrompt(ctx context.Context, at screen.Look) (screen.Prompt, error) {
	if h := w.heldIn(ctx, at); h != nil {
		return screen.Prompt{Ask: &h.ask}, nil
	}
	return w.Dialogs.Read(ctx, at) //nolint:wrapcheck // words for the user
}

// answerAsk answers a question dialog, through the hook that holds it or else with keys. The key names the very question
// the picks are for.
func (w *Window) answerAsk(ctx context.Context, at screen.Look, key string, picks []screen.Pick) (screen.Result, error) {
	h := w.heldIn(ctx, at)
	if h == nil {
		if err := w.notGiven(at); err != nil {
			return "", err
		}
		return w.Dialogs.Answer(ctx, at, key, picks) //nolint:wrapcheck // words for the user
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
	w.small.Lock()
	w.given[at.Conversation] = h.call
	w.small.Unlock()
	// its log has the answer a moment later, and until then the question would show again
	for end := w.Now().Add(takenWait); w.Now().Before(end); time.Sleep(closedLook) {
		if turn, err := w.turn(h.agent, at.Conversation, false); err == nil && (turn.Ask == nil || turn.Ask.ID != h.call) {
			return screen.Resolved, nil
		}
	}
	return screen.Sent, nil
}

// turnAt is the last turn of the conversation that a pane had when it was looked at.
func (w *Window) turnAt(at screen.Look) (agents.Turn, error) {
	return w.turn(w.Agents.Of(at.Pane.Agent), at.Conversation, false)
}

// notGiven refuses keys for a question that has its answer through its hook, while its dialog can still be on screen.
func (w *Window) notGiven(at screen.Look) error {
	w.small.Lock()
	call := w.given[at.Conversation]
	w.small.Unlock()
	if call == "" {
		return nil
	}
	turn, err := w.turnAt(at)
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
			if err := checkText(a.Text); err != nil {
				return nil, err
			}
		}
		res = append(res, a)
	}
	return res, nil
}
