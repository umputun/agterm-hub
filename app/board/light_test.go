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
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
)

// aLight is what the row of the hub shows in agterm after a round.
func (b *bench) aLight() string {
	b.t.Helper()
	b.round()
	s, ok := b.app.Session(b.hub)
	require.True(b.t, ok)
	if s.Status == "" {
		return agterm.StatusIdle
	}
	assert.Equal(b.t, s.Status, b.shows(StateQuery{}).Light)
	return s.Status
}

// aTypes has the user send a text to the supervisor, which reads it, and gives its number.
func (b *bench) aTypes(view string) int64 {
	b.t.Helper()
	_, err := b.Send(b.ctx(), mail.Send{View: view, Text: "what runs?"})
	require.NoError(b.t, err)
	b.takes(b.live.Supervisor())
	lines, err := b.Store.Newest(b.ctx(), b.id, 1, store.Filter{NoTask: true, Authors: []string{store.AuthorUser}})
	require.NoError(b.t, err)
	require.Len(b.t, lines, 1)
	return lines[0].ID
}

// aSaysBack has the supervisor say something about a text, in answer to it or as an open question.
func (b *bench) aSaysBack(entry int64, kind, text string) {
	b.t.Helper()
	e, err := b.talks.Entry(b.ctx(), entry)
	require.NoError(b.t, err)
	b.aLine(store.Entry{View: e.View, Chat: e.Chat, Author: store.AuthorSupervisor, Kind: store.KindText, Text: text, ReplyTo: entry, Context: kind})
}

func (b *bench) aDeals(entry int64) {
	b.t.Helper()
	require.NoError(b.t, b.Store.FinishEntry(b.ctx(), b.id, entry))
}

func TestWindow_TheLightSaysHowTheTasksStand(t *testing.T) {
	inWindow(t, func(b *bench) {
		assert.Equal(t, agterm.StatusIdle, b.aLight())
		one, two := b.task("fix the lexer"), b.task("fix the parser")
		assert.Equal(t, agterm.StatusActive, b.aLight())
		s, _ := b.app.Session(b.hub)
		assert.True(t, s.StatusBlink)

		asked := b.aNeeds(one, "Which one?")
		assert.Equal(t, agterm.StatusBlocked, b.aLight())
		b.aFinishes(two, store.Report{Text: "fixed"})
		assert.Equal(t, agterm.StatusBlocked, b.aLight())
		_, err := b.Send(b.ctx(), mail.Send{View: store.ViewTasks, Task: one.ID, Conversation: one.Conversation, Need: asked, Text: "the first"})
		require.NoError(t, err)
		assert.Equal(t, agterm.StatusActive, b.aLight())
		b.takes(one)
		b.aFinishes(one, store.Report{Text: "fixed"})
		b.round()
		assert.Equal(t, agterm.StatusCompleted, b.aLight())

		b.app.ForgetRequests()
		assert.Equal(t, agterm.StatusCompleted, b.aLight())
		assert.Empty(t, b.app.Requests("session.status"), "nothing is written while nothing changes")
		require.NoError(t, b.Touched(b.ctx()))
		assert.Equal(t, agterm.StatusIdle, b.shows(StateQuery{}).Light)
		assert.Equal(t, agterm.StatusIdle, b.aLight())
	})
}

// a light that agterm lost or the user cleared stayed on record, so it was never written again
func TestWindow_TheLightFollowsWhatAgtermShows(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.aAdded("PR #7", false)
		lost := func() { b.app.ChangeSession(b.hub, func(s *agtermtest.Session) { s.Status = "" }) }
		require.Equal(t, agterm.StatusActive, b.aLight())
		lost()
		assert.Equal(t, agterm.StatusActive, b.aLight(), "an agterm that started again")
		b.aFinishes(task, store.Report{Text: "read"})
		require.Equal(t, agterm.StatusCompleted, b.aLight())
		lost()
		assert.Equal(t, []string{agterm.StatusIdle, agterm.StatusIdle}, []string{b.aLight(), b.aLight()}, "a green one that the user cleared")
	})
}

