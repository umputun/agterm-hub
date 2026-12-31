package board

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/store"
)

// Adding is a session that was there already, to be shown on the page.
type Adding struct {
	Codex   bool // the caller is Codex, even before agterm knows the foreground program
	Title   string
	Source  string // the program that opened it, whose task stays out of sight until it needs the user. "" for a person
	Session string // "" for the one that asks
	Handoff bool   // it is a companion made just now for this work, and closes after its result
	Caller  store.Caller
}

var sourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,29}$`)

// Check refuses what no window would take.
func (a Adding) Check() error {
	if err := checkTitle(a.Title); err != nil {
		return err
	}
	if a.Source != "" && !sourceName.MatchString(a.Source) {
		return refuse("--from is a short name of lowercase letters, digits and dashes")
	}
	return nil
}

// Add puts a session on the page as a task, and tells what to print. It returns false when this window does not have it.
func (w *Window) Add(ctx context.Context, a Adding) (said string, here bool, err error) {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.Wake()
	l, err := w.read(ctx)
	if err != nil {
		return "", false, err
	}
	id := a.Session
	if id == "" {
		id = a.Caller.Session
	}
	s := l.sessions[id]
	if s == nil || l.sessions[w.Hub.Session] == nil || s.ID == w.Hub.Session {
		return "", false, nil
	}
	j, err := w.joining(ctx, a, s, l)
	if err != nil {
		return "", true, err
	}
	t, isNew, err := w.Store.Join(ctx, j)
	if err != nil {
		return "", true, w.replied(err)
	}
	said = fmt.Sprintf("task %d", t.ID)
	if !isNew {
		said += ", added before"
	}
	if j.Rename {
		said += "\n\n" + w.Words.Report()
	}
	return said, true, nil
}

func (w *Window) joining(ctx context.Context, a Adding, s *agterm.Session, l *look) (store.Joining, error) {
	if err := w.addable(a, s); err != nil {
		return store.Joining{}, err
	}
	// a session made a moment ago, or while the display sleeps, has no pane yet
	pane := s.PaneID(left)
	conversation := ""
	if log := w.Hooks.Log(pane); pane != "" && log != "" {
		conversation = stem(log)
	}
	own := s.ID == a.Caller.Session
	if own {
		if conversation = a.Caller.Conversation; conversation == "" || a.Caller.Pane != pane {
			return store.Joining{}, refuse("Only the Claude in the left pane can add its own session")
		}
	}
	early := slices.Contains(w.Settings().ShownSources, a.Source)
	t := store.Task{Window: w.id, Session: s.ID, Pane: pane, Conversation: conversation, Project: projectOf(s.Cwd), Title: a.Title,
		Source: a.Source, Quiet: a.Source != "" && !early}
	if a.Source == "" {
		t.Source = sourceHere
	}
	if a.Handoff && !own && s.Parent != "" {
		t.Opened, t.Parent = true, s.Parent
	}
	if !early {
		// that text heads the task of a review, and as its line too it would hide what the session says
		t.Line = s.Context
	}
	// a session that adds itself has its instructions from the answer
	j := store.Joining{Task: t, About: s.Context, Rename: own && a.Source == ""}
	if j.About == "" {
		j.About = a.Title
	}
	switch {
	case j.Rename:
	case a.Source != "":
		j.Brief = w.Words.Joined()
	default:
		j.Brief = w.Words.Followed()
	}
	var err error
	j.Companions, err = w.companions(ctx, t, conversation, l)
	return j, err
}

// Asks is the number and the words of the question the calling conversation's task has open, "" with none.
func (w *Window) Asks(ctx context.Context, by store.Caller) (string, error) {
	t, err := w.Store.Waiting(ctx, by)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", w.replied(err)
	}
	return fmt.Sprintf("%d\n%s", t.Need, t.Line), nil
}

func (w *Window) addable(a Adding, s *agterm.Session) error {
	if s.RemoteHost != "" || s.Content == "page" {
		return refuse("Only a session of this Mac with a terminal can be added")
	}
	if w.agent(s, left) == screen.Codex || s.ID == a.Caller.Session && a.Codex {
		return refuse("Only Codex tasks started by the hub have its mail hook and can be followed")
	}
	return nil
}
