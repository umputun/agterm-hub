package board

import (
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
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
		logs := b.Logs
		b.aReads(func(string, transcript.Look) (transcript.Turn, error) { return transcript.Turn{}, errors.New("no log") })
		require.Error(t, b.Round(b.ctx()))
		b.Logs = logs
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
		b.aReads(func(string, transcript.Look) (transcript.Turn, error) { panic("oh") })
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
			b.aTurn(t).State, b.aTurn(t).Cut = transcript.Stopped, transcript.APIError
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
		b.logs[unread.Pane] = ""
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
		b.logs[unheard.Pane] = ""
		b.round()
		assert.True(t, b.taskAt(unheard.ID).Quiet, "no hook told of it, so nothing is known that needs the user")
	})
}

func TestWindow_ASnoozedTaskComesBackAfterItsReviewWasOverTheHub(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = b.now() + 3600 })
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

func TestWindow_APictureThatASessionNamesIsKept(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		path := filepath.Join(b.project, "shot.png")
		f, err := os.Create(path)
		require.NoError(t, err)
		require.NoError(t, png.Encode(f, image.NewGray(image.Rect(0, 0, 2, 2))))
		require.NoError(t, f.Close())
		require.NoError(t, os.Chtimes(path, time.Now(), time.Now()))
		b.reports(task, store.Report{Kind: store.KindStage, Text: "it looks so: " + path, Context: store.StageImplementing})
		b.round()
		lines, err := b.Store.Newest(b.ctx(), b.id, 1, store.Filter{Tasks: []int64{task.ID}, Kinds: []string{store.KindStage}})
		require.NoError(t, err)
		assert.Len(t, b.Images.Copies(lines[0].ID), 1)
	})
}
