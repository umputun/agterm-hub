// Package board has the tasks of each agterm window: what the page shows of them, what is delivered to their sessions,
// and what the user, the supervisor and the sessions do to them.
//
// A Window is looked over in rounds. A round reads agterm's tree once, and makes rows from the record, the logs of the
// sessions and what the hooks said. The page gets a snapshot of the last round, which is never changed.
package board

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/forge"
	"github.com/umputun/agterm-hub/app/hooks"
	"github.com/umputun/agterm-hub/app/images"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
	"github.com/umputun/agterm-hub/app/words"
)

//go:generate moq -out mocks/agterm.go -pkg mocks -skip-ensure -fmt goimports . Agterm
//go:generate moq -out mocks/logs.go -pkg mocks -skip-ensure -fmt goimports . Logs
//go:generate moq -out mocks/hooks.go -pkg mocks -skip-ensure -fmt goimports . Hooks
//go:generate moq -out mocks/dialogs.go -pkg mocks -skip-ensure -fmt goimports . Dialogs
//go:generate moq -out mocks/sessions.go -pkg mocks -skip-ensure -fmt goimports . Sessions
//go:generate moq -out mocks/center.go -pkg mocks -skip-ensure -fmt goimports . Center
//go:generate moq -out mocks/items.go -pkg mocks -skip-ensure -fmt goimports . Items
//go:generate moq -out mocks/summaries.go -pkg mocks -skip-ensure -fmt goimports . Summaries

// Agterm is what a window asks of its agterm.
type Agterm interface {
	Tree(ctx context.Context, window string) (agterm.Tree, error)
	WindowName(ctx context.Context, window string) (string, error)
	SetStatus(ctx context.Context, s agterm.Status) error
	CloseSession(ctx context.Context, window, session string) error
	CloseUndoable(ctx context.Context, window, session string) error
	CloseChecked(ctx context.Context, window, session string, companions ...string) error
	Snooze(ctx context.Context, window, session string, until time.Time) error
	Unsnooze(ctx context.Context, window, session string) error
	FlagSession(ctx context.Context, window, session string, on bool) error
	SelectWindow(ctx context.Context, window string) error
	SelectSession(ctx context.Context, window, session string) error
	FocusPane(ctx context.Context, window, session, pane string) error
	ShowOverlay(ctx context.Context, window, session, pane string) error
	HideOverlay(ctx context.Context, window, session, pane string) error
	Review(ctx context.Context, id string, content bool) (agterm.Review, error)
	MoveReview(ctx context.Context, id, session string) (agterm.Review, error)
	PutReviewAside(ctx context.Context, id string) (agterm.Review, error)
	AnswerReview(ctx context.Context, id string, answers agterm.Answers) (agterm.Review, error)
	SubmitReview(ctx context.Context, id string, answers agterm.Answers) (agterm.Review, error)
}

// Logs reads what Claude Code writes about a session.
type Logs interface {
	// Turn is the last turn in a log, an empty one for a log that is not there yet.
	Turn(path string, look transcript.Look) (transcript.Turn, error)
}

// Hooks is what the hooks of the sessions say, and the way a message gets to one. A pane is named by its id.
type Hooks interface {
	// Log is the transcript of the Claude in a pane, "" while none is known.
	Log(pane string) string
	Listens(pane string) bool
	Takes(pane string, turn transcript.Turn) bool
	CutOff(pane string, turn transcript.Turn, typed float64) bool
	// Deliver says that a message is in the record for a pane. wake is for words of the user after a turn that was cut off.
	Deliver(pane string, wake bool)
	Asked(conversation string) *transcript.Asked
	// Held is the question of a conversation that waits for an answer from here, and Answer gives it, with the text for each
	// of its questions. That returns hooks.ErrNotHeld when the session does not get it. Drop lets go of one that is over.
	Held(conversation string) (hooks.Held, bool)
	Answer(id string, answers map[string]string) error
	Drop(id string)
	// Commands are those that wait for a permission in a conversation, the newest first.
	Commands(conversation string) []screen.Command
	// Prompted is when the Claude of a conversation last asked for a permission itself, 0 when that is not known or a subagent can ask.
	Prompted(conversation string) float64
	// Status is what the supervisor's own hooks reported last.
	Status(session string) string
}

