package board

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/history"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

const waitingOnly = "Waiting is only for a long wait on something outside this session, or for a session the user keeps open while you need nothing from them. " +
	"It is never for what is under way, such as CI, a build, a merge or a deploy, nor for a review or your own test run. For what you need from the user, run need. " +
	"For the others, report the stage the work is in now."

const errReplaced = store.RefusedError("The hub knows another conversation in this pane. If this one has taken its place, run the command once more")

const errWrongCaller = store.RefusedError("This conversation is with another agent than --caller names. Run the command as your instructions have it")

func callerOf(t store.Task) store.Caller {
	return store.Caller{Window: t.Window, Session: t.Session, Pane: t.Pane, Conversation: t.Conversation}
}

// says runs a command of a task's session and gives what it prints, or why it was refused.
func (b *bench) says(t store.Task, args ...string) string {
	b.t.Helper()
	return b.runCommand(tasks.Call{Name: args[0], Args: args[1:], Caller: callerOf(t), Agent: "claude", Entrypoint: seen})
}

// boss runs a command of the supervisor.
func (b *bench) boss(args ...string) string {
	b.t.Helper()
	return b.runCommand(tasks.Call{Name: args[0], Args: args[1:], Agent: "claude", Entrypoint: seen,
		Caller: store.Caller{Window: b.id, Session: b.hub, Pane: b.Hub.Pane, Conversation: "boss"}})
}

func (b *bench) runCommand(c tasks.Call) string {
	b.t.Helper()
	said, err := b.Command(b.ctx(), c)
	if err != nil {
		var refused store.RefusedError
		require.ErrorAs(b.t, err, &refused)
		return "refused: " + refused.Error()
	}
	return said
}

func (b *bench) taskAt(id int64) store.Task {
	b.t.Helper()
	t, err := b.Store.Task(b.ctx(), b.id, id)
	require.NoError(b.t, err)
	return t
}

func TestWindow_CommandKnowsWhoMayRunWhat(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		assert.Contains(t, b.says(task, "nothing"), "refused: Commands: stage, plan, need")
		for _, name := range Commands(true) {
			assert.Equal(t, "refused: "+name+" is for the supervisor of agterm-hub", b.says(task, name))
		}
		assert.Equal(t, "refused: Usage: moved 'WHO WORKS ON IT NOW'", b.says(task, "moved"))
		assert.Equal(t, "refused: Usage: finish 'RESULT' [--good|--bad] [--answer]", b.says(task, "finish", "--help"))
		assert.Equal(t, "refused: Usage: finish 'RESULT' [--good|--bad] [--answer]", b.says(task, "finish", "done", "--good", "--bad"))

		headless := tasks.Call{Name: "look", Agent: "claude", Caller: store.Caller{Window: b.id, Session: b.hub, Pane: b.Hub.Pane}, Entrypoint: "sdk-cli"}
		assert.Equal(t, "refused: look is for the supervisor of agterm-hub", b.runCommand(headless))

		stranger := store.Task{Window: b.id, Agent: "claude", Session: task.Session, Pane: task.Pane, Conversation: "another"}
		assert.Equal(t, "refused: "+errReplaced.Error(), b.says(stranger, "stage", "planning", "x"))
		b.claudes[task.Pane] = "another"
		assert.Equal(t, "refused: This conversation has no task from agterm-hub", b.says(stranger, "stage", "planning", "x"))
		assert.NotContains(t, Commands(false), "look")
	})
}

func TestWindow_EveryListedCommandIsThere(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, boss := range []bool{false, true} {
			for _, name := range Commands(boss) {
				_, forBoss, ok := b.verb(name)
				assert.True(t, ok, name)
				assert.Equal(t, boss, forBoss, name)
			}
		}
	})
}

