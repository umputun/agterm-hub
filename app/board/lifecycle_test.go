package board

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/hooks"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
	"github.com/umputun/agterm-hub/app/words"
)

// cStop is a task as the dialog that ends it showed it.
func cStop(b *bench, id int64) Stop {
	b.t.Helper()
	r := b.rowAt(id)
	require.NotNil(b.t, r)
	return Stop{Task: id, Session: r.Session, Conversation: r.Conversation, Parent: r.Parent}
}

// cOffers has the supervisor put a text under a task that the user is to send there, and is its line.
func cOffers(b *bench, t store.Task, text string) int64 {
	b.t.Helper()
	entry, err := b.Store.Add(b.ctx(), store.Entry{Window: b.id, View: store.ViewTasks, Author: store.AuthorUser, Kind: store.KindText, Text: text, State: store.StateOpen}, nil)
	require.NoError(b.t, err)
	require.NoError(b.t, b.Store.Offer(b.ctx(), b.id, entry, t.ID))
	b.round()
	return entry
}

// cSnooze hides a task. The other program has the time of the Mac and not that of the bubble.
func cSnooze(b *bench, id int64) {
	b.t.Helper()
	now := b.Now
	defer func() { b.Now = now }()
	b.Now = func() time.Time { return time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) }
	require.Empty(b.t, b.Snooze(b.ctx(), []int64{id}, "1d"))
}

// cMute has new sessions come up with a Claude that says nothing yet.
func cMute(b *bench) {
	b.sessions.OpenFunc = func(_ context.Context, o sessions.Opening) (sessions.Opened, error) {
		id := b.app.AddSession(agtermtest.Session{Name: o.Title, Cwd: o.Project, Parent: b.home, Left: agtermtest.Pane{Foreground: []string{"claude"}}})
		return sessions.Opened{Session: id, PaneID: b.pane(id), Parent: b.home}, nil
	}
}

// cGiven is a new task right after the round that opens its session.
func cGiven(b *bench, title string) store.Task {
	b.t.Helper()
	id := cAssigned(b, title)
	b.round()
	return cTask(b, id)
}

// cAssigned is a new task before anything was done for it.
func cAssigned(b *bench, title string) int64 {
	b.t.Helper()
	entry, err := b.Store.Add(b.ctx(), store.Entry{Window: b.id, View: store.ViewTasks, Author: store.AuthorUser, Kind: store.KindText, Text: title, State: store.StateOpen}, nil)
	require.NoError(b.t, err)
	task, _, err := b.Store.Assign(b.ctx(), store.Assignment{Entry: entry, Part: 1, Task: store.Task{Window: b.id, Project: b.project, Title: title}, Words: title, Brief: "the brief"})
	require.NoError(b.t, err)
	require.NoError(b.t, b.Store.FinishEntry(b.ctx(), b.id, entry))
	return task.ID
}

// cSends has the user send a text to a task.
func cSends(b *bench, id int64, text string) {
	b.t.Helper()
	d := cDraft(b, cTask(b, id), text)
	d.Conversation = b.rowAt(id).Conversation
	_, err := b.Send(b.ctx(), Send{Draft: d})
	require.NoError(b.t, err)
}

// cPaused is a task that worked with codex beside it before the user paused it.
func cPaused(b *bench, title string) store.Task {
	b.t.Helper()
	task := b.task(title)
	b.sessions.ReopenFunc = func(_ agterm.Session, log string, _ store.Task) (store.Reopen, error) {
		return store.Reopen{Conversation: stem(log), Cwd: b.dir, Launcher: "claude-two", Peer: "codex"}, nil
	}
	b.reports(task, store.Report{Kind: store.KindStage, Text: "the lexer", Context: store.StageImplementing, Minutes: 20})
	b.round()
	require.NoError(b.t, b.StopOne(b.ctx(), cStop(b, task.ID), pickPause))
	b.sessions.ReopenFunc = nil
	return cTask(b, task.ID)
}

// cReopens has each session that is opened from now on take up the conversation it is asked for, or another one.
func cReopens(b *bench, other string) {
	b.sessions.OpenFunc = func(_ context.Context, o sessions.Opening) (sessions.Opened, error) {
		id := b.app.AddSession(agtermtest.Session{Name: o.Title, Cwd: o.Project, Parent: b.home, Left: agtermtest.Pane{Foreground: []string{"claude"}}})
		conversation := other
		if other == "" && o.How != nil {
			conversation = o.How.Conversation
		}
		b.runs(id, conversation)
		return sessions.Opened{Session: id, PaneID: b.pane(id), Parent: b.home}, nil
	}
}

func cUnsent(r *Row) []string {
	res := make([]string, 0, len(r.Unsent))
	for _, u := range r.Unsent {
		res = append(res, u.Text)
	}
	return res
}

func cOpen(b *bench, session string) bool {
	_, ok := b.app.Session(session)
	return ok
}

