package sessions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/screen"
)

// trusts is the answer Claude Code offers before its first start in a folder. No hook runs before that.
const trusts = "Yes, I trust this folder"

// Typing tells whether the input box of an agent in the session holds a text of the user that he did not send.
func (s *Sessions) Typing(ctx context.Context, at Place, node agterm.Session) (bool, error) {
	w, agy := s.at(at), nameOf(s.p.Settings().Agy)
	box := screen.New(Terminal(w), nil, "")
	for _, slot := range []string{agterm.Left, agterm.Right} {
		name := program(node.Program(slot))
		if name == "" {
			continue
		}
		agent := screen.Claude
		if name == codexName || name == nameOf(s.p.Settings().Codex) {
			agent = screen.Codex
		}
		if name == agyName || name == agy {
			agent = screen.Agy
		}
		typed, err := box.Typing(ctx, screen.Pane{Window: at.Window, Session: node.ID, Slot: slot, ID: node.PaneID(slot)}, agent)
		if err != nil {
			return false, fmt.Errorf("look for a text in the session: %w", err)
		}
		if typed {
			return true, nil
		}
	}
	return false, nil
}

// Trust tells whether the Claude of a session asks whether to trust its folder.
func (s *Sessions) Trust(ctx context.Context, at Place, session string) (bool, error) {
	text, err := s.at(at).Text(ctx, agterm.TextRequest{Window: at.Window, Session: session, Pane: agterm.Left})
	if err != nil {
		return false, fmt.Errorf("read the screen of the session: %w", err)
	}
	return strings.Contains(text, trusts), nil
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
	text, err := t.Agterm.Text(ctx, agterm.TextRequest{Window: p.Window, Session: p.Session, Pane: cmp.Or(p.ID, p.Slot), Lines: lines})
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
