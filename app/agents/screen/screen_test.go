package screen_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agents/screen/internal/screens"
	"github.com/umputun/agterm-hub/app/agents/screen/mocks"
)

const (
	logFile = "/home/user/a.jsonl"
	esc     = "\x1b"
	enter   = "\r"
	up      = "\x1b[A"
	down    = "\x1b[B"
	right   = "\x1b[C"
	done    = "done"
)

var (
	leftPane  = screen.Pane{Window: "W1", Session: "S1", Slot: screen.Left, ID: "P-L"}
	rightPane = screen.Pane{Window: "W1", Session: "S1", Slot: "right", ID: "P-R"}
	errAway   = errors.New("no answer")

	size     = screen.Question{Text: "Pick a size", Header: "Size", Options: []string{"Small", "Medium", "Large"}}
	toppings = screen.Question{Text: "Pick toppings", Header: "Toppings", Multi: true, Options: []string{"Cheese", "Olives", "Basil"}}
	fruit    = screen.Question{Text: "Pick a fruit", Header: "Fruit", Options: []string{"Apple", "Pear"}}
)

// fake is a terminal whose screen moves on as keys arrive, with the log of its Claude.
type fake struct {
	*screen.Driver
	term    *mocks.TerminalMock
	at      string
	screens map[string]string
	carets  map[string]int
	moves   map[[2]string]string
	sent    []string
	typed   func(keys string)
	due     time.Time
	change  func()
	turn    screen.Turn
	results []string
	textErr error
	turnErr error
	claims  string
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{screens: map[string]string{done: "⏺ ok\n"}, carets: map[string]int{}, moves: map[[2]string]string{},
		turn: screen.Turn{Conversation: logFile, State: screen.Running}, claims: t.TempDir()}
	f.term = &mocks.TerminalMock{
		TextFunc: func(ctx context.Context, _ screen.Pane) (string, error) {
			f.catchUp()
			return f.screens[f.at], errors.Join(ctx.Err(), f.textErr)
		},
		TailFunc: func(_ context.Context, _ screen.Pane, lines int) (string, error) {
			rows := strings.SplitAfter(strings.TrimSpace(f.screens[f.at])+"\n", "\n")
			return strings.Join(rows[max(0, len(rows)-lines):], ""), f.textErr
		},
		CaretFunc: func(context.Context, screen.Pane) (int, error) { return f.carets[f.at], f.textErr },
		TypeFunc: func(ctx context.Context, _ screen.Pane, keys string) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			f.sent = append(f.sent, keys)
			if next, ok := f.moves[[2]string{f.at, keys}]; ok {
				f.at = next
			}
			if f.at == done {
				f.results = append(f.results, f.turn.AskID)
				for _, c := range f.turn.Calls {
					f.results = append(f.results, c.ID)
				}
			}
			if f.typed != nil {
				f.typed(keys)
			}
			return nil
		},
	}
	f.Driver = screen.New(f.term, turnsOf(f), f.claims)
	return f
}

func turnsOf(f *fake) *mocks.TurnsMock {
	return &mocks.TurnsMock{TurnFunc: func(context.Context, screen.Pane) (screen.Turn, error) {
		f.catchUp()
		turn := f.turn
		turn.Answered = func(call string) bool { return slices.Contains(f.results, call) }
		return turn, f.turnErr
	}}
}

func (f *fake) after(wait time.Duration, change func()) {
	f.due, f.change = time.Now().Add(wait), change
}

func (f *fake) catchUp() {
	if f.change != nil && !time.Now().Before(f.due) {
		f.change()
		f.change = nil
	}
}

func from(t *testing.T, text, start string) string {
	t.Helper()
	_, rest, ok := strings.Cut(text, start)
	require.True(t, ok, start)
	return start + rest
}

func (f *fake) onRead(change func()) {
	f.term.TextFunc = func(context.Context, screen.Pane) (string, error) {
		change()
		return f.screens[f.at], nil
	}
}

func (f *fake) shows(text string, caret int) {
	f.add(text, text, caret)
	f.at = text
}

func (f *fake) add(name, text string, caret int) { f.screens[name], f.carets[name] = text, caret }

func (f *fake) asks(id string, qs ...screen.Question) { f.turn.AskID, f.turn.Questions = id, qs }

func (f *fake) runs(ids ...string) {
	f.turn.Calls = nil
	for _, id := range ids {
		f.turn.Calls = append(f.turn.Calls, screen.Call{ID: id, Command: "make " + id})
	}
}

func claudeLook() screen.Look {
	return screen.Look{Task: 1, Pane: leftPane, Agent: screen.Claude, Conversation: logFile}
}

func otherLook(agent screen.Agent) screen.Look {
	return screen.Look{Task: 1, Pane: rightPane, Agent: agent, Conversation: "/home/user/b.jsonl"}
}

func (f *fake) keys(t *testing.T, look screen.Look) *screen.Keys {
	t.Helper()
	got := f.Keys(t.Context(), look)
	require.NotNil(t, got)
	return got
}

func swap(t *testing.T, text string, pairs ...string) string {
	t.Helper()
	for pair := range slices.Chunk(pairs, 2) {
		require.Contains(t, text, pair[0])
		text = strings.ReplaceAll(text, pair[0], pair[1])
	}
	return text
}

func inBubble(t *testing.T, name string, test func(t *testing.T, f *fake)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) { test(t, newFake(t)) })
	})
}

func refused(t *testing.T, err error, text string, final bool) {
	t.Helper()
	var got *screen.RefusedError
	require.ErrorAs(t, err, &got)
	assert.Contains(t, got.Error(), text)
	assert.Equal(t, final, got.Final())
}

func TestDriver_OneAnswerAtATimeInAPane(t *testing.T) {
	f := newFake(t)
	f.shows(screens.Get("edit"), 1)
	f.moves[[2]string{f.at, "1"}] = done
	key := f.keys(t, claudeLook()).Key
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := f.Press(t.Context(), claudeLook(), key, 0)
			results <- err
		}()
	}
	first, second := <-results, <-results
	assert.Equal(t, []string{"1"}, f.sent)
	assert.NotEqual(t, first == nil, second == nil)
}
