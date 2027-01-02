package board

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	agentmocks "github.com/umputun/agterm-hub/app/agents/mocks"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/mocks"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/images"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/inbox/forge/activity"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const seen = "seen" // how an agent that somebody can see says it was started

// bench is a window whose record and agterm are real, or as good as that, and whose other neighbors are stubs with the
// answers below. Its clock is that of the bubble the test runs in.
type bench struct {
	*Window
	t     testing.TB
	app   *agtermtest.App
	set   config.Settings
	coder *agentmocks.AgentMock // plays Claude Code
	robot *agentmocks.AgentMock // another agent, which has nothing in common with that
	dir   string

	running context.Context // for what a test leaves running
	stop    context.CancelFunc

	clock       func() time.Time
	beforeRead  func()
	beforeLeave func()

	hub     string // the session of the supervisor
	project string // the checkout of app
	home    string // the session there, which gets the companions
	others  []*Window

	mu      sync.Mutex              // for claudes and robots, since a session opens beside a round
	claudes map[string]string       // the conversation of the Claude in each pane
	robots  map[string]string       // that of the robot in each pane
	turns   map[string]*agents.Turn // by conversation
	skills  map[string][]agents.Skill
	deaf    map[string]bool // the panes that take no mail
	rung    []string        // the panes told of mail
	prompts map[string]screen.Prompt
	drawn   bool // the dialog of a question is on the screen

	dialogs  *mocks.DialogsMock
	sessions *mocks.SessionsMock
	center   *mocks.CenterMock
	lists    *mocks.ListsMock
	forges   *mocks.ForgesMock
	messages *mocks.MessagesMock
	sums     *mocks.SummariesMock
}

type leaving struct {
	Agterm
	b *bench
}

func (l leaving) Tree(ctx context.Context, window string) (agterm.Tree, error) {
	if l.b.beforeRead != nil {
		l.b.beforeRead()
	}
	return l.Agterm.Tree(ctx, window)
}

func (l leaving) SubmitReview(ctx context.Context, id string, a agterm.Answers) (agterm.Review, error) {
	l.leave()
	return l.Agterm.SubmitReview(ctx, id, a)
}

func (l leaving) CloseChecked(ctx context.Context, window, session string, expect ...string) error {
	l.leave()
	return l.Agterm.CloseChecked(ctx, window, session, expect...)
}

func (l leaving) leave() {
	if l.b.beforeLeave != nil {
		l.b.beforeLeave()
	}
}

// inWindow runs a test on a bench of its own, after a first round and beside other tests. A test has one window.
func inWindow(t *testing.T, test func(b *bench)) {
	t.Helper()
	t.Parallel()
	// its goroutines wait on sockets, which would keep the clock of the bubble from moving on
	app := agtermtest.Start(t)
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, app)
		b.round()
		test(b)
		b.stop() // rounds without an end would move the clock on for good
		b.jobs.Wait()
	})
}

func newBench(t testing.TB, app *agtermtest.App) *bench {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	b := &bench{t: t, app: app, dir: dir, project: filepath.Join(dir, "app"), drawn: true, clock: time.Now,
		claudes: map[string]string{}, robots: map[string]string{}, turns: map[string]*agents.Turn{}, deaf: map[string]bool{},
		prompts: map[string]screen.Prompt{}}
	b.running, b.stop = context.WithCancel(t.Context())
	require.NoError(t, os.MkdirAll(filepath.Join(b.project, ".git"), 0o700))
	cfg, err := config.Load(filepath.Join(dir, "config"))
	require.NoError(t, err)
	b.set = cfg.Settings()

	b.hub = app.AddSession(agtermtest.Session{Name: "agterm-hub", Cwd: dir, Left: agtermtest.Pane{Foreground: []string{"claude"}}})
	b.home = app.AddSession(agtermtest.Session{Name: "app", Workspace: "work", Cwd: b.project})
	b.runs(b.hub, "boss")

	record, err := store.Open(t.Context(), filepath.Join(dir, "hub.db"), "mac")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, record.Close()) })
	hub := store.Hub{Window: app.Window(), Machine: "mac", Socket: app.Socket(), Session: b.hub, Pane: b.pane(b.hub), Agent: "claude"}
	require.NoError(t, record.SaveHub(t.Context(), hub))
	b.stub()
	b.Window = New(Params{Hub: hub, Store: record, Agterm: leaving{agterm.New(app.Socket()), b}, Agents: agents.NewRegistry(b.coder, b.robot),
		Dialogs: b.dialogs, Sessions: b.sessions, Center: b.center, Lists: []Lists{b.lists}, Forges: b.forges, Messages: b.messages, Summaries: b.sums,
		Images: images.New(filepath.Join(dir, "pictures"), filepath.Join(dir, "home")), Words: words.New(cfg, "/bin/agterm-hub"),
		Settings: func() config.Settings { return b.set }, Home: filepath.Join(dir, "home"), Now: func() time.Time { return b.clock() }, Finder: func(context.Context, string) error { return nil },
		Others: func() []*Window { return b.others }})
	return b
}