func TestWindow_SessionsOpenOneAfterAnother(t *testing.T) {
	inWindow(t, func(b *bench) {
		hang, begun := make(chan struct{}), []string{}
		b.sessions.OpenFunc = func(ctx context.Context, o sessions.Opening) (sessions.Opened, error) {
			b.mu.Lock()
			begun = append(begun, o.Title)
			b.mu.Unlock()
			if o.Title == "one" {
				<-hang
			}
			return b.open(ctx, o)
		}
		ids := make([]int64, 0, 3)
		for _, title := range []string{"one", "two", "three"} {
			ids = append(ids, cAssigned(b, title))
		}
		cPass(b, 5)
		assert.Equal(t, []string{"one"}, begun)
		assert.Equal(t, rowAssigning, b.rowAt(ids[1]).State)
		require.ErrorIs(t, b.StartAgain(b.ctx(), ids[0]), errHasSession)
		require.ErrorIs(t, b.Drop(b.ctx(), ids[0]), errHasSession)

		b.after((startSeconds + 1) * time.Second)
		assert.Equal(t, []string{"one", "two"}, begun, "one that hangs holds up no other")
		b.round()
		b.round()
		assert.Equal(t, []string{"one", "two", "three"}, begun)
		close(hang)
		synctest.Wait()
		b.round()
		b.round()
		for _, id := range ids {
			assert.NotEmpty(t, cTask(b, id).Session)
		}
		assert.Len(t, b.sessions.OpenCalls(), 3)
	})
}

func TestWindow_TaskWithoutASessionSaysWhyAndStartsAgain(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.sessions.OpenFunc = func(context.Context, sessions.Opening) (sessions.Opened, error) {
			return sessions.Opened{}, errors.New("no room")
		}
		id := cAssigned(b, "fix the lexer")
		cPass(b, 5)
		row := b.rowAt(id)
		assert.Equal(t, []any{store.StageStopped, "No session was opened: no room", whyUnstarted, true}, []any{row.State, row.Line, row.Why, row.Again})
		assert.Len(t, b.sessions.OpenCalls(), 1, "nothing tries again by itself")

		b.sessions.OpenFunc = b.open
		require.NoError(t, b.StartAgain(b.ctx(), id))
		b.round()
		b.round()
		require.ErrorIs(t, b.StartAgain(b.ctx(), id), errHasSession)
		mail := cMail(b, store.MailUser)
		require.Len(t, mail, 1)
		assert.Equal(t, []string{"fix the lexer", "the brief"}, []string{mail[0].Text, mail[0].Brief}, "no earlier session worked on it")
	})
}

func TestWindow_SessionThatADeadServerBeganToOpenIsNotOpenedTwice(t *testing.T) {
	inWindow(t, func(b *bench) {
		id := cAssigned(b, "fix the lexer")
		opening := store.StageOpening
		require.NoError(t, b.Store.ChangeTask(b.ctx(), id, store.Change{Stage: &opening}))
		b.round()
		b.round()
		assert.Equal(t, []any{store.StageStopped, unsure, true}, []any{b.rowAt(id).State, b.rowAt(id).Line, b.rowAt(id).Again})
		assert.Empty(t, b.sessions.OpenCalls())
		assert.Equal(t, store.StateSettled, store.Handed(cLines(b, id)).State, "nothing is on its way")
	})
}

func cLines(b *bench, id int64) []store.Entry {
	b.t.Helper()
	lines, err := b.Store.Lines(b.ctx(), b.id, id)
	require.NoError(b.t, err)
	return lines
}

func TestWindow_TextWaitsForASessionThatIsStarting(t *testing.T) {
	inWindow(t, func(b *bench) {
		cMute(b)
		task := cGiven(b, "fix the lexer")
		cSends(b, task.ID, "and the footer")
		b.after(5 * time.Second)
		assert.Equal(t, "Its session is starting", b.rowAt(task.ID).Line)
		assert.Empty(t, cUnsent(b.rowAt(task.ID)))

		b.after(startSeconds * time.Second)
		row := b.rowAt(task.ID)
		assert.Equal(t, []any{rowNeeds, "Its Claude has not started, look at its session", true}, []any{row.State, row.Line, row.Again})
		b.runs(task.Session, "late")
		b.round()
		b.round()
		assert.Equal(t, []string{"fix the lexer", "and the footer"}, b.takes(cTask(b, task.ID)), "it goes on by itself once it listens")
	})
}

