package board

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/mocks"
	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

// aTurn is what the log of a task's Claude says.
func (b *bench) aTurn(t store.Task) *transcript.Turn { return b.turns[b.logs[t.Pane]] }

// aSession changes the session of a task.
func (b *bench) aSession(t store.Task, change func(s *agtermtest.Session)) {
	b.app.ChangeSession(t.Session, change)
}

// aRests has a session stand still, whatever its agent reported before.
func (b *bench) aRests(t store.Task) {
	b.aSession(t, func(s *agtermtest.Session) { s.Status, s.StatusPane, s.ActivePanes = "", "", nil })
}

// aRuns has something at work in a session after its turn.
func (b *bench) aRuns(t store.Task) {
	b.aSession(t, func(s *agtermtest.Session) {
		s.Status, s.StatusPane, s.ActivePanes = statusActive, left, []string{left}
	})
}

// aSays has the Claude of a task say something in its turn.
func (b *bench) aSays(t store.Task, text string) {
	turn := b.aTurn(t)
	turn.Said, turn.SaidAt = text, b.now()
}

// aAsks opens a question dialog there.
func (b *bench) aAsks(t store.Task, questions ...string) {
	ask := &transcript.Ask{ID: "q"}
	for _, q := range questions {
		ask.Questions = append(ask.Questions, transcript.Question{Text: q, Options: []transcript.Option{{Label: "Yes"}, {Label: "No"}}})
	}
	b.aTurn(t).Ask = ask
}

// aNeeds has a task ask the user, and gives the question.
func (b *bench) aNeeds(t store.Task, text string) int64 {
	b.t.Helper()
	b.reports(t, store.Report{Kind: store.KindNeed, Text: text})
	return b.aTask(t.ID).Need
}

// aFinishes has a task report its result at the end of its turn.
func (b *bench) aFinishes(t store.Task, r store.Report) {
	b.t.Helper()
	r.Kind = store.KindResult
	b.reports(t, r)
	b.ends(t, r.Text)
}

func (b *bench) aTask(id int64) store.Task {
	b.t.Helper()
	t, err := b.Store.Task(b.ctx(), b.id, id)
	require.NoError(b.t, err)
	return t
}

// aLines are the texts of a kind in the log of a task, 0 for no task.
func (b *bench) aLines(task int64, kind string) []string {
	b.t.Helper()
	f := store.Filter{Kinds: []string{kind}}
	if task > 0 {
		f.Tasks = []int64{task}
	}
	lines, err := b.Store.Entries(b.ctx(), b.id, f)
	require.NoError(b.t, err)
	res := make([]string, len(lines))
	for i, e := range lines {
		res[i] = e.Text
	}
	return res
}

// aLine writes a line about a task.
func (b *bench) aLine(e store.Entry) int64 {
	b.t.Helper()
	e.Window = b.id
	if e.View == "" {
		e.View = store.ViewTasks
	}
	id, err := b.Store.Add(b.ctx(), e, nil)
	require.NoError(b.t, err)
	return id
}

// aMails sends something to the session of a task, which it reads at once.
func (b *bench) aMails(t store.Task, kind, text string) {
	b.t.Helper()
	if kind == store.MailAsk {
		entry := b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "how is it?", State: store.StateOpen})
		to := store.Caller{Window: b.id, Session: t.Session, Pane: t.Pane, Conversation: t.Conversation}
		_, err := b.Store.Ask(b.ctx(), store.Question{Entry: entry, Text: text, To: to, Mail: func(int64) string { return text }})
		require.NoError(b.t, err)
	} else {
		_, err := b.Store.Post(b.ctx(), store.Message{Kind: kind, Text: text, Task: &t.ID, Session: t.Session, Pane: t.Pane, Conversation: t.Conversation})
		require.NoError(b.t, err)
	}
	require.Equal(b.t, []string{text}, b.takes(t))
}

// aJoins puts a session that is there on the page.
func (b *bench) aJoins(session, title string, quiet bool) store.Task {
	b.t.Helper()
	b.runs(session, "talk of "+title)
	s, _ := b.app.Session(session)
	t, _, err := b.Store.Join(b.ctx(), store.Joining{About: title, Task: store.Task{Window: b.id, Session: session, Pane: b.pane(session),
		Conversation: "talk of " + title, Project: s.Cwd, Title: title, Source: "flow", Quiet: quiet}})
	require.NoError(b.t, err)
	b.turns[b.logs[t.Pane]] = &transcript.Turn{State: transcript.Running, Started: b.now()}
	return t
}

