package board

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board/history"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/images"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

//go:generate moq -out mocks/agterm.go -pkg mocks -skip-ensure -fmt goimports . Agterm
//go:generate moq -out mocks/dialogs.go -pkg mocks -skip-ensure -fmt goimports . Dialogs
//go:generate moq -out mocks/sessions.go -pkg mocks -skip-ensure -fmt goimports . Sessions
//go:generate moq -out mocks/center.go -pkg mocks -skip-ensure -fmt goimports . Center
//go:generate moq -out mocks/lists.go -pkg mocks -skip-ensure -fmt goimports . Lists
//go:generate moq -out mocks/forges.go -pkg mocks -skip-ensure -fmt goimports . Forges
//go:generate moq -out mocks/summaries.go -pkg mocks -skip-ensure -fmt goimports . Summaries

// Agterm is what a window asks of its agterm.
type Agterm interface {
	live.Agterm
	rows.Agterm
	mail.Agterm
	tasks.StartsAgterm
	tasks.EndsAgterm
	tasks.PicksAgterm
	WindowName(ctx context.Context, window string) (string, error)
	SetStatus(ctx context.Context, s agterm.Status) error
	SelectWindow(ctx context.Context, window string) error
	SelectSession(ctx context.Context, window, session string) error
	FocusPane(ctx context.Context, window, session, pane string) error
	ShowOverlay(ctx context.Context, window, session, pane string) error
	HideOverlay(ctx context.Context, window, session, pane string) error
	MoveReview(ctx context.Context, id, session string) (agterm.Review, error)
	PutReviewAside(ctx context.Context, id string) (agterm.Review, error)
	AnswerReview(ctx context.Context, id string, answers agterm.Answers) (agterm.Review, error)
	SubmitReview(ctx context.Context, id string, answers agterm.Answers) (agterm.Review, error)
}

// Dialogs reads the prompts on the screens of the sessions and answers them.
type Dialogs interface {
	live.Dialogs
	rows.Dialogs
	tasks.Typing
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
	tasks.StartsSessions
	tasks.PicksSessions
	// WorkFolder is the folder with the files of a task, its worktree or its project.
	WorkFolder(node agterm.Session, task store.Task) string
	// Trust tells whether the agent in a session, by its name, asks whether to trust its folder.
	Trust(ctx context.Context, at sessions.Place, agent, session string) (bool, error)
	Limits(ctx context.Context) (sessions.Limits, error)
	// Projects are the given ones, then the other checkouts that work can start in.
	Projects(open []string) []string
	// Checkout is the main checkout that holds a folder, "" outside of git.
	Checkout(folder string) string
}

// Lists are what needs the user elsewhere, in a list for each place. A window is named by its id.
type Lists interface {
	State(ctx context.Context, window string, drafted []int64, worksOn func(ref string, checked float64) int64) []inbox.List
	Item(ctx context.Context, id int64) (inbox.Item, error)
	Details(ctx context.Context, id int64) (inbox.Details, error)
	Look(ctx context.Context, window string, id int64, changed string) error
	Hide(ctx context.Context, id int64, changed string, hide bool) error
	Check(list string)
}

// Forges know the projects, and the PRs, issues and discussions that tasks are named by. A window is named by its id.
type Forges interface {
	rows.Forges
	history.Forges
	Settle(ctx context.Context, window string, view forge.View)
	// Picture is one in the thread of an item of their lists.
	Picture(ctx context.Context, id int64, address string) (data []byte, kind string, err error)
}

// Summaries are short texts for a card. Each is nil until it is there.
type Summaries interface {
	rows.Summaries
	Command(text, folder string) *string
}

