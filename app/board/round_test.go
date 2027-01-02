package board

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
)

// aStarts makes the rounds in the background, and gives how they end.
func (b *bench) aStarts() <-chan error {
	over := make(chan error, 1)
	b.jobs.Go(func() { over <- b.Run(b.running) })
	return over
}

func TestWindow_TheRoundsEndWithTheSessionOfTheHub(t *testing.T) {
	inWindow(t, func(b *bench) {
		over := b.aStarts()
		time.Sleep(2 * tick)
		assert.Empty(t, over)
		b.app.Close(b.hub)
		time.Sleep(2 * tick)
		require.Len(t, over, 1)
		assert.NoError(t, <-over)
	})
}

func TestWindow_TheRoundsEndWhenAgtermStaysAway(t *testing.T) {
	inWindow(t, func(b *bench) {
		over := b.aStarts()
		time.Sleep(tick)
		b.app.Fail(agtermtest.Fault{Cmd: "tree", Times: -1, Refuse: "away"})
		time.Sleep(4 * time.Minute)
		b.app.Recover()
		time.Sleep(2 * tick)
		b.app.Fail(agtermtest.Fault{Cmd: "tree", Times: -1, Refuse: "away"})
		time.Sleep(4 * time.Minute)
		assert.Empty(t, over, "a short absence is forgotten")
		time.Sleep(time.Minute + 2*tick)
		require.Len(t, over, 1)
		assert.ErrorIs(t, <-over, ErrAway)
	})
}

func TestWindow_ARoundThatFailsIsTriedAgain(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aReads(func(string, bool) (agents.Turn, error) { return agents.Turn{}, errors.New("no log") })
		require.Error(t, b.Round(b.ctx()))
		b.aReads(b.turnOf)
		b.reports(task, store.Report{Kind: store.KindStage, Text: "on it", Context: store.StageImplementing})
		assert.Equal(t, "on it", b.aRow(task).Line)
	})
}

func TestWindow_IsAtWorkUntilItsJobsAreDone(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, end := range []func(){func() {}, func() { panic("broken") }} {
			goes := make(chan struct{})
			b.job(func() { <-goes; end() })
			assert.True(t, b.AtWork())
			close(goes)
			b.Wait()
			assert.False(t, b.AtWork())
		}
	})
}

func TestWindow_APanicIsARoundThatFailed(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.task("fix the lexer")
		b.aReads(func(string, bool) (agents.Turn, error) { panic("oh") })
		b.job(func() { panic("a job") })
		b.Wait()
		err := b.Round(b.ctx())
		require.ErrorContains(t, err, "it broke: oh")
		assert.ErrorAs(t, err, new(staleError), "the window ends when that goes on")
	})
}

func TestWindow_ATaskOfAFlowShowsOnceItNeedsTheUser(t *testing.T) {
	t.Parallel()
	for name, act := range map[string]func(b *bench, t store.Task){
		"a question":           func(b *bench, t store.Task) { b.aNeeds(t, "Approve it?") },
		"a dialog":             func(b *bench, t store.Task) { b.aAsks(t, "Approve it?") },
		"a text offered to it": func(b *bench, t store.Task) { b.aOffers(t, "approve it") },
		"a turn cut off": func(b *bench, t store.Task) {
			b.aTurn(t).State, b.aTurn(t).Cut = agents.Stopped, agents.APIError
			b.aRests(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.aAdded("PR #7", true)
				require.True(t, b.aRow(task).Quiet)
				assert.Empty(t, b.shows(StateQuery{}).Tasks)
				act(b, task)
				b.round()
				assert.False(t, b.aTask(task.ID).Quiet)
				assert.Len(t, b.shows(StateQuery{}).Tasks, 1)
			})
		})
	}
}

func TestWindow_AQuietTaskThatEndedIsForgotten(t *testing.T) {
	inWindow(t, func(b *bench) {
		forgotten := func(t store.Task) bool {
			_, err := b.Store.Task(b.ctx(), b.id, t.ID)
			return errors.Is(err, store.ErrNotFound)
		}
		done, closed, unread := b.aAdded("PR #7", true), b.aAdded("PR #8", true), b.aAdded("PR #9", true)
		b.aFinishes(done, store.Report{Text: "read"})
		b.claudes[unread.Pane] = ""
		b.aCloses(closed)
		b.round()
		assert.Equal(t, []bool{true, true, false}, []bool{forgotten(done), forgotten(closed), forgotten(unread)}, "one that cannot be read for a moment stays")
		assert.Nil(t, b.rowAt(done.ID))

		kept := b.aAdded("PR #10", true)
		b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "and the docs", Task: kept.ID, State: store.StateOpen})
		b.aFinishes(kept, store.Report{Text: "read"})
		b.round()
		assert.False(t, forgotten(kept), "a text of the user is under it")

		unheard := b.aAdded("PR #11", true)
		b.claudes[unheard.Pane] = ""
		b.round()
		assert.True(t, b.taskAt(unheard.ID).Quiet, "no hook told of it, so nothing is known that needs the user")
	})
}