// Dialogs reads the prompts on the screens of the sessions and answers them.
type Dialogs interface {
	Drawn(ctx context.Context, st screen.Status) bool
	// Fronted tells whether another prompt stands before the question of a pane.
	Fronted(ctx context.Context, p screen.Pane) bool
	// Asks tells whether an agent asks something on the screen of a pane, also when that cannot be read.
	Asks(ctx context.Context, p screen.Pane) bool
	Unsaid(ctx context.Context, st screen.Status) bool
	LeftOver(ctx context.Context, st screen.Status) bool
	Midway(ctx context.Context, panes []screen.Pane) (screen.Pane, bool)
	LookClear(ctx context.Context, panes []screen.Pane, newest float64)
	Keys(ctx context.Context, look screen.Look) *screen.Keys
	Typing(ctx context.Context, p screen.Pane, agent screen.Agent) (bool, error)
	Begun(ctx context.Context, st screen.Status) (bool, error)
	Read(ctx context.Context, look screen.Look) (screen.Prompt, error)
	Answer(ctx context.Context, look screen.Look, key string, picks []screen.Pick) (screen.Result, error)
	Permit(ctx context.Context, look screen.Look, key string, choice int) (screen.Result, error)
	Press(ctx context.Context, look screen.Look, key string, choice int) (screen.Result, error)
	// Close sends Esc, and tells whether the turn ended with that.
	Close(ctx context.Context, look screen.Look, key string) (bool, error)
}

// Center is the hub's own session in this window: the supervisor and the page over it.
type Center interface {
	// Showing tells whether the page or the supervisor is being put in place right now.
	Showing() bool
	// BringBack opens the page again that another device had. It is given the session as the round saw it.
	BringBack(ctx context.Context, own agterm.Session)
	// OldRules is why the supervisor still has its old rules, "" when it has the present ones.
	OldRules() string
	// Show puts the page over the supervisor and starts that anew when it has to. Restore only opens the page.
	Show(ctx context.Context)
	Restore(ctx context.Context)
	// OpenView opens a page, a file, a folder or a session over the page of the hub, in place of the last one, and CloseView
	// closes it.
	OpenView(ctx context.Context, o agterm.Overlay) error
	CloseView(ctx context.Context, own agterm.Session) error
}

// Sessions opens the sessions of the tasks and knows the accounts they run on.
type Sessions interface {
	Open(ctx context.Context, o sessions.Opening) (sessions.Opened, error)
	// Reopen is how the conversation of a task can be opened again after a pause.
	Reopen(node agterm.Session, log string, task store.Task) (store.Reopen, error)
	// WorkFolder is the folder with the files of a task, its worktree or its project. The log can be "".
	WorkFolder(node agterm.Session, log string, task store.Task) string
	// Trust tells whether the Claude in a session asks whether to trust its folder.
	Trust(ctx context.Context, at sessions.Place, session string) (bool, error)
	Limits(ctx context.Context) (sessions.Limits, error)
	// Projects are the given ones, then the other checkouts that work can start in.
	Projects(open []string) []string
}

// Items names the PRs, issues and discussions that tasks are about, and keeps the lists of those that need the user. A
// window is named by its id.
type Items interface {
	Settle(ctx context.Context, window string, view forge.View)
	// Address is host/owner/repo of a project, "" for one without.
	Address(ctx context.Context, project string) string
	// Title is that of an item at its forge, "" until it was read.
	Title(item forge.Named, older bool) string
	Code(window string, day forge.Day) (rows []forge.Code, due bool)
	State(ctx context.Context, window string, drafted []int64, worksOn func(ref string, checked float64) int64) []forge.List
	Item(ctx context.Context, id int64) (forge.Item, error)
	Details(ctx context.Context, id int64) (forge.Details, error)
	Picture(ctx context.Context, id int64, address string) (data []byte, kind string, err error)
	Look(ctx context.Context, window string, id int64, changed string) error
	Hide(ctx context.Context, id int64, changed string, hide bool) error
	Check(forge string)
}

// Summaries are short texts for a card. Each is nil until it is there.
type Summaries interface {
	Review(id, title, text string, pinned []string, whole bool) *string
	Command(text, folder string) *string
}

