package board

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/hooks"
	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

// aGives has the user give a task to a new session, which has not read it yet.
func (b *bench) aGives(title string) store.Task {
	b.t.Helper()
	entry := b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: title, State: store.StateOpen})
	t, _, err := b.Store.Assign(b.ctx(), store.Assignment{Entry: entry, Part: 1, Task: store.Task{Window: b.id, Project: b.project, Title: title}, Words: title, Brief: "the brief"})
	require.NoError(b.t, err)
	require.NoError(b.t, b.Store.FinishEntry(b.ctx(), b.id, entry))
	b.round()
	b.round()
	return b.aTask(t.ID)
}

// aOpens has each new session run these programs, with no conversation until a test says which.
func (b *bench) aOpens(programs ...string) {
	b.sessions.OpenFunc = func(_ context.Context, o sessions.Opening) (sessions.Opened, error) {
		id := b.app.AddSession(agtermtest.Session{Name: o.Title, Cwd: o.Project, Parent: b.home, Left: agtermtest.Pane{Foreground: programs}})
		return sessions.Opened{Session: id, PaneID: b.pane(id), Parent: b.home}, nil
	}
}

func TestWindow_ATurnWithoutAReportGoesToTheSupervisorOnce(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		time.Sleep(time.Second)
		b.ends(task, "Shall I go on?")
		b.round()
		b.round()
		assert.Equal(t, []string{"Shall I go on?"}, b.aLines(task.ID, store.KindTurn))
		mail := b.takes(b.supervisor())
		require.Len(t, mail, 1)
		assert.Contains(t, mail[0], "Shall I go on?")
		assert.Equal(t, rowWorking, b.rowAt(task.ID).State)

		b.works(task)
		b.round()
		time.Sleep(time.Second)
		b.ends(task, "")
		b.round()
		assert.Len(t, b.aLines(task.ID, store.KindTurn), 2, "a later turn is another one")
	})
}

func TestWindow_ATurnThatReportedIsNoSilentOne(t *testing.T) {
	inWindow(t, func(b *bench) {
		for name, r := range map[string]store.Report{
			"a question": {Kind: store.KindNeed, Text: "merge it?"},
			"a result":   {Kind: store.KindResult, Text: "merged"},
		} {
			task := b.task(name)
			time.Sleep(time.Second)
			b.reports(task, r)
			b.ends(task, "that is it")
			b.round()
			b.after(time.Hour)
			assert.Empty(t, b.aLines(task.ID, store.KindTurn), name)
		}
	})
}

func TestWindow_ATurnOfToolsAloneRepeatsNoOlderWords(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		time.Sleep(time.Second)
		b.ends(task, "")
		b.aTurn(task).Reply = "Shall I go on?"
		b.round()
		assert.Equal(t, []string{""}, b.aLines(task.ID, store.KindTurn))
	})
}

func TestWindow_AReviewThatWasJustAnsweredLeavesNoQuestion(t *testing.T) {
	inWindow(t, func(b *bench) {
		for name, tt := range map[string]struct {
			pane string
			held bool
		}{"over the session": {"", true}, "over the other pane": {right, false}} {
			task := b.task(name)
			id := b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: tt.pane, Title: "a draft", Content: "text"})
			time.Sleep(time.Second)
			b.ends(task, "The page waits.")
			b.round()
			assert.Empty(t, b.aLines(task.ID, store.KindTurn), name)
			time.Sleep(time.Second)
			b.app.EndReview(id, true)
			b.round()
			if !tt.held {
				assert.Len(t, b.aLines(task.ID, store.KindTurn), 1, name)
				continue
			}
			assert.Empty(t, b.aLines(task.ID, store.KindTurn), "%s: its answer is about to wake the session", name)
			b.after(31 * time.Second)
			assert.Equal(t, []string{"The page waits."}, b.aLines(task.ID, store.KindTurn), name)
		}
	})
}