func (b *bench) restarts() {
	b.t.Helper()
	b.jobs.Wait()
	p := b.Params
	p.Since = b.live.Now()
	b.Window = New(p)
	b.round()
}

// checkout makes a project beside app and gives its folder.
func (b *bench) checkout(name string) string {
	b.t.Helper()
	res := filepath.Join(b.dir, name)
	require.NoError(b.t, os.MkdirAll(filepath.Join(res, ".git"), 0o700))
	return res
}

// beside adds another window with a hub, after a first round. It has a session of the project in the workspace.
func (b *bench) beside(name, project, workspace string) *Window {
	b.t.Helper()
	id := b.app.AddWindow(agtermtest.Window{Name: name})
	p := b.Params
	p.Hub.Window = id
	p.Hub.Session = b.app.AddSession(agtermtest.Session{Window: id, Name: "agterm-hub", Cwd: b.dir, Left: agtermtest.Pane{Foreground: []string{"claude"}}})
	p.Hub.Pane = b.pane(p.Hub.Session)
	p.Images = images.New(filepath.Join(b.dir, "pictures of "+id), filepath.Join(b.dir, "home"))
	b.app.AddSession(agtermtest.Session{Window: id, Name: filepath.Base(project), Workspace: workspace, Cwd: project})
	require.NoError(b.t, b.Store.SaveHub(b.ctx(), p.Hub))
	res := New(p)
	require.NoError(b.t, res.Round(b.ctx()))
	b.others = append(b.others, res)
	return res
}

func (b *bench) turnOf(conversation string, _ bool) (agents.Turn, error) {
	if turn := b.turns[conversation]; turn != nil {
		return *turn, nil
	}
	return agents.Turn{State: agents.None}, nil
}

func (b *bench) skillsOf(conversations ...string) ([]agents.Skill, error) {
	for _, conversation := range conversations {
		if res := b.skills[conversation]; len(res) > 0 {
			return res, nil
		}
	}
	return nil, nil
}

func (b *bench) anAgent(name string, talks map[string]string) *agentmocks.AgentMock {
	talk := func(pane string) string {
		b.mu.Lock()
		defer b.mu.Unlock()
		return talks[pane]
	}
	return &agentmocks.AgentMock{
		NameFunc:         func() string { return name },
		RunsFunc:         func(args []string) bool { return args[0] == name },
		InteractiveFunc:  func(entrypoint string) bool { return entrypoint == seen },
		AddPromptFunc:    func(agents.Role) string { return "" },
		AsksTrustFunc:    func(string) bool { return false },
		SkillUseFunc:     func(string) (string, bool) { return "", false },
		TurnFunc:         b.turnOf,
		SkillsFunc:       b.skillsOf,
		RecordFunc:       func(string) string { return "" },
		ConversationFunc: talk,
		ListensFunc:      func(pane string) bool { return talk(pane) != "" && !b.deaf[pane] },
		TakesFunc:        func(pane string, _ agents.Turn) bool { return talk(pane) != "" && !b.deaf[pane] },
		CutOffFunc:       func(string, agents.Turn, float64) bool { return false },
		NotifyFunc:       func(pane string, _ bool) { b.rung = append(b.rung, pane) },
		PendingFunc:      func(string) (agents.Pending, bool) { return agents.Pending{}, false },
		DropFunc:         func(string) {},
		PermissionsFunc:  func(string) []agents.Permission { return nil },
		PromptedFunc:     func(string) float64 { return 0 },
		StatusFunc:       func(string) string { return agterm.StatusIdle },
	}
}