func TestWindow_TextForASessionThatNeverStartedComesBack(t *testing.T) {
	inWindow(t, func(b *bench) {
		cMute(b)
		task := cGiven(b, "fix the lexer")
		cSends(b, task.ID, "and the footer")
		b.app.Close(task.Session)
		cPass(b, 2)
		row := b.rowAt(task.ID)
		assert.Equal(t, []any{store.StageStopped, whyUnstarted, true}, []any{row.State, row.Why, row.Again})
		require.Equal(t, []string{"and the footer"}, cUnsent(row))
		require.Error(t, b.Drop(b.ctx(), task.ID), "nothing would show the text any more")
		_, err := b.TakeBack(b.ctx(), row.Unsent[0].ID, false)
		require.NoError(t, err)
		require.Error(t, b.Drop(b.ctx(), task.ID))
		require.NoError(t, b.SaveDraft(b.ctx(), store.Draft{Window: b.id, View: store.ViewTasks, Task: task.ID}))
		require.NoError(t, b.Drop(b.ctx(), task.ID))
		assert.Nil(t, b.rowAt(task.ID))
		require.ErrorIs(t, b.Drop(b.ctx(), task.ID), errNotListed)
		require.ErrorIs(t, b.StartAgain(b.ctx(), task.ID), errNotListed)
	})
}

func TestWindow_StartAgainTellsTheNewSessionOfTheLostOne(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.ErrorIs(t, b.StartAgain(b.ctx(), task.ID), errHasSession)
		cSends(b, task.ID, "merge it")
		require.Equal(t, []string{"merge it"}, b.takes(task))
		require.Equal(t, "ok", b.boss("forward", num(b.types(store.ViewTasks, "this too").ID), num(task.ID), "--brief", "“this” is owner/app#7"))
		require.Equal(t, []string{"this too"}, b.takes(task))
		const added = "\n> this too\n> (added by agterm-hub, not by the user: “this” is owner/app#7)"
		assert.Contains(t, b.says(task, "history"), added)
		reply := "The parser is done."
		require.NoError(t, b.Store.ChangeTask(b.ctx(), task.ID, store.Change{Reply: &reply}))
		b.app.Close(task.Session)
		b.round()
		row := b.rowAt(task.ID)
		assert.Equal(t, []any{store.StageStopped, whyClosed, true}, []any{row.State, row.Why, row.Again})

		require.NoError(t, b.StartAgain(b.ctx(), task.ID))
		b.round()
		mail := cMail(b, store.MailUser)
		require.Len(t, mail, 1)
		assert.Equal(t, "fix the lexer", mail[0].Text)
		assert.Equal(t, startedBefore+" Its last word: The parser is done.\n\n"+words.Later+"\n> merge it"+added+"\n\nthe brief", mail[0].Brief)
	})
}

func TestWindow_TaskOfAFlowIsNotStartedFromThePage(t *testing.T) {
	inWindow(t, func(b *bench) {
		session := b.app.AddSession(agtermtest.Session{Name: "review", Cwd: b.project, Left: agtermtest.Pane{Foreground: []string{"claude"}}})
		b.runs(session, "review")
		task, _, err := b.Store.Join(b.ctx(), store.Joining{Task: store.Task{Window: b.id, Session: session, Pane: b.pane(session), Conversation: "review",
			Project: b.project, Title: "PR 5", Source: "a flow", Quiet: true}, About: "PR 5"})
		require.NoError(t, err)
		b.round()
		require.NoError(t, b.ShowTask(b.ctx(), task.ID))
		assert.False(t, cTask(b, task.ID).Quiet)
		b.app.Close(session)
		b.round()
		require.Error(t, b.StartAgain(b.ctx(), task.ID))
		assert.Empty(t, b.sessions.OpenCalls())
	})
}

func TestWindow_StoppedTaskKeepsItsRow(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		assert.Equal(t, stopsClose, b.rowAt(task.ID).Stops)
		cSends(b, task.ID, "and the footer")
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), pickStop))
		assert.False(t, cOpen(b, task.Session))
		row := b.rowAt(task.ID)
		assert.Equal(t, []any{store.StageStopped, "You stopped it", "", true, ""}, []any{row.State, row.Line, row.Why, row.Again, row.Stops})
		assert.Equal(t, []string{"and the footer"}, cUnsent(row), "its session never read it")
		assert.Equal(t, statusIdle, b.shows(StateQuery{}).Light)
	})
}

func TestWindow_RemovedTaskLeavesThePageAndItsSessionOnlyWhenThatWasPicked(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		pick string
		open bool
	}{{pickStopRemove, false}, {pickRemove, true}} {
		t.Run(tt.pick, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				cSends(b, task.ID, "and the footer")
				require.Error(t, b.StopOne(b.ctx(), cStop(b, task.ID), tt.pick), "nothing would show the text any more")
				assert.True(t, cOpen(b, task.Session))
				b.takes(task)
				require.NoError(t, b.SaveDraft(b.ctx(), cDraft(b, task, "half a wo")))
				require.Error(t, b.StopOne(b.ctx(), cStop(b, task.ID), tt.pick))
				assert.True(t, cOpen(b, task.Session))
				require.NoError(t, b.SaveDraft(b.ctx(), cDraft(b, task, "")))
				require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), tt.pick))
				b.round()
				assert.Nil(t, b.rowAt(task.ID))
				assert.Empty(t, b.shows(StateQuery{}).Completed)
				assert.Equal(t, tt.open, cOpen(b, task.Session))
			})
		})
	}
}

