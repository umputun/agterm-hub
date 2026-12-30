package board

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
	"github.com/umputun/agterm-hub/app/words"
)

func callerOf(t store.Task) store.Caller {
	return store.Caller{Window: t.Window, Session: t.Session, Pane: t.Pane, Conversation: t.Conversation}
}

// says runs a command of a task's session and gives what it prints, or why it was refused.
func (b *bench) says(t store.Task, args ...string) string {
	b.t.Helper()
	return b.runCommand(Call{Name: args[0], Args: args[1:], Caller: callerOf(t), Entrypoint: calledFrom})
}

// boss runs a command of the supervisor.
func (b *bench) boss(args ...string) string {
	b.t.Helper()
	return b.runCommand(Call{Name: args[0], Args: args[1:], Entrypoint: calledFrom,
		Caller: store.Caller{Window: b.id, Session: b.hub, Pane: b.Hub.Pane, Conversation: "boss"}})
}

func (b *bench) runCommand(c Call) string {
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
			assert.Equal(t, "refused: "+name+" is for agterm-hub's own Claude", b.says(task, name))
		}
		assert.Equal(t, "refused: Usage: moved 'WHO WORKS ON IT NOW'", b.says(task, "moved"))
		assert.Equal(t, "refused: Usage: finish 'RESULT' [--good|--bad] [--answer]", b.says(task, "finish", "--help"))
		assert.Equal(t, "refused: Usage: finish 'RESULT' [--good|--bad] [--answer]", b.says(task, "finish", "done", "--good", "--bad"))

		headless := Call{Name: "look", Caller: store.Caller{Window: b.id, Session: b.hub, Pane: b.Hub.Pane}, Entrypoint: "sdk-cli"}
		assert.Equal(t, "refused: look is for agterm-hub's own Claude", b.runCommand(headless))

		stranger := store.Task{Window: b.id, Session: task.Session, Pane: task.Pane, Conversation: "another"}
		assert.Equal(t, "refused: This conversation has no task from agterm-hub", b.says(stranger, "stage", "planning", "x"))
		assert.NotContains(t, Commands(false), "look")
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
		said, err := b.Asks(b.ctx(), callerOf(task))
		require.NoError(t, err)
		assert.Contains(t, said, "\nWhich one?\n- a\n- b")

		assert.Equal(t, "ok", b.says(task, "answered", said[:len(said)-len("\nWhich one?\n- a\n- b")]))
		assert.Zero(t, b.taskAt(task.ID).Need)
		said, err = b.Asks(b.ctx(), callerOf(task))
		require.NoError(t, err)
		assert.Empty(t, said)
		assert.NotContains(t, b.says(task, "need", "And now?", "yes (Recommended)", "no"), "No answer was marked")
	})
}

func TestWindow_NothingIsAskedInTwoPlaces(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.turns[b.logs[task.Pane]].Ask = &transcript.Ask{ID: "q1", Questions: []transcript.Question{{Text: "Merge?"}}}
		assert.Contains(t, b.says(task, "need", "Merge?"), "refused: The dialog is already on the user's page")
		b.turns[b.logs[task.Pane]].Ask = nil
		b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft"})
		assert.Contains(t, b.says(task, "need", "Merge?"), "refused: The review is already on the user's page")
	})
}

func TestWindow_ASessionOpensATaskOfItsOwnForOtherWork(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		assert.Contains(t, b.says(task, "new", "/nowhere", "docs", "write the docs"), "refused: PROJECT is one of these folders:\n"+b.project)
		assert.Equal(t, "refused: TITLE is up to 80 plain characters", b.says(task, "new", b.project, "docs\nmore", "write the docs"))
		cSends(b, task.ID, "looks good\nwrite the user’s docs, after this one")
		for _, words := range []string{"write the docs", "the brief", "fix the lexer", "looks good and write", `\n`} {
			assert.Contains(t, b.says(task, "new", b.project, "write docs", words), "refused: WORDS is one part, copied exactly, of a text the user typed", words)
		}
		assert.Contains(t, b.says(task, "new", b.project, "write docs", "write the user's docs, after this one"), "is on the user's page and starts in a session of its own")
		b.round()
		b.round()
		tasks, err := b.Store.Tasks(b.ctx(), b.id)
		require.NoError(t, err)
		require.Len(t, tasks, 2)
		made := tasks[1]
		if made.ID == task.ID {
			made = tasks[0]
		}
		assert.Equal(t, "write docs", made.Title)
		require.NotEmpty(t, made.Session)
		lines, err := b.Store.Lines(b.ctx(), b.id, made.ID)
		require.NoError(t, err)
		assert.Equal(t, "write the user’s docs, after this one", lines[0].Text)
		assert.Contains(t, lines[0].Context, "asked for this in the session of task 1, “fix the lexer”")
		assert.Contains(t, lines[0].Context, "it approves nothing")
		assert.Contains(t, lines[0].Context, b.Words.Report())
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
			tasks, err := b.Store.Tasks(b.ctx(), b.id)
			require.NoError(t, err)
			made := tasks[slices.IndexFunc(tasks, func(t store.Task) bool { return t.Title == tt.name })]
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
		assert.Contains(t, said, "The user, "+b.stamp(b.now())+":\n> fix the lexer\n\n")
		assert.Contains(t, said, "\n\nProgress, ")
		assert.Contains(t, said, ":\n> Which one?\n> - a (Recommended)\n> - b")
		assert.Contains(t, said, "No log of an earlier conversation is left.")
		long := b.wholly(string(make([]rune, shownMax+1)))
		assert.Contains(t, long, b.Words.ReadAll()+"\n\n")
		assert.NotEmpty(t, b.Words.Tell(words.From{Task: 1}))
	})
}