func (b *bench) stub() {
	b.coder = b.anAgent("claude", b.claudes)
	b.coder.RecordFunc = func(conversation string) string { return "/logs/" + conversation + ".jsonl" }
	b.coder.RunsFunc = func(args []string) bool {
		name := config.Program(args)
		return name != "" && (name == "claude" || name == config.NameOf(b.set.SupervisorCommand) ||
			slices.ContainsFunc(b.set.Accounts(""), func(a config.Account) bool { return config.NameOf(a.Line) == name }))
	}
	b.robot = b.anAgent("robot", b.robots)
	b.dialogs = &mocks.DialogsMock{
		DrawnFunc:     func(context.Context, screen.Status) bool { return b.drawn },
		FrontedFunc:   func(context.Context, screen.Pane) bool { return false },
		UnsaidFunc:    func(context.Context, screen.Status) bool { return false },
		LeftOverFunc:  func(context.Context, screen.Status) bool { return false },
		MidwayFunc:    func(context.Context, []screen.Pane) (screen.Pane, bool) { return screen.Pane{}, false },
		LookClearFunc: func(context.Context, []screen.Pane, float64) {},
		KeysFunc:      func(_ context.Context, look screen.Look) *screen.Keys { return b.prompts[look.Pane.ID].Keys },
		TypingFunc:    func(context.Context, screen.Pane, screen.Agent) (bool, error) { return false, nil },
		BegunFunc:     func(context.Context, screen.Status) (bool, error) { return false, nil },
		ReadFunc:      func(_ context.Context, look screen.Look) (screen.Prompt, error) { return b.prompts[look.Pane.ID], nil },
		AnswerFunc: func(context.Context, screen.Look, string, []screen.Pick) (screen.Result, error) {
			return screen.Resolved, nil
		},
		PermitFunc: func(context.Context, screen.Look, string, int) (screen.Result, error) { return screen.Resolved, nil },
		PressFunc:  func(context.Context, screen.Look, string, int) (screen.Result, error) { return screen.Resolved, nil },
		CloseFunc:  func(context.Context, screen.Look, string) (bool, error) { return true, nil },
	}
	b.sessions = &mocks.SessionsMock{
		OpenFunc: b.open,
		ReopenFunc: func(node agterm.Session, t store.Task) (store.Reopen, error) {
			return store.Reopen{Conversation: t.Conversation, Cwd: node.Cwd}, nil
		},
		WorkFolderFunc: func(node agterm.Session, _ store.Task) string { return node.Cwd },
		TrustFunc:      func(context.Context, sessions.Place, string, string) (bool, error) { return false, nil },
		LimitsFunc:     func(context.Context) (sessions.Limits, error) { return sessions.Limits{}, nil },
		ProjectsFunc:   func(open []string) []string { return open },
		CheckoutFunc:   new(sessions.Sessions).Checkout,
	}
	b.center = &mocks.CenterMock{
		ShowingFunc:   func() bool { return false },
		ShowFunc:      func(context.Context) {},
		RestoreFunc:   func(context.Context) {},
		BringBackFunc: func(context.Context, agterm.Session) {},
		OldRulesFunc:  func() string { return "" },
		OpenViewFunc:  func(context.Context, agterm.Overlay) error { return nil },
		CloseViewFunc: func(context.Context, agterm.Session) error { return nil },
	}
	b.lists = &mocks.ListsMock{NameFunc: func() string { return "forge" }, StateFunc: func(context.Context, string, []int64, func(string, float64) int64) []inbox.List { return nil }}
	b.forges = &mocks.ForgesMock{
		NameFunc:    b.lists.Name,
		SettleFunc:  func(context.Context, string, forge.View) {},
		AddressFunc: func(_ context.Context, project string) string { return "github.com/owner/" + filepath.Base(project) },
		TitleFunc:   func(forge.Named, bool) string { return "" },
		CodeFunc:    func(string, activity.Day) ([]activity.Code, bool) { return nil, false },
	}
	b.messages = &mocks.MessagesMock{NameFunc: func() string { return "messages" }, SettleFunc: func(string, []string) {}}
	none := ""
	b.sums = &mocks.SummariesMock{
		ReviewFunc:  func(string, string, string, []string, bool) *string { return &none },
		CommandFunc: func(string, string) *string { return &none },
	}
}

