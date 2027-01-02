package tasks

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	log "github.com/go-pkgz/lgr"
	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// unsure is for a task whose start nobody saw the end of.
const unsure = "The hub restarted while a session was opening for this. Look for that session before you start it again"

// StartsStore is the part of the record that Starts needs.
type StartsStore interface {
	Unopened(ctx context.Context, task int64, line string) error
	Lines(ctx context.Context, window string, task int64) ([]store.Entry, error)
	Undelivered(ctx context.Context, window string) ([]store.Message, error)
	Tasks(ctx context.Context, window string) ([]store.Task, error)
	Listed(ctx context.Context, window string, id int64) (store.Task, error)
	ChangeTask(ctx context.Context, id int64, ch store.Change) error
	Join(ctx context.Context, j store.Joining) (task store.Task, isNew bool, err error)
	BindSession(ctx context.Context, task int64, o store.Opened) error
	BindConversation(ctx context.Context, task int64, b store.Bound) error
}

// StartsAgterm closes the sessions that did not come up.
type StartsAgterm interface {
	CloseSession(ctx context.Context, window, session string) error
	CloseChecked(ctx context.Context, window, session string, companions ...string) error
}

// StartsSessions opens the sessions of the tasks.
type StartsSessions interface {
	Open(ctx context.Context, o sessions.Opening) (sessions.Opened, error)
	// Trust tells whether the agent in a session, by its name, asks whether to trust its folder.
	Trust(ctx context.Context, at sessions.Place, agent, session string) (bool, error)
	// Projects are the given ones, then the other checkouts that work can start in.
	Projects(open []string) []string
}

// StartsParams is what Starts needs.
type StartsParams struct {
	Hub      store.Hub
	Store    StartsStore
	Live     *live.Reader
	Rows     *rows.Maker
	Agterm   StartsAgterm
	Agents   *agents.Registry
	Sessions StartsSessions
	Callers  *Callers
	Board    Board
	Settings func() config.Settings
	// Words are the texts as the agent of this name reads them
	Words func(agent string) *words.Words
}

// Starts gives the tasks their sessions: it opens one, follows it until its agent listens, and adds one that was there
// before.
type Starts struct {
	p     StartsParams
	began map[int64]float64 // when the agent of a session was first seen. It is used with the lock of the board

	// small is held for a moment, also inside a round
	small   sync.Mutex
	opening map[int64]float64 // the tasks whose session is being opened, by when that began
}

// NewStarts makes Starts.
func NewStarts(p StartsParams) *Starts {
	return &Starts{p: p, began: map[int64]float64{}, opening: map[int64]float64{}}
}

// place is where the sessions of this window are.
func (st *Starts) place() sessions.Place {
	return sessions.Place{Window: st.p.Hub.Window, Socket: st.p.Hub.Socket}
}

// Open opens a session for each task that has none, one after another. Many that open side by side keep agterm so
// busy that some are given up as not there in time. One that hangs holds up no other. One begun by a server that died is
// left to the user.
func (st *Starts) Open(ctx context.Context) error {
	st.small.Lock()
	free := true
	for _, began := range st.opening {
		free = free && st.p.Live.Now() > began+rows.StartSeconds
	}
	st.small.Unlock()
	tasks, err := st.p.Store.Tasks(ctx, st.p.Hub.Window)
	if err != nil {
		return fmt.Errorf("read the tasks: %w", err)
	}
	for _, t := range tasks {
		if !st.Owed(t) {
			continue
		}
		if t.Stage == store.StageOpening {
			// it can have been opened since the list was read
			if t, err = st.p.Store.Listed(ctx, st.p.Hub.Window, t.ID); err != nil {
				return err
			}
			if t.Session == "" && t.Stage == store.StageOpening && !st.Opening(t.ID) {
				if err := store.IgnoreLate(st.p.Store.Unopened(ctx, t.ID, unsure)); err != nil {
					return err
				}
			}
			continue
		}
		if !free {
			continue
		}
		free = false
		opening := store.StageOpening
		if err := st.p.Store.ChangeTask(ctx, t.ID, store.Change{Stage: &opening}); err != nil {
			return fmt.Errorf("open a session for task %d: %w", t.ID, err)
		}
		st.small.Lock()
		st.opening[t.ID] = st.p.Live.Now()
		st.small.Unlock()
		st.p.Board.Later(func() { st.openTask(context.WithoutCancel(ctx), t) })
	}
	return nil
}