func TestWindow_ASilentEndWithSomethingRunningIsTakenUpAfterTenMinutes(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		time.Sleep(time.Second)
		b.ends(task, "The tests run.")
		b.aRuns(task)
		b.round()
		b.after(9 * time.Minute)
		assert.Empty(t, b.aLines(task.ID, store.KindTurn))
		b.deaf[b.pane(b.hub)] = true
		b.after(2 * time.Minute)
		assert.Empty(t, b.aLines(task.ID, store.KindTurn), "the supervisor can take no mail")
		b.deaf[b.pane(b.hub)] = false
		b.round()
		b.after(time.Hour)
		lines, err := b.Store.Entries(b.ctx(), b.id, store.Filter{Tasks: []int64{task.ID}, Kinds: []string{store.KindTurn}})
		require.NoError(t, err)
		require.Len(t, lines, 1)
		assert.Equal(t, []string{"The tests run.", store.ReasonRuns, store.StateOpen}, []string{lines[0].Text, lines[0].Reason, lines[0].State})
		assert.Equal(t, rowWorking, b.rowAt(task.ID).State)

		b.aRests(task)
		b.round()
		assert.Len(t, b.aLines(task.ID, store.KindTurn), 2, "what was told while something ran counts only as long as it runs")
	})
}

func TestWindow_ATurnThatAnswersTheSupervisorIsNotTheTasks(t *testing.T) {
	inWindow(t, func(b *bench) {
		for name, tt := range map[string]struct {
			typed  bool
			kind   string
			silent bool
		}{
			"a question of the supervisor alone": {false, "", false},
			"words of the user beside it":        {true, "", true},
			"a remark beside it":                 {false, store.MailForward, true},
		} {
			task := b.task(name)
			b.reports(task, store.Report{Kind: store.KindStage, Text: "waits", Context: store.StageImplementing})
			time.Sleep(time.Minute)
			b.aMails(task, store.MailAsk, "how far are you?")
			if tt.kind != "" {
				b.aMails(task, tt.kind, "use blue")
			}
			b.works(task)
			if tt.typed {
				b.aTurn(task).Typed = []transcript.Text{{Text: "and?", At: b.now()}}
			}
			time.Sleep(10 * time.Second)
			b.ends(task, "Half way.")
			b.round()
			assert.Len(t, b.aLines(task.ID, store.KindTurn), map[bool]int{true: 1}[tt.silent], name)
		}
	})
}

func TestWindow_WhatAnAddedSessionDidBeforeAnythingWasSentToItCounts(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.aAdded("PR #7", false)
		time.Sleep(time.Second)
		b.ends(task, "Approve it?")
		b.round()
		assert.Equal(t, []string{"Approve it?"}, b.aLines(task.ID, store.KindTurn))
	})
}

func TestWindow_ASecondQuestionAfterARemarkIsFoundBesideTheFirst(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		asked := b.aNeeds(task, "merge it?")
		b.ends(task, "merge it?")
		b.after(time.Minute)
		b.works(task)
		time.Sleep(time.Second)
		b.ends(task, "The checks are over.")
		b.round()
		assert.Empty(t, b.aLines(task.ID, store.KindTurn), "background work after a question asks nothing")

		time.Sleep(time.Minute)
		b.aMails(task, store.MailForward, "use blue")
		b.works(task)
		time.Sleep(10 * time.Second)
		b.ends(task, "Light or dark blue?")
		b.round()
		assert.Equal(t, []string{"Light or dark blue?"}, b.aLines(task.ID, store.KindTurn))
		assert.Equal(t, asked, b.rowAt(task.ID).Need)
	})
}