// Params is what a Window needs.
type Params struct {
	Hub       store.Hub
	Store     *store.Store
	Agterm    Agterm
	Agents    *agents.Registry
	Dialogs   Dialogs
	Sessions  Sessions
	Center    Center
	Lists     Lists
	Forges    Forges
	Summaries Summaries
	Images    *images.Images
	Words     *words.Words
	Settings  func() config.Settings
	Home      string // the home folder of the user
	Now       func() time.Time
	Since     float64 // when the server began, which the waiting hooks come back to within seconds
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
	live  *live.Reader
	maker *rows.Maker
	facts *history.Facts
	days  *history.Days

	*mail.Box
	*mail.Unsent
	talks    *mail.Talk
	delivery *mail.Delivery

	*tasks.Picks
	callers *tasks.Callers
	reports *tasks.Reports
	starts  *tasks.Starts
	ends    *tasks.Ends
	filing  *tasks.Filing

	pilot *pilot
	last  atomic.Pointer[snapshot]
	wish  atomic.Pointer[wish] // what a request from outside waits for
	wake  chan struct{}        // has the next round begin at once
	jobs  sync.WaitGroup
	going atomic.Int64 // jobs that are not done

	wishes atomic.Int64

	// busy is held for a round, and by every request that changes what a round goes by, but for a task that another window
	// gives this one. What stands below it is only used with it.
	busy      sync.Mutex
	rows      []*rows.Row
	working   map[string]rows.Holder // the task of each item that has one
	visits    map[string]string      // the reviews that were over the hub in the last round, with their sessions
	lit       light
	deafSince float64

	// small is held for a moment, also inside a round
	small    sync.Mutex
	answered map[int64]int     // the tasks an answer of the user is being typed into
	given    map[string]string // the call of the last question that was answered through its hook, by conversation
}

// snapshot is what the page gets of a round.
type snapshot struct {
	look       *live.Look
	rows, done []*rows.Row
	older      []store.Task // completed ones filed before those of done
	events     []history.Event
	day        *history.Day // only while there is no task
	working    map[string]rows.Holder
	projects   []string // those with an open session
	repos      []string // of the user, as host/owner/repo
	found      int      // projects that work can start in
	ready      bool     // a round was done
	light      string
	name       string // of the window
	oldRules   string
	style      Style
}

// why a session cannot take a text now, in words for the user
const (
	errGone          = store.RefusedError("Its session is gone or on other work")
	supervisorDown   = "agterm-hub's supervisor cannot take it now"
	supervisorSilent = "agterm-hub's supervisor did nothing with it"
	partly           = "agterm-hub's supervisor did not say that all of this is dealt with"
	turnUnknown      = "It stopped without saying where it stands. Look at its last reply"
)

