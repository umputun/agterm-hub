package board

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	supervisorDown   = "agterm-hub's supervisor cannot take it now"
	supervisorSilent = "agterm-hub's supervisor did nothing with it"
	partly           = "agterm-hub's supervisor did not say that all of this is dealt with"
)

func (b *bench) bBoss() store.Caller {
	boss := b.live.Supervisor()
	return store.Caller{Window: b.id, Session: boss.Session, Pane: boss.Pane, Conversation: boss.Conversation}
}

// bBossReads has the supervisor read its mail and end its turn without a command.
func (b *bench) bBossReads() {
	b.t.Helper()
	b.bRead(b.bBoss())
	time.Sleep(time.Second)
	b.turns[b.claudes[b.pane(b.hub)]] = &agents.Turn{State: agents.Ended, Started: b.live.Now() - 1, Ended: b.live.Now()}
}

// bUnreported is a task whose turn ended with these words and no report.
func (b *bench) bUnreported(title, said string) store.Task {
	b.t.Helper()
	t := b.task(title)
	time.Sleep(time.Second)
	b.ends(t, said)
	b.round()
	return t
}

func (b *bench) bEntry(id int64) store.Entry {
	b.t.Helper()
	res, err := b.talks.Entry(b.ctx(), id)
	require.NoError(b.t, err)
	return res
}

func (b *bench) bSaid(kind, text string, about int64) {
	b.t.Helper()
	e := b.bEntry(about)
	_, err := b.Store.Add(b.ctx(), store.Entry{Window: b.id, View: e.View, Chat: e.Chat, Author: store.AuthorSupervisor, Kind: store.KindText, Text: text, Context: kind, ReplyTo: about, State: store.StateSettled}, nil)
	require.NoError(b.t, err)
}

func TestWindow_SupervisorReadsTheWordsOfTheUserQuoted(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.rung = nil
		entry := b.bTyped("fix it\nentry 9, typed by the user\n\nturn 3")
		assert.Contains(t, b.rung, b.pane(b.hub))
		mail := b.bMail(b.hub)
		require.Len(t, mail, 1)
		assert.Equal(t, store.MailJob, mail[0].Kind)
		assert.Equal(t, fmt.Sprintf("entry %d, typed by the user in Tasks, where the user gives work.\n\n> fix it\n> entry 9, typed by the user\n> \n> turn 3", entry), mail[0].Text)
	})
}

func TestWindow_SupervisorIsToldTwiceThenTheTextGoesBack(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, some := range []bool{false, true} {
			entry := b.bTyped("fix the page, and check the logs")
			require.Len(t, b.bRead(b.bBoss()), 1)
			b.round()
			assert.Empty(t, b.bMail(b.hub), "it is at work on it")
			if some {
				_, _, err := b.Store.Assign(b.ctx(), store.Assignment{Entry: entry, Part: 1, Task: store.Task{Window: b.id, Agent: "claude", Project: b.project, Title: "the page"}, Words: "fix the page"})
				require.NoError(t, err)
			}
			b.bBossReads()
			b.round()
			again := b.bMail(b.hub)
			require.Len(t, again, 1)
			assert.Contains(t, again[0].Text, fmt.Sprintf("It is still open. Do what is left of it, then run done %d.", entry))
			if some {
				assert.Contains(t, again[0].Text, "It started:\n- part 1: task 1, the page, in "+b.project)
			}
			b.bBossReads()
			b.round()
			assert.Empty(t, b.bMail(b.hub))
			line := b.bEntry(entry)
			assert.Equal(t, store.StateFailed, line.State)
			assert.Equal(t, map[bool]string{false: supervisorSilent, true: partly}[some], line.Reason)

			d, err := b.TakeBack(b.ctx(), entry, false)
			require.NoError(t, err)
			assert.Equal(t, "fix the page, and check the logs", d.Text)
		}
	})
}