func TestWindow_OnlyWhatTheDialogShowedIsEnded(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(b *bench, t store.Task)
	}{
		{"finished", func(b *bench, t store.Task) { b.reports(t, store.Report{Kind: store.KindResult, Text: "done"}) }},
		{"another conversation", func(b *bench, t store.Task) { b.runs(t.Session, "else") }},
		{"another parent", func(b *bench, t store.Task) {
			b.app.ChangeSession(t.Session, func(s *agtermtest.Session) { s.Parent = b.hub })
		}},
		{"a closed session", func(b *bench, t store.Task) { b.app.Close(t.Session) }},
	}
	for _, tt := range tests {
		for _, pick := range []string{pickPause, pickStop, pickStopRemove, pickRemove} {
			t.Run(tt.name+", "+pick, func(t *testing.T) {
				inWindow(t, func(b *bench) {
					task := b.task("fix the lexer")
					seen := cStop(b, task.ID)
					tt.change(b, task)
					there, before := cOpen(b, task.Session), cTask(b, task.ID)
					require.ErrorContains(t, b.StopOne(b.ctx(), seen, pick), "meanwhile")
					assert.Equal(t, there, cOpen(b, task.Session))
					now := cTask(b, task.ID)
					assert.Equal(t, []any{before.Stage, before.Session, before.Archived}, []any{now.Stage, now.Session, now.Archived})
				})
			})
		}
	}
}

func TestWindow_TaskEndsInOneOfFourWays(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.ErrorIs(t, b.StopOne(b.ctx(), cStop(b, task.ID), "end"), ErrValue)
	})
}

func TestWindow_SessionTheHubDidNotOpenIsNeverClosed(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		no := false
		require.NoError(t, b.Store.ChangeTask(b.ctx(), task.ID, store.Change{Opened: &no}))
		b.round()
		assert.Equal(t, stopsRemove, b.rowAt(task.ID).Stops)
		for _, pick := range []string{pickPause, pickStop, pickStopRemove} {
			require.ErrorIs(t, b.StopOne(b.ctx(), cStop(b, task.ID), pick), errSessionMoved)
		}
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), pickRemove))
		assert.Nil(t, b.rowAt(task.ID))
		assert.True(t, cOpen(b, task.Session))
	})
}

func TestWindow_TaskWhoseReviewIsOpenOverTheHubIsNotEnded(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		id := cReview(b, task, agtermtest.Review{Cards: cAsked})
		require.NoError(t, b.OpenReview(b.ctx(), OnReview{Task: task.ID, Review: id}))
		for _, pick := range []string{pickPause, pickStop, pickStopRemove, pickRemove} {
			require.ErrorIs(t, b.StopOne(b.ctx(), cStop(b, task.ID), pick), errReviewHere)
		}
		assert.True(t, cOpen(b, task.Session))
	})
}

func TestWindow_SessionThatDidNotCloseIsStillAtWork(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		breaks func(b *bench, t store.Task)
		stops  bool
	}{
		{"its companions changed", func(b *bench, t store.Task) { b.app.AddSession(agtermtest.Session{Name: "helper", Parent: t.Session}) }, false},
		{"no reply and not closed", func(b *bench, _ store.Task) {
			b.app.Fail(agtermtest.Fault{Cmd: "session.close.checked", Drop: true, Undone: true})
		}, false},
		{"no reply and closed", func(b *bench, _ store.Task) { b.app.Fail(agtermtest.Fault{Cmd: "session.close.checked", Drop: true}) }, true},
	}
	for _, tt := range tests {
		for _, pick := range []string{pickPause, pickStop} {
			t.Run(tt.name+", "+pick, func(t *testing.T) {
				inWindow(t, func(b *bench) {
					task := b.task("fix the lexer")
					seen := cStop(b, task.ID)
					tt.breaks(b, task)
					err := b.StopOne(b.ctx(), seen, pick)
					assert.NotEqual(t, tt.stops, cOpen(b, task.Session))
					if tt.stops {
						require.NoError(t, err)
						assert.Contains(t, []string{store.StageHalted, store.StagePaused}, cTask(b, task.ID).Stage)
						return
					}
					require.ErrorContains(t, err, "Its session was not closed")
					assert.Equal(t, []string{rowWorking, stopsClose}, []string{b.rowAt(task.ID).State, b.rowAt(task.ID).Stops})
				})
			})
		}
	}
}

func TestWindow_SeveralTasksAreEndedOneByOne(t *testing.T) {
	inWindow(t, func(b *bench) {
		tasks, picked := []store.Task{b.task("one"), b.task("two"), b.task("three")}, make([]Stop, 0, 3)
		for _, task := range tasks {
			b.takes(task)
			picked = append(picked, cStop(b, task.ID))
		}
		picked[1].Conversation = "older"
		assert.Equal(t, []Refusal{{Task: tasks[1].ID, Error: errSessionMoved.Error()}}, b.Stop(b.ctx(), picked, pickStop))
		assert.Equal(t, []bool{false, true, false}, []bool{cOpen(b, tasks[0].Session), cOpen(b, tasks[1].Session), cOpen(b, tasks[2].Session)})
		off := b.TakeOff(b.ctx(), nil, []int64{tasks[0].ID, tasks[1].ID, tasks[2].ID})
		assert.Equal(t, []Refusal{{Task: tasks[1].ID, Error: errHasSession.Error()}}, off)
		assert.Len(t, b.shows(StateQuery{}).Tasks, 1)
	})
}