func TestWindow_AWaitWithNothingLeftToEndItGoesToTheSupervisor(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindStage, Text: "the nightly run", Context: store.StageWaiting})
		time.Sleep(time.Second)
		b.ends(task, "I wait for the nightly run.")
		b.aRuns(task)
		b.round()
		b.after(time.Hour)
		assert.Empty(t, b.aLines(task.ID, store.KindTurn), "something runs that can wake it")
		assert.Equal(t, store.StageWaiting, b.rowAt(task.ID).State)

		b.aRests(task)
		b.round()
		require.Len(t, b.aLines(task.ID, store.KindTurn), 1)
		turns, err := b.Store.Entries(b.ctx(), b.id, store.Filter{Kinds: []string{store.KindTurn}})
		require.NoError(t, err)
		require.NoError(t, b.Store.SettleTurn(b.ctx(), b.id, turns[0].ID, store.Report{Kind: store.KindStage, Text: "a timer", Context: store.StageWaiting}))
		b.aMails(task, store.MailAsk, "how far are you?")
		b.works(task)
		time.Sleep(time.Second)
		b.ends(task, "Not yet.")
		b.aRests(task)
		b.round()
		assert.Len(t, b.aLines(task.ID, store.KindTurn), 1, "it was looked at with nothing running already")
	})
}

func TestWindow_ASessionStaysOpenWhileSomethingInItIsLeft(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aFinishes(task, store.Report{Text: "fixed"})
		time.Sleep(time.Second)
		b.reports(task, store.Report{Kind: store.KindResult, Text: "fixed"})
		stays := func(name, why string) {
			t.Helper()
			b.round()
			require.False(t, b.aGone(task), name)
			r := b.aRow(task)
			assert.Equal(t, []string{store.StageFinalizing, why}, []string{r.State, r.Kept}, name)
		}
		stays("the turn of the report is not over", keptWork)
		b.aTurn(task).Ended = b.now()

		b.aSession(task, func(s *agtermtest.Session) { s.Selected = true })
		stays("the user looks at it", keptOnScreen)
		b.app.Select(b.home)
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) {
			s.Overlays = []agtermtest.Overlay{{Kind: "session", Source: task.Session}}
		})
		b.app.Select(b.hub)
		stays("the user looks at it over the page", keptOnScreen)
		b.app.Select(b.home)
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) { s.Overlays = nil })
		b.aSession(task, func(s *agtermtest.Session) {
			s.Overlays = []agtermtest.Overlay{{Pane: right, Kind: "url", Hidden: true}}
		})
		stays("a page out of sight", keptPage)
		b.aSession(task, func(s *agtermtest.Session) { s.Overlays = nil })

		b.aSession(task, func(s *agtermtest.Session) { s.ActivePanes = []string{right} })
		stays("the other agent works", keptWork)
		b.aSession(task, func(s *agtermtest.Session) {
			s.ActivePanes, s.Left.Mail = nil, []agtermtest.Mail{{ID: "m", Body: "hello"}}
		})
		stays("a message of its other agent", keptMail)
		b.aSession(task, func(s *agtermtest.Session) { s.Left.Mail = nil })

		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = b.now() + 3600 })
		stays("agterm forgets a snooze with the session", keptSnoozed)
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = 0 })

		log := b.logs[task.Pane]
		b.logs[task.Pane] = ""
		stays("its conversation cannot be read", keptOpen)
		b.logs[task.Pane] = log

		b.dialogs.TypingFunc = func(_ context.Context, p screen.Pane, _ screen.Agent) (bool, error) {
			return p.Session == task.Session, nil
		}
		stays("a text in its box", keptText)
		b.dialogs.TypingFunc = func(context.Context, screen.Pane, screen.Agent) (bool, error) { return false, errors.New("no answer") }
		stays("a box that cannot be read", keptUnread)

		b.dialogs.TypingFunc = func(context.Context, screen.Pane, screen.Agent) (bool, error) { return false, nil }
		b.round()
		assert.True(t, b.aGone(task))
		assert.Equal(t, rowCompleted, b.aRow(task).State)
		assert.False(t, b.aTask(task.ID).Opened)
	})
}

func TestWindow_ASessionWhoseReviewJustClosedIsNotClosedYet(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		id := b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: right, Title: "a draft", Content: "text"})
		b.aFinishes(task, store.Report{Text: "fixed"})
		b.round()
		time.Sleep(time.Second)
		b.app.EndReview(id, true)
		b.aRests(task)
		b.round()
		b.after(20 * time.Second)
		assert.False(t, b.aGone(task), "the answer is about to wake it")
		b.after(12 * time.Second)
		assert.True(t, b.aGone(task))
	})
}

