package board

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
)

// aGives has the user give a task to a new session, which has not read it yet.
func (b *bench) aGives(title string) store.Task {
	b.t.Helper()
	entry := b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: title, State: store.StateOpen})
	t, _, err := b.Store.Assign(b.ctx(), store.Assignment{Entry: entry, Part: 1, Task: store.Task{Window: b.id, Agent: "claude", Project: b.project, Title: title}, Words: title, Brief: "the brief"})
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
		mail := b.takes(b.live.Supervisor())
		require.Len(t, mail, 1)
		assert.Contains(t, mail[0], "Shall I go on?")
		assert.Equal(t, rows.Working, b.rowAt(task.ID).State)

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
		}{"over the session": {"", true}, "over the other pane": {agterm.Right, false}} {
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
		assert.Equal(t, rows.Working, b.rowAt(task.ID).State)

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
				b.aTurn(task).Typed = []agents.Text{{Text: "and?", At: b.live.Now()}}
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
		stays("the turn of the report is not over", "is still at work")
		b.aTurn(task).Ended = b.live.Now()

		b.aSession(task, func(s *agtermtest.Session) { s.Selected = true })
		stays("the user looks at it", "is open on screen")
		b.app.Select(b.home)
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) {
			s.Overlays = []agtermtest.Overlay{{Kind: "session", Source: task.Session}}
		})
		b.app.Select(b.hub)
		stays("the user looks at it over the page", "is open on screen")
		b.app.Select(b.home)
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) { s.Overlays = nil })
		b.aSession(task, func(s *agtermtest.Session) {
			s.Overlays = []agtermtest.Overlay{{Pane: agterm.Right, Kind: "url", Hidden: true}}
		})
		stays("a page out of sight", "has a page open")
		b.aSession(task, func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{ID: "O1", Pane: agterm.Left}} })
		stays("a program over one pane", "has a page open")
		b.aSession(task, func(s *agtermtest.Session) { s.Overlays = nil })

		b.aSession(task, func(s *agtermtest.Session) { s.ActivePanes = []string{agterm.Right} })
		stays("the other agent works", "is still at work")
		b.aSession(task, func(s *agtermtest.Session) {
			s.ActivePanes, s.Left.Mail = nil, []agtermtest.Mail{{ID: "m", Body: "hello"}}
		})
		stays("a message of its other agent", "has unread mail")
		b.aSession(task, func(s *agtermtest.Session) { s.Left.Mail = nil })

		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = b.live.Now() + 3600 })
		stays("agterm forgets a snooze with the session", "is snoozed")
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = 0 })

		log := b.claudes[task.Pane]
		b.claudes[task.Pane] = ""
		stays("its conversation cannot be read", "is still open")
		b.claudes[task.Pane] = log

		b.dialogs.TypingFunc = func(_ context.Context, p screen.Pane, _ screen.Agent) (bool, error) {
			return p.Session == task.Session, nil
		}
		stays("a text in its box", "has unsent text")
		b.dialogs.TypingFunc = func(context.Context, screen.Pane, screen.Agent) (bool, error) { return false, errors.New("no answer") }
		stays("a box that cannot be read", "could not be read")

		b.dialogs.TypingFunc = func(context.Context, screen.Pane, screen.Agent) (bool, error) { return false, nil }
		b.round()
		assert.True(t, b.aGone(task))
		assert.Equal(t, rows.Completed, b.aRow(task).State)
		assert.False(t, b.aTask(task.ID).Opened)
	})
}

func TestWindow_ASessionWhoseReviewJustClosedIsNotClosedYet(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		id := b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: agterm.Right, Title: "a draft", Content: "text"})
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
				b.aTurn(t).Typed = []agents.Text{{Text: "one more thing", At: b.live.Now()}}
			},
			"what was read does not reach back": func(t store.Task) { b.aTurn(t).Since = b.live.Now() + 1 },
			"cut off after the result": func(t store.Task) {
				b.aTurn(t).State, b.aTurn(t).Cut = agents.Stopped, agents.Interrupted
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
			assert.Equal(t, rows.Completed, b.rowAt(task.ID).State, "%s: nothing is left to wait for", name)
		}
	})
}

