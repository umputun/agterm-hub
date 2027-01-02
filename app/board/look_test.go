package board

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
)

// aTurn is what the log of a task's Claude says.
func (b *bench) aTurn(t store.Task) *agents.Turn { return b.turns[b.claudes[t.Pane]] }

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
		s.Status, s.StatusPane, s.ActivePanes = agterm.StatusActive, agterm.Left, []string{agterm.Left}
	})
}

// aSays has the Claude of a task say something in its turn.
func (b *bench) aSays(t store.Task, text string) {
	turn := b.aTurn(t)
	turn.Said, turn.SaidAt = text, b.live.Now()
}

// aAsks opens a question dialog there.
func (b *bench) aAsks(t store.Task, questions ...string) {
	ask := &agents.Ask{ID: "q"}
	for _, q := range questions {
		ask.Questions = append(ask.Questions, agents.Question{Text: q, Options: []agents.Option{{Label: "Yes"}, {Label: "No"}}})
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
	t, _, err := b.Store.Join(b.ctx(), store.Joining{About: title, Task: store.Task{Window: b.id, Agent: "claude", Session: session, Pane: b.pane(session),
		Conversation: "talk of " + title, Project: s.Cwd, Title: title, Source: "flow", Quiet: quiet}})
	require.NoError(b.t, err)
	b.turns[b.claudes[t.Pane]] = &agents.Turn{State: agents.Running, Started: b.live.Now()}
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
func (b *bench) aReads(read func(conversation string, typed bool) (agents.Turn, error)) {
	b.coder.TurnFunc = read
}

// aCloses closes the session of a task.
func (b *bench) aCloses(t store.Task) { b.app.Close(t.Session) }

// aGone tells whether the session of a task is closed.
func (b *bench) aGone(t store.Task) bool {
	_, there := b.app.Session(t.Session)
	return !there
}

func (b *bench) aLook() *live.Look {
	b.t.Helper()
	l, err := b.live.Read(b.ctx())
	require.NoError(b.t, err)
	return l
}

func TestWindow_AnAgentIsKnownByItsProgram(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.Claude = []string{"claude", "work-claude=/some/folder"}
		b.set.SupervisorCommand, b.set.Codex, b.set.Agy = "boss --fast", "/opt/tools/codex-session.py", "agy"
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
			{"a script of python", []string{"/opt/Python.app/Contents/MacOS/Python", "/usr/local/bin/claude"}, screen.Claude},
			{"one of a version", []string{"python3.13", "/usr/local/bin/work-claude"}, screen.Claude},
			{"a script of perl", []string{"perl", "/usr/local/bin/claude"}, screen.Claude},
			{"a relative script", []string{"node", "claude"}, screen.Claude},
			{"a line for tcsh", []string{"tcsh", "-c", "claude --resume x"}, screen.Claude},
			{"codex", []string{"node", "/usr/local/bin/codex"}, screen.Codex},
			{"codex of the settings in a framework of python", []string{"/opt/Python.app/Contents/MacOS/Python", "/opt/tools/codex-session.py", "resume", "x"}, screen.Codex},
			{"and with a version", []string{"/usr/bin/python3.13", "/opt/tools/codex-session.py"}, screen.Codex},
			{"agy", []string{"agy"}, screen.Agy},
		} {
			assert.Equal(t, tt.want, b.live.Agent(&agterm.Session{Foreground: tt.args}, agterm.Left), tt.name)
		}
	})
}

func TestWindow_TheSideOfThePaneTellsTheAgentsOfOneCommandApart(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, tt := range []struct{ boss, codex, agy string }{
			{"work claude", "work codex", "agy"},
			{"env ROLE=claude work", "env ROLE=codex work", "agy"},
			{"/opt/bin/work", "~/bin/work", "agy"},
			{"work claude", "codex", "work agy"},
		} {
			b.set.SupervisorCommand, b.set.Codex, b.set.Agy = tt.boss, tt.codex, tt.agy
			want := screen.Codex
			if tt.agy != "agy" {
				want = screen.Agy
			}
			for _, args := range [][]string{{"work"}, {"sh", "/opt/work", "claude"}, {"work", "codex"}} {
				s := agterm.Session{Foreground: args, SplitForeground: args, Surfaces: []agterm.Surface{{PaneID: "P9", Kind: agterm.Left}}}
				assert.Equal(t, screen.Claude, b.live.Agent(&s, agterm.Left), "%v %v", tt, args)
				assert.Equal(t, want, b.live.Agent(&s, agterm.Right), "%v %v", tt, args)
				assert.True(t, b.live.Has(&s, ""), "%v %v", tt, args)
			}
		}
	})
}