func TestWindow_ALightThatCouldNotBeWrittenIsWrittenByTheNextRound(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aNeeds(task, "Which one?")
		b.app.Fail(agtermtest.Fault{Cmd: "session.status", Refuse: "busy"})
		b.round()
		s, _ := b.app.Session(b.hub)
		assert.Equal(t, agterm.StatusActive, s.Status)
		assert.Equal(t, agterm.StatusBlocked, b.aLight())
	})
}

func TestWindow_AStartShowsNoOldResultAsGreen(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.aAdded("PR #7", false)
		b.aFinishes(task, store.Report{Text: "read"})
		require.Equal(t, agterm.StatusCompleted, b.aLight())
		b.Window = New(b.Params)
		assert.Equal(t, agterm.StatusIdle, b.aLight())
	})
}

func TestWindow_WorkThatEndedUnfinishedLightsNothingGreen(t *testing.T) {
	inWindow(t, func(b *bench) {
		one, two := b.task("fix the lexer"), b.task("fix the parser")
		b.aFinishes(one, store.Report{Text: "fixed"})
		b.round()
		require.Equal(t, agterm.StatusActive, b.aLight())
		b.aCloses(two)
		assert.Equal(t, agterm.StatusIdle, b.aLight())
		require.NoError(t, b.Drop(b.ctx(), two.ID))
		assert.Equal(t, agterm.StatusIdle, b.aLight(), "no earlier result comes up once it is gone")

		moved := b.aAdded("PR #7", false)
		require.Equal(t, agterm.StatusActive, b.aLight())
		b.aFinishes(moved, store.Report{Text: "another one has it", Context: store.StageMoved})
		assert.Equal(t, agterm.StatusIdle, b.aLight())
	})
}

func TestWindow_ATaskTheUserStoppedKeepsNoLightFromGreen(t *testing.T) {
	inWindow(t, func(b *bench) {
		one, two := b.task("fix the lexer"), b.task("fix the parser")
		require.NoError(t, b.StopOne(b.ctx(), tasks.Stop{Task: one.ID, Session: one.Session, Conversation: one.Conversation, Parent: b.home}, "stop"))
		require.Equal(t, agterm.StatusActive, b.aLight())
		b.aFinishes(two, store.Report{Text: "fixed"})
		b.round()
		assert.Equal(t, agterm.StatusCompleted, b.aLight())
	})
}

func TestWindow_AnAnswerThatWasNotReadIsNeverGreen(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.aAdded("PR #7", false)
		b.aFinishes(task, store.Report{Text: "It is the cache.", Context: store.KindAnswer})
		assert.Equal(t, agterm.StatusBlocked, b.aLight())
		require.NoError(t, b.See(b.ctx(), task.ID, b.rowAt(task.ID).Last))
		assert.Equal(t, agterm.StatusIdle, b.aLight())
	})
}

func TestWindow_WhatIsPutAsideAsksForNothingAndIsNotGreen(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		id := b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft", Content: "text"})
		require.Equal(t, agterm.StatusBlocked, b.aLight())
		b.app.ChangeReview(id, func(r *agtermtest.Review) { r.Later = b.live.Now() })
		assert.Equal(t, agterm.StatusIdle, b.aLight())
		other := b.aAdded("PR #7", false)
		b.aFinishes(other, store.Report{Text: "read"})
		assert.Equal(t, agterm.StatusIdle, b.aLight())
	})
}

func TestWindow_AQuietTaskLightsNothingUntilItStops(t *testing.T) {
	inWindow(t, func(b *bench) {
		quiet := b.aAdded("PR #7", true)
		require.Equal(t, agterm.StatusIdle, b.aLight())
		task := b.aAdded("PR #8", false)
		b.aFinishes(task, store.Report{Text: "read"})
		require.Equal(t, agterm.StatusCompleted, b.aLight())
		turn := b.aTurn(quiet)
		turn.State, turn.Cut, turn.Ended = agents.Stopped, agents.APIError, b.live.Now()
		b.aRests(quiet)
		b.round()
		assert.Equal(t, agterm.StatusIdle, b.aLight())
		assert.False(t, b.rowAt(quiet.ID).Quiet)
	})
}