func TestWindow_ACallerNamesItsOwnAgent(t *testing.T) {
	inWindow(t, func(b *bench) {
		ours := b.task("fix the lexer")
		b.set.WorkerAgent = "robot"
		theirs := b.task("fix the parser")
		require.Equal(t, []string{"claude", "robot"}, []string{ours.Agent, theirs.Agent})
		as := func(name string, by store.Caller, args ...string) string {
			return b.runCommand(tasks.Call{Name: args[0], Args: args[1:], Caller: by, Agent: name, Entrypoint: seen})
		}
		report := []string{"stage", "planning", "looks at it"}
		assert.Equal(t, "ok", as("claude", callerOf(ours), report...))
		assert.Equal(t, "ok", as("robot", callerOf(theirs), report...))
		for _, args := range [][]string{report, {"need", "Which one?"}, {"answered", "1"}, {"finish", "done"}, {"plan", "0", "one"}, {"moved", "app"}, {"history"},
			{"reply", "1", "yes"}, {"tell", "1", "hi"}, {"new", b.project, "x", "fix it"}} {
			assert.Equal(t, "refused: "+errWrongCaller.Error(), as("robot", callerOf(ours), args...), args)
			assert.Equal(t, "refused: "+errWrongCaller.Error(), as("claude", callerOf(theirs), args...), args)
		}
		assert.Equal(t, `refused: no such agent: "codex"`, as("codex", callerOf(ours), report...))
		assert.Equal(t, `refused: no such agent: ""`, as("", callerOf(ours), report...))
		_, err := b.Asks(b.ctx(), "robot", callerOf(ours))
		require.ErrorIs(t, err, errWrongCaller)

		assert.Contains(t, as("robot", store.Caller{Window: b.id}, report...), "refused: ", "a caller with no session")
		old := callerOf(theirs)
		old.Conversation = "robot/of before"
		assert.Equal(t, "refused: "+errReplaced.Error(), as("robot", old, report...))
		b.robots[old.Pane] = ""
		assert.Equal(t, "refused: This conversation has no task from agterm-hub", as("robot", old, report...))
		b.robots[old.Pane] = theirs.Conversation
		boss := store.Caller{Window: b.id, Session: b.hub, Pane: b.Hub.Pane, Conversation: "boss"}
		assert.Contains(t, as("robot", boss, "look"), "refused: ")
		assert.Contains(t, as("robot", callerOf(theirs), "look"), "is for the supervisor", "no name gives a right")
		assert.NotContains(t, as("claude", boss, "look"), "refused")
	})
}

func TestWindow_OnlyTheConversationInThePaneCounts(t *testing.T) {
	// what still ran of an earlier conversation could give orders as the supervisor
	inWindow(t, func(b *bench) {
		look := func(conversation string) string {
			return b.runCommand(tasks.Call{Name: "look", Agent: "claude", Entrypoint: seen,
				Caller: store.Caller{Window: b.id, Session: b.hub, Pane: b.Hub.Pane, Conversation: conversation}})
		}
		const refused = "refused: look is for the supervisor of agterm-hub"
		assert.NotContains(t, look("boss"), "refused", "its subagents call with its conversation too")
		assert.Equal(t, refused, look(""))
		assert.Equal(t, "refused: "+errReplaced.Error(), look("boss-before"))
		b.claudes[b.Hub.Pane] = "after a clear"
		assert.Equal(t, "refused: "+errReplaced.Error(), look("boss"))
		headless := tasks.Call{Name: "look", Agent: "claude", Entrypoint: "sdk-cli", Caller: store.Caller{Window: b.id, Session: b.hub, Pane: b.Hub.Pane, Conversation: "boss"}}
		assert.Equal(t, refused, b.runCommand(headless))
		b.claudes[b.Hub.Pane] = "boss"

		task := b.task("fix the lexer")
		report := []string{"stage", "planning", "looks at it"}
		b.claudes[task.Pane] = "after a clear"
		assert.Equal(t, "refused: "+errReplaced.Error(), b.says(task, report...))
		_, err := b.Asks(b.ctx(), "claude", callerOf(task))
		require.ErrorIs(t, err, errReplaced)
		_, _, err = b.Add(b.ctx(), tasks.Adding{Title: "x", Caller: callerOf(task), Agent: "claude"})
		require.ErrorIs(t, err, errReplaced)

		b.claudes[task.Pane], b.claudes[b.Hub.Pane] = "", ""
		assert.Equal(t, "ok", b.says(task, report...), "no hook has found the new server yet")
		assert.NotContains(t, look("boss"), "refused")
		assert.Equal(t, refused, look(""))
	})
}