func TestWindow_OnlyASessionTheHubOpenedForTheTaskIsClosed(t *testing.T) {
	inWindow(t, func(b *bench) {
		for name, change := range map[string]func(t store.Task){
			"moved under another one": func(t store.Task) {
				other := b.app.AddSession(agtermtest.Session{Cwd: b.project})
				b.aSession(t, func(s *agtermtest.Session) { s.Parent = other })
			},
			"the user went on there": func(t store.Task) {
				time.Sleep(time.Second)
				b.aTurn(t).Typed = []transcript.Text{{Text: "one more thing", At: b.now()}}
			},
			"what was read does not reach back": func(t store.Task) { b.aTurn(t).Since = b.now() + 1 },
			"cut off after the result": func(t store.Task) {
				b.aTurn(t).State, b.aTurn(t).Cut = transcript.Stopped, transcript.Interrupted
			},
			"not opened by the hub": func(t store.Task) {
				no := false
				require.NoError(b.t, b.Store.ChangeTask(b.ctx(), t.ID, store.Change{Opened: &no}))
			},
		} {
			task := b.task(name)
			b.aFinishes(task, store.Report{Text: "fixed"})
			change(task)
			b.round()
			b.round()
			assert.False(t, b.aGone(task), name)
			assert.Equal(t, rowCompleted, b.rowAt(task.ID).State, "%s: nothing is left to wait for", name)
		}
	})
}

func TestWindow_ASessionTheUserWentOnWithStaysTheirs(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aFinishes(task, store.Report{Text: "fixed"})
		b.aTurn(task).Typed = []transcript.Text{{Text: "one more thing", At: b.now() + 1}}
		b.round()
		b.aTurn(task).Typed = nil
		b.aTurn(task).Ended = b.now() + 5
		b.after(time.Minute)
		assert.False(t, b.aGone(task), "a longer log pushed these words out of sight")
	})
}

func TestWindow_ACompanionThatCannotBeReadStaysOpenAndStopsNothingElse(t *testing.T) {
	t.Parallel()
	// its error ended every round before the filing and, after five minutes, the window
	for name, state := range map[string]string{"its log": rowUnknown, "its box": store.StageFinalizing} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				bad, good, own := b.task("fix the lexer"), b.task("fix the parser"), b.aAdded("PR #7", false)
				for _, task := range []store.Task{bad, good, own} {
					b.aFinishes(task, store.Report{Text: "done"})
				}
				var broken atomic.Bool
				broken.Store(true)
				if state == rowUnknown {
					b.aReads(func(path string, look transcript.Look) (transcript.Turn, error) {
						if broken.Load() && path == b.log(bad.Pane) {
							return transcript.Turn{}, errors.New("no log")
						}
						return b.turnOf(path, look)
					})
				} else {
					b.dialogs.TypingFunc = func(_ context.Context, p screen.Pane, _ screen.Agent) (bool, error) {
						if broken.Load() && p.Session == bad.Session {
							return false, errors.New("no such surface")
						}
						return false, nil
					}
				}
				over := b.aStarts()
				time.Sleep(goneAfter + time.Minute)
				assert.Empty(t, over, "the rounds go on")
				assert.Equal(t, []bool{false, true}, []bool{b.aGone(bad), b.aGone(good)})
				assert.Equal(t, []bool{false, true, true}, []bool{b.aFiled(bad), b.aFiled(good), b.aFiled(own)})
				r := b.shows(StateQuery{})
				require.Len(t, r.Tasks, 1)
				assert.Equal(t, state, r.Tasks[0].State)
				if state != rowUnknown {
					assert.Equal(t, keptUnread, r.Tasks[0].Kept)
				}
				broken.Store(false)
				time.Sleep(2 * tick)
				assert.True(t, b.aGone(bad))
			})
		})
	}
}