func TestWindow_ATextThatWasNotSentKeepsTheLightFromGreen(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.aAdded("PR #7", false)
		b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "and the docs", Task: task.ID, State: store.StateFailed})
		b.aFinishes(task, store.Report{Text: "read"})
		assert.Equal(t, agterm.StatusIdle, b.aLight())

		lost := b.aAdded("PR #8", false)
		b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "and the docs", Task: lost.ID, State: store.StateOpen})
		b.aCloses(lost)
		assert.Equal(t, agterm.StatusIdle, b.aLight(), "one that never reached a closed session is no work")
		assert.True(t, b.rowAt(lost.ID).Sending)
	})
}

func TestWindow_TheLightAfterTextsToTheSupervisor(t *testing.T) {
	t.Parallel()
	type said struct{ view, kind, text string }
	answer, open := store.KindAnswer, store.KindOpen
	for _, tt := range []struct {
		name  string
		texts []said
		want  string
	}{
		{"answered in Tasks", []said{{store.ViewTasks, answer, "Nothing."}}, agterm.StatusCompleted},
		{"answered in Chat", []said{{store.ViewChat, answer, "Nothing."}}, agterm.StatusCompleted},
		{"asked back", []said{{store.ViewTasks, open, "Which project?"}}, agterm.StatusIdle},
		{"asked back in Chat", []said{{store.ViewChat, open, "Which one?"}}, agterm.StatusIdle},
		{"asked back, then a chat", []said{{store.ViewTasks, open, "Which project?"}, {store.ViewChat, answer, "Nothing."}}, agterm.StatusIdle},
		{"a chat asked back, then an answer in Tasks", []said{{store.ViewChat, open, "Which one?"}, {store.ViewTasks, answer, "Nothing."}}, agterm.StatusIdle},
		{"the user went on", []said{{store.ViewTasks, open, "Which project?"}, {store.ViewTasks, answer, "Nothing."}}, agterm.StatusCompleted},
	} {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				for _, s := range tt.texts {
					id := b.aTypes(s.view)
					assert.Equal(t, agterm.StatusActive, b.aLight())
					b.aSaysBack(id, s.kind, s.text)
					b.aDeals(id)
				}
				assert.Equal(t, tt.want, b.aLight())
			})
		})
		t.Run(tt.name+", beside a task that ended", func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.aAdded("PR #7", false)
				for _, s := range tt.texts {
					id := b.aTypes(s.view)
					b.aSaysBack(id, s.kind, s.text)
					b.aDeals(id)
					assert.Equal(t, agterm.StatusActive, b.aLight())
				}
				b.aFinishes(task, store.Report{Text: "read"})
				assert.Equal(t, tt.want, b.aLight())
			})
		})
	}
}

func TestWindow_AnUndeliveredTextKeepsALaterAnswerFromGreen(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "and this", State: store.StateFailed})
		id := b.aTypes(store.ViewChat)
		b.round()
		b.aSaysBack(id, store.KindAnswer, "Nothing.")
		b.aDeals(id)
		assert.Equal(t, agterm.StatusIdle, b.aLight())
	})
}

func TestWindow_AChatThatWasClearedIsNoWorkThatEnded(t *testing.T) {
	inWindow(t, func(b *bench) {
		id := b.aTypes(store.ViewChat)
		require.Equal(t, agterm.StatusActive, b.aLight())
		e, err := b.talks.Entry(b.ctx(), id)
		require.NoError(t, err)
		require.NoError(t, b.ClearChat(b.ctx(), e.Chat))
		assert.Equal(t, agterm.StatusIdle, b.aLight())
		b.aSaysBack(id, store.KindAnswer, "Nothing.")
		b.aDeals(id)
		assert.Equal(t, agterm.StatusIdle, b.aLight())
	})
}