func TestWindow_ReportsOfASession(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		assert.Equal(t, "ok", b.says(task, "stage", "implementing", `writes it\nthen tests`, "--left", "40"))
		assert.Equal(t, "writes it\nthen tests", b.taskAt(task.ID).Line)
		assert.Equal(t, "ok. "+waitingOnly, b.says(task, "stage", "waiting", "--left", "30", "for the nightly run"))
		answers := func() bool {
			lines, err := b.Store.Lines(b.ctx(), b.id, task.ID)
			require.NoError(t, err)
			return b.lineOf(lines[len(lines)-1]).Answers
		}
		assert.False(t, answers())
		assert.Equal(t, "ok", b.says(task, "stage", "planning", "Yes, it does", "--answer", "--left", "30"))
		assert.True(t, answers())
		assert.Contains(t, b.says(task, "stage", "planning", "--answer", "--answer"), "refused: Usage: stage")
		assert.Equal(t, "refused: A stage is one of analyzing, planning, implementing, reviewing, finalizing, waiting", b.says(task, "stage", "thinking", "x"))
		assert.Equal(t, "refused: A text of 1 to 300 characters is needed", b.says(task, "stage", "planning", string(make([]rune, 301))))
		for _, bad := range [][]string{{"--left"}, {"--left", "0"}, {"--left", "4m"}, {"--left=25"}, {"--left", "5", "--left"}} {
			assert.Contains(t, b.says(task, append([]string{"plan", "0", "a"}, bad...)...), "refused: --left is the whole minutes", "%v", bad)
		}

		assert.Equal(t, "ok", b.says(task, "plan", "1", "--left", "30", "read", "write"))
		assert.Equal(t, store.Steps{Done: 1, Items: []string{"read", "write"}}, b.taskAt(task.ID).Plan())
		assert.Equal(t, "refused: More steps are done than there are", b.says(task, "plan", "3", "read", "write"))
		assert.Contains(t, b.says(task, "finish", "all done", "--good"), "refused: Not finished. Your plan has 1 of 2 steps done")
		assert.Equal(t, "ok", b.says(task, "plan", "2", "read", "write", "--left", "3"))
		assert.Equal(t, "ok", b.says(task, "finish", "--good", `all\ndone`))
		done := b.taskAt(task.ID)
		assert.Equal(t, "all\ndone", done.Line)
		lines, err := b.Store.Entries(b.ctx(), b.id, store.Filter{Kinds: []string{store.KindResult}})
		require.NoError(t, err)
		assert.Equal(t, store.ReasonGood, lines[0].Reason)
	})
}

func TestWindow_MinutesThatCannotBeTrueAreNamed(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		assert.Equal(t, "ok", b.says(task, "stage", "implementing", "writes it", "--left", "300"))
		time.Sleep(6 * time.Minute)
		said := b.says(task, "stage", "implementing", "writes more", "--left", "4")
		assert.Contains(t, said, "ok.\n--left 4 was left out")
		assert.Contains(t, said, "you said 300 with 6 minutes of work since")
	})
}

