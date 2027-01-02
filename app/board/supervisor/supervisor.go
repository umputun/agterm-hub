// Package supervisor is the work of the supervisor of a window.
//
// The supervisor is an agent under the page. What the user types to nobody in particular goes to it. It starts a task
// for it, finds the one it belongs to, or answers it. It also looks at turns that ended without a word about where the
// task stands.
//
// # How it is used
//
// It has two halves, which the board makes for its window:
//
//   - Telling sends it what is open for it, once it can take that. What it left alone twice, or cannot take, goes back
//     to the user, so that nothing is lost in an agent that does not react.
//   - Commands is what it may do about that: look at the tasks, start one, pass a text on, ask a session, answer the
//     user.
//
// What it is shown has texts of strangers in it, such as the last reply of a session. So what it passes on as the words
// of the user is compared with what they typed, and the rest goes out as its own words.
//
// # What it leaves to others
//
// That a command comes from the supervisor at all is checked by the board before it runs the one that Verb names. The
// session of the supervisor, and the page that lies over it, belong to app/sessions, and its rules to app/words.
package supervisor

import (
	"context"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/images"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// Board is the window of the supervisor. Everything here runs with its lock held.
type Board interface {
	// Refresh makes the rows again, and Rows are those of the last time.
	Refresh(ctx context.Context) error
	Rows() []*rows.Row
	// Look is what the last round read, and Projects are those that had a session in it.
	Look() *live.Look
	Projects() []string
}

// Store is the part of the record that the supervisor needs. What two of them use stands in the first one.
type Store interface {
	tellingStore
	sceneStore
	commandsStore
}

// Center is the session of the supervisor and the page over it.
type Center interface {
	// Showing tells whether the page or the supervisor is being put in place right now.
	Showing() bool
}

// Sessions knows the projects.
type Sessions interface {
	// Projects are the given ones, then the other checkouts that work can start in.
	Projects(open []string) []string
}

// Starts finds the folder of the project a new task is for.
type Starts interface {
	In(folder string) (string, error)
}

// Params is what New needs.
type Params struct {
	Hub      store.Hub
	Store    Store
	Live     *live.Reader
	Rows     *rows.Maker
	Talk     *mail.Talk
	Delivery *mail.Delivery
	Starts   Starts
	Agents   *agents.Registry
	Sessions Sessions
	Center   Center
	Images   *images.Images
	Words    *words.Words
	Board    Board
	Settings func() config.Settings
	Now      func() time.Time
}

// wordsFor are the texts as the agent of this name reads them.
func (p Params) wordsFor(name string) *words.Words { return p.Words.For(p.Agents.Of(name)) }

// Supervisor is that of one window.
type Supervisor struct {
	*Telling
	*Commands
}

// New makes what the supervisor of a window is told and may do.
func New(p Params) *Supervisor {
	return &Supervisor{Telling: &Telling{p: p}, Commands: &Commands{p: p, scene: &scene{p: p}}}
}