func TestWindow_TheSupervisorsOwnStateCounts(t *testing.T) {
	inWindow(t, func(b *bench) {
		boss, status := b.live.Supervisor(), agterm.StatusActive
		b.coder.StatusFunc = func(string) string { return status }
		b.turns[b.claudes[boss.Pane]] = &agents.Turn{State: agents.Running, Started: b.live.Now()}
		assert.Equal(t, agterm.StatusActive, b.aLight())
		status = agterm.StatusBlocked
		assert.Equal(t, agterm.StatusBlocked, b.aLight())
		assert.Equal(t, live.ErrWaitsThere, b.live.Obstacle(b.ctx(), boss, b.aLook()))
		status = agterm.StatusActive
		b.dialogs.UnsaidFunc = func(context.Context, screen.Status) bool { return true }
		assert.Equal(t, agterm.StatusBlocked, b.aLight(), "a prompt under the page that no hook tells of")
		b.dialogs.UnsaidFunc = func(context.Context, screen.Status) bool { return false }
		status = agterm.StatusIdle
		b.aTurn(boss).State, b.aTurn(boss).Ended = agents.Ended, b.live.Now()
		assert.Equal(t, agterm.StatusIdle, b.aLight())

		b.claudes[boss.Pane] = ""
		b.sessions.TrustFunc = func(_ context.Context, _ sessions.Place, _, session string) (bool, error) {
			return session == b.hub, nil
		}
		assert.Equal(t, agterm.StatusBlocked, b.aLight(), "whether to trust its folder")
	})
}

func TestWindow_AWaitForSomethingOutsideLightsNothing(t *testing.T) {
	inWindow(t, func(b *bench) {
		waits := b.task("fix the lexer")
		b.reports(waits, store.Report{Kind: store.KindStage, Text: "the nightly run", Context: store.StageWaiting})
		b.ends(waits, "")
		b.aRuns(waits)
		assert.Equal(t, agterm.StatusIdle, b.aLight())
		task := b.aAdded("PR #7", false)
		assert.Equal(t, agterm.StatusActive, b.aLight())
		b.aFinishes(task, store.Report{Text: "read"})
		assert.Equal(t, agterm.StatusCompleted, b.aLight())

		for _, tt := range []struct {
			touched bool
			want    string
		}{{false, agterm.StatusCompleted}, {true, agterm.StatusIdle}} {
			time.Sleep(time.Minute)
			b.works(waits)
			assert.Equal(t, agterm.StatusActive, b.aLight())
			if tt.touched {
				require.NoError(t, b.Touched(b.ctx()))
			}
			b.ends(waits, "")
			b.aRuns(waits)
			assert.Equal(t, tt.want, b.aLight(), "it looked and waits on")
		}
	})
}

func TestWindow_SnoozingOrPausingTheLastWorkLightsNoEarlierResultGreen(t *testing.T) {
	t.Parallel()
	put := map[string]func(b *bench, t store.Task){
		"snooze": func(b *bench, t store.Task) {
			b.aSession(t, func(s *agtermtest.Session) { s.SnoozedUntil = b.live.Now() + 3600 })
		},
		"pause": func(b *bench, t store.Task) {
			require.NoError(b.t, b.StopOne(b.ctx(), tasks.Stop{Task: t.ID, Session: t.Session, Conversation: t.Conversation, Parent: b.home}, tasks.PickPause))
		},
	}
	for name, act := range put {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				done, last := b.aAdded("PR #7", false), b.task("fix the lexer")
				b.aFinishes(done, store.Report{Text: "read"})
				require.Equal(t, agterm.StatusActive, b.aLight())
				act(b, last)
				assert.Equal(t, agterm.StatusIdle, b.aLight())
			})
		})
	}
}

func TestWindow_ASnoozedTaskAsksForNothing(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = b.live.Now() + 3600 })
		b.aNeeds(task, "Red?")
		assert.Equal(t, agterm.StatusIdle, b.aLight())
		assert.Equal(t, rows.Needs, b.rowAt(task.ID).State)
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = 0 })
		assert.Equal(t, agterm.StatusBlocked, b.aLight())
	})
}