// New makes a window that nobody has looked at yet.
func New(p Params) *Window {
	w := &Window{Params: p, id: p.Hub.Window, wake: make(chan struct{}, 1), working: map[string]rows.Holder{}, visits: map[string]string{},
		answered: map[int64]int{}, given: map[string]string{}, lit: newLight()}
	w.live = live.New(live.Params{Hub: p.Hub, Agterm: p.Agterm, Agents: p.Agents, Dialogs: p.Dialogs, Settings: p.Settings, Now: p.Now,
		Since: p.Since, Shown: w.shownPrompt})
	w.maker = rows.New(rows.Params{Window: w.id, Store: p.Store, Live: w.live, Agterm: p.Agterm, Dialogs: p.Dialogs, Forges: p.Forges,
		Summaries: p.Summaries, Settings: p.Settings, Home: p.Home, Checkout: func(folder string) string { return p.Sessions.Checkout(folder) },
		AdvanceStart: func(ctx context.Context, t store.Task, l *live.Look) (rows.StartState, error) {
			return w.starts.Advance(ctx, t, l)
		}, Answered: w.isAnswered})
	w.facts = history.NewFacts(w.id, p.Store, w.live)
	w.days = history.NewDays(history.DaysParams{Window: w.id, Store: p.Store, Rows: w.maker, Forges: p.Forges, Now: p.Now})
	parts := shared{w}
	w.talks = mail.NewTalk(w.id, p.Store)
	w.delivery = mail.NewDelivery(mail.DeliveryParams{Hub: p.Hub, Store: p.Store, Live: w.live, Rows: w.maker, Agterm: p.Agterm, Center: p.Center,
		Board: parts, Since: p.Since})
	w.Box = mail.NewBox(mail.BoxParams{Hub: p.Hub, Store: p.Store, Live: w.live, Rows: w.maker, Delivery: w.delivery, Talk: w.talks,
		Board: parts, Words: w.wordsFor})
	w.Unsent = mail.NewUnsent(mail.UnsentParams{Window: w.id, Store: p.Store, Images: p.Images, Board: parts})
	w.callers = tasks.NewCallers(tasks.CallersParams{Hub: p.Hub, Store: p.Store, Live: w.live, Agents: p.Agents})
	w.reports = tasks.NewReports(tasks.ReportsParams{Window: w.id, Store: p.Store, Live: w.live, Rows: w.maker, Agents: p.Agents, Callers: w.callers,
		Words: w.wordsFor, Now: p.Now})
	w.starts = tasks.NewStarts(tasks.StartsParams{Hub: p.Hub, Store: p.Store, Live: w.live, Rows: w.maker, Agterm: p.Agterm, Agents: p.Agents,
		Sessions: p.Sessions, Callers: w.callers, Board: parts, Settings: p.Settings, Words: w.wordsFor})
	w.Picks = tasks.NewPicks(tasks.PicksParams{Hub: p.Hub, Store: p.Store, Live: w.live, Rows: w.maker, Delivery: w.delivery, Unsent: w.Unsent,
		Starts: w.starts, Agterm: p.Agterm, Sessions: p.Sessions, Board: parts, Answering: w.isAnswered, Words: w.wordsFor, Now: p.Now})
	w.ends = tasks.NewEnds(tasks.EndsParams{Window: w.id, Store: p.Store, Live: w.live, Rows: w.maker, Agterm: p.Agterm, Dialogs: p.Dialogs})
	w.filing = tasks.NewFiling(tasks.FilingParams{Window: w.id, Store: p.Store, Ends: w.ends, Picks: w.Picks, Board: parts, Settings: p.Settings})
	w.pilot = newPilot(w)
	w.last.Store(&snapshot{look: &live.Look{Sessions: map[string]*agterm.Session{}}, light: lightIdle, style: styleIn(p.AgtermSettings)})
	return w
}

// Wake has the next round begin at once.
func (w *Window) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// TellFacts keeps how the work went on finished tasks that nobody looked at yet, and tells whether there were any. It runs
// beside the rounds.
func (w *Window) TellFacts(ctx context.Context) (bool, error) {
	return w.facts.Tell(ctx)
}

// place is where the sessions of this window are.
func (w *Window) place() sessions.Place { return sessions.Place{Window: w.id, Socket: w.Hub.Socket} }

// wordsFor are the texts as the agent of this name reads them.
func (w *Window) wordsFor(name string) *words.Words { return w.Words.For(w.Agents.Of(name)) }

// shownPrompt is the prompt in the left pane of a session as the last round showed it, false when it showed none there.
func (w *Window) shownPrompt(session string) (prompt string, waits bool) {
	for _, r := range w.last.Load().rows {
		if r.Session == session && r.Dialog == agterm.Left {
			prompt, waits = r.Prompt, true
		}
	}
	return prompt, waits
}

// isAnswered tells whether an answer of the user is being typed into the task's session right now.
func (w *Window) isAnswered(task int64) bool {
	w.small.Lock()
	defer w.small.Unlock()
	return w.answered[task] > 0
}

// Add puts a session on the page as a task, and tells what to print. It returns false when this window does not have it.
func (w *Window) Add(ctx context.Context, a tasks.Adding) (said string, here bool, err error) {
	return w.starts.Add(ctx, a)
}

// Asks is the number and the words of the question the calling conversation's task has open, "" with none.
func (w *Window) Asks(ctx context.Context, agent string, by store.Caller) (string, error) {
	return w.reports.Asks(ctx, agent, by)
}

// Leave files a finished task whose result the user has seen, now or once its session is closed.
func (w *Window) Leave(ctx context.Context, task, result int64) error {
	return w.filing.Leave(ctx, task, result)
}

// TakeOff takes the picked tasks off the list, and gives those that stay with the reason.
func (w *Window) TakeOff(ctx context.Context, done []tasks.Done, gone []int64) []tasks.Refusal {
	return w.filing.TakeOff(ctx, done, gone)
}
