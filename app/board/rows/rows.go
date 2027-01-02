// Package rows says where each task stands, as the page shows it.
//
// A Maker makes the Row of a task from what the record has of it, what package live tells of its session, and the review
// that is open there. It also says what a project is called, which item a task is about, and why a turn that ended says
// nothing about its task. To make a full row can change the record: it keeps the last reply of the session, and ends a question
// that the user answered there. It sends nothing and opens no session.
package rows

import (
	"cmp"
	"context"
	"math"
	"path/filepath"
	"sync/atomic"

	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
)

// limits of time in seconds
const (
	StartSeconds = 30.0  // how long an agent, a waiter or an answer gets to show
	AskSeconds   = 3.0   // between a question that was delivered and the turn it began
	RunsSeconds  = 600.0 // how long what a turn left running can hold up the question how the task stands
)

// ResultMax is how much of what a session said is kept.
const ResultMax = 12000

// Store is the part of the record that a row is made from.
type Store interface {
	Lines(ctx context.Context, window string, task int64) ([]store.Entry, error)
	Listed(ctx context.Context, window string, id int64) (store.Task, error)
	LastDelivered(ctx context.Context, task int64, kinds ...string) (float64, error)
	AsksDelivered(ctx context.Context, to store.Address) ([]float64, error)
	Undelivered(ctx context.Context, window string) ([]store.Message, error)
	ChangeTask(ctx context.Context, id int64, ch store.Change) error
	Answered(ctx context.Context, task, need int64) error
}

// Agterm has the reviews.
type Agterm interface {
	Review(ctx context.Context, id string, content bool) (agterm.Review, error)
}

// Dialogs reads the prompts on the screens of the sessions.
type Dialogs interface {
	Unsaid(ctx context.Context, st screen.Status) bool
	LeftOver(ctx context.Context, st screen.Status) bool
	LookClear(ctx context.Context, panes []screen.Pane, newest float64)
	Keys(ctx context.Context, look screen.Look) *screen.Keys
}

// Forges know the projects, and the PRs, issues and discussions that tasks are named by.
type Forges interface {
	// Address is host/owner/repo of a project, "" for one without.
	Address(ctx context.Context, project string) string
	// Title is that of an item at its forge, "" until it was read.
	Title(item forge.Named, older bool) string
}

// Summaries are short texts for a card, nil until one is there.
type Summaries interface {
	Review(id, title, text string, pinned []string, whole bool) *string
}

// StartState is how far the session of a task is whose conversation is not known yet.
type StartState int

// how far a start is
const (
	StartFailed StartState = iota
	StartWaits
	StartAsks  // its agent asks whether to trust the folder
	StartStuck // its agent runs and takes no mail
)

// Params is what a Maker needs.
type Params struct {
	Window    string // the id of the window
	Store     Store
	Live      *live.Reader
	Agterm    Agterm
	Dialogs   Dialogs
	Forges    Forges
	Summaries Summaries
	Settings  func() config.Settings
	Home      string // the home folder of the user
	// Checkout is the main checkout that holds a folder, "" outside of git
	Checkout func(folder string) string
	// AdvanceStart takes the start of a task on whose conversation is not known yet. It can bind that conversation, and close
	// the session when it did not come up
	AdvanceStart func(ctx context.Context, t store.Task, l *live.Look) (StartState, error)
	// Answered tells whether an answer of the user is being typed into the task's session right now
	Answered func(task int64) bool
}

// Maker makes the rows of one window. Full rows, the texts of reviews and the tasks that hold an item are for one caller at
// a time. What Know gave it is never changed in place, so what goes by that alone can be asked at any moment.
type Maker struct {
	p            Params
	known        atomic.Pointer[known]
	reviewClosed map[string]float64      // when the reviews of a session's left pane were first seen gone, infinite while one is open
	texts        map[string]*review.Text // what the open reviews say
	forgotten    map[string]Holder       // the task of each item whose task is deleted already
}

// New makes a Maker that knows no project yet.
func New(p Params) *Maker {
	m := &Maker{p: p, reviewClosed: map[string]float64{}, texts: map[string]*review.Text{}, forgotten: map[string]Holder{}}
	m.known.Store(&known{})
	return m
}

// Know gives the home of each project with an open session, and the results that have facts. Neither is changed after that.
func (m *Maker) Know(homes map[string]Home, told map[int64]bool) {
	m.known.Store(&known{homes: homes, told: told})
}

// HomeOf is where a project stands, false without a session in this window that a new one can go under.
func (m *Maker) HomeOf(project string) (Home, bool) {
	res, ok := m.known.Load().homes[project]
	return res, ok
}

// ProjectOf is the checkout of a folder, or the folder itself: a project need not be a checkout.
func (m *Maker) ProjectOf(folder string) string {
	folder = cmp.Or(folder, "/")
	return cmp.Or(m.p.Checkout(folder), folder)
}

// Called are the names on the page of the projects whose folder has another, each with its workspace.
func (m *Maker) Called(projects []string) map[string]string {
	res := map[string]string{}
	for _, project := range projects {
		if m.NameOf(project) != filepath.Base(project) {
			res[project] = m.PlaceOf(project)
		}
	}
	return res
}

// Holder is the task that works on an item, and when it finished.
type Holder struct {
	Task  int64
	Until float64 // infinite for one at work
}

// Home is where a project stands in agterm.
type Home struct {
	Workspace string
	Name      string // "" with no session of the user there
}

// known is what a round found out about more than one task. It is never changed.
type known struct {
	homes map[string]Home // of each project with an open session
	told  map[int64]bool  // the results that have facts
}

// SeenGone keeps when something was first seen gone: infinite while it is there.
func SeenGone(at map[string]float64, key string, there bool, now float64) {
	switch {
	case there:
		at[key] = forever
	case math.IsInf(at[key], 1):
		at[key] = now
	}
}

// FiledRows are the rows of completed tasks that were filed. older is for the ones that Completed does not show by itself.
func (m *Maker) FiledRows(ctx context.Context, tasks []store.Task, lines map[int64][]store.Entry, l *live.Look, older bool) []*Row {
	res := make([]*Row, 0, len(tasks))
	for _, t := range tasks {
		r := m.RowOf(ctx, t, lines[t.ID], older)
		r.Older, r.There, r.Closed = &older, l.Sessions[t.Session] != nil, m.p.Live.Closed(t, l)
		res = append(res, r)
	}
	return res
}

var forever = math.Inf(1)