// aAdded is a session a flow opened, with its task.
func (b *bench) aAdded(title string, quiet bool) store.Task {
	b.t.Helper()
	id := b.app.AddSession(agtermtest.Session{Name: title, Cwd: b.project, Workspace: "flows", Left: agtermtest.Pane{Foreground: []string{"claude"}}})
	t := b.aJoins(id, title, quiet)
	b.works(t)
	b.round()
	return t
}

// aReads has the logs read in a way of its own.
func (b *bench) aReads(read func(path string, look transcript.Look) (transcript.Turn, error)) {
	b.Logs = &mocks.LogsMock{TurnFunc: read}
}

// aCloses closes the session of a task.
func (b *bench) aCloses(t store.Task) { b.app.Close(t.Session) }

// aGone tells whether the session of a task is closed.
func (b *bench) aGone(t store.Task) bool {
	_, there := b.app.Session(t.Session)
	return !there
}

func (b *bench) aLook() *look {
	b.t.Helper()
	l, err := b.read(b.ctx())
	require.NoError(b.t, err)
	return l
}

func TestWindow_AnAgentIsKnownByItsProgram(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.Claude = []string{"claude", "work-claude=/some/folder", "tsx /x/cli.ts", "pnpm exec work-agent", "pnpm claude"}
		b.set.SupervisorCommand, b.set.Codex, b.set.Agy = "boss --fast", "codex", "agy"
		for _, tt := range []struct {
			name string
			args []string
			want screen.Agent
		}{
			{"a shell", nil, ""},
			{"another program", []string{"vim", "notes", "claude"}, ""},
			{"Claude Code", []string{"/usr/local/bin/claude", "--resume", "x"}, screen.Claude},
			{"a launcher from the settings", []string{"/bin/sh", "/usr/local/bin/work-claude"}, screen.Claude},
			{"the one of the supervisor", []string{"boss"}, screen.Claude},
			{"a script line", []string{"/bin/sh", "-c", "env A=1 exec work-claude --resume x"}, screen.Claude},
			{"a quoted one", []string{"/bin/sh", "-c", `"claude" -p`}, screen.Claude},
			{"a line that only names it", []string{"/bin/sh", "-c", "cat claude"}, ""},
			{"codex", []string{"node", "/usr/local/bin/codex"}, screen.Codex},
			{"tcsh", []string{"tcsh", "/opt/work-claude"}, screen.Claude},
			{"csh", []string{"csh", "-c", "work-claude"}, screen.Claude},
			{"node starts tsx", []string{"node", "/x/bin/tsx", "/x/cli.ts"}, screen.Claude},
			{"node starts pnpm", []string{"node", "/x/bin/pnpm", "claude"}, screen.Claude},
			{"tsx script", []string{"tsx", "/x/cli.ts"}, screen.Claude},
			{"pnpm script", []string{"node", "/bin/pnpm", "exec", "work-agent"}, screen.Claude},
			{"pnpm js", []string{"node", "/bin/pnpm.js", "exec", "work-agent"}, screen.Claude},
			{"Claude script", []string{"node", "/opt/claude"}, screen.Claude},
			{"agy script", []string{"node", "/opt/agy"}, screen.Agy},
			{"versioned node", []string{"node22", "/opt/claude"}, screen.Claude},
			{"lua", []string{"lua", "/opt/agy"}, screen.Agy},
			{"macOS Python", []string{"/opt/Python.app/Contents/MacOS/Python", "/opt/claude"}, screen.Claude},
			{"versioned Python", []string{"python3.12", "/opt/claude"}, screen.Claude},
			{"tsx", []string{"tsx", "/opt/agy"}, screen.Agy},
			{"python script", []string{"python3", "/opt/agy"}, screen.Agy},
			{"runner", []string{"npx", "-y", "@openai/codex"}, screen.Codex},
			{"npm", []string{"node", "/opt/bin/codex.js"}, screen.Codex},
			{"codex config", []string{"codex", "-c", "x=y"}, screen.Codex},
			{"an argument", []string{"echo", "codex"}, ""},
			{"agy", []string{"agy"}, screen.Agy},
		} {
			assert.Equal(t, tt.want, b.agent(&agterm.Session{Foreground: tt.args}, left), tt.name)
		}
	})
}