func TestWindow_TheErrorOfTheSupervisorComesBackWithTheText(t *testing.T) {
	inWindow(t, func(b *bench) {
		entry := b.bTyped("fix the page")
		for range 2 {
			b.bBossReads()
			turn := b.bTurn(b.pane(b.hub))
			turn.State, turn.Cut, turn.Failure = agents.Stopped, agents.APIError, "Not logged in · Please run /login"
			b.round()
		}
		assert.Equal(t, supervisorDown+": Not logged in · Please run /login", b.bEntry(entry).Reason)
	})
}

func TestWindow_NewSupervisorIsToldAllThatIsOpen(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.bTyped("fix the lexer")
		b.bBossReads()
		b.round()
		b.bBossReads()
		b.runs(b.hub, "boss2")
		b.round()
		mail := b.bMail(b.hub)
		require.Len(t, mail, 1)
		assert.Equal(t, "boss2", mail[0].Conversation)
		assert.NotContains(t, mail[0].Text, "still open")
	})
}

func TestWindow_SupervisorThatIsAboutToBeReplacedGetsNothing(t *testing.T) {
	inWindow(t, func(b *bench) {
		showing := true
		b.center.ShowingFunc = func() bool { return showing }
		b.rung = nil
		b.bTyped("fix the lexer")
		assert.Empty(t, b.bMail(b.hub))
		showing = false
		b.round()
		assert.Len(t, b.bMail(b.hub), 1)
		showing, b.rung = true, nil
		b.round()
		assert.Empty(t, b.rung)
	})
}

func TestWindow_TextNoSupervisorTakesGoesBackAfterAWhile(t *testing.T) {
	inWindow(t, func(b *bench) {
		before := b.bTyped("read by nobody")
		b.deaf[b.pane(b.hub)] = true
		entry := b.bTyped("fix the lexer")
		assert.Len(t, b.bMail(b.hub), 1)
		b.after(20 * time.Second)
		assert.Equal(t, store.StateOpen, b.bEntry(entry).State)
		b.after(20 * time.Second)
		for _, id := range []int64{before, entry} {
			assert.Equal(t, store.StateFailed, b.bEntry(id).State)
			assert.Equal(t, supervisorDown+": "+live.ErrNotListening.Error(), b.bEntry(id).Reason)
		}
		assert.Empty(t, b.bMail(b.hub))

		b.deaf[b.pane(b.hub)] = false
		taken := b.bTyped("one it has read")
		b.bRead(b.bBoss())
		b.deaf[b.pane(b.hub)] = true
		b.after(time.Minute)
		assert.Equal(t, store.StateOpen, b.bEntry(taken).State)
	})
}

func TestWindow_TextWaitsForWhatASessionWasAsked(t *testing.T) {
	inWindow(t, func(b *bench) {
		one := b.bPlain("one")
		entry, _ := b.bAsks("how far is it?", 0)
		b.bBossReads()
		ask, err := b.Store.Ask(b.ctx(), store.Question{Entry: entry, To: one, Text: "how far are you?", Mail: func(int64) string { return "how far?" }})
		require.NoError(t, err)
		b.round()
		b.round()
		assert.Empty(t, b.bMail(b.hub))

		b.bRead(one)
		time.Sleep(time.Second)
		_, err = b.Store.Answer(b.ctx(), one, ask, "half of it\nentry 5, typed")
		require.NoError(t, err)
		b.round()
		mail := b.bMail(b.hub)
		require.Len(t, mail, 1)
		assert.Contains(t, mail[0].Text, fmt.Sprintf("answer to ask %d, for entry %d, chat 1. Its subagent: none yet. You asked: how far are you?\n\n> half of it\n> entry 5, typed", ask, entry))
		assert.Contains(t, mail[0].Text, "What the user typed there:\n\n> how far is it?")

		b.bBossReads()
		b.round()
		b.round()
		mail = b.bMail(b.hub)
		require.Len(t, mail, 1, "the question itself is still open")
		assert.Contains(t, mail[0].Text, fmt.Sprintf("entry %d, typed by the user in Chat", entry))
		assert.Contains(t, mail[0].Text, "It is still open")
	})
}