// Params is what a Window needs.
type Params struct {
	Hub       store.Hub
	Store     *store.Store
	Agterm    Agterm
	Logs      Logs
	Hooks     Hooks
	Dialogs   Dialogs
	Sessions  Sessions
	Center    Center
	Items     Items
	Summaries Summaries
	Images    *images.Images
	Words     *words.Words
	Settings  func() config.Settings
	Now       func() time.Time
	Since     float64 // when the server began, which the waiting hooks come back to within seconds
	// FindLog is the transcript of a conversation, false when it is gone
	FindLog func(conversation string) (string, bool)
	// ReadFacts reads what the logs of these conversations say of the work in the spans, false when none is there
	ReadFacts func(ctx context.Context, conversations []string, spans []transcript.Span) (transcript.Facts, bool, error)
	// Account is the name of the command that uses a config folder of Claude Code, "" for none
	Account func(folder string) string
	// Others gives the other windows of the same agterm that have a hub
	Others func() []*Window
	// Finder shows a file there, and opens and runs nothing of it
	Finder         func(ctx context.Context, path string) error
	AgtermSettings string // the file with agterm's own settings
}

// Window is the board of one agterm window.
type Window struct {
	Params
	id    string
	pilot *pilot
	last  atomic.Pointer[snapshot]
	known atomic.Pointer[known]
	wish  atomic.Pointer[wish] // what a request from outside waits for
	wake  chan struct{}        // has the next round begin at once
	jobs  sync.WaitGroup
	going atomic.Int64 // jobs that are not done
	first time.Time    // when it was made

	wishes atomic.Int64

	untold map[int64]bool // the results whose facts could not be read, for TellFacts alone

	// busy is held for a round, and by every request that changes what a round goes by, but for a task that another window
	// gives this one. What stands below it is only used with it.
	busy sync.Mutex
	rows []*Row
	// when the reviews of a session's left pane, and those of both panes of a finished one, were first seen gone. It is
	// infinite while one is open
	reviewClosed, reviewGone map[string]float64
	panelSince               map[string]float64 // when a program was first seen over a session the user does not look at
	began                    map[int64]float64  // when the Claude of a session was first seen
	leftOpen                 map[int64]string   // why the last look at a finished task's input box left its session open
	leaving                  map[int64]int64    // the results of the tasks the user read and left
	filing                   map[filing]float64
	his                      map[filing]bool         // finished tasks whose session the user went on with
	atWork                   map[conversation]bool   // what works on an unfinished task
	working                  map[string]holder       // the task of each item that has one
	forgotten                map[string]holder       // the same of tasks that are deleted already
	texts                    map[string]*review.Text // what the open reviews say
	visits                   map[string]string       // the reviews that were over the hub in the last round, with their sessions
	lit                      light
	deafSince                float64
	daySince                 float64 // since when the page about the day waits for its first count, 0 for not

	picturing sync.Mutex
	pictured  int64 // the last line whose pictures were looked for

	// small is held for a moment, also inside a round
	small    sync.Mutex
	opening  map[int64]float64 // the tasks whose session is being opened, by when that began
	answered map[int64]int     // the tasks an answer of the user is being typed into
	given    map[string]string // the call of the last question that was answered through its hook, by conversation

	// saving has room for one: who saves a draft, or ends a task with nothing unsent in its box
	saving chan struct{}
}

// filing is a completed task with its result, or one whose session closed with 0.
type filing struct{ task, result int64 }

// conversation is one conversation of a session.
type conversation struct{ session, id string }

// holder is the task that works on an item, and when it finished.
type holder struct {
	task  int64
	until float64 // infinite for one at work
}

// known is what a round found out about more than one task. It is never changed.
type known struct {
	homes map[string]home // of each project with an open session
	told  map[int64]bool  // the results that have facts
}

// home is where a project stands in agterm.
type home struct {
	workspace string
	name      string // "" with no session of the user there
}

// snapshot is what the page gets of a round.
type snapshot struct {
	look       *look
	rows, done []*Row
	older      []store.Task // completed ones filed before those of done
	events     []Event
	day        *Day // only while there is no task
	working    map[string]holder
	projects   []string // those with an open session
	repos      []string // of the user, as host/owner/repo
	found      int      // projects that work can start in
	ready      bool     // a round was done
	light      string
	name       string // of the window
	oldRules   string
	style      Style
}

const (
	startSeconds       = 30.0 // how long a Claude, a waiter or an answer gets to show
	waiterStartSeconds = 3.0  // from the end of a turn until its Stop hook waits
	waiterBackSeconds  = 10.0 // from a start of the server until the waiting hooks found it
	askSeconds         = 3.0  // between a question that was delivered and the turn it began
	runsSeconds        = 600.0
	panelSeconds       = 5.0 // how long a panel is open before it counts as one that waits for the user
	resultMax          = 12000
	textMax            = 64 << 10 // bytes of one text of the user
	closedMax          = 60       // how many filed tasks are looked at for a session to close
)