func TestWindow_ACompanionThatCannotBeClosedStopsNothingElse(t *testing.T) {
	inWindow(t, func(b *bench) {
		bad, good, own := b.task("fix the lexer"), b.task("fix the parser"), b.aAdded("PR #7", false)
		for _, task := range []store.Task{bad, good, own} {
			b.aFinishes(task, store.Report{Text: "done"})
		}
		b.app.Fail(agtermtest.Fault{Cmd: "session.close", Refuse: "not now"})
		b.round()
		assert.Equal(t, []bool{false, true}, []bool{b.aGone(bad), b.aGone(good)})
		assert.True(t, b.aTask(bad.ID).Opened)

		b.app.Fail(agtermtest.Fault{Cmd: "session.close", Times: -1, Refuse: "not now"})
		over := b.aStarts()
		time.Sleep(goneAfter + time.Minute)
		assert.Empty(t, over, "the rounds go on")
		assert.True(t, b.aFiled(own))
		r := b.shows(StateQuery{})
		require.Len(t, r.Tasks, 1)
		assert.Equal(t, []string{store.StageFinalizing, keptUnclosed}, []string{r.Tasks[0].State, r.Tasks[0].Kept})
		b.app.Recover()
		time.Sleep(2 * tick)
		assert.True(t, b.aGone(bad))
	})
}

func TestWindow_ASessionWithNoClaudeGetsNothing(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.aOpens()
		task := b.aGives("fix the lexer")
		r := b.aRow(task)
		assert.Equal(t, []any{rowAssigning, "Its session is starting"}, []any{r.State, r.Line})
		b.after(31 * time.Second)
		r = b.rowAt(task.ID)
		assert.Equal(t, []any{store.StageStopped, whyUnstarted, store.ReasonUnstarted, true}, []any{r.State, r.Why, r.Line, r.Again})

		b.aSession(task, func(s *agtermtest.Session) { s.Left.Foreground = []string{"claude"} })
		b.runs(task.Session, "something else")
		b.round()
		task = b.aTask(task.ID)
		assert.Equal(t, store.NeverStarted, task.Conversation)
		r = b.aRow(task)
		assert.Equal(t, []any{store.StageStopped, whyUnstarted}, []any{r.State, r.Why}, "a Claude started later is about something else")
		assert.Empty(t, b.takes(store.Task{Session: task.Session, Pane: b.pane(task.Session), Conversation: "something else"}))
	})
}

func TestWindow_AClaudeThatDoesNotListenIsLookedAtByTheUser(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.aOpens("claude")
		b.prompts = map[string]screen.Prompt{}
		task := b.aGives("fix the lexer")
		b.after(28 * time.Second)
		assert.Equal(t, rowAssigning, b.rowAt(task.ID).State)
		b.after(3 * time.Second)
		r := b.rowAt(task.ID)
		assert.Equal(t, []any{rowNeeds, "Its Claude has not started, look at its session", true}, []any{r.State, r.Line, r.Again})

		b.sessions.TrustFunc = func(_ context.Context, _ sessions.Place, session string) (bool, error) {
			return session == task.Session, nil
		}
		b.prompts[b.pane(task.Session)] = screen.Prompt{Keys: &screen.Keys{Key: "trust"}}
		r = b.aRow(task)
		assert.Equal(t, []any{rowNeeds, left, "trust", "Claude asks whether to trust the folder " + b.project, false}, []any{r.State, r.Dialog, r.Prompt, r.Line, r.Again})

		b.runs(task.Session, "at last")
		b.round()
		b.round()
		assert.Equal(t, "at last", b.aTask(task.ID).Conversation)
		assert.Equal(t, rowAssigning, b.rowAt(task.ID).State)
		assert.NotEmpty(t, b.takes(b.aTask(task.ID)))
		assert.Equal(t, rowWorking, b.aRow(task).State)
	})
}