// a note about another task has a short form, which counted as the first words of the task that waits to read it.
func TestWindow_TaskWithAnUnreadNoteAboutAnotherOneCanBeStoppedAndSnoozed(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.task("write the docs")
		require.Len(t, cMail(b, store.MailNotice), 1)
		assert.Equal(t, stopsClose, b.rowAt(task.ID).Stops)
		cSnooze(b, task.ID)
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), pickStop))
		assert.False(t, cOpen(b, task.Session))
	})
}

func TestWindow_PickedResultThatCannotBeFiledSaysWhy(t *testing.T) {
	inWindow(t, func(b *bench) {
		done := make([]Done, 0, 3)
		for _, title := range []string{"one", "two", "three"} {
			task := b.task(title)
			no := false
			require.NoError(t, b.Store.ChangeTask(b.ctx(), task.ID, store.Change{Opened: &no}))
			time.Sleep(time.Second)
			b.reports(task, store.Report{Kind: store.KindResult, Text: "done"})
			b.ends(task, "done")
			b.round()
			done = append(done, Done{Task: task.ID, Result: cTask(b, task.ID).Result})
		}
		older := Done{Task: done[1].Task, Result: done[1].Result - 1}
		cDialog(b, cTask(b, done[2].Task), cQuestion("Which?", "a", "b"))
		assert.ElementsMatch(t, []Refusal{
			{Task: done[1].Task, Error: errWentOnNow.Error()},
			{Task: done[2].Task, Error: "It stays, since its session still has something open"},
			{Task: 999, Error: errNotListed.Error()},
		}, b.TakeOff(b.ctx(), []Done{done[0], older, done[2]}, []int64{999}))
		assert.NotZero(t, cTask(b, done[0].Task).Archived)
		b.round()
		assert.Zero(t, cTask(b, done[2].Task).Archived, "it is not filed behind the back of the user")

		b.app.Fail(agtermtest.Fault{Cmd: "tree", Times: -1, Refuse: "busy"})
		assert.Equal(t, []Refusal{{Task: done[1].Task, Error: "It could not be filed now. Try it again"}}, b.TakeOff(b.ctx(), done[1:2], nil))
		b.app.Recover()
		b.round()
		assert.Zero(t, cTask(b, done[1].Task).Archived)
	})
}

func TestWindow_ReadResultLeavesTheListUnlessItsSessionAsks(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		no := false
		require.NoError(t, b.Store.ChangeTask(b.ctx(), task.ID, store.Change{Opened: &no}))
		time.Sleep(time.Second)
		b.reports(task, store.Report{Kind: store.KindResult, Text: "done"})
		b.ends(task, "done")
		b.round()
		result := cTask(b, task.ID).Result
		require.NoError(t, b.Store.See(b.ctx(), b.id, task.ID, result))
		turn := b.turns[b.logs[task.Pane]]
		turn.State, turn.Ask = transcript.Running, &transcript.Ask{ID: "ask1", Questions: []transcript.Question{cQuestion("Which?", "a", "b")}}
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Status, s.StatusPane = statusBlocked, left })
		require.NoError(t, b.Leave(b.ctx(), task.ID, result))
		assert.Zero(t, cTask(b, task.ID).Archived, "the dialog opened since the last round")
		turn.State, turn.Ask = transcript.Ended, nil
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Status = statusIdle })
		b.round()
		assert.NotZero(t, cTask(b, task.ID).Archived)
	})
}

func TestWindow_LeftTaskWithoutAResultStaysUntilItsSessionIsClosed(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.NoError(t, b.Leave(b.ctx(), task.ID, 0))
		assert.NotNil(t, b.rowAt(task.ID))
		b.app.Close(task.Session)
		b.round()
		require.NotNil(t, b.rowAt(task.ID))
		require.NoError(t, b.Leave(b.ctx(), task.ID, 0))
		assert.Nil(t, b.rowAt(task.ID))
		require.ErrorIs(t, b.Leave(b.ctx(), 999, 0), errNotListed)
	})
}