func TestWindow_AnAgentWithACommandOfItsOwnIsKnownInEitherPane(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.Claude, b.set.Codex = []string{"claude", "claude2=~/.claude2"}, "/opt/tools/codex-session.py"
		for want, all := range map[screen.Agent][][]string{
			screen.Claude: {{"claude", "codex"}, {"node", "/opt/claude2"}},
			screen.Codex:  {{"codex", "claude"}, {"python3.13", "/opt/tools/codex-session.py", "resume", "x"}},
			screen.Agy:    {{"agy"}},
		} {
			for _, args := range all {
				s := agterm.Session{Foreground: args, SplitForeground: args, Surfaces: []agterm.Surface{{PaneID: "P9", Kind: agterm.Left}}}
				assert.Equal(t, []screen.Agent{want, want}, []screen.Agent{b.live.Agent(&s, agterm.Left), b.live.Agent(&s, agterm.Right)}, "%v", args)
				assert.Equal(t, want == screen.Claude, b.live.Has(&s, ""), "%v", args)
			}
		}
	})
}

func TestWindow_AClaudeUnderAnUnknownNameIsKnownByItsHooks(t *testing.T) {
	inWindow(t, func(b *bench) {
		pane := func(id string) []agterm.Surface { return []agterm.Surface{{PaneID: id, Kind: agterm.Left}} }
		s := agterm.Session{Foreground: []string{"/bin/sh", "/usr/local/bin/mine"}, Surfaces: pane("P9")}
		assert.Empty(t, b.live.Agent(&s, agterm.Left))
		b.claudes["P9"] = "C9"
		assert.Equal(t, screen.Claude, b.live.Agent(&s, agterm.Left))
		assert.Empty(t, b.live.Agent(&agterm.Session{LeftShell: "zsh", Surfaces: pane("P9")}, agterm.Left))
	})
}

// regression: what one agent had in a pane was taken for the conversation of the next one there
func TestWindow_AnAgentLeavesNothingToTheNextOneInItsPane(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) { s.Left.Foreground = []string{"robot"} })
		l := b.aLook()
		_, ok := b.live.Find(task, l)
		assert.False(t, ok, "its hooks still name the conversation")
		assert.False(t, b.live.Unheard(task, l))
		b.robots[task.Pane] = task.Conversation
		_, ok = b.live.Find(task, b.aLook())
		assert.False(t, ok, "the same id in another agent is another conversation")
		assert.True(t, b.live.Left(task, b.aLook()))
		_, at, err := b.promptOf(b.ctx(), task, l, agterm.Left)
		require.NoError(t, err)
		assert.Equal(t, []string{"robot", task.Conversation}, []string{at.Pane.Agent, at.Conversation})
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
		_, err := b.Send(b.ctx(), mail.Send{View: store.ViewTasks, Task: task.ID, Conversation: task.Conversation, Text: "and the parser"})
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
		obstacle := func(t store.Task) error { return b.live.Obstacle(b.ctx(), t, b.aLook()) }
		require.NoError(t, obstacle(task))

		b.deaf[task.Pane] = true
		assert.Equal(t, live.ErrNotListening, obstacle(task))
		b.deaf[task.Pane] = false

		starting := task
		starting.Conversation = ""
		assert.Equal(t, live.ErrStarting, obstacle(starting))

		id := b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: agterm.Right, Title: "a draft", Content: "text"})
		require.NoError(t, obstacle(task), "a review of the other pane")
		b.app.EndReview(id, false)
		id = b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft", Content: "text"})
		assert.Equal(t, live.ErrWaitsThere, obstacle(task))
		b.app.ChangeReview(id, func(r *agtermtest.Review) { r.Later = b.live.Now() })
		require.NoError(t, obstacle(task), "one put aside")
		b.app.EndReview(id, false)

		b.aAsks(task, "Which size?")
		assert.Equal(t, live.ErrWaitsThere, obstacle(task))
		b.aTurn(task).Ask = nil
		b.dialogs.UnsaidFunc = func(_ context.Context, st screen.Status) bool { return st.Task == task.ID }
		assert.Equal(t, live.ErrWaitsThere, obstacle(task), "a prompt no hook tells of")
		b.dialogs.UnsaidFunc = func(context.Context, screen.Status) bool { return false }

		log := b.claudes[task.Pane]
		b.claudes[task.Pane] = ""
		assert.Equal(t, live.ErrUnheard, obstacle(task), "no hook told of it yet")
		for _, conversation := range []string{"", store.NeverStarted} {
			other := task
			other.Conversation = conversation
			assert.False(t, b.live.Unheard(other, b.aLook()), "a Claude that starts, or never did")
		}
		b.claudes[task.Pane] = log

		log = b.claudes[done.Pane]
		b.claudes[done.Pane] = ""
		assert.Equal(t, live.ErrUnreadable, obstacle(b.aTask(done.ID)), "its status line rewrites the file that names the conversation")
		b.claudes[done.Pane] = "another"
		assert.Equal(t, live.ErrEnded, obstacle(b.aTask(done.ID)))
		b.claudes[done.Pane] = log
		b.aCloses(task)
		assert.Equal(t, live.ErrEnded, obstacle(task))
	})
}