func TestWindow_ASnoozedTaskComesBackAfterItsReviewWasOverTheHub(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = b.live.Now() + 3600 })
		id := b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft", Content: "text"})
		b.round()
		b.app.EndReview(id, true)
		b.round()
		assert.NotZero(t, b.aRow(task).Snoozed, "one that ended in its session")
		id = b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft", Content: "text", ShownOver: b.hub})
		b.round()
		b.app.EndReview(id, true)
		b.round()
		assert.Zero(t, b.aRow(task).Snoozed)
	})
}

func BenchmarkRound(b *testing.B) {
	for _, size := range []struct{ active, filed, pending int }{
		{10, 0, 0}, {10, 2000, 0}, {10, 10000, 0},
		{100, 0, 0}, {100, 2000, 0}, {100, 2000, 100},
		{500, 50000, 0},
	} {
		for _, changed := range []bool{false, true} {
			name := fmt.Sprintf("active=%d/filed=%d/pending=%d/change=%t", size.active, size.filed, size.pending, changed)
			b.Run(name, func(b *testing.B) {
				w := newBench(b, agtermtest.Start(b))
				b.Cleanup(w.stop)
				seedRound(b, w, size.active, size.filed, size.pending)
				ctx := b.Context()
				for range 2 {
					require.NoError(b, w.Round(ctx))
				}
				require.Len(b, w.rows, size.active)
				require.Len(b, w.last.Load().older, size.filed)
				for _, r := range w.rows {
					require.Equal(b, store.StageImplementing, r.State)
					turn, err := w.turnOf(r.Conversation, false)
					require.NoError(b, err)
					require.Equal(b, agents.Running, turn.State)
				}
				mail, err := w.Store.Undelivered(ctx, w.id)
				require.NoError(b, err)
				require.Len(b, mail, size.pending)
				rev := w.Store.Rev()
				var writes uint64
				b.ReportAllocs()
				for b.Loop() {
					if changed {
						b.StopTimer()
						reply := fmt.Sprintf("progress %d", writes)
						require.NoError(b, w.Store.ChangeTask(ctx, 1, store.Change{Reply: &reply}))
						writes++
						b.StartTimer()
					}
					if err = w.Round(ctx); err != nil {
						b.Fatal(err)
					}
				}
				require.Equal(b, rev+writes, w.Store.Rev(), "unexpected writes during the measured rounds")
			})
		}
	}
}

func seedRound(b *testing.B, w *bench, active, filed, pending int) {
	b.Helper()
	db, err := sql.Open("sqlite", filepath.Join(w.dir, "hub.db"))
	require.NoError(b, err)
	defer db.Close()
	tx, err := db.Begin()
	require.NoError(b, err)
	defer func() { _ = tx.Rollback() }()
	now := w.live.Now()
	archived := now - 365*24*60*60
	for id := 1; id <= active; id++ {
		title := fmt.Sprintf("Implement feature %d", id)
		var s sessions.Opened
		s, err = w.open(b.Context(), sessions.Opening{Title: title, Project: w.project, Agent: w.set.WorkerAgent})
		require.NoError(b, err)
		w.works(store.Task{Session: s.Session, Pane: s.PaneID, Conversation: w.talk(s.PaneID)})
		_, err = tx.Exec(`INSERT INTO tasks(id,window,machine,project,title,session,pane,conversation,created,stage,reported)
            VALUES(?,?,?,?,?,?,?,?,?,?,?)`, id, w.id, w.Hub.Machine, w.project, title, s.Session, s.PaneID, w.talk(s.PaneID), now-60, store.StageImplementing, now-30)
		require.NoError(b, err)
	}
	_, err = tx.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 WHERE ? > 0 UNION ALL SELECT i+1 FROM n WHERE i < ?)
        INSERT INTO tasks(id,window,machine,project,title,session,pane,conversation,created,reported,archived,result,seen)
        SELECT ?+i,?,?,?,'Completed feature '||i,'old-'||i,'pane-'||i,'conversation-'||i,?-i-60,?-i,?-i,?+i,?+i FROM n`,
		filed, filed, active, w.id, w.Hub.Machine, w.project, archived, archived, archived, active, active)
	require.NoError(b, err)
	_, err = tx.Exec(`INSERT INTO log(id,window,machine,view,task,author,kind,text,created)
        SELECT id,window,machine,?,id,?,CASE WHEN archived=0 THEN ? ELSE ? END,title,reported FROM tasks`,
		store.ViewTasks, store.AuthorSession, store.KindStage, store.KindResult)
	require.NoError(b, err)
	_, err = tx.Exec(`INSERT INTO messages(id,machine,task,kind,text,session,pane,conversation,created,out)
        SELECT 'user-'||id,machine,id,?,'Check progress',session,pane,conversation,?,1 FROM tasks WHERE id<=?`,
		store.MailUser, now, pending)
	require.NoError(b, err)
	require.NoError(b, tx.Commit())
}