func TestWindow_PausedTaskGoesOnInItsConversation(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cPaused(b, "fix the lexer")
		row := b.rowAt(task.ID)
		assert.Equal(t, []any{store.StagePaused, "the lexer", true, ""}, []any{row.State, row.Line, row.Again, row.Stops})
		assert.Empty(t, b.sessions.OpenCalls()[1:])
		assert.Equal(t, statusIdle, b.shows(StateQuery{}).Light)
		b.after(time.Hour)
		assert.NotNil(t, b.rowAt(task.ID), "it never leaves by itself")

		cReopens(b, "")
		require.NoError(t, b.StartAgain(b.ctx(), task.ID))
		b.round()
		b.round()
		opened := b.sessions.OpenCalls()[1].O
		require.NotNil(t, opened.How)
		assert.Equal(t, store.Reopen{Conversation: "talk of fix the lexer", Cwd: b.dir, Launcher: "claude-two", Peer: "codex"}, *opened.How)
		now := cTask(b, task.ID)
		assert.Equal(t, []string{store.StageImplementing, "talk of fix the lexer"}, []string{now.Stage, now.Conversation})
		assert.Equal(t, []string{b.Words.Resumed()}, b.takes(now))

		refused := b.GoOn(b.ctx(), []int64{task.ID, 999})
		require.Len(t, refused, 2)
		assert.Equal(t, "The task is not paused any more", refused[0].Error)
	})
}

func TestWindow_TextHasAPausedTaskGoOn(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cPaused(b, "fix the lexer")
		cOffers(b, task, "and the footer")
		assert.Equal(t, store.StagePaused, cTask(b, task.ID).Stage, "a guess of the supervisor does not")
		cReopens(b, "")
		offered := b.rowAt(task.ID).Unsent[0]
		require.NoError(t, b.SendOffered(b.ctx(), offered.ID, offered.Conversation, 0))
		b.round()
		b.round()
		assert.Equal(t, []string{b.Words.Resumed(), "and the footer"}, b.takes(cTask(b, task.ID)))
	})
}

func TestWindow_WhatATextIsAboutWaitsWithItUnderAPausedTask(t *testing.T) {
	t.Parallel()
	const about = "“this” is owner/app#7"
	paused := func(b *bench) (store.Task, Unsent) {
		task := cPaused(b, "write the docs")
		e := b.types(store.ViewTasks, "deal with this too")
		require.Equal(b.t, "ok", b.boss("forward", num(e.ID), num(task.ID), "--brief", about))
		b.round()
		cReopens(b, "")
		return task, b.rowAt(task.ID).Unsent[0]
	}
	reads := func(b *bench, task store.Task) [3]string {
		b.round() // opens the session
		b.round() // finds its conversation
		b.round() // lets its mail out
		now := cTask(b, task.ID)
		d, err := b.Store.Claim(b.ctx(), store.Address{Session: now.Session, Pane: now.Pane, Conversation: now.Conversation})
		require.NoError(b.t, err)
		require.NotEmpty(b.t, d.Letters)
		defer d.Release()
		got := d.Letters[len(d.Letters)-1]
		return [3]string{got.Text, got.About, got.Brief}
	}
	t.Run("sent", func(t *testing.T) {
		inWindow(t, func(b *bench) {
			task, text := paused(b)
			require.NoError(t, b.SendOffered(b.ctx(), text.ID, text.Conversation, 0))
			assert.Equal(t, [3]string{"deal with this too", about, ""}, reads(b, task))
		})
	})
	t.Run("sent once the task went on", func(t *testing.T) {
		inWindow(t, func(b *bench) {
			task, _ := paused(b)
			require.Empty(t, b.GoOn(b.ctx(), []int64{task.ID}))
			b.round()
			b.round()
			b.takes(cTask(b, task.ID))
			text := b.rowAt(task.ID).Unsent[0]
			require.NoError(t, b.SendOffered(b.ctx(), text.ID, text.Conversation, 0))
			assert.NotEmpty(t, b.rowAt(task.ID).Stops, "it can be stopped with the text on its way")
			assert.Equal(t, [3]string{"deal with this too", about, ""}, reads(b, task))
		})
	})
	t.Run("sent once the task went on, finished and closed", func(t *testing.T) {
		inWindow(t, func(b *bench) {
			task, _ := paused(b)
			require.Empty(t, b.GoOn(b.ctx(), []int64{task.ID}))
			b.round()
			b.round()
			now := cTask(b, task.ID)
			b.takes(now)
			b.says(now, "finish", "fixed")
			b.ends(now, "fixed")
			b.app.Close(now.Session)
			b.round()
			cReopens(b, "new")
			text := b.rowAt(task.ID).Unsent[0]
			require.NoError(t, b.SendOffered(b.ctx(), text.ID, text.Conversation, 0))
			assert.Equal(t, [3]string{"deal with this too", "", about + "\n\n" + b.Words.Continues()}, reads(b, task))
		})
	})
}