func TestWindow_ASessionTheHubOpenedForAProjectComesAfterTheUsersOwn(t *testing.T) {
	inWindow(t, func(b *bench) {
		shell := b.app.AddSession(agtermtest.Session{Name: "app", Workspace: b.set.NewProjects, Cwd: b.project})
		b.app.AddSession(agtermtest.Session{Name: "elsewhere", Workspace: "work", Cwd: b.project, RemoteHost: "other-mac"})
		b.task("fix the lexer")
		last := b.app.AddSession(agtermtest.Session{Name: "notes", Cwd: b.dir})
		top := b.live.TopLevel(b.aLook())
		got := make([]string, 0, len(top))
		for _, s := range top {
			got = append(got, s.ID)
		}
		assert.Equal(t, []string{b.home, last, shell}, got)
	})
}

func TestWindow_AQuestionThatIsHeldWaitsAlsoWhenItsScreenCannotBeRead(t *testing.T) {
	// it had no row until somebody could read its pane
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.drawn = false
		h := cHeld(b, task, cQuestion("Which?", "a", "b"))
		r := b.aRow(task)
		assert.Equal(t, []any{rows.Needs, agterm.Left, "Which?"}, []any{r.State, r.Dialog, r.Line})
		h.Questions = []agents.Question{{Text: "Another?"}}
		h.ID, h.Call = "ask2", "ask2"
		assert.Equal(t, screen.PermissionLine, b.aRow(task).Line, "a check can still refuse this one")
	})
}

func TestWindow_AHeldQuestionThatIsOverIsLetGoByTheRound(t *testing.T) {
	t.Parallel()
	// its hook hung on until somebody looked at the prompt
	for name, end := range map[string]func(b *bench, turn *agents.Turn){
		"the turn ended":    func(b *bench, turn *agents.Turn) { turn.State, turn.Ended = agents.Ended, b.live.Now() },
		"it was closed":     func(b *bench, turn *agents.Turn) { turn.State, turn.Ended = agents.Stopped, b.live.Now() },
		"the next one runs": func(b *bench, turn *agents.Turn) { turn.Started = b.live.Now() },
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				cHeld(b, task, cQuestion("Which?", "a", "b"))
				b.after(time.Second)
				assert.Empty(t, b.coder.DropCalls())
				b.aTurn(task).Ask = nil
				end(b, b.aTurn(task))
				b.round()
				assert.Len(t, b.coder.DropCalls(), 1)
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
				l, err := b.live.Read(b.ctx())
				require.NoError(t, err)
				assert.Equal(t, tt.want, b.live.OnScreen(l.Sessions[task.Session], l))
			})
		})
	}
}
