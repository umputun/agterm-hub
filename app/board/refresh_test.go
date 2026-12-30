package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

func (b *bench) aFiled(t store.Task) bool { return b.aTask(t.ID).Archived > 0 }

// aCompleted is a task that shows Completed since this round, in a session that stays open.
func (b *bench) aCompleted(title string) store.Task {
	b.t.Helper()
	task := b.aAdded(title, false)
	b.aFinishes(task, store.Report{Text: "done"})
	require.Equal(b.t, rowCompleted, b.aRow(task).State)
	return task
}

func (b *bench) aOffers(t store.Task, text string) int64 {
	return b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: text, Task: t.ID, State: store.StateFailed, Reason: store.ReasonOffered})
}

func TestWindow_ACompletedTaskLeavesAfterFiveMinutesUnread(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.aCompleted("PR #7")
		b.after(5*time.Minute - time.Second)
		assert.False(t, b.aFiled(task))
		b.after(time.Second)
		assert.True(t, b.aFiled(task))
		on := b.shows(StateQuery{})
		assert.Empty(t, on.Tasks)
		require.Len(t, on.Completed, 1)
		assert.Equal(t, []any{task.ID, rowCompleted, true}, []any{on.Completed[0].ID, on.Completed[0].State, on.Completed[0].New})
		assert.Len(t, b.aLines(task.ID, store.KindDone), 1)

		b.reports(task, store.Report{Kind: store.KindStage, Text: "the footer", Context: store.StageImplementing})
		b.works(task)
		assert.Equal(t, store.StageImplementing, b.aRow(task).State, "one that goes on comes back")
		assert.Empty(t, b.shows(StateQuery{}).Completed)
	})
}

func TestWindow_TheTimeOfFilingComesFromTheSettings(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.FileMinutes = 1
		task := b.aCompleted("PR #7")
		b.after(time.Minute)
		assert.True(t, b.aFiled(task))
	})
}

func TestWindow_WhatShowsOverAResultBeginsTheFiveMinutesAgain(t *testing.T) {
	t.Parallel()
	question := func(b *bench, t store.Task) func() {
		b.aAsks(t, "Which size?")
		return func() { b.aTurn(t).Ask = nil }
	}
	for name, shows := range map[string]func(b *bench, t store.Task) (over func()){
		"a dialog": question,
		"a question that is not drawn yet": func(b *bench, t store.Task) func() {
			b.drawn = false
			return question(b, t)
		},
		"a review": func(b *bench, t store.Task) func() {
			id := b.app.AddReview(agtermtest.Review{Session: t.Session, Title: "a draft", Content: "text"})
			return func() { b.app.EndReview(id, false) }
		},
		"a new result": func(b *bench, t store.Task) func() {
			b.aFinishes(t, store.Report{Text: "done, and the docs"})
			return func() {}
		},
		"a snooze": func(b *bench, t store.Task) func() {
			b.aSession(t, func(s *agtermtest.Session) { s.SnoozedUntil = b.now() + 1e6 })
			return func() { b.aSession(t, func(s *agtermtest.Session) { s.SnoozedUntil = 0 }) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.aCompleted("PR #7")
				b.after(5*time.Minute - time.Second)
				over := shows(b, task)
				b.after(time.Second)
				if name != "a new result" {
					b.after(10 * time.Minute)
				}
				assert.False(t, b.aFiled(task))
				over()
				b.round()
				b.after(5*time.Minute - 2*time.Second)
				assert.False(t, b.aFiled(task))
				b.after(2 * time.Second)
				assert.True(t, b.aFiled(task))
			})
		})
	}
}

func TestWindow_TheFiveMinutesBeginOnceTheSessionIsClosed(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aFinishes(task, store.Report{Text: "fixed"})
		b.aSession(task, func(s *agtermtest.Session) { s.Selected = true })
		b.round()
		b.after(10 * time.Minute)
		assert.False(t, b.aFiled(task))
		b.app.Select(b.home)
		b.round()
		require.True(t, b.aGone(task))
		b.round()
		b.after(5*time.Minute - time.Second)
		assert.False(t, b.aFiled(task))
		b.after(time.Second)
		assert.True(t, b.aFiled(task))
	})
}

func TestWindow_ATextOfTheUserKeepsACompletedTaskInTheList(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.aCompleted("PR #7")
		text := b.aOffers(task, "and push it")
		b.after(10 * time.Minute)
		assert.False(t, b.aFiled(task))
		require.NoError(t, b.DropOffered(b.ctx(), text))
		b.round()
		assert.True(t, b.aFiled(task))

		sent := b.aCompleted("PR #8")
		b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "and the docs", Task: sent.ID, State: store.StateOpen})
		b.after(10 * time.Minute)
		assert.False(t, b.aFiled(sent))
	})
}