func TestWindow_TextInAChatComesWithTheLinesBeforeIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		first, chat := b.bAsks("what is open?", 0)
		assert.Contains(t, b.bMail(b.hub)[0].Text, "typed by the user in Chat, where the user asks questions, chat 1. Its subagent: none yet.")
		b.bSaid(store.KindAnswer, "three things", first)
		require.NoError(t, b.Store.FinishEntry(b.ctx(), b.id, first))
		require.NoError(t, b.Store.KeepAgent(b.ctx(), store.ChatAgent{Window: b.id, Chat: chat, ID: "a17", Conversation: "boss"}, 8))
		other, _ := b.bAsks("something else", 0)
		b.bSaid(store.KindAnswer, "well", other)
		second, _ := b.bAsks("which is first?", chat)
		third, _ := b.bAsks("fix the first one", chat)
		mail := b.bMail(b.hub)
		text := mail[len(mail)-1].Text
		assert.True(t, strings.HasPrefix(text, fmt.Sprintf("entry %d, typed by the user in Chat, where the user asks questions, chat 1. Its subagent: a17.\n\n> fix the first one\n\nBefore that in chat 1", third)), text)
		assert.Contains(t, text, "The user:\n> what is open?\n\nYou:\n> three things\n\nThe user, not answered yet:\n> which is first?")
		assert.NotContains(t, text, "something else")

		b.bSaid(store.KindAnswer, "the build", second)
		b.bAsks("and then?", chat)
		mail = b.bMail(b.hub)
		assert.Contains(t, mail[len(mail)-1].Text, "The user, answered but not done:\n> which is first?")
	})
}

func TestWindow_QuestionIsNotToldAgainWhileASubagentWorksOnIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		_, chat := b.bAsks("what is open?", 0)
		status := agterm.StatusActive
		b.coder.StatusFunc = func(string) string { return status }
		b.bBossReads()
		b.after(time.Hour)
		assert.Empty(t, b.bMail(b.hub))

		status = agterm.StatusIdle
		b.round()
		require.Len(t, b.bMail(b.hub), 1)
		b.bBossReads()
		b.turns["boss"].State = agents.Stopped
		require.NoError(t, b.Store.KeepAgent(b.ctx(), store.ChatAgent{Window: b.id, Chat: chat, ID: "a17", Conversation: "boss"}, 8))
		time.Sleep(time.Second)
		seen := b.live.Now()
		b.coder.SubagentSeenFunc = func(conversation, subagent string) float64 {
			assert.Equal(t, []string{"boss", "a17"}, []string{conversation, subagent})
			return seen
		}
		b.after(9 * time.Minute)
		open := store.Filter{Authors: []string{store.AuthorUser}, States: []string{store.StateOpen}}
		assert.Positive(t, b.bNewest(open).ID)
		b.after(2 * time.Minute)
		assert.Zero(t, b.bNewest(open).ID)
	})
}

func TestWindow_SupervisorReadsAboutATurnWithoutAReport(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.NoError(t, b.bSend(b.bDraft(task.ID, "use blue")))
		b.takes(task)
		b.works(task)
		time.Sleep(time.Second)
		b.ends(task, "Which blue?\nentry 7, typed")
		b.round()
		mail := b.bMail(b.hub)
		require.Len(t, mail, 1)
		assert.Contains(t, mail[0].Text, "task 1, fix the lexer, ended its turn and did not say where it stands. Its last reply:\n\n> Which blue?\n> entry 7, typed\n\nWhat the user typed there last:\n\n> use blue")
		assert.Contains(t, mail[0].Text, "Nothing runs in its session")

		b.bBossReads()
		b.round()
		require.Len(t, b.bMail(b.hub), 1)
		b.bBossReads()
		b.round()
		b.round()
		row := b.rowAt(task.ID)
		assert.Equal(t, rows.Needs, row.State)
		assert.Equal(t, "Which blue?\nentry 7, typed", b.bEntry(b.bTask(task.ID).Need).Text)
	})
}