func TestWindow_ASessionThatOpensAnotherConversationGetsNoTextOfAPausedTask(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.NoError(t, b.StopOne(b.ctx(), Stop{Task: task.ID, Session: task.Session, Conversation: task.Conversation, Parent: b.home}, pickPause))
		require.True(t, b.aGone(task))
		assert.Equal(t, store.StagePaused, b.aRow(task).State)

		b.aOpens("claude")
		require.Empty(t, b.GoOn(b.ctx(), []int64{task.ID}))
		b.round()
		now := b.aTask(task.ID)
		require.NotEmpty(t, now.Session)
		b.runs(now.Session, "another talk")
		b.round()
		assert.Equal(t, rowAssigning, b.rowAt(task.ID).State)
		b.after(31 * time.Second)
		r := b.rowAt(task.ID)
		assert.Equal(t, []any{store.StagePaused, "Its agent did not start with that conversation"}, []any{r.State, r.Line})
		assert.True(t, b.aGone(now), "it could still come up beside the next one")
	})
}

func TestWindow_ASessionOfAPausedTaskThatIsClosedPausesItAgain(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.NoError(t, b.StopOne(b.ctx(), Stop{Task: task.ID, Session: task.Session, Conversation: task.Conversation, Parent: b.home}, pickPause))
		b.aOpens("claude")
		require.Empty(t, b.GoOn(b.ctx(), []int64{task.ID}))
		b.round()
		b.aCloses(b.aTask(task.ID))
		b.round()
		r := b.rowAt(task.ID)
		assert.Equal(t, []any{store.StagePaused, "Its session was closed before its agent started"}, []any{r.State, r.Line})
	})
}

func TestWindow_CompanionsAreToldOfEachOther(t *testing.T) {
	inWindow(t, func(b *bench) {
		first := b.task("fix the lexer")
		b.aAdded("PR #7", false)
		cut := b.task("fix the parser")
		b.takes(first)
		b.aTurn(cut).State, b.aTurn(cut).Cut = transcript.Stopped, transcript.Interrupted
		b.aRests(cut)

		unread := b.aGives("fix the printer")
		assert.Equal(t, stopsClose, b.aRow(first).Stops, "it can be stopped with a note on its way")
		told := b.takes(first)
		require.Len(t, told, 1)
		assert.Contains(t, told[0], "fix the printer")
		assert.Contains(t, told[0], unread.Session)
		mail := b.takes(unread)
		require.Len(t, mail, 2, "its own words and a note about the first one alone")
		assert.Contains(t, mail[1], "fix the lexer")
		assert.Empty(t, b.takes(cut), "a line typed there would start it again")

		b.round()
		assert.Empty(t, b.takes(first), "once")
	})
}

func TestWindow_HowATaskAtWorkCanEnd(t *testing.T) {
	inWindow(t, func(b *bench) {
		task, added := b.task("fix the lexer"), b.aAdded("PR #7", false)
		assert.Equal(t, stopsClose, b.rowAt(task.ID).Stops)
		assert.Equal(t, stopsRemove, b.rowAt(added.ID).Stops)
		b.aSession(task, func(s *agtermtest.Session) { s.Parent = "" })
		assert.Equal(t, stopsRemove, b.aRow(task).Stops)
		unread := b.aGives("fix the parser")
		assert.Empty(t, b.aRow(unread).Stops, "its session has not taken its words")
		b.logs[task.Pane] = filepath.Join(b.dir, "another.jsonl")
		assert.Empty(t, b.aRow(task).Stops)
	})
}

func TestWindow_OnlyATaskWhoseOwnSessionIsSnoozedIs(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		until := b.now() + 3600
		b.app.ChangeSession(b.home, func(s *agtermtest.Session) { s.SnoozedUntil = until })
		assert.Zero(t, b.aRow(task).Snoozed)
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = until })
		assert.InDelta(t, until, b.aRow(task).Snoozed, 1)
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozeShowing = true })
		assert.Zero(t, b.aRow(task).Snoozed, "agterm shows it in the sidebar while it is blocked")
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozeShowing = false })
		b.logs[task.Pane] = filepath.Join(b.dir, "another.jsonl")
		assert.Zero(t, b.aRow(task).Snoozed)
	})
}