func TestWindow_AnAnswerStaysUntilItWasRead(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.aAdded("PR #7", false)
		b.aFinishes(task, store.Report{Text: "It is the cache.", Context: store.KindAnswer})
		b.round()
		b.after(10 * time.Minute)
		assert.False(t, b.aFiled(task))
		assert.True(t, b.rowAt(task.ID).Answer)
		require.NoError(t, b.See(b.ctx(), task.ID, b.rowAt(task.ID).Last))
		b.round()
		b.after(5*time.Minute - time.Second)
		assert.False(t, b.aFiled(task))
		b.after(time.Second)
		assert.True(t, b.aFiled(task))
	})
}

func TestWindow_ATaskWhoseSessionClosedLeavesByItselfOnlyWhenItWasAdded(t *testing.T) {
	inWindow(t, func(b *bench) {
		added, own, offered := b.aAdded("PR #7", false), b.task("fix the lexer"), b.aAdded("PR #8", false)
		text := b.aOffers(offered, "merge it")
		for _, task := range []store.Task{added, own, offered} {
			b.aCloses(task)
		}
		b.round()
		b.after(5*time.Minute - time.Second)
		assert.False(t, b.aFiled(added))
		b.after(time.Second)
		assert.Equal(t, []bool{true, false, false}, []bool{b.aFiled(added), b.aFiled(own), b.aFiled(offered)})
		assert.True(t, b.rowAt(own.ID).Again)
		assert.Empty(t, b.shows(StateQuery{}).Completed)

		require.NoError(t, b.Leave(b.ctx(), own.ID, 0))
		assert.True(t, b.aFiled(own), "once the user opened and left it")
		assert.Empty(t, b.aLines(own.ID, store.KindDone))
		require.NoError(t, b.Leave(b.ctx(), offered.ID, 0))
		assert.False(t, b.aFiled(offered))
		require.NoError(t, b.DropOffered(b.ctx(), text))
		b.after(6 * time.Minute)
		assert.True(t, b.aFiled(offered))
	})
}

func TestWindow_OnlyAClosedSessionTakesAnUnfinishedTaskOffTheList(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.NoError(t, b.Leave(b.ctx(), task.ID, 0))
		b.after(10 * time.Minute)
		assert.False(t, b.aFiled(task))
		assert.Empty(t, b.leaving)
	})
}

func TestWindow_ATaskTheUserLeftStaysWhileItsSessionWaits(t *testing.T) {
	t.Parallel()
	for name, shows := range map[string]func(b *bench, t store.Task) (over func()){
		"a dialog": func(b *bench, t store.Task) func() {
			b.aAsks(t, "Which size?")
			return func() { b.aTurn(t).Ask = nil }
		},
		"one that is not drawn yet": func(b *bench, t store.Task) func() {
			b.drawn = false
			b.aAsks(t, "Which size?")
			return func() { b.aTurn(t).Ask = nil }
		},
		"a snooze": func(b *bench, t store.Task) func() {
			b.aSession(t, func(s *agtermtest.Session) { s.SnoozedUntil = b.now() + 1e6 })
			return func() { b.aSession(t, func(s *agtermtest.Session) { s.SnoozedUntil = 0 }) }
		},
		"a row that cannot be read": func(b *bench, t store.Task) func() {
			logs := b.Logs
			b.aReads(func(path string, look transcript.Look) (transcript.Turn, error) {
				if path == b.logs[t.Pane] {
					return transcript.Turn{}, errors.New("no log")
				}
				return b.turnOf(path, look)
			})
			return func() { b.Logs = logs }
		},
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.aCompleted("PR #7")
				require.NoError(t, b.See(b.ctx(), task.ID, b.rowAt(task.ID).Last))
				over := shows(b, task)
				require.NoError(t, b.Leave(b.ctx(), task.ID, b.rowAt(task.ID).Result))
				assert.False(t, b.aFiled(task))
				over()
				b.round()
				assert.True(t, b.aFiled(task))
			})
		})
	}
}