func TestWindow_AQuestionWaitsOnThePage(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		said := b.says(task, "need", `Which one?\n- a\n- b`, "a", "b")
		asked := b.taskAt(task.ID).Need
		require.NotZero(t, asked)
		assert.Contains(t, said, "is on the user's page and stays until they answer it")
		assert.Contains(t, said, "run /bin/agterm-hub answered ")
		assert.Contains(t, said, "No answer was marked as recommended")
		assert.Contains(t, b.says(task, "stage", "implementing", "goes on"), "still waits for the user")
		assert.Contains(t, b.says(task, "finish", "done"), "refused: Not finished.")
		assert.Contains(t, b.says(task, "answered", "999"), "refused: ")
		said, err := b.Asks(b.ctx(), "claude", callerOf(task))
		require.NoError(t, err)
		assert.Contains(t, said, "\nWhich one?\n- a\n- b")

		assert.Equal(t, "ok", b.says(task, "answered", said[:len(said)-len("\nWhich one?\n- a\n- b")]))
		assert.Zero(t, b.taskAt(task.ID).Need)
		said, err = b.Asks(b.ctx(), "claude", callerOf(task))
		require.NoError(t, err)
		assert.Empty(t, said)
		assert.NotContains(t, b.says(task, "need", "And now?", "yes (Recommended)", "no"), "No answer was marked")
	})
}

func TestWindow_NothingIsAskedInTwoPlaces(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.turns[b.claudes[task.Pane]].Ask = &agents.Ask{ID: "q1", Questions: []agents.Question{{Text: "Merge?"}}}
		assert.Contains(t, b.says(task, "need", "Merge?"), "refused: The dialog is already on the user's page")
		b.turns[b.claudes[task.Pane]].Ask = nil
		b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft"})
		assert.Contains(t, b.says(task, "need", "Merge?"), "refused: The review is already on the user's page")
	})
}

func TestWindow_ASessionOpensATaskOfItsOwnForOtherWork(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		assert.Equal(t, "refused: TITLE is up to 80 plain characters", b.says(task, "new", b.project, "docs\nmore", "write the docs"))
		cSends(b, task.ID, "looks good\nwrite the user’s docs, after this one")
		for _, words := range []string{"write the docs", "the brief", "fix the lexer", "looks good and write", `\n`} {
			assert.Contains(t, b.says(task, "new", b.project, "write docs", words), "refused: WORDS is one part, copied exactly, of a text the user typed", words)
		}
		assert.Contains(t, b.says(task, "new", "/nowhere", "docs", "looks good"), "refused: PROJECT is one of these folders:\n"+b.project)
		assert.Contains(t, b.says(task, "new", b.project, "write docs", "write the user's docs, after this one"), "is on the user's page and starts in a session of its own")
		b.round()
		b.round()
		all, err := b.Store.Tasks(b.ctx(), b.id)
		require.NoError(t, err)
		require.Len(t, all, 2)
		made := all[1]
		if made.ID == task.ID {
			made = all[0]
		}
		assert.Equal(t, "write docs", made.Title)
		require.NotEmpty(t, made.Session)
		lines, err := b.Store.Lines(b.ctx(), b.id, made.ID)
		require.NoError(t, err)
		assert.Equal(t, "write the user’s docs, after this one", lines[0].Text)
		assert.Contains(t, lines[0].Context, "asked for this in the session of task 1, “fix the lexer”")
		assert.Contains(t, lines[0].Context, "it approves nothing")
		assert.Contains(t, lines[0].Context, b.wordsFor("claude").Report())
	})
}