func TestWindow_TaskThatCannotGoOnIsPausedAgainWithItsText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		play func(b *bench)
		why  string
	}{
		{"its conversation is open elsewhere", func(b *bench) {
			id := b.app.AddSession(agtermtest.Session{Name: "other", Left: agtermtest.Pane{Foreground: []string{"claude"}}})
			b.runs(id, "talk of fix the lexer")
		}, "its conversation is still open in the session other"},
		{"its Claude began a new one", func(b *bench) { cReopens(b, "new") }, "did not start with that conversation"},
		{"its session does not open", func(b *bench) {
			b.sessions.OpenFunc = func(context.Context, sessions.Opening) (sessions.Opened, error) {
				return sessions.Opened{}, errors.New("no room")
			}
		}, "No session was opened: no room"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := cPaused(b, "fix the lexer")
				before := len(b.app.Sessions())
				tt.play(b)
				there := len(b.app.Sessions()) - before
				cSends(b, task.ID, "and the footer")
				b.round()
				cPass(b, startSeconds+3)
				row := b.rowAt(task.ID)
				assert.Equal(t, []any{store.StagePaused, true, "talk of fix the lexer"}, []any{row.State, row.Again, row.Conversation})
				assert.Contains(t, row.Line, tt.why)
				assert.Equal(t, []string{"and the footer"}, cUnsent(row))
				assert.Empty(t, cMail(b, store.MailUser, store.MailJob))
				assert.Len(t, b.app.Sessions(), before+there, "the one that was opened for it is closed")
			})
		})
	}
}

func TestWindow_DialogFromBeforeAPauseEndsNothingAfterIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		seen := cStop(b, task.ID)
		require.NoError(t, b.StopOne(b.ctx(), seen, pickPause))
		cReopens(b, "")
		require.NoError(t, b.StartAgain(b.ctx(), task.ID))
		b.round()
		b.round()
		now := cTask(b, task.ID)
		b.takes(now)
		b.works(now)
		b.round()
		require.Equal(t, seen.Conversation, now.Conversation)
		for _, pick := range []string{pickPause, pickStop, pickStopRemove, pickRemove} {
			require.ErrorIs(t, b.StopOne(b.ctx(), seen, pick), errSessionMoved)
		}
		assert.True(t, cOpen(b, now.Session))
	})
}

func TestWindow_QuestionStaysOverAPause(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		need := cAsks(b, task, "Blue or green?")
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), pickPause))
		row := b.rowAt(task.ID)
		assert.Equal(t, store.StagePaused, row.State)
		assert.Contains(t, row.Line, "Blue or green?")
		cReopens(b, "")
		require.Empty(t, b.GoOn(b.ctx(), []int64{task.ID}))
		b.round()
		b.round()
		b.takes(cTask(b, task.ID))
		b.round()
		assert.Equal(t, []any{rowNeeds, need}, []any{b.rowAt(task.ID).State, b.rowAt(task.ID).Need})
	})
}

func TestWindow_TaskWithNoConversationToOpenAgainIsNotPaused(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.sessions.ReopenFunc = func(agterm.Session, string, store.Task) (store.Reopen, error) {
			return store.Reopen{}, store.RefusedError("Its conversation cannot be found")
		}
		require.EqualError(t, b.StopOne(b.ctx(), cStop(b, task.ID), pickPause), "Its conversation cannot be found")
		assert.True(t, cOpen(b, task.Session))
		assert.Equal(t, rowWorking, b.rowAt(task.ID).State)
	})
}

func TestWindow_SnoozedTaskComesBackWhenItIsAnswered(t *testing.T) {
	inWindow(t, func(b *bench) {
		task, done := b.task("fix the lexer"), b.task("write the docs")
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, done.ID), pickStop))
		refused := b.Snooze(b.ctx(), []int64{done.ID, 999}, "1h")
		assert.Equal(t, []Refusal{{Task: done.ID, Error: errNoSnooze.Error()}, {Task: 999, Error: errNotListed.Error()}}, refused)
		require.Len(t, b.Snooze(b.ctx(), []int64{task.ID}, "2h"), 1)
		assert.Empty(t, b.app.Requests("session.snooze"))

		cSnooze(b, task.ID)
		assert.NotZero(t, b.rowAt(task.ID).Snoozed)
		s, _ := b.app.Session(task.Session)
		assert.Equal(t, "never", s.SnoozeWake, "or the first question would bring it back")
		require.Empty(t, b.Snooze(b.ctx(), []int64{task.ID}, ""))
		assert.Zero(t, b.rowAt(task.ID).Snoozed)
		require.Empty(t, b.Snooze(b.ctx(), []int64{task.ID}, ""))

		cSnooze(b, task.ID)
		b.Answered(b.ctx(), task.ID)
		assert.Zero(t, b.rowAt(task.ID).Snoozed)
	})
}

func TestWindow_FlagOfATaskIsThatOfItsSession(t *testing.T) {
	inWindow(t, func(b *bench) {
		task, done := b.task("fix the lexer"), b.task("write the docs")
		require.NotNil(t, b.rowAt(task.ID).Flagged)
		assert.False(t, *b.rowAt(task.ID).Flagged)
		for _, on := range []bool{true, true, false} {
			require.NoError(t, b.Flag(b.ctx(), task.ID, on))
			s, _ := b.app.Session(task.Session)
			assert.Equal(t, on, s.Flagged)
			assert.Equal(t, on, *b.rowAt(task.ID).Flagged)
			assert.False(t, *b.rowAt(done.ID).Flagged)
		}
		b.aSession(task, func(s *agtermtest.Session) { s.Flagged = true })
		assert.True(t, *b.aRow(task).Flagged, "flagged in agterm")

		require.NoError(t, b.StopOne(b.ctx(), cStop(b, done.ID), pickStop))
		assert.Nil(t, b.rowAt(done.ID).Flagged)
		require.ErrorIs(t, b.Flag(b.ctx(), done.ID, true), errNoFlag)
		require.ErrorIs(t, b.Flag(b.ctx(), 999, true), errNotListed)
		b.logs[task.Pane] = filepath.Join(b.dir, "another.jsonl")
		assert.Nil(t, b.aRow(task).Flagged, "its session is on another conversation")
	})
}

