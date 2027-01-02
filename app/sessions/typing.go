package sessions

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
)

// Trust tells whether the agent of a session, by its name, asks whether to trust its folder.
func (s *Sessions) Trust(ctx context.Context, at Place, with, session string) (bool, error) {
	a, err := s.p.Agents.Get(with)
	if err != nil {
		return false, fmt.Errorf("look whether its agent asks something: %w", err)
	}
	text, err := paneOf{site: s.at(at), session: session}.Text(ctx)
	if err != nil {
		return false, fmt.Errorf("look whether its agent asks something: %w", err)
	}
	return a.AsksTrust(text), nil
}

// Terminal reads the panes of an agterm as the screen package does. It types nothing.
func Terminal(a Agterm) screen.Terminal { return terminal{a} }

type terminal struct{ Agterm }

// Text is what is on the screen of a pane.
func (t terminal) Text(ctx context.Context, p screen.Pane) (string, error) { return t.read(ctx, p, 0) }

// Tail is the last lines of a pane.
func (t terminal) Tail(ctx context.Context, p screen.Pane, lines int) (string, error) {
	return t.read(ctx, p, lines)
}

func (t terminal) read(ctx context.Context, p screen.Pane, lines int) (string, error) {
	text, err := t.Agterm.Text(ctx, agterm.TextRequest{
		Window:  p.Window,
		Session: p.Session,
		Pane:    cmp.Or(p.ID, p.Slot),
		Lines:   lines,
	})
	if err != nil {
		return "", fmt.Errorf("read the pane: %w", err)
	}
	return text, nil
}

// Caret is the column of the caret.
func (t terminal) Caret(ctx context.Context, p screen.Pane) (int, error) {
	column, err := t.Cursor(ctx, p.Window, p.Session, cmp.Or(p.ID, p.Slot))
	if err != nil {
		return 0, fmt.Errorf("read the caret: %w", err)
	}
	return column, nil
}

// Type refuses, since a look for a text types nothing.
func (t terminal) Type(context.Context, screen.Pane, string) error {
	return fmt.Errorf("nothing is typed here: %w", errors.ErrUnsupported)
}