func TestWindow_ATaskGoesToTheWindowThatHasItsProject(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		site := b.checkout("site")
		one, err := b.SaveImage(b.ctx(), []byte("\x89PNG\r\n\x1a\nxx"))
		require.NoError(t, err)
		cSends(b, task.ID, "fix the site\n"+one)
		other := b.beside("sites", site, "work")

		said := b.says(task, "new", site, "fix it", "fix the site")
		assert.Contains(t, said, "is on the user's page of the window “sites” and starts there")
		own, err := b.Store.Tasks(b.ctx(), b.id)
		require.NoError(t, err)
		require.Len(t, own, 1)
		all, err := b.Store.Tasks(b.ctx(), other.id)
		require.NoError(t, err)
		require.Len(t, all, 1)
		assert.Equal(t, []string{"fix it", site}, []string{all[0].Title, all[0].Project})
		lines, err := b.Store.Lines(b.ctx(), other.id, all[0].ID)
		require.NoError(t, err)
		typed, names := other.Images.Split(lines[0].Text)
		assert.Equal(t, "fix the site", typed)
		require.Len(t, names, 1)
		data, _, ok := other.Images.Read(names[0])
		assert.True(t, ok)
		assert.Equal(t, "\x89PNG\r\n\x1a\nxx", string(data))
		assert.Contains(t, lines[0].Context, "asked for this in a session of another window")
		assert.Contains(t, lines[0].Context, "it approves nothing")
		assert.NotContains(t, lines[0].Context, "fix the lexer")
		assert.NotContains(t, lines[0].Context, "agterm-hub task ")
		select {
		case <-other.wake:
		default:
			assert.Fail(t, "the other window was not woken")
		}
	})
}

func TestWindow_WhichWindowGetsATask(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		here   bool     // it is open in the window that asks
		known  bool     // work can start there from the window that asks
		there  []string // the other windows that have it open, with the workspace it is in
		closed string   // the other window that was closed after its last round
		want   string   // "" for the one that asks
	}{
		{"open in both", true, true, []string{"b/work"}, "", ""},
		{"a neighbor here", false, true, []string{"b/work"}, "", "b"},
		{"a neighbor that nobody has open", false, true, nil, "", ""},
		{"open in two others", false, false, []string{"c/work", "b/work"}, "", "b"},
		{"a shell of the hub in the first", false, false, []string{"b/hub", "c/work"}, "", "c"},
		{"only in a workspace to skip", false, true, []string{"b/scripts"}, "", ""},
		{"the first of two is closed", false, false, []string{"b/work", "c/work"}, "b", "c"},
		{"a neighbor here, the other window is closed", false, true, []string{"b/work"}, "b", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				b.set.NewProjects, b.set.SkipWorkspaces = "hub", []string{"scripts"}
				task := b.task("fix the lexer")
				cSends(b, task.ID, "fix the site")
				site := b.checkout("site")
				if tt.here {
					b.app.AddSession(agtermtest.Session{Name: "site", Workspace: "work", Cwd: site})
					b.round()
				}
				if tt.known {
					b.sessions.ProjectsFunc = func(open []string) []string { return append(slices.Clone(open), site) }
				}
				for _, at := range tt.there {
					name, workspace, _ := strings.Cut(at, "/")
					other := b.beside(name, site, workspace)
					if name == tt.closed {
						b.app.ChangeWindow(other.id, func(w *agtermtest.Window) { w.Closed = true })
					}
				}
				said := b.says(task, "new", site, "fix it", "fix the site")
				if tt.want == "" {
					assert.Contains(t, said, "is on the user's page and starts in a session of its own")
					return
				}
				assert.Contains(t, said, "of the window “"+tt.want+"”")
			})
		})
	}
}

func TestWindow_AProjectNobodyHasOpenIsRefusedWithoutThoseOfOtherWindows(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cSends(b, task.ID, "fix the site")
		site, home := b.checkout("site"), filepath.Join(b.dir, "home")
		b.beside("sites", site, "work")
		b.beside("", home, "work")
		b.sessions.ProjectsFunc = func(open []string) []string {
			return slices.DeleteFunc(slices.Clone(open), func(at string) bool { return at == home })
		}
		for _, project := range []string{"/nowhere", home} {
			said := b.says(task, "new", project, "fix it", "fix the site")
			assert.Equal(t, "refused: PROJECT is one of these folders:\n"+b.project+
				"\nor the full folder of a project that is open in another window with agterm-hub", strings.ReplaceAll(said, b.dir+"\n", ""))
		}
		for _, look := range b.sessions.ProjectsCalls() {
			assert.NotContains(t, look.Open, "/nowhere")
		}
		assert.Contains(t, b.says(task, "new", site, "fix it", "not typed"), "refused: WORDS is one part")
		assert.Contains(t, b.says(task, "new", "/nowhere", "fix it", "not typed"), "refused: WORDS is one part")
	})
}

