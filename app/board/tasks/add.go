package tasks

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
)

// Adding is a session that was there already, to be shown on the page.
type Adding struct {
	Title   string
	Source  string // the program that opened it, whose task stays out of sight until it needs the user. "" for a person
	Session string // "" for the one that asks
	Handoff bool   // it is a companion made just now for this work, and closes after its result
	Caller  store.Caller
	Agent   string // the name of the agent that asks
}

// sourceName is the name a program gives itself with --from: 1 to 30 lowercase letters, digits and dashes, no dash first.
var sourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,29}$`)

// Check refuses what no window would take.
func (a Adding) Check() error {
	if err := CheckTitle(a.Title); err != nil {
		return err
	}
	if a.Source != "" && !sourceName.MatchString(a.Source) {
		return store.Refuse("--from is a short name of lowercase letters, digits and dashes")
	}
	return nil
}

// Add puts a session on the page as a task, and tells what to print. It returns false when this window does not have it.
func (st *Starts) Add(ctx context.Context, a Adding) (said string, here bool, err error) {
	st.p.Board.Lock()
	defer st.p.Board.Unlock()
	defer st.p.Board.Wake()
	l, err := st.p.Live.Read(ctx)
	if err != nil {
		return "", false, err
	}
	id := a.Session
	if id == "" {
		id = a.Caller.Session
	}
	s := l.Sessions[id]
	if s == nil || l.Sessions[st.p.Hub.Session] == nil || s.ID == st.p.Hub.Session {
		return "", false, nil
	}
	j, err := st.joining(ctx, a, s, l)
	if err != nil {
		return "", true, err
	}
	t, isNew, err := st.p.Store.Join(ctx, j)
	if err != nil {
		return "", true, store.ForUser(err)
	}
	said = fmt.Sprintf("task %d", t.ID)
	if !isNew {
		said += ", added before"
	}
	if j.Rename {
		said += "\n\n" + st.p.Words(a.Agent).Report()
	}
	return said, true, nil
}

func (st *Starts) joining(ctx context.Context, a Adding, s *agterm.Session, l *live.Look) (store.Joining, error) {
	if s.RemoteHost != "" || s.Content == "page" {
		return store.Joining{}, store.Refuse("Only a session of this Mac with a terminal can be added")
	}
	// a session made a moment ago, or while the display sleeps, has no pane yet
	pane := s.PaneID(agterm.Left)
	with, conversation := st.joins(s)
	own := s.ID == a.Caller.Session
	if own {
		if conversation = a.Caller.Conversation; conversation == "" || a.Caller.Pane != pane {
			return store.Joining{}, store.Refuse("Only Claude Code in the left pane can add its own session")
		}
		if err := st.p.Callers.SpeaksFor(ctx, a.Agent, a.Caller); err != nil {
			return store.Joining{}, err
		}
	}
	// one that nobody knows yet is corrected as soon as its conversation is
	name := st.p.Settings().WorkerAgent
	switch {
	case own:
		name = a.Agent
	case with != nil:
		name = with.Name()
	}
	early := slices.Contains(st.p.Settings().ShownSources, a.Source)
	t := store.Task{
		Window:       st.p.Hub.Window,
		Session:      s.ID,
		Pane:         pane,
		Conversation: conversation,
		Agent:        name,
		Project:      st.p.Rows.ProjectOf(s.Cwd),
		Title:        a.Title,
		Source:       a.Source,
		Quiet:        a.Source != "" && !early,
	}
	if a.Source == "" {
		t.Source = rows.SourceSession
	}
	if a.Handoff && !own && s.Parent != "" {
		t.Opened, t.Parent = true, s.Parent
	}
	if !early {
		// that text heads the task of a review, and as its line too it would hide what the session says
		t.Line = s.Context
	}
	// a session that adds itself has its instructions from the answer
	j := store.Joining{Task: t, About: s.Context, Rename: own && a.Source == "", Rebrief: st.rebrief}
	if j.About == "" {
		j.About = a.Title
	}
	switch {
	case j.Rename:
	case a.Source != "":
		j.Brief = st.p.Words(name).Joined()
	default:
		j.Brief = st.p.Words(name).Followed()
	}
	var err error
	j.Companions, err = st.companions(ctx, t, conversation, l)
	return j, err
}

// joins is the agent in the left pane of a session that is added, with its conversation, nil and "" for none. After a start
// of agterm a pane has its conversation before its program, and a suspended agent leaves the pane to something else. Without
// the conversation the session would get a second task.
func (st *Starts) joins(s *agterm.Session) (agents.Agent, string) {
	pane := s.PaneID(agterm.Left)
	if a, conversation := st.p.Live.Connected(s, agterm.Left); a != nil || pane == "" {
		return a, conversation
	}
	return st.p.Agents.In(pane)
}