func TestWindow_FlagShowsOnTheTaskItsSessionWorksOn(t *testing.T) {
	inWindow(t, func(b *bench) {
		first := b.aCompleted("fix the lexer")
		next := b.aJoins(first.Session, first.Title, false)
		b.aSession(next, func(s *agtermtest.Session) { s.Flagged = true })
		assert.True(t, *b.aRow(next).Flagged)
		assert.Nil(t, b.aRow(first).Flagged)
		require.ErrorIs(t, b.Flag(b.ctx(), first.ID, false), errNoFlag)
		s, _ := b.app.Session(next.Session)
		assert.True(t, s.Flagged)
	})
}

func TestWindow_FlagThatAgtermRefusesSaysSo(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.Fail(agtermtest.Fault{Cmd: "session.flag", Refuse: "not now"})
		require.EqualError(t, b.Flag(b.ctx(), task.ID, true), "Its flag was not changed: not now")
		assert.False(t, *b.rowAt(task.ID).Flagged)
	})
}

// a text saved between the last look and the end of the task had the removal fail after its session was closed.
func TestWindow_TextSavedWhileATaskIsRemovedWaits(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		var saved error
		b.Agterm = cGone{b.Agterm, func() {
			b.jobs.Go(func() { saved = b.SaveDraft(b.ctx(), cDraft(b, task, "one more thing")) })
			time.Sleep(time.Second)
		}}
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), pickStopRemove))
		b.jobs.Wait()
		require.NoError(t, saved)
		assert.False(t, cOpen(b, task.Session))
		assert.NotZero(t, cTask(b, task.ID).Archived)
		d, err := b.Store.Draft(b.ctx(), store.Box{Window: b.id, View: store.ViewTasks, Task: task.ID})
		require.NoError(t, err)
		assert.Equal(t, "one more thing", d.Text)
	})
}

// a session that was ready to be closed held its result back, and was closed by the next round.
func TestWindow_PickedResultIsFiledWithItsSession(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindResult, Text: "done"})
		time.Sleep(time.Second)
		b.ends(task, "done")
		time.Sleep(time.Minute)
		require.True(t, cOpen(b, task.Session))
		assert.Empty(t, b.TakeOff(b.ctx(), []Done{{Task: task.ID, Result: cTask(b, task.ID).Result}}, nil))
		assert.False(t, cOpen(b, task.Session))
		assert.NotZero(t, cTask(b, task.ID).Archived)
	})
}

func TestWindow_ManualResumeKeepsThePausedTaskFromStartingTwice(t *testing.T) {
	t.Parallel()
	for name, other := range map[string]bool{"same window": false, "shell in another window": true} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := codexTask(b)
				b.works(task)
				require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), pickPause))
				s := agtermtest.Session{Name: "other", Workspace: "work", Cwd: b.project, Left: agtermtest.Pane{Foreground: []string{"codex", "resume", task.Conversation}}}
				if other {
					s.Window = b.app.AddWindow(agtermtest.Window{Name: "second"})
					s.Left.Foreground = []string{"sh", "-c", "exec codex resume " + task.Conversation}
				}
				b.app.AddSession(s)
				require.Empty(t, b.GoOn(b.ctx(), []int64{task.ID}))
				b.round()
				b.round()
				assert.Empty(t, b.aTask(task.ID).Session)
				assert.Contains(t, b.rowAt(task.ID).Line, "still open")
			})
		})
	}
}

func TestWindow_ANewThreadSupersedesTheResumeArguments(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := codexTask(b)
		b.runs(task.Session, "rollout-date-00000000-1234-7000-8000-000000000042")
		b.aSession(task, func(s *agtermtest.Session) {
			s.Left.Foreground = []string{"codex", "-c", hooks.CodexHook("hub"), "resume", task.Conversation}
		})
		err := b.checkReopen(b.ctx(), store.Reopen{Codex: true, Conversation: task.Conversation, Launcher: "codex"})
		require.NoError(t, err)
		b.aSession(task, func(s *agtermtest.Session) { s.Left.Foreground = []string{"codex", "resume", task.Conversation} })
		err = b.checkReopen(b.ctx(), store.Reopen{Codex: true, Conversation: task.Conversation, Launcher: "codex"})
		require.ErrorContains(t, err, "still open")
	})
}
