// Package questions is what waits for an answer: the prompts and the reviews of the tasks. The user answers them on the
// page, and autopilot where they left that to it.
//
// A question gets the answer its session recommends once the user left it alone until its clock was over. Whoever is
// first gives the answer, and each goes out once: what was refused or not confirmed is never tried again.
//
// What a task asks with a command of its own is a line in the record, which mail delivers the answer to. What an agent's
// screen shows is known to screen, and what a review says to review.
package questions

import (
	"context"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// Board is the window the questions are asked in. Its lock is held for a round, and by every request that changes what a
// round goes by.
type Board interface {
	Lock()
	Unlock()
	// Write is one change of the record the user made, with the lock held and a round after it.
	Write(ctx context.Context, what func() error) error
	// Again makes a round at once, and Refresh only the rows. Rows are those of the last one. All are called with the lock.
	Again(ctx context.Context)
	Refresh(ctx context.Context) error
	Rows() []*rows.Row
	// Look is what the last round read.
	Look() *live.Look
	// Wake has the next round begin at once, and Later does what takes too long for one.
	Wake()
	Later(do func())
}

// Dialogs reads and answers what the agents ask on their screens.
type Dialogs interface {
	Fronted(ctx context.Context, p screen.Pane) bool
	// Begun tells whether the user began to answer in the session.
	Begun(ctx context.Context, st screen.Status) (bool, error)
	Read(ctx context.Context, look screen.Look) (screen.Prompt, error)
	Answer(ctx context.Context, look screen.Look, key string, picks []screen.Pick) (screen.Result, error)
	Permit(ctx context.Context, look screen.Look, key string, choice int) (screen.Result, error)
	Press(ctx context.Context, look screen.Look, key string, choice int) (screen.Result, error)
	// Close sends Esc, and tells whether the turn ended with that.
	Close(ctx context.Context, look screen.Look, key string) (bool, error)
}

// Agterm has the reviews.
type Agterm interface {
	MoveReview(ctx context.Context, id, session string) (agterm.Review, error)
	PutReviewAside(ctx context.Context, id string) (agterm.Review, error)
	AnswerReview(ctx context.Context, id string, answers agterm.Answers) (agterm.Review, error)
	SubmitReview(ctx context.Context, id string, answers agterm.Answers) (agterm.Review, error)
}

// Center is the page of the hub, which a review opens over.
type Center interface {
	CloseView(ctx context.Context, own agterm.Session) error
}

// Store is the part of the record that questions need. What two of them use stands in the first one.
type Store interface {
	switchStore
	cardsStore
	reviewsStore
	pilotStore
}

// Params is what New needs.
type Params struct {
	Hub      store.Hub
	Store    Store
	Live     *live.Reader
	Rows     *rows.Maker
	Delivery *mail.Delivery
	Agterm   Agterm
	Agents   *agents.Registry
	Dialogs  Dialogs
	Center   Center
	Words    *words.Words
	Board    Board
	Settings func() config.Settings
	Now      func() time.Time
}

// Questions are those of one window, with all that answers them.
type Questions struct {
	*Cards
	*Reviews
	*Switch
	*Pilot
}

// New puts together what answers the questions of a window.
func New(p Params) *Questions {
	seconds := func() time.Duration { return time.Duration(p.Settings().AutopilotSeconds) * time.Second }
	sw := &Switch{p: p, clocks: startClocks(seconds)}
	cards := &Cards{p: p, sw: sw, answered: map[int64]int{}, given: map[string]string{}}
	reviews := &Reviews{p: p, sw: sw}
	pilot := &Pilot{p: p, sw: sw, cards: cards, reviews: reviews, going: map[int64]question{}, refused: map[string]bool{}}
	return &Questions{Cards: cards, Reviews: reviews, Switch: sw, Pilot: pilot}
}