func codexTask(b *bench) store.Task {
	t := b.t
	t.Helper()
	b.aOpens("old-wrapper", "-c", hooks.CodexHook("hub"))
	open := b.sessions.OpenFunc
	b.sessions.OpenFunc = func(ctx context.Context, o sessions.Opening) (sessions.Opened, error) {
		s, err := open(ctx, o)
		s.Codex = "old-wrapper"
		return s, err
	}
	task := b.aGives("fix the parser")
	b.runs(task.Session, "someone else")
	b.round()
	assert.Empty(t, b.aTask(task.ID).Conversation)
	const id = "00000000-1234-7000-8000-123456789abc"
	b.deaf[task.Pane] = false
	b.runs(task.Session, "rollout-date-00000000-1234-7000-8000-000000000001")
	b.round()
	require.Empty(t, b.aTask(task.ID).Conversation)
	b.deaf[task.Pane] = true
	b.launched[task.Pane] = id
	b.runs(task.Session, "rollout-date-"+id)
	b.round()
	require.Equal(t, id, b.aTask(task.ID).Conversation)
	b.deaf[task.Pane] = false
	b.round()
	b.round()
	got := b.aTask(task.ID)
	require.Equal(t, id, got.Conversation)
	require.NotEmpty(t, b.takes(got))
	return got
}

func TestWindow_ACodexTaskWaitsForTheRightThread(t *testing.T) {
	inWindow(t, func(b *bench) {
		got := codexTask(b)
		say := func(name string, args ...string) string {
			return b.runCommand(Call{Name: name, Args: args, Caller: callerOf(got)})
		}
		assert.Equal(t, "ok", say("stage", "implementing", "reading the input"))
		assert.Contains(t, say("need", "Which format?", "short", "long"), "is on the user's page")
		assert.NotZero(t, b.aTask(got.ID).Need)
		assert.Contains(t, say("finish", "done"), "refused:")
		asked, err := b.Asks(b.ctx(), callerOf(got))
		require.NoError(t, err)
		assert.Equal(t, "ok", say("answered", strings.SplitN(asked, "\n", 2)[0]))
		assert.Equal(t, "ok", say("finish", "done", "--good"))
		done := b.aTask(got.ID)
		require.NotZero(t, done.Result)
		b.hooks.CodexSeenFunc = func(string, string) bool { return false }
		_, kept := b.kept(b.ctx(), done, b.aLook())
		assert.False(t, kept)
		b.hooks.CodexSeenFunc = func(string, string) bool { return true }
		b.app.ChangeSession(got.Session, func(s *agtermtest.Session) { s.Left.Foreground = nil })
		assert.False(t, b.closed(done, b.aLook()))
		b.app.ChangeSession(got.Session, func(s *agtermtest.Session) { s.Left.Foreground = []string{"codex", "-c", "x=y"} })
		l, err := b.read(b.ctx())
		require.NoError(t, err)
		_, ok := b.live(done, l)
		assert.False(t, ok)
		_, ours := b.kept(b.ctx(), done, l)
		assert.False(t, ours)
	})
}