func TestWindow_ASessionTheUserWentOnWithStaysTheirs(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aFinishes(task, store.Report{Text: "fixed"})
		b.aTurn(task).Typed = []agents.Text{{Text: "one more thing", At: b.live.Now() + 1}}
		b.round()
		b.aTurn(task).Typed = nil
		b.aTurn(task).Ended = b.live.Now() + 5
		b.after(time.Minute)
		assert.False(t, b.aGone(task), "a longer log pushed these words out of sight")
	})
}

// bGoesOn has the time go by in which a result is filed and failing rounds end the window. Each round may fail at a task,
// but not in the way that counts for that end.
func (b *bench) bGoesOn() {
	b.t.Helper()
	for range 4 {
		time.Sleep(goneAfter / 2)
		assert.NotErrorAs(b.t, b.Round(b.ctx()), new(staleError))
		synctest.Wait()
	}
}

func TestWindow_ACompanionThatCannotBeReadStaysOpenAndStopsNothingElse(t *testing.T) {
	t.Parallel()
	// its error ended every round before the filing and, once that had gone on for long, the window
	for name, state := range map[string]string{"its log": rows.Unknown, "its box": store.StageFinalizing} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				bad, good, own := b.task("fix the lexer"), b.task("fix the parser"), b.aAdded("PR #7", false)
				for _, task := range []store.Task{bad, good, own} {
					b.aFinishes(task, store.Report{Text: "done"})
				}
				var broken atomic.Bool
				broken.Store(true)
				if state == rows.Unknown {
					b.aReads(func(conversation string, typed bool) (agents.Turn, error) {
						if broken.Load() && conversation == b.talk(bad.Pane) {
							return agents.Turn{}, errors.New("no log")
						}
						return b.turnOf(conversation, typed)
					})
				} else {
					b.dialogs.TypingFunc = func(_ context.Context, p screen.Pane, _ screen.Agent) (bool, error) {
						if broken.Load() && p.Session == bad.Session {
							return false, errors.New("no such surface")
						}
						return false, nil
					}
				}
				b.bGoesOn()
				assert.Equal(t, []bool{false, true}, []bool{b.aGone(bad), b.aGone(good)})
				assert.Equal(t, []bool{false, true, true}, []bool{b.aFiled(bad), b.aFiled(good), b.aFiled(own)})
				r := b.shows(StateQuery{})
				require.Len(t, r.Tasks, 1)
				assert.Equal(t, state, r.Tasks[0].State)
				if state != rows.Unknown {
					assert.Equal(t, "could not be read", r.Tasks[0].Kept)
				}
				broken.Store(false)
				b.after(tick)
				b.after(tick)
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
		b.bGoesOn()
		assert.True(t, b.aFiled(own))
		r := b.shows(StateQuery{})
		require.Len(t, r.Tasks, 1)
		assert.Equal(t, []string{store.StageFinalizing, "could not be closed"}, []string{r.Tasks[0].State, r.Tasks[0].Kept})
		b.app.Recover()
		b.after(tick)
		b.after(tick)
		assert.True(t, b.aGone(bad))
	})
}

func TestWindow_ASessionWithNoClaudeGetsNothing(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.aOpens()
		task := b.aGives("fix the lexer")
		r := b.aRow(task)
		assert.Equal(t, []any{rows.Assigning, "Its session is starting"}, []any{r.State, r.Line})
		b.after(31 * time.Second)
		r = b.rowAt(task.ID)
		assert.Equal(t, []any{store.StageStopped, rows.WhyUnstarted, store.ReasonUnstarted, true}, []any{r.State, r.Why, r.Line, r.Again})

		b.aSession(task, func(s *agtermtest.Session) { s.Left.Foreground = []string{"claude"} })
		b.runs(task.Session, "something else")
		b.round()
		task = b.aTask(task.ID)
		assert.Equal(t, store.NeverStarted, task.Conversation)
		r = b.aRow(task)
		assert.Equal(t, []any{store.StageStopped, rows.WhyUnstarted}, []any{r.State, r.Why}, "a Claude started later is about something else")
		assert.Empty(t, b.takes(store.Task{Session: task.Session, Pane: b.pane(task.Session), Conversation: "something else"}))
	})
}