func TestWindow_AClaudeUnderAnUnknownNameIsKnownByItsHooks(t *testing.T) {
	inWindow(t, func(b *bench) {
		pane := func(id string) []agterm.Surface { return []agterm.Surface{{PaneID: id, Kind: left}} }
		s := agterm.Session{Foreground: []string{"/bin/sh", "/usr/local/bin/mine"}, Surfaces: pane("P9")}
		assert.Empty(t, b.agent(&s, left))
		b.logs["P9"] = "/logs/C9.jsonl"
		assert.Equal(t, screen.Claude, b.agent(&s, left))
		assert.Empty(t, b.agent(&agterm.Session{LeftShell: "zsh", Surfaces: pane("P9")}, left))
	})
}

func TestWindow_ARoundReadsTheTreeOnceUntilSomethingHasToGoOut(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		reads := func() int {
			b.app.ForgetRequests()
			b.round()
			return len(b.app.Requests("tree"))
		}
		assert.Equal(t, 1, reads())
		_, err := b.Send(b.ctx(), Send{View: store.ViewTasks, Task: task.ID, Conversation: task.Conversation, Text: "and the parser"})
		require.NoError(t, err)
		assert.Equal(t, 2, reads(), "a text is on its way")
		b.takes(task)
		assert.Equal(t, 1, reads())
	})
}

func TestWindow_WhyASessionTakesNoText(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		done := b.task("fix the parser")
		b.aFinishes(done, store.Report{Text: "fixed"})
		obstacle := func(t store.Task) error { return b.obstacle(b.ctx(), t, b.aLook()) }
		require.NoError(t, obstacle(task))

		b.deaf[task.Pane] = true
		assert.Equal(t, errNotListening, obstacle(task))
		b.deaf[task.Pane] = false

		starting := task
		starting.Conversation = ""
		assert.Equal(t, errStarting, obstacle(starting))

		id := b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: right, Title: "a draft", Content: "text"})
		require.NoError(t, obstacle(task), "a review of the other pane")
		b.app.EndReview(id, false)
		id = b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft", Content: "text"})
		assert.Equal(t, errWaitsThere, obstacle(task))
		b.app.ChangeReview(id, func(r *agtermtest.Review) { r.Later = b.now() })
		require.NoError(t, obstacle(task), "one put aside")
		b.app.EndReview(id, false)

		b.aAsks(task, "Which size?")
		assert.Equal(t, errWaitsThere, obstacle(task))
		b.aTurn(task).Ask = nil
		b.dialogs.UnsaidFunc = func(_ context.Context, st screen.Status) bool { return st.Task == task.ID }
		assert.Equal(t, errWaitsThere, obstacle(task), "a prompt no hook tells of")
		b.dialogs.UnsaidFunc = func(context.Context, screen.Status) bool { return false }

		log := b.logs[task.Pane]
		b.logs[task.Pane] = ""
		assert.Equal(t, errUnheard, obstacle(task), "no hook told of it yet")
		for _, conversation := range []string{"", store.NeverStarted} {
			other := task
			other.Conversation = conversation
			assert.False(t, b.unheard(other, b.aLook()), "a Claude that starts, or never did")
		}
		b.logs[task.Pane] = log

		log = b.logs[done.Pane]
		b.logs[done.Pane] = ""
		assert.Equal(t, errUnreadable, obstacle(b.aTask(done.ID)), "its status line rewrites the file that names the conversation")
		b.logs[done.Pane] = filepath.Join(b.dir, "another.jsonl")
		assert.Equal(t, errEnded, obstacle(b.aTask(done.ID)))
		b.logs[done.Pane] = log
		b.aCloses(task)
		assert.Equal(t, errEnded, obstacle(task))
	})
}

func TestWindow_ATextWaitsForAReceiverThatIsAboutToStart(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.ends(task, "it waits")
		calls := 0
		b.hooks.TakesFunc = func(string, transcript.Turn) bool {
			calls++
			return calls > 3
		}
		require.NoError(t, b.accept(b.ctx(), task, b.aLook(), true))
		assert.Equal(t, 4, calls)

		b.hooks.TakesFunc = func(string, transcript.Turn) bool { return false }
		began := time.Now()
		require.ErrorIs(t, b.accept(b.ctx(), task, b.aLook(), true), errNotListening)
		assert.LessOrEqual(t, time.Since(began), 4*time.Second)

		b.hooks.CutOffFunc = func(string, transcript.Turn, float64) bool { return true }
		require.NoError(t, b.accept(b.ctx(), task, b.aLook(), true), "the user's own words wake a session whose turn was cut off")
		require.ErrorIs(t, b.accept(b.ctx(), task, b.aLook(), false), errNotListening)
	})
}