// why a session cannot take a text now, in words for the user
const (
	errEnded         = store.RefusedError("That conversation ended")
	errNotListening  = store.RefusedError("This session cannot get messages from here until you type one prompt in it")
	errUnheard       = store.RefusedError("Its session is open but not connected to agterm-hub yet. Restart the Claude in it, with the same conversation")
	errReturning     = store.RefusedError("agterm-hub has just started. Try again in a moment")
	errStarting      = store.RefusedError("Its Claude is still starting")
	errWaitsThere    = store.RefusedError("It is waiting for your answer there")
	errUnreadable    = store.RefusedError("Its session is open and cannot be read right now. Try again in a moment. If its Claude has ended, close that session, and the task goes on in a new one")
	errGone          = store.RefusedError("Its session is gone or on other work")
	errNotListed     = store.RefusedError("That task is not in the list any more")
	supervisorDown   = "agterm-hub's Claude cannot take it now"
	supervisorSilent = "agterm-hub's Claude did nothing with it"
	partly           = "agterm-hub's Claude did not say that all of this is dealt with"
	turnUnknown      = "It stopped without saying where it stands. Look at its last reply"
)

// New makes a window that nobody has looked at yet.
func New(p Params) *Window {
	w := &Window{Params: p, id: p.Hub.Window, wake: make(chan struct{}, 1),
		reviewClosed: map[string]float64{}, reviewGone: map[string]float64{}, panelSince: map[string]float64{}, began: map[int64]float64{}, leftOpen: map[int64]string{},
		leaving: map[int64]int64{}, filing: map[filing]float64{}, his: map[filing]bool{}, atWork: map[conversation]bool{},
		working: map[string]holder{}, forgotten: map[string]holder{}, texts: map[string]*review.Text{}, visits: map[string]string{},
		opening: map[int64]float64{}, answered: map[int64]int{}, given: map[string]string{}, saving: make(chan struct{}, 1), lit: newLight(), untold: map[int64]bool{}}
	w.first = time.Now()
	w.pilot = newPilot(w)
	w.last.Store(&snapshot{look: &look{sessions: map[string]*agterm.Session{}}, light: lightIdle, style: styleIn(p.AgtermSettings)})
	w.known.Store(&known{})
	return w
}

// Wake has the next round begin at once.
func (w *Window) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// place is where the sessions of this window are.
func (w *Window) place() sessions.Place { return sessions.Place{Window: w.id, Socket: w.Hub.Socket} }

func (w *Window) now() float64 { return float64(w.Now().UnixNano()) / 1e9 }

// awake is the time since the start without what the Mac slept, never 0. Nobody sees a page meanwhile. Only a time right
// from time.Now has the clock that stops then.
func (w *Window) awake() float64 { return 1 + time.Since(w.first).Seconds() }

// task is one of this window. One the user removed at work keeps its session, which nothing may reach from here.
func (w *Window) task(ctx context.Context, id int64) (store.Task, error) {
	task, err := w.Store.Task(ctx, w.id, id)
	if errors.Is(err, store.ErrNotFound) || task.Archived > 0 && task.Stage == store.StageHalted {
		return store.Task{}, errNotListed
	}
	if err != nil {
		return store.Task{}, fmt.Errorf("read task %d: %w", id, err)
	}
	return task, nil
}

// supervisor is the hub's own Claude in the shape of a task.
func (w *Window) supervisor() store.Task {
	return store.Task{Window: w.id, Session: w.Hub.Session, Pane: w.Hub.Pane, Conversation: stem(w.Hooks.Log(w.Hub.Pane)), Title: "agterm-hub"}
}

// isOpening tells whether the session of a task is being opened right now.
func (w *Window) isOpening(task int64) bool {
	w.small.Lock()
	defer w.small.Unlock()
	_, ok := w.opening[task]
	return ok
}

// isAnswered tells whether an answer of the user is being typed into the task's session right now.
func (w *Window) isAnswered(task int64) bool {
	w.small.Lock()
	defer w.small.Unlock()
	return w.answered[task] > 0
}

var forever = math.Inf(1)