// Owed tells whether a task still needs a session.
func (st *Starts) Owed(t store.Task) bool {
	return t.Session == "" && (t.Stage == "" || t.Stage == store.StageOpening) && !st.Opening(t.ID)
}

// Opening tells whether the session of a task is being opened right now.
func (st *Starts) Opening(task int64) bool {
	st.small.Lock()
	defer st.small.Unlock()
	_, ok := st.opening[task]
	return ok
}

// openTask starts a session for the task under that of its project. Its first message waits until that agent listens.
func (st *Starts) openTask(ctx context.Context, t store.Task) {
	defer st.p.Board.Wake()
	defer func() {
		st.small.Lock()
		defer st.small.Unlock()
		delete(st.opening, t.ID)
	}()
	err := st.openIt(ctx, t)
	if err == nil {
		return
	}
	log.Printf("[WARN] no session was opened for task %d: %v", t.ID, err)
	if err = store.IgnoreLate(st.p.Store.Unopened(ctx, t.ID, "No session was opened: "+err.Error())); err != nil {
		log.Printf("[ERROR] task %d stays without a session: %v", t.ID, err)
	}
}

func (st *Starts) openIt(ctx context.Context, t store.Task) error {
	lines, err := st.p.Store.Lines(ctx, st.p.Hub.Window, t.ID)
	if err != nil {
		return fmt.Errorf("read its lines: %w", err)
	}
	o := sessions.Opening{Place: st.place(), Hub: st.p.Hub.Session, Agent: t.Agent, Project: t.Project, Title: t.Title}
	if how, again := store.ReopenOf(lines); again {
		l, e := st.p.Live.Read(ctx)
		if e != nil {
			return e
		}
		for _, s := range l.Sessions {
			// two of them would write one log
			if st.p.Live.Has(s, t.Agent) && st.p.Live.WorkerIn(s).Conversation(s.PaneID(agterm.Left)) == how.Conversation {
				return store.RefusedError(fmt.Sprintf("its conversation is still open in the session %s, close that one first", s.Name))
			}
		}
		o.How = &how
	}
	made, err := st.p.Sessions.Open(ctx, o)
	if err != nil {
		return err
	}
	st.p.Board.Lock()
	defer st.p.Board.Unlock()
	delete(st.began, t.ID)
	opened := store.Opened{
		Session: made.Session,
		Pane:    made.PaneID,
		Parent:  made.Parent,
	}
	if err := st.p.Store.BindSession(ctx, t.ID, opened); err != nil {
		if closing := st.p.Agterm.CloseSession(ctx, st.p.Hub.Window, made.Session); closing != nil {
			log.Printf("[WARN] the session of task %d stays open: %v", t.ID, closing)
		}
		return fmt.Errorf("keep its session: %w", err)
	}
	return nil
}

// In is a project that work can start in, given by its folder.
func (st *Starts) In(folder string) (string, error) {
	all := st.p.Sessions.Projects(st.p.Board.Projects())
	if !slices.Contains(all, folder) {
		called, listed := st.p.Rows.Called(all), slices.Clone(all)
		for i, project := range listed {
			if name := called[project]; name != "" {
				listed[i] += " (called " + name + ")"
			}
		}
		return "", store.Refuse("PROJECT is one of these folders:\n%s", strings.Join(listed, "\n"))
	}
	return folder, nil
}