func TestWindow_ASessionTheHubOpenedForAProjectComesAfterTheUsersOwn(t *testing.T) {
	inWindow(t, func(b *bench) {
		shell := b.app.AddSession(agtermtest.Session{Name: "app", Workspace: b.set.NewProjects, Cwd: b.project})
		b.app.AddSession(agtermtest.Session{Name: "elsewhere", Workspace: "work", Cwd: b.project, RemoteHost: "other-mac"})
		b.task("fix the lexer")
		last := b.app.AddSession(agtermtest.Session{Name: "notes", Cwd: b.dir})
		top := b.topLevel(b.aLook())
		got := make([]string, 0, len(top))
		for _, s := range top {
			got = append(got, s.ID)
		}
		assert.Equal(t, []string{b.home, last, shell}, got)
	})
}

func TestScreenTurn_KnowsWhichCallsHaveTheirResult(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log.jsonl")
	require.NoError(t, os.WriteFile(log, []byte(`{"type":"user","timestamp":"2026-12-29T10:00:00Z","message":{"role":"user","content":"go"}}
{"type":"assistant","timestamp":"2026-12-29T10:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"q1","name":"Read","input":{}}]}}
{"type":"user","timestamp":"2026-12-29T10:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"q1","content":"ok"}]}}
`), 0o600))
	turn, err := transcript.New(transcript.Labels{}, regexp.MustCompile("^$")).Turn(log, transcript.Look{})
	require.NoError(t, err)
	got := screenTurn(log, turn)
	assert.True(t, got.Answered("q1"))
	assert.False(t, got.Answered("q2"))
}

func TestWindow_AQuestionThatIsHeldWaitsAlsoWhenItsScreenCannotBeRead(t *testing.T) {
	// it had no row until somebody could read its pane
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.drawn = false
		h := cHeld(b, task, cQuestion("Which?", "a", "b"))
		r := b.aRow(task)
		assert.Equal(t, []any{rowNeeds, left, "Which?"}, []any{r.State, r.Dialog, r.Line})
		h.Input = json.RawMessage(`{"questions":[{"question":"Another?"}]}`)
		h.ID, h.Call = "ask2", "ask2"
		assert.Equal(t, screen.PermissionLine, b.aRow(task).Line, "a check can still refuse this one")
	})
}

func TestWindow_AHeldQuestionThatIsOverIsLetGoByTheRound(t *testing.T) {
	t.Parallel()
	// its hook hung on until somebody looked at the prompt
	for name, end := range map[string]func(b *bench, turn *transcript.Turn){
		"the turn ended":    func(b *bench, turn *transcript.Turn) { turn.State, turn.Ended = transcript.Ended, b.now() },
		"it was closed":     func(b *bench, turn *transcript.Turn) { turn.State, turn.Ended = transcript.Stopped, b.now() },
		"the next one runs": func(b *bench, turn *transcript.Turn) { turn.Started = b.now() },
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				cHeld(b, task, cQuestion("Which?", "a", "b"))
				b.after(time.Second)
				assert.Empty(t, b.hooks.DropCalls())
				b.aTurn(task).Ask = nil
				end(b, b.aTurn(task))
				b.round()
				assert.Len(t, b.hooks.DropCalls(), 1)
			})
		})
	}
}

func TestWindow_SessionOverThePageIsOnScreenWithIt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		front         func(b *bench) string
		hidden, other bool
		want          bool
	}{
		{"the hub in front", func(b *bench) string { return b.hub }, false, false, true},
		{"another session in front", func(b *bench) string { return b.home }, false, false, false},
		{"the panel is hidden", func(b *bench) string { return b.hub }, true, false, false},
		{"on another Mac", func(b *bench) string { return b.home }, false, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				b.app.ChangeSession(b.hub, func(s *agtermtest.Session) {
					s.Overlays = []agtermtest.Overlay{{Kind: "session", Source: task.Session, Hidden: tt.hidden, Remote: tt.other}}
				})
				b.app.Select(tt.front(b))
				l, err := b.read(b.ctx())
				require.NoError(t, err)
				assert.Equal(t, tt.want, b.onScreen(l.sessions[task.Session], l))
			})
		})
	}
}
