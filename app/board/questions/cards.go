package questions

import (
	"context"
	"fmt"
	"strings"
	"sync"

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
)

// Answer is an answer to a dialog. Picks are those of a question dialog, else Choice is the option of a permission.
type Answer struct {
	Task   int64  `json:"task"`
	Key    string `json:"key"` // the prompt the user saw
	Picks  []Pick `json:"picks"`
	Choice *int   `json:"choice"`
}

// Pick is the answer to one question of a dialog: places of options from 0, or words of the user's own.
type Pick struct {
	Choices []int  `json:"choices"`
	Text    string `json:"text"`
}

// Close is a card the user closes without an answer.
type Close struct {
	Task int64  `json:"task"`
	Need int64  `json:"need"` // the reported question, 0 for a prompt
	Key  string `json:"key"`
}

// Cards answers what the agent of a task asks in its session: a question dialog, a permission, any other prompt.
type Cards struct {
	p  Params
	sw *Switch

	mu       sync.Mutex        // held for a moment, also inside a round
	answered map[int64]int     // the tasks an answer is being typed into
	given    map[string]string // the call of the last question that was answered through its hook, by conversation
}

type cardsStore interface {
	CloseCard(ctx context.Context, task, question int64) error
	AskAgain(ctx context.Context, seen store.Task, text string, ended float64) error
}

// beginAnswer keeps every other answer from a task, and the task from being stopped or removed, before the user knows how
// this one went. endAnswer ends it.
func (c *Cards) beginAnswer(task int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.answered[task] > 0 {
		return errAnswering
	}
	c.answered[task]++
	return nil
}

func (c *Cards) endAnswer(task int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.answered, task)
}

// IsAnswered tells whether an answer of the user is being typed into the task's session right now.
func (c *Cards) IsAnswered(task int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.answered[task] > 0
}

// PromptOf is what a row asks, as the page answers it. A long command and the commands that wait come along.
func (c *Cards) PromptOf(ctx context.Context, t store.Task, l *live.Look, slot string) (screen.Prompt, screen.Look, error) {
	s := l.Sessions[t.Session]
	if s == nil || slot == "" {
		return screen.Prompt{}, screen.Look{}, nil
	}
	in, conversation := c.p.Live.Connected(s, slot)
	if slot == agterm.Left && t.Conversation != "" && conversation != t.Conversation {
		return screen.Prompt{}, screen.Look{}, nil
	}
	if t.Conversation == "" {
		conversation = ""
	}
	at := c.p.Live.LookAt(t, s, slot, conversation)
	at.Commands = c.p.Rows.CommandsOf(in, conversation)
	res, err := c.readPrompt(ctx, at)
	if err != nil {
		return screen.Prompt{}, at, fmt.Errorf("read what it asks: %w", err)
	}
	return res, at, nil
}

// asked is what a task asks, where it is asked and as its row says it.
type asked struct {
	task store.Task
	at   screen.Look
	key  string
	line string
}

// asksNow is where a task's row says that it asks, looked at anew.
func (c *Cards) asksNow(ctx context.Context, task int64) (res asked, err error) {
	c.p.Board.Lock()
	defer c.p.Board.Unlock()
	if err = c.p.Board.Refresh(ctx); err != nil {
		return res, err
	}
	if res.task, err = c.p.Store.Listed(ctx, c.p.Hub.Window, task); err != nil {
		return res, err
	}
	slot := ""
	for _, r := range c.p.Board.Rows() {
		if r.ID == task {
			slot, res.line = r.Dialog, r.Line
		}
	}
	p, at, err := c.PromptOf(ctx, res.task, c.p.Board.Look(), slot)
	res.at, res.key = at, p.Key()
	return res, err
}

// Answer gives an answer to the dialog of a task's agent. The key names the very dialog it is for.
func (c *Cards) Answer(ctx context.Context, req Answer) (string, error) {
	res, err := c.answerDialog(ctx, req)
	return c.answeredBy(ctx, res, err)
}

// answeredBy makes the rows again after an answer that went out, so that what the page reads next has it.
func (c *Cards) answeredBy(ctx context.Context, res screen.Result, err error) (string, error) {
	if err != nil {
		return "", err
	}
	c.p.Board.Lock()
	defer c.p.Board.Unlock()
	c.p.Board.Again(ctx)
	return string(res), nil
}