// open plays the session a task gets, whose agent listens at once in a conversation named by the task.
func (b *bench) open(_ context.Context, o sessions.Opening) (sessions.Opened, error) {
	id := b.app.AddSession(agtermtest.Session{Name: o.Title, Cwd: o.Project, Parent: b.home, Left: agtermtest.Pane{Foreground: []string{o.Agent}}})
	if o.Agent == b.robot.Name() {
		b.mu.Lock()
		b.robots[b.pane(id)] = "robot/" + o.Title
		b.mu.Unlock()
	} else {
		b.runs(id, "talk of "+o.Title)
	}
	return sessions.Opened{Session: id, PaneID: b.pane(id), Parent: b.home}, nil
}

// runs has a Claude run in the left pane of a session.
func (b *bench) runs(session, conversation string) {
	pane := b.pane(session)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.claudes[pane] = conversation
}

func (b *bench) talk(pane string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.claudes[pane]
}

func (b *bench) pane(session string) string {
	s, ok := b.app.Session(session)
	require.True(b.t, ok, "no session %s", session)
	return s.Left.ID
}

func (b *bench) ctx() context.Context { return b.t.Context() }

func (b *bench) round() {
	b.t.Helper()
	require.NoError(b.t, b.Round(b.ctx()))
	synctest.Wait()
	if b.AtWork() {
		// sqlite waits for a lock with a sleep, which in the bubble ends only once the test sleeps too. A whole second,
		// since the record and the window round a part of one differently
		time.Sleep(time.Second)
		synctest.Wait()
	}
}

// after makes the round that comes once the time has passed.
func (b *bench) after(d time.Duration) {
	b.t.Helper()
	time.Sleep(d)
	b.round()
}

// task is a task in a session of its own, which has read its first text and works. Only opened, which goes
// through the rounds, also has what they do on the way: the calls that open the session and the notes about it.
func (b *bench) task(title string) store.Task {
	b.t.Helper()
	t := b.assigned(title)
	made, err := b.open(b.ctx(), sessions.Opening{Agent: t.Agent, Project: t.Project, Title: title})
	require.NoError(b.t, err)
	require.NoError(b.t, b.Store.BindSession(b.ctx(), t.ID, store.Opened{Session: made.Session, Pane: made.PaneID, Parent: made.Parent}))
	with, err := b.Agents.Get(t.Agent)
	require.NoError(b.t, err)
	require.NoError(b.t, b.Store.BindConversation(b.ctx(), t.ID, store.Bound{Conversation: with.Conversation(made.PaneID), Agent: t.Agent}))
	mail, err := b.Store.Undelivered(b.ctx(), b.id)
	require.NoError(b.t, err)
	for _, m := range mail {
		if m.Task != nil && *m.Task == t.ID {
			require.NoError(b.t, b.Store.LetOut(b.ctx(), m.ID))
		}
	}
	return b.begins(title)
}

// opened is a task whose session the rounds open, as they do for the user.
func (b *bench) opened(title string) store.Task {
	b.t.Helper()
	b.assigned(title)
	b.round() // opens the session
	b.round() // finds its conversation and its mail
	return b.begins(title)
}

func (b *bench) assigned(title string) store.Task {
	b.t.Helper()
	entry, err := b.Store.Add(b.ctx(), store.Entry{Window: b.id, View: store.ViewTasks, Author: store.AuthorUser, Kind: store.KindText, Text: title, State: store.StateOpen}, nil)
	require.NoError(b.t, err)
	t, _, err := b.Store.Assign(b.ctx(), store.Assignment{Entry: entry, Part: 1, Task: store.Task{Window: b.id, Agent: b.set.WorkerAgent, Project: b.project, Title: title}, Words: title, Brief: "the brief"})
	require.NoError(b.t, err)
	require.NoError(b.t, b.Store.FinishEntry(b.ctx(), b.id, entry))
	return t
}

// begins has the session of a task read its first text and work on it.
func (b *bench) begins(title string) store.Task {
	b.t.Helper()
	tasks, err := b.Store.Tasks(b.ctx(), b.id)
	require.NoError(b.t, err)
	for _, t := range tasks {
		if t.Title != title {
			continue
		}
		require.NotEmpty(b.t, t.Conversation)
		b.takes(t)
		b.works(t)
		b.round()
		return t
	}
	b.t.Fatal("the task is not there")
	return store.Task{}
}