func TestWindow_CodexResumesTheSameQuestionAfterASkippedHook(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := codexTask(b)
		b.works(task)
		need := cAsks(b, task, "Which file?")
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), pickPause))
		require.Empty(t, b.GoOn(b.ctx(), []int64{task.ID}))
		b.round()
		b.round()
		next := b.aTask(task.ID)
		b.after(31 * time.Second)
		b.round()
		require.True(t, cOpen(b, next.Session))
		assert.False(t, b.rowAt(task.ID).Again)
		assert.Contains(t, b.rowAt(task.ID).Line, "/hooks")
		assert.Contains(t, b.rowAt(task.ID).Line, "type a prompt")
		require.Error(t, b.StartAgain(b.ctx(), task.ID))
		assert.Equal(t, need, b.aTask(task.ID).Need)
		b.turns[b.logs[task.Pane]] = &transcript.Turn{State: transcript.Ended, Ended: b.now()}
		b.runs(next.Session, "rollout-date-"+task.Conversation)
		b.hooks.BindingPromptFunc = func(_, _ string, text transcript.Text) bool { return text.TurnID == "bind" }
		b.round()
		b.after(time.Second)
		b.turns[b.logs[next.Pane]].Typed = []transcript.Text{{Text: "hello", At: b.now(), TurnID: "bind"}}
		b.round()
		assert.Equal(t, need, b.aTask(task.ID).Need)
		b.round()
		b.deaf[next.Pane] = true
		b.after(31 * time.Second)
		b.round()
		assert.Contains(t, b.rowAt(task.ID).Line, "Codex did not collect")
		assert.Zero(t, b.rowAt(task.ID).Need)
		assert.Equal(t, need, b.aTask(task.ID).Need)
		b.after(time.Second)
		b.turns[b.logs[next.Pane]] = &transcript.Turn{State: transcript.Ended, WakeStarted: b.now(), WakeEnded: b.now()}
		b.round()
		assert.Contains(t, b.rowAt(task.ID).Line, "Codex did not collect")
		assert.Zero(t, b.rowAt(task.ID).Need)
		b.after(time.Second)
		b.turns[b.logs[next.Pane]] = &transcript.Turn{State: transcript.Running, Started: b.now(), Typed: []transcript.Text{{At: b.now(), Text: "the main file"}}}
		b.round()
		assert.Zero(t, b.aTask(task.ID).Need)
	})
}

func TestWindow_EmptyWakeKeepsAnUnreportedTurn(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := codexTask(b)
		b.works(task)
		time.Sleep(time.Second)
		b.ends(task, "Ready for review?")
		turn := b.aTurn(task)
		turn.WakeStarted, turn.WakeEnded = b.now()+1, b.now()+2
		b.after(3 * time.Second)
		b.round()
		assert.Equal(t, []string{"Ready for review?"}, b.aLines(task.ID, store.KindTurn))
		mail := b.takes(b.supervisor())
		require.Len(t, mail, 1)
		assert.Contains(t, mail[0], "Ready for review?")
	})
}

func TestWindow_EmptyWakeAfterAReportDoesNotNotifyTheSupervisor(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := codexTask(b)
		b.works(task)
		time.Sleep(time.Second)
		b.reports(task, store.Report{Kind: store.KindNeed, Text: "Which file?"})
		b.ends(task, "Which file?")
		b.aTurn(task).WakeStarted, b.aTurn(task).WakeEnded = b.now()+1, b.now()+2
		b.after(3 * time.Second)
		b.round()
		assert.Empty(t, b.aLines(task.ID, store.KindTurn))
		assert.Empty(t, b.bMail(b.hub))
	})
}

func TestWindow_CodexLeavesTheShellOpenAfterASkippedHook(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := codexTask(b)
		b.works(task)
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), pickPause))
		require.Empty(t, b.GoOn(b.ctx(), []int64{task.ID}))
		b.round()
		b.round()
		next := b.aTask(task.ID)
		b.after(31 * time.Second)
		require.Contains(t, b.rowAt(task.ID).Line, "/hooks")
		b.app.ChangeSession(next.Session, func(s *agtermtest.Session) { s.Left.Foreground = []string{"vim", "notes"} })
		b.round()
		assert.True(t, cOpen(b, next.Session))
		assert.Equal(t, store.StagePaused, b.aTask(task.ID).Stage)
	})
}

func TestWindow_CodexReportConfirmsItsThreadAfterRestart(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := codexTask(b)
		b.works(task)
		b.hooks.CodexSeenFunc = func(string, string) bool { return len(b.hooks.CodexReportedCalls()) > 0 }
		b.round()
		require.True(t, b.rowAt(task.ID).Unconfirmed)
		require.Equal(t, "ok", b.says(task, "finish", "done", "--good"))
		calls := b.hooks.CodexReportedCalls()
		require.Len(t, calls, 1)
		assert.Equal(t, callerOf(task), calls[0].By)
		b.ends(task, "done")
		b.after(time.Minute)
		b.round()
		assert.False(t, cOpen(b, task.Session))
	})
}