func TestWindow_AClaudeThatDoesNotListenIsLookedAtByTheUser(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.aOpens("claude")
		b.prompts = map[string]screen.Prompt{}
		task := b.aGives("fix the lexer")
		b.after(28 * time.Second)
		assert.Equal(t, rows.Assigning, b.rowAt(task.ID).State)
		b.after(3 * time.Second)
		r := b.rowAt(task.ID)
		assert.Equal(t, []any{rows.Needs, "Its agent has not started, look at its session", true}, []any{r.State, r.Line, r.Again})

		b.sessions.TrustFunc = func(_ context.Context, _ sessions.Place, _, session string) (bool, error) {
			return session == task.Session, nil
		}
		b.prompts[b.pane(task.Session)] = screen.Prompt{Keys: &screen.Keys{Key: "trust"}}
		r = b.aRow(task)
		assert.Equal(t, []any{rows.Needs, agterm.Left, "trust", "The agent asks whether to trust the folder " + b.project, false}, []any{r.State, r.Dialog, r.Prompt, r.Line, r.Again})

		b.runs(task.Session, "at last")
		b.round()
		b.round()
		assert.Equal(t, "at last", b.aTask(task.ID).Conversation)
		assert.Equal(t, rows.Assigning, b.rowAt(task.ID).State)
		assert.NotEmpty(t, b.takes(b.aTask(task.ID)))
		assert.Equal(t, rows.Working, b.aRow(task).State)
	})
}

func TestWindow_ASessionThatOpensAnotherConversationGetsNoTextOfAPausedTask(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.NoError(t, b.StopOne(b.ctx(), tasks.Stop{Task: task.ID, Session: task.Session, Conversation: task.Conversation, Parent: b.home}, tasks.PickPause))
		require.True(t, b.aGone(task))
		assert.Equal(t, store.StagePaused, b.aRow(task).State)

		b.aOpens("claude")
		require.Empty(t, b.GoOn(b.ctx(), []int64{task.ID}))
		b.round()
		now := b.aTask(task.ID)
		require.NotEmpty(t, now.Session)
		b.runs(now.Session, "another talk")
		b.round()
		assert.Equal(t, rows.Assigning, b.rowAt(task.ID).State)
		b.after(31 * time.Second)
		r := b.rowAt(task.ID)
		assert.Equal(t, []any{store.StagePaused, "Its agent did not start with that conversation"}, []any{r.State, r.Line})
		assert.True(t, b.aGone(now), "it could still come up beside the next one")
	})
}

func TestWindow_ASessionOfAPausedTaskThatIsClosedPausesItAgain(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.NoError(t, b.StopOne(b.ctx(), tasks.Stop{Task: task.ID, Session: task.Session, Conversation: task.Conversation, Parent: b.home}, tasks.PickPause))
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
		b.aTurn(cut).State, b.aTurn(cut).Cut = agents.Stopped, agents.Interrupted
		b.aRests(cut)

		unread := b.aGives("fix the printer")
		assert.Equal(t, rows.StopsClose, b.aRow(first).Stops, "it can be stopped with a note on its way")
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
		assert.Equal(t, rows.StopsClose, b.rowAt(task.ID).Stops)
		assert.Equal(t, rows.StopsRemove, b.rowAt(added.ID).Stops)
		b.aSession(task, func(s *agtermtest.Session) { s.Parent = "" })
		assert.Equal(t, rows.StopsRemove, b.aRow(task).Stops)
		unread := b.aGives("fix the parser")
		assert.Empty(t, b.aRow(unread).Stops, "its session has not taken its words")
		b.claudes[task.Pane] = "another"
		assert.Empty(t, b.aRow(task).Stops)
	})
}

func TestWindow_OnlyATaskWhoseOwnSessionIsSnoozedIs(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		until := b.live.Now() + 3600
		b.app.ChangeSession(b.home, func(s *agtermtest.Session) { s.SnoozedUntil = until })
		assert.Zero(t, b.aRow(task).Snoozed)
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozedUntil = until })
		assert.InDelta(t, until, b.aRow(task).Snoozed, 1)
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozeShowing = true })
		assert.Zero(t, b.aRow(task).Snoozed, "agterm shows it in the sidebar while it is blocked")
		b.aSession(task, func(s *agtermtest.Session) { s.SnoozeShowing = false })
		b.claudes[task.Pane] = "another"
		assert.Zero(t, b.aRow(task).Snoozed)
	})
}