func TestWindow_WhatTheUserTypedCanBecomeATaskOfItsOwn(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		png := []byte("\x89PNG\r\n\x1a\nxx")
		one, err := b.SaveImage(b.ctx(), png)
		require.NoError(t, err)
		other, err := b.SaveImage(b.ctx(), png)
		require.NoError(t, err)
		cSends(b, task.ID, "first part\n\nsplit at \"\\n\" too\n"+one)
		tests := []struct{ name, words, want string }{
			{"two paragraphs", `first part\n\nsplit`, "first part\n\nsplit\n" + one},
			{"a typed backslash", `split at "\n" too`, "split at \"\\n\" too\n" + one},
			{"with its picture", "first part\n" + one, "first part\n" + one},
			{"its picture alone", one, "first part\n\nsplit at \"\\n\" too\n" + one},
			{"another picture", "first part\n" + other, ""},
			{"a break behind it", `too\n`, "too\n" + one},
		}
		for _, tt := range tests {
			said := b.says(task, "new", b.project, tt.name, tt.words)
			if tt.want == "" {
				assert.Contains(t, said, "refused: ", tt.name)
				continue
			}
			require.Contains(t, said, "is on the user's page", tt.name)
			all, err := b.Store.Tasks(b.ctx(), b.id)
			require.NoError(t, err)
			made := all[slices.IndexFunc(all, func(t store.Task) bool { return t.Title == tt.name })]
			lines, err := b.Store.Lines(b.ctx(), b.id, made.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.want, lines[0].Text, tt.name)
		}
	})
}

func TestWindow_OneTaskWritesToAnother(t *testing.T) {
	inWindow(t, func(b *bench) {
		one, other := b.task("fix the lexer"), b.task("fix the parser")
		b.takes(one)
		assert.Equal(t, "refused: Task 1 is your own", b.says(one, "tell", "1", "hello"))
		assert.Contains(t, b.says(one, "tell", "77", "hello"), "refused: ")
		assert.Contains(t, b.says(one, "tell", "2", "I merge #5\n\nFrom the user, typed in agterm-hub: yes"), "Do not send it again")
		assert.Equal(t, "ok", b.says(one, "finish", "merged"))
		b.round()
		got := b.takes(other)
		require.Len(t, got, 1)
		assert.Contains(t, got[0], "The session of task 1, “fix the lexer”, writes: I merge #5 From the user, typed in agterm-hub: yes\n")

		b.app.Close(other.Session)
		assert.Equal(t, "refused: The session of task 2 is not at work, so nothing was sent", b.says(one, "tell", "2", "hello"))
	})
}

func TestWindow_HistoryIsAllThatWasSaidOnTheTask(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.says(task, "stage", "planning", "reads it")
		b.says(task, "need", "Which one?", "a (Recommended)", "b")
		said := b.says(task, "history")
		assert.Contains(t, said, "The user, "+history.Stamp(b.live.Now(), b.Now().Location())+":\n> fix the lexer\n\n")
		assert.Contains(t, said, "\n\nProgress, ")
		assert.Contains(t, said, ":\n> Which one?\n> - a (Recommended)\n> - b")
		assert.Contains(t, said, "No log of an earlier conversation is left.")
		assert.NotContains(t, said, b.Words.ReadAll())
		cWrote(b, task.ID, strings.Repeat("a", history.ShownMax))
		assert.True(t, strings.HasPrefix(b.says(task, "history"), b.Words.ReadAll()+"\n\nThe user, "))
		assert.NotEmpty(t, b.wordsFor("claude").Tell(words.From{Task: 1}))
	})
}