// takes has the session of a task read its mail, after the round that lets it out, and gives that.
func (b *bench) takes(t store.Task) []string {
	b.t.Helper()
	mail, err := b.Store.Undelivered(b.ctx(), b.id)
	require.NoError(b.t, err)
	if slices.ContainsFunc(mail, func(m store.Message) bool { return m.Pane == t.Pane && !m.Out }) {
		b.round()
	}
	d, err := b.Store.Claim(b.ctx(), store.Address{Session: t.Session, Pane: t.Pane, Conversation: t.Conversation})
	require.NoError(b.t, err)
	if d == nil {
		return nil
	}
	var ids, texts []string
	for _, letter := range d.Letters {
		ids, texts = append(ids, letter.ID), append(texts, letter.Text)
	}
	require.NoError(b.t, d.Commit(b.ctx(), ids...))
	return texts
}

// works has the Claude of a task in the middle of a turn, and ends has it over with these words.
func (b *bench) works(t store.Task) {
	b.turns[t.Conversation] = &agents.Turn{State: agents.Running, Started: b.live.Now()}
	b.app.ChangeSession(t.Session, func(s *agtermtest.Session) {
		s.Status, s.StatusPane, s.ActivePanes = agterm.StatusActive, agterm.Left, []string{agterm.Left}
	})
}

func (b *bench) ends(t store.Task, said string) {
	turn := b.turns[b.claudes[t.Pane]]
	turn.State, turn.Ended, turn.Said, turn.SaidAt, turn.Reply = agents.Ended, b.live.Now(), said, b.live.Now(), said
	b.app.ChangeSession(t.Session, func(s *agtermtest.Session) { s.Status, s.ActivePanes = agterm.StatusCompleted, nil })
}

func (b *bench) reports(t store.Task, r store.Report) {
	b.t.Helper()
	_, err := b.Store.Report(b.ctx(), store.Caller{Window: b.id, Session: t.Session, Pane: t.Pane, Conversation: t.Conversation}, r)
	require.NoError(b.t, err)
}

// row is a task in the list of the page, nil for one that is not there.
func (b *bench) rowAt(id int64) *rows.Row {
	for _, r := range b.last.Load().rows {
		if r.ID == id {
			return r
		}
	}
	return nil
}

// shows is the state as the page gets it.
func (b *bench) shows(q StateQuery) state {
	b.t.Helper()
	res, err := b.State(b.ctx(), q)
	require.NoError(b.t, err)
	_, err = json.Marshal(res)
	require.NoError(b.t, err)
	return *res.(*state)
}

func TestWindow_TaskRunsFromTheTextToTheCompletedList(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		assert.Equal(t, rows.Working, b.rowAt(task.ID).State)
		assert.Equal(t, "work > app", b.rowAt(task.ID).Place)

		b.reports(task, store.Report{Kind: store.KindStage, Text: "reads the code", Context: store.StageAnalyzing, Minutes: 20})
		b.round()
		assert.Equal(t, store.StageAnalyzing, b.rowAt(task.ID).State)
		assert.Equal(t, "reads the code", b.rowAt(task.ID).Line)
		assert.Equal(t, agterm.StatusActive, b.shows(StateQuery{}).Light)

		b.reports(task, store.Report{Kind: store.KindResult, Text: "the lexer is fixed", Reason: store.ReasonGood})
		b.ends(task, "done")
		b.after(5 * time.Second)
		b.round()
		_, open := b.app.Session(task.Session)
		assert.False(t, open, "its session closes after the result")
		assert.Equal(t, rows.Completed, b.rowAt(task.ID).State)
		assert.Equal(t, agterm.StatusCompleted, b.shows(StateQuery{}).Light)

		b.after(6 * time.Minute)
		shown := b.shows(StateQuery{})
		assert.Empty(t, shown.Tasks)
		require.Len(t, shown.Completed, 1)
		assert.Equal(t, "the lexer is fixed", shown.Completed[0].Line)
		require.NotNil(t, shown.Day)
		assert.Len(t, shown.Day.Runs, 1)
	})
}