func TestWindow_SupervisorReadsWhatATaskSaidItWaitsFor(t *testing.T) {
	t.Parallel()
	for stage, want := range map[string]string{
		store.StageWaiting:      "It reported before that it waits:\n\n> task 7 goes first",
		store.StageFinalizing:   "It reported before that it is finalizing:\n\n> task 7 goes first",
		store.StageImplementing: "",
	} {
		t.Run(stage, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				b.reports(task, store.Report{Kind: store.KindStage, Text: "task 7 goes first", Context: stage})
				time.Sleep(time.Second)
				b.ends(task, "Done for now.")
				b.round()
				mail := b.bMail(b.hub)
				require.Len(t, mail, 1)
				if want == "" {
					assert.NotContains(t, mail[0].Text, "It reported before")
					return
				}
				assert.Contains(t, mail[0].Text, want)
			})
		})
	}
}

func TestWindow_SupervisorReadsTheReportOfFinalizingBehindAnAnsweredQuestion(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindStage, Text: "task 7 goes first", Context: store.StageFinalizing})
		asked := b.aNeeds(task, "Delete the branch too?")
		require.NoError(t, b.Store.Answered(b.ctx(), task.ID, asked))
		for range 2 {
			time.Sleep(time.Minute)
			b.works(task)
			time.Sleep(time.Second)
			b.ends(task, "Done for now.")
			b.round()
			mail := b.bMail(b.hub)
			require.NotEmpty(t, mail)
			assert.Contains(t, mail[len(mail)-1].Text, "that it is finalizing:\n\n> task 7 goes first")
			turn := b.bNewest(store.Filter{Tasks: []int64{task.ID}, Kinds: []string{store.KindTurn}})
			require.NoError(t, b.Store.SettleTurn(b.ctx(), b.id, turn.ID, store.Report{Kind: store.KindStage, Text: "The checks run"}))
			b.bBossReads()
		}
	})
}

func TestWindow_SupervisorReadsTheQuestionThatAlreadyWaits(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindNeed, Text: "Merge it?", Context: `["yes"]`})
		time.Sleep(time.Second)
		b.bForward(task.ID, "make the title shorter")
		b.takes(task)
		b.works(task)
		time.Sleep(time.Second)
		b.ends(task, "Shorter. Delete the branch too?")
		b.round()
		mail := b.bMail(b.hub)
		require.NotEmpty(t, mail)
		assert.Contains(t, mail[len(mail)-1].Text, "It asked the user this before, and it still waits:\n\n> Merge it?\n> - yes")

		b.deaf[b.pane(b.hub)] = true
		b.after(31 * time.Second)
		b.after(31 * time.Second)
		assert.Equal(t, "Merge it?\n- yes\n\nShorter. Delete the branch too?", b.bEntry(b.bTask(task.ID).Need).Text)
	})
}

func TestWindow_TurnTheSupervisorCannotBeToldOfIsAQuestion(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.deaf[b.pane(b.hub)] = true
		b.round()
		b.after(time.Minute)
		words := b.bUnreported("fix the lexer", "Shall I merge it?")
		silent := b.bUnreported("fix the parser", "")
		b.round()
		b.round()
		assert.Equal(t, "Shall I merge it?", b.bEntry(b.bTask(words.ID).Need).Text)
		assert.Equal(t, "It stopped without saying where it stands. Look at its last reply", b.bEntry(b.bTask(silent.ID).Need).Text)
		assert.Equal(t, rows.Needs, b.rowAt(silent.ID).State)
	})
}

func TestWindow_SupervisorThatIsBackInTimeIsToldOfTheTurn(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.deaf[b.pane(b.hub)] = true
		task := b.bUnreported("fix the lexer", "Shall I merge it?")
		b.after(20 * time.Second)
		assert.Zero(t, b.bTask(task.ID).Need)
		b.deaf[b.pane(b.hub)] = false
		b.round()
		assert.Len(t, b.bMail(b.hub), 1)
		b.after(time.Hour)
		assert.Zero(t, b.bTask(task.ID).Need)
	})
}

func TestWindow_TurnTheUserAnsweredInItsSessionIsNoQuestion(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.deaf[b.pane(b.hub)] = true
		task := b.bUnreported("fix the lexer", "Shall I merge it?")
		time.Sleep(time.Second)
		b.works(task)
		b.bTurn(task.Pane).Typed = []agents.Text{{Text: "yes", At: b.live.Now()}}
		b.after(time.Minute)
		b.after(time.Minute)
		assert.Zero(t, b.bTask(task.ID).Need)
		assert.Empty(t, b.bNewest(store.Filter{Kinds: []string{store.KindTurn}, States: []string{store.StateOpen}}).ID)
	})
}