func TestWindow_WhichListACompletedTaskIsIn(t *testing.T) {
	inWindow(t, func(b *bench) {
		first, moved := b.aCompleted("PR #1"), b.aAdded("PR #2", false)
		b.aFinishes(moved, store.Report{Text: "another one has it", Context: store.StageMoved})
		b.round()
		b.after(6 * time.Minute)
		require.True(t, b.aFiled(first))
		late := b.aCompleted("PR #3")
		b.aOffers(late, "merge it")
		b.after(23*time.Hour + time.Minute)
		third := b.aCompleted("PR #4")
		b.after(time.Hour)
		require.True(t, b.aFiled(third))
		require.Empty(t, b.TakeOff(b.ctx(), nil, nil))
		for _, u := range b.rowAt(late.ID).Unsent {
			require.NoError(t, b.DropOffered(b.ctx(), u.ID))
		}
		b.round()

		shown := func(q StateQuery) (now, older []int64, count int) {
			on := b.shows(q)
			for _, r := range on.Completed {
				if *r.Older {
					older = append(older, r.ID)
				} else {
					now = append(now, r.ID)
				}
			}
			return now, older, on.Older
		}
		now, older, count := shown(StateQuery{})
		assert.Equal(t, []any{[]int64{third.ID, late.ID}, []int64(nil), 1}, []any{now, older, count}, "by when it was filed, in the order of the results")
		_, older, _ = shown(StateQuery{Every: true})
		assert.Equal(t, []int64{first.ID}, older, "one that moved is in neither")
		_, older, _ = shown(StateQuery{Task: first.ID})
		assert.Equal(t, []int64{first.ID}, older)
	})
}

func TestWindow_TheBarMovesOnlyWhileTheSessionWorks(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		moves := func() bool {
			r := b.aRow(task)
			bar, ok := b.aTask(task.ID).Bar()
			require.True(t, ok)
			assert.Contains(t, string(r.Pace), `"since"`)
			return bar.Since > 0
		}
		assert.JSONEq(t, `{}`, string(b.aRow(task).Pace))
		b.reports(task, store.Report{Kind: store.KindStage, Text: "on it", Context: store.StageImplementing, Minutes: 20})
		assert.True(t, moves())
		before := b.aTask(task.ID)
		b.after(time.Second)
		assert.Equal(t, before, b.aTask(task.ID), "one write for each change")
		asked := b.aNeeds(task, "Which one?")
		assert.False(t, moves())
		require.NoError(t, b.Store.Answered(b.ctx(), task.ID, asked))
		assert.True(t, moves())
		id := b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft", Content: "text"})
		assert.False(t, moves())
		b.app.EndReview(id, false)
		assert.True(t, moves())
		b.reports(task, store.Report{Kind: store.KindStage, Text: "the nightly run", Context: store.StageWaiting, Minutes: 5})
		assert.False(t, moves())
	})
}

func TestWindow_TheTimeOfATaskRunsWhileItDoesNotWaitForTheUser(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		runs := func() bool {
			r := b.aRow(task)
			assert.InDelta(t, b.aTask(task.ID).IdleSince, r.IdleSince, 0.001)
			return r.IdleSince == 0
		}
		assert.True(t, runs())
		asked := b.aNeeds(task, "Which one?")
		assert.False(t, runs())
		time.Sleep(time.Minute)
		require.NoError(t, b.Store.Answered(b.ctx(), task.ID, asked))
		assert.True(t, runs())
		assert.InDelta(t, 60, b.rowAt(task.ID).Idle, 1)
		id := b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft", Content: "text"})
		assert.False(t, runs())
		b.app.EndReview(id, false)
		b.reports(task, store.Report{Kind: store.KindStage, Text: "the nightly run", Context: store.StageWaiting})
		assert.True(t, runs(), "a wait for something outside counts")
		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.ActivePanes = "", nil })
		assert.False(t, runs(), "with nothing running it is the user who keeps the session open")
		b.aSession(task, func(s *agtermtest.Session) { s.Status = statusActive })
		assert.True(t, runs())
		b.aSession(task, func(s *agtermtest.Session) { s.Selected = true })
		b.aFinishes(task, store.Report{Text: "fixed"})
		assert.False(t, runs())
		text := b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "and the footer", Task: task.ID, State: store.StateOpen})
		assert.True(t, runs(), "the next text starts it again before the session has read it")
		_, err := b.Store.FailEntry(b.ctx(), b.id, text, "no")
		require.NoError(t, err)
		assert.False(t, runs())
	})
}

