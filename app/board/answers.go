package board

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	errAnswering = store.RefusedError("An answer is on its way there already")
	errNoKey     = store.RefusedError("The session shows something else now, so no key was sent")
	errNotClosed = store.RefusedError("The session shows something else now, so nothing was closed")
	closedLook   = 200 * time.Millisecond // between two looks at whether a turn ended
)

// beginAnswer keeps every other answer from a task, and the task from being stopped or removed, before the user knows how
// this one went. endAnswer ends it.
func (w *Window) beginAnswer(task int64) error {
	w.small.Lock()
	defer w.small.Unlock()
	if w.answered[task] > 0 {
		return errAnswering
	}
	w.answered[task]++
	return nil
}

func (w *Window) endAnswer(task int64) {
	w.small.Lock()
	defer w.small.Unlock()
	delete(w.answered, task)
}

// promptOf is what a row asks, as the page answers it. A long command and the commands that wait come along.
func (w *Window) promptOf(ctx context.Context, t store.Task, l *live.Look, slot string) (screen.Prompt, screen.Look, error) {
	s := l.Sessions[t.Session]
	if s == nil || slot == "" {
		return screen.Prompt{}, screen.Look{}, nil
	}
	in, conversation := w.live.Connected(s, slot)
	if slot == agterm.Left && t.Conversation != "" && conversation != t.Conversation {
		return screen.Prompt{}, screen.Look{}, nil
	}
	if t.Conversation == "" {
		conversation = ""
	}
	at := w.live.LookAt(t, s, slot, conversation)
	at.Commands = w.maker.CommandsOf(in, conversation)
	res, err := w.readPrompt(ctx, at)
	if err != nil {
		return screen.Prompt{}, at, fmt.Errorf("read what it asks: %w", err)
	}
	return res, at, nil
}

// asksNow is where a task's row says that it asks, looked at anew.
func (w *Window) asksNow(ctx context.Context, task int64) (t store.Task, at screen.Look, key string, err error) {
	w.busy.Lock()
	defer w.busy.Unlock()
	if err = w.refresh(ctx); err != nil {
		return t, at, "", err
	}
	if t, err = w.Store.Listed(ctx, w.id, task); err != nil {
		return t, at, "", err
	}
	slot := ""
	for _, r := range w.rows {
		if r.ID == task {
			slot = r.Dialog
		}
	}
	p, at, err := w.promptOf(ctx, t, w.last.Load().look, slot)
	return t, at, p.Key(), err
}

// Answer gives an answer to the dialog of a task's agent. The key names the very dialog it is for.
func (w *Window) Answer(ctx context.Context, req Answer) (string, error) {
	res, err := w.answerDialog(ctx, req)
	return w.answeredBy(ctx, res, err)
}

// answeredBy makes the rows again after an answer that went out, so that what the page reads next has it.
func (w *Window) answeredBy(ctx context.Context, res screen.Result, err error) (string, error) {
	if err != nil {
		return "", err
	}
	w.busy.Lock()
	defer w.busy.Unlock()
	w.again(ctx)
	return string(res), nil
}

func (w *Window) answerDialog(ctx context.Context, req Answer) (screen.Result, error) {
	if err := w.beginAnswer(req.Task); err != nil {
		return "", err
	}
	defer w.endAnswer(req.Task)
	t, err := w.Store.Listed(ctx, w.id, req.Task)
	if err != nil {
		return "", err
	}
	l, err := w.live.Read(ctx)
	if err != nil {
		return "", err
	}
	s, ok := w.live.Find(t, l)
	if !ok {
		return "", live.ErrEnded
	}
	at := w.live.LookAt(t, s.Session, agterm.Left, s.Conversation)
	at.Commands = w.maker.CommandsOf(s.Agent, t.Conversation)
	// typing an answer and seeing it taken lasts seconds, and holds up no round
	if req.Choice != nil {
		return w.Dialogs.Permit(ctx, at, req.Key, *req.Choice) //nolint:wrapcheck // words for the user
	}
	picks := make([]screen.Pick, len(req.Picks))
	for i, p := range req.Picks {
		picks[i] = screen.Pick(p)
	}
	return w.answerAsk(ctx, at, req.Key, picks)
}

// Press answers a prompt of a task's session with one of its options, only while its screen is the one the user saw.
func (w *Window) Press(ctx context.Context, task int64, key string, choice int) (string, error) {
	res, err := w.press(ctx, task, key, choice)
	return w.answeredBy(ctx, res, err)
}

func (w *Window) press(ctx context.Context, task int64, key string, choice int) (screen.Result, error) {
	if err := w.beginAnswer(task); err != nil {
		return "", err
	}
	defer w.endAnswer(task)
	_, at, now, err := w.asksNow(ctx, task)
	if err != nil {
		return "", err
	}
	if now == "" || now != key {
		return "", errNoKey
	}
	return w.Dialogs.Press(ctx, at, key, choice) //nolint:wrapcheck // words for the user
}

// CloseCard takes the card of a question away, which stays as a line the user answers in the usual box. A prompt gets an
// Esc in its session.
func (w *Window) CloseCard(ctx context.Context, req Close) error {
	// also with autopilot off, since the switch can be turned on before the user has answered
	late, err := w.pilot.choose(ctx, req.Task, false)
	if err != nil {
		return err
	}
	if late {
		return store.RefusedError(pilotLate)
	}
	if req.Need > 0 {
		return w.write(ctx, func() error {
			t, err := w.Store.Listed(ctx, w.id, req.Task)
			if err != nil {
				return err
			}
			return w.Store.CloseCard(ctx, t.ID, req.Need)
		})
	}
	if err := w.beginAnswer(req.Task); err != nil {
		return err
	}
	defer w.endAnswer(req.Task)
	return w.closePrompt(ctx, req)
}

func (w *Window) closePrompt(ctx context.Context, req Close) error {
	t, at, now, err := w.asksNow(ctx, req.Task)
	if err != nil {
		return err
	}
	if now == "" || now != req.Key {
		return errNotClosed
	}
	line := ""
	for _, r := range w.last.Load().rows {
		if r.ID == t.ID {
			line = r.Line
		}
	}
	key := req.Key
	if h := w.heldIn(ctx, at); h != nil {
		if h.ask.Key != req.Key {
			return errNotClosed
		}
		if key, err = w.keyOnScreen(ctx, at, h); err != nil {
			return err
		}
	} else if err = w.notGiven(at); err != nil {
		return err
	}
	// a page that goes away does not lose the question of a prompt that was closed
	ctx = context.WithoutCancel(ctx)
	ended, err := w.Dialogs.Close(ctx, at, key)
	if err != nil {
		return err //nolint:wrapcheck // words for the user
	}
	return w.write(ctx, func() error {
		if !ended {
			// a prompt that Esc only refuses lets the turn go on, and nothing is left to answer
			return nil
		}
		turn, err := w.turnAt(at)
		if err != nil {
			return err
		}
		if err := w.delivery.KeepSaid(ctx, t, &rows.Row{Now: rows.WordsNow(t, turn)}); err != nil {
			return err
		}
		return w.Store.AskAgain(ctx, t, closedPrompt(turn, line), turn.Ended)
	})
}

// closedPrompt is what a closed prompt asked. What a screen says can be a stranger's words, which are no markdown.
func closedPrompt(turn agents.Turn, line string) string {
	if len(turn.Unanswered) > 0 {
		return rows.ClosedText(turn.Unanswered)
	}
	return "**Closed without an answer:**\n\n    " + strings.ReplaceAll(line, "\n", "\n    ")
}