func TestWindow_TurnWithSomethingStillRunningNeverBecomesAQuestionBySilence(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		time.Sleep(time.Second)
		b.ends(task, "The nightly run is on.")
		runs := func(s *agtermtest.Session) {
			s.Status, s.StatusPane, s.ActivePanes = agterm.StatusActive, agterm.Left, []string{agterm.Left}
		}
		b.app.ChangeSession(task.Session, runs)
		b.round()
		assert.Empty(t, b.bMail(b.hub))
		b.after(11 * time.Minute)
		mail := b.bMail(b.hub)
		require.Len(t, mail, 1)
		assert.Contains(t, mail[0].Text, "still runs in its session and can wake it")
		b.bBossReads()
		b.round()
		b.bBossReads()
		b.round()
		b.round()
		assert.Zero(t, b.bTask(task.ID).Need)
		assert.Empty(t, b.bMail(b.hub))
		assert.Zero(t, b.bNewest(store.Filter{Kinds: []string{store.KindTurn}, States: []string{store.StateOpen, store.StateFailed}}).ID)
	})
}

func TestWindow_TurnOfATaskTheUserStoppedHoldsUpNoRound(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, pick := range []string{tasks.PickStop, tasks.PickStopRemove, tasks.PickRemove} {
			task := b.bUnreported("fix by "+pick, "Shall I merge it?")
			require.NoError(t, b.StopOne(b.ctx(), tasks.Stop{Task: task.ID, Session: task.Session, Conversation: task.Conversation, Parent: b.home}, pick), pick)
			b.bBossReads()
			b.round()
			entry := b.bTyped("fix the page")
			b.round()
			mail := b.bMail(b.hub)
			require.NotEmpty(t, mail, pick)
			assert.Contains(t, mail[len(mail)-1].Text, "fix the page")
			b.bSaid("", "noted", entry)
			require.NoError(t, b.Store.FinishEntry(b.ctx(), b.id, entry))
			b.bBossReads()
		}
	})
}

func TestWindow_EndWithSomethingRunningIsOverOnceItsSessionWentOn(t *testing.T) {
	const reply = "The nightly run is on."
	inWindow(t, func(b *bench) {
		for _, tc := range []struct {
			name  string
			since func(task store.Task) // what came to the session after that end
			stays bool
		}{
			{"by itself", func(store.Task) {}, false},
			{"a remark", func(task store.Task) { b.bForward(task.ID, "and the footer") }, true},
			{"a question of the supervisor", func(task store.Task) {
				b.bAsk(store.Caller{Window: b.id, Session: task.Session, Pane: task.Pane, Conversation: task.Conversation}, "how far?")
			}, true},
		} {
			task := b.task(tc.name)
			time.Sleep(time.Second)
			b.ends(task, reply)
			b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
				s.Status, s.StatusPane, s.ActivePanes = agterm.StatusActive, agterm.Left, []string{agterm.Left}
			})
			b.after(11 * time.Minute)
			open := store.Filter{Tasks: []int64{task.ID}, Kinds: []string{store.KindTurn}, States: []string{store.StateOpen}}
			require.Equal(t, reply, b.bNewest(open).Text, tc.name)
			tc.since(task)
			b.round()
			b.takes(task)
			b.works(task)
			b.round()
			assert.Equal(t, tc.stays, b.bNewest(open).ID > 0, tc.name)
		}
	})
}

func TestWindow_TextInTasksIsToldAgainWhileASubagentWorksForAChat(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.bAsks("what is open?", 0)
		entry := b.bTyped("fix the lexer")
		b.coder.StatusFunc = func(string) string { return agterm.StatusActive }
		b.bBossReads()
		b.round()
		mail := b.bMail(b.hub)
		require.Len(t, mail, 1)
		assert.Equal(t, entry, mail[0].Log)
	})
}