func (c *Cards) answerDialog(ctx context.Context, req Answer) (screen.Result, error) {
	// a pause holds this lock from its look for an answer until the session is closed
	c.p.Board.Lock()
	err := c.beginAnswer(req.Task)
	c.p.Board.Unlock()
	if err != nil {
		return "", err
	}
	defer c.endAnswer(req.Task)
	t, err := c.p.Store.Listed(ctx, c.p.Hub.Window, req.Task)
	if err != nil {
		return "", err
	}
	l, err := c.p.Live.Read(ctx)
	if err != nil {
		return "", err
	}
	s, ok := c.p.Live.Find(t, l)
	if !ok {
		return "", live.ErrEnded
	}
	at := c.p.Live.LookAt(t, s.Session, agterm.Left, s.Conversation)
	at.Commands = c.p.Rows.CommandsOf(s.Agent, t.Conversation)
	// typing an answer and seeing it taken lasts seconds, and holds up no round
	if req.Choice != nil {
		return c.p.Dialogs.Permit(ctx, at, req.Key, *req.Choice)
	}
	picks := make([]screen.Pick, len(req.Picks))
	for i, p := range req.Picks {
		picks[i] = screen.Pick(p)
	}
	return c.answerAsk(ctx, at, req.Key, picks)
}

// Press answers a prompt of a task's session with one of its options, only while its screen is the one the user saw.
func (c *Cards) Press(ctx context.Context, task int64, key string, choice int) (string, error) {
	res, err := c.press(ctx, task, key, choice)
	return c.answeredBy(ctx, res, err)
}

func (c *Cards) press(ctx context.Context, task int64, key string, choice int) (screen.Result, error) {
	if err := c.beginAnswer(task); err != nil {
		return "", err
	}
	defer c.endAnswer(task)
	now, err := c.asksNow(ctx, task)
	if err != nil {
		return "", err
	}
	if now.key == "" || now.key != key {
		return "", errNoKey
	}
	return c.p.Dialogs.Press(ctx, now.at, key, choice)
}

// CloseCard takes the card of a question away, which stays as a line the user answers in the usual box. A prompt gets an
// Esc in its session.
func (c *Cards) CloseCard(ctx context.Context, req Close) error {
	// also with autopilot off, since the switch can be turned on before the user has answered
	late, err := c.sw.choose(ctx, req.Task, false)
	if err != nil {
		return err
	}
	if late {
		return store.RefusedError(pilotLate)
	}
	if req.Need > 0 {
		return c.p.Board.Write(ctx, func() error {
			t, err := c.p.Store.Listed(ctx, c.p.Hub.Window, req.Task)
			if err != nil {
				return err
			}
			return c.p.Store.CloseCard(ctx, t.ID, req.Need)
		})
	}
	if err := c.beginAnswer(req.Task); err != nil {
		return err
	}
	defer c.endAnswer(req.Task)
	return c.closePrompt(ctx, req)
}

func (c *Cards) closePrompt(ctx context.Context, req Close) error {
	now, err := c.asksNow(ctx, req.Task)
	if err != nil {
		return err
	}
	if now.key == "" || now.key != req.Key {
		return errNotClosed
	}
	at, key := now.at, req.Key
	if h := c.heldIn(ctx, at); h != nil {
		if h.ask.Key != req.Key {
			return errNotClosed
		}
		if key, err = c.keyOnScreen(ctx, at, h); err != nil {
			return err
		}
	} else if err = c.notGiven(at); err != nil {
		return err
	}
	// a page that goes away does not lose the question of a prompt that was closed
	ctx = context.WithoutCancel(ctx)
	ended, err := c.p.Dialogs.Close(ctx, at, key)
	if err != nil {
		return err
	}
	return c.p.Board.Write(ctx, func() error {
		if !ended {
			// a prompt that Esc only refuses lets the turn go on, and nothing is left to answer
			return nil
		}
		turn, err := c.turnAt(at)
		if err != nil {
			return err
		}
		if err := c.p.Delivery.KeepSaid(ctx, now.task, &rows.Row{Now: rows.WordsNow(now.task, turn)}); err != nil {
			return err
		}
		return c.p.Store.AskAgain(ctx, now.task, closedPrompt(turn, now.line), turn.Ended)
	})
}

// closedPrompt is what a closed prompt asked. What a screen says can be a stranger's words, which are no markdown.
func closedPrompt(turn agents.Turn, line string) string {
	if len(turn.Unanswered) > 0 {
		return rows.ClosedText(turn.Unanswered)
	}
	return "**Closed without an answer:**\n\n    " + strings.ReplaceAll(line, "\n", "\n    ")
}