func TestWindow_AProjectIsNamedWithTheWorkspaceOfItsOwnSession(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.SkipWorkspaces = []string{"flows"}
		plain, bare := filepath.Join(b.dir, "plain"), filepath.Join(b.dir, "bare")
		require.NoError(t, os.MkdirAll(plain, 0o700))
		b.app.ChangeSession(b.home, func(s *agtermtest.Session) { s.Workspace = "" })
		b.app.AddSession(agtermtest.Session{Name: "far", Workspace: "remotes", Cwd: b.project, RemoteHost: "other-mac"})
		b.app.AddSession(agtermtest.Session{Name: "flow", Workspace: "flows", Cwd: plain})
		b.app.AddSession(agtermtest.Session{Name: "plain", Workspace: "libs", Cwd: plain})
		b.app.AddSession(agtermtest.Session{Name: "plain too", Workspace: "zoo", Cwd: plain})
		reviewed := filepath.Join(b.dir, "reviewed")
		require.NoError(t, os.MkdirAll(filepath.Join(reviewed, ".git"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(reviewed, ".git", "HEAD"), []byte("ref"), 0o600))
		b.app.AddSession(agtermtest.Session{Name: "review", Workspace: "flows", Cwd: reviewed})
		task := b.task("fix the lexer")
		b.round()
		place := func(project string) string { return b.rowOf(b.ctx(), store.Task{Project: project}, nil, false).Place }
		assert.Equal(t, []string{"app", "libs > plain", "bare"}, []string{b.rowAt(task.ID).Place, place(plain), place(bare)})
		assert.Equal(t, []string{b.project, plain, reviewed}, b.shows(StateQuery{}).Projects)
	})
}

func TestWindow_AProjectIsCalledLikeItsSessionInTheTree(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.NewProjects = "hub"
		at := func(folder string, sessions ...agtermtest.Session) string {
			project := filepath.Join(b.dir, folder)
			require.NoError(t, os.MkdirAll(project, 0o700))
			for _, s := range sessions {
				s.Cwd = project
				b.app.AddSession(s)
			}
			return project
		}
		projects := []string{
			at("mail/service", agtermtest.Session{Name: "opened by the hub", Workspace: "hub"}, agtermtest.Session{Name: "mail", Workspace: "libs"}),
			at("shop/core", agtermtest.Session{Name: "opened by the hub", Workspace: "hub"}),
			at("parser", agtermtest.Session{Name: "lexer", Workspace: "zoo"}, agtermtest.Session{Name: "parser", Workspace: "libs"}),
			at("closed"),
		}
		b.round()
		names, places := make([]string, len(projects)), make([]string, len(projects))
		for i, project := range projects {
			r := b.rowOf(b.ctx(), store.Task{Project: project}, nil, false)
			names[i], places[i] = r.Name, r.Place
		}
		assert.Equal(t, []string{"mail", "core", "parser", "closed"}, names, "a session of the user gives the name, unless one is called like the folder")
		assert.Equal(t, []string{"libs > mail", "hub > core", "libs > parser", "closed"}, places)
		assert.Equal(t, map[string]string{projects[0]: "libs > mail"}, b.looks().Called, "the supervisor cannot tell this name from the path")
		assert.Contains(t, b.boss("start", num(b.types(store.ViewTasks, "fix it").ID), "1", "mail", "fix it", ""), projects[0]+" (called libs > mail)\n")
	})
}

func TestWindow_ATaskThatWasEverOnAutopilotKeepsTheMark(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		own  int
		all  bool
		want bool
	}{
		"its own button": {1, false, true},
		"the switch":     {0, true, true},
		"it asks":        {-1, true, false},
		"neither":        {0, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task, closed, done := b.task("fix the lexer"), b.task("fix the parser"), b.aCompleted("PR #7")
				b.aCloses(closed)
				b.round()
				for _, id := range []int64{task.ID, closed.ID, done.ID} {
					require.NoError(t, b.Store.ChangeTask(b.ctx(), id, store.Change{Pilot: &tt.own}))
				}
				require.NoError(t, b.SwitchPilot(b.ctx(), tt.all))
				b.round()
				asks := -1
				require.NoError(t, b.Store.ChangeTask(b.ctx(), task.ID, store.Change{Pilot: &asks}))
				b.round()
				assert.Equal(t, tt.want, b.rowAt(task.ID).Flew)
				assert.Equal(t, []bool{false, false}, []bool{b.rowAt(closed.ID).Flew, b.rowAt(done.ID).Flew}, "nobody works on them")
			})
		})
	}
}

func TestWindow_ARoundWithoutItsHubTellsNobody(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.dialogs.DrawnFunc = func(context.Context, screen.Status) bool { return true }
		rung := len(b.rung)
		b.app.Close(b.hub)
		require.ErrorIs(t, b.Round(b.ctx()), errNoHub)
		assert.Len(t, b.rung, rung)
	})
}
