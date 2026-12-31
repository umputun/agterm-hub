package board

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

// bPlain is a session with a Claude that has no task.
func (b *bench) bPlain(name string) store.Caller {
	id := b.app.AddSession(agtermtest.Session{Name: name, Workspace: "work", Cwd: b.project, Left: agtermtest.Pane{Foreground: []string{"claude"}}})
	b.runs(id, name)
	b.turns[b.logs[b.pane(id)]] = &transcript.Turn{State: transcript.Ended, Started: b.now() - 60, Ended: b.now() - 50}
	return store.Caller{Window: b.id, Session: id, Pane: b.pane(id), Conversation: name}
}

func (b *bench) bAsk(to store.Caller, text string) int64 {
	b.t.Helper()
	entry, _ := b.bAsks(text, 0)
	id, err := b.Store.Ask(b.ctx(), store.Question{Entry: entry, To: to, Text: text, Mail: func(int64) string { return text }})
	require.NoError(b.t, err)
	return id
}

func (b *bench) bRead(to store.Caller) []string {
	return b.takes(store.Task{Session: to.Session, Pane: to.Pane, Conversation: to.Conversation})
}

func (b *bench) bAnswerOf(ask int64) string {
	return b.bNewest(store.Filter{ReplyTo: ask, Kinds: []string{store.KindAnswer}}).Text
}

func (b *bench) bTurn(pane string) *transcript.Turn { return b.turns[b.logs[pane]] }

// bStops has the turn of a session cut off.
func (b *bench) bStops(t store.Task) {
	turn := b.bTurn(t.Pane)
	turn.State, turn.Ended, turn.Cut = transcript.Stopped, b.now(), transcript.Interrupted
	b.app.ChangeSession(t.Session, func(s *agtermtest.Session) { s.Status, s.ActivePanes = "", nil })
}

// bGets is what a hook of a session would show right now.
func (b *bench) bGets(t store.Task) []string {
	b.t.Helper()
	d, err := b.Store.Claim(b.ctx(), store.Address{Session: t.Session, Pane: t.Pane, Conversation: t.Conversation})
	require.NoError(b.t, err)
	defer d.Release()
	res := make([]string, 0, len(d.Letters))
	for _, letter := range d.Letters {
		res = append(res, letter.Text)
	}
	return res
}

func TestWindow_MailIsOutOnlyOnceWhatComesFirstIsDone(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindStage, Text: "reads", Context: store.StageAnalyzing})
		time.Sleep(time.Second)
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.SnoozedUntil = b.now() + 3600 })
		b.round()
		b.bForward(task.ID, "and the footer")
		b.ends(task, "Delete the branch?")
		assert.Empty(t, b.bGets(task))
		b.round()
		assert.Equal(t, []string{"and the footer"}, b.bGets(task))
		assert.Equal(t, "Delete the branch?", b.bNewest(store.Filter{Tasks: []int64{task.ID}, Kinds: []string{store.KindTurn}}).Text)
		s, _ := b.app.Session(task.Session)
		assert.Zero(t, s.SnoozedUntil)

		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.SnoozedUntil = b.now() + 3600 })
		b.round()
		s, _ = b.app.Session(task.Session)
		assert.NotZero(t, s.SnoozedUntil, "snoozed again since")
	})
}

func TestWindow_NothingWaitsLongerThanARoundToBeOut(t *testing.T) {
	inWindow(t, func(b *bench) {
		boss := store.Task{Session: b.hub, Pane: b.pane(b.hub), Conversation: "boss"}
		b.bTyped("what is left?")
		assert.Len(t, b.bGets(boss), 1, "in the round that told the supervisor")

		b.bAssignedDone("fix the lexer")
		b.round()
		b.round()
		tasks, err := b.Store.Tasks(b.ctx(), b.id)
		require.NoError(t, err)
		task := tasks[0]
		require.NotEmpty(t, task.Conversation, "its Claude was found in this round")
		b.round()
		assert.Equal(t, []string{"fix the lexer"}, b.bGets(task))
		b.takes(task)
		b.works(task)

		require.NoError(t, b.bSend(b.bDraft(task.ID, "and the docs")))
		assert.Equal(t, []string{"and the docs"}, b.bGets(task))
		to := b.bPlain("other")
		b.bAsk(to, "how far?")
		b.round()
		assert.Equal(t, []string{"how far?"}, b.bGets(store.Task{Session: to.Session, Pane: to.Pane, Conversation: to.Conversation}))
	})
}

func TestWindow_NoteAboutASessionThatIsGoneIsNeverOut(t *testing.T) {
	inWindow(t, func(b *bench) {
		first, second := b.task("fix the lexer"), b.task("fix the parser")
		require.Len(t, b.bMail(first.Session), 1)
		b.takes(first)
		b.app.Close(second.Session)
		_, err := b.Store.Post(b.ctx(), store.Message{Kind: store.MailNotice, Task: &first.ID, Routes: &second.ID, Text: "note", Session: first.Session, Pane: first.Pane, Conversation: first.Conversation})
		require.NoError(t, err)
		assert.Empty(t, b.bGets(first))
		b.round()
		assert.Empty(t, b.bGets(first))
		assert.Empty(t, b.bMail(first.Session))
	})
}

// a read that failed once dropped the note for good
func TestWindow_NoteStaysWhenItsCompanionsCannotBeReadAndHoldsUpNoOtherMail(t *testing.T) {
	inWindow(t, func(b *bench) {
		first, second, third := b.task("fix the lexer"), b.task("fix the parser"), b.task("fix the docs")
		for _, task := range []store.Task{first, second, third} {
			b.takes(task)
		}
		_, err := b.Store.Post(b.ctx(), store.Message{Kind: store.MailNotice, Task: &first.ID, Routes: &second.ID, Text: "note", Session: first.Session, Pane: first.Pane, Conversation: first.Conversation})
		require.NoError(t, err)
		db, err := sql.Open("sqlite", filepath.Join(b.dir, "hub.db"))
		require.NoError(t, err)
		defer db.Close()
		set := func(created string) {
			_, e := db.ExecContext(b.ctx(), "UPDATE tasks SET created = ? WHERE id = ?", created, second.ID)
			require.NoError(t, e)
		}
		set("broken")
		b.bForward(third.ID, "and the footer")
		l, err := b.read(b.ctx())
		require.NoError(t, err)
		b.busy.Lock()
		err = b.deliver(b.ctx(), l)
		b.busy.Unlock()
		require.Error(t, err)
		assert.Equal(t, []string{"and the footer"}, b.bGets(third))
		assert.Empty(t, b.bGets(first))

		set("1")
		b.takes(third)
		b.round()
		assert.Equal(t, []string{"note"}, b.bGets(first))
	})
}

func TestWindow_ForwardedTextAnswersNothingAndIsRungUntilItIsRead(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindNeed, Text: "Merge it?"})
		time.Sleep(time.Second)
		b.bForward(task.ID, "make the title shorter")
		b.rung = nil
		b.round()
		b.round()
		assert.Equal(t, []string{task.Pane, task.Pane}, b.rung)
		mail := b.bMail(task.Session)
		require.Len(t, mail, 1)
		assert.Equal(t, store.MailForward, mail[0].Kind)
		said := b.shows(StateQuery{}).Said
		assert.Equal(t, fmt.Sprintf("Sent to task %d, “fix the lexer”.", task.ID), said[len(said)-1].Text)

		b.takes(task)
		b.round()
		row := b.rowAt(task.ID)
		assert.Equal(t, rowNeeds, row.State)
		assert.Equal(t, "Merge it?", row.Line)
		assert.False(t, row.Answered)
		assert.False(t, row.Sending)
	})
}

func TestWindow_TextForASessionNoHookToldOfComesBackWithTheReason(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.ends(task, "ok")
		b.deaf[task.Pane] = true
		b.bForward(task.ID, "make the title shorter")
		b.logs[task.Pane] = ""
		b.after(29 * time.Second)
		assert.Empty(t, b.rowAt(task.ID).Unsent, "its Claude may only be starting again")
		b.after(2 * time.Second)
		row := b.rowAt(task.ID)
		require.Len(t, row.Unsent, 1)
		assert.Equal(t, errUnheard.Error(), row.Unsent[0].Reason)
	})
}

func TestWindow_TextNobodyListensForComesBackWithTheReason(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.ends(task, "ok")
		b.deaf[task.Pane] = true
		b.bForward(task.ID, "make the title shorter")
		b.after(29 * time.Second)
		assert.True(t, b.rowAt(task.ID).Sending)
		b.after(2 * time.Second)
		row := b.rowAt(task.ID)
		assert.False(t, row.Sending)
		require.Len(t, row.Unsent, 1)
		assert.Equal(t, "make the title shorter", row.Unsent[0].Text)
		assert.Equal(t, errNotListening.Error(), row.Unsent[0].Reason)
		assert.Empty(t, b.bMail(task.Session))
	})
}

func TestWindow_TextWaitsUntilTheHooksFoundTheNewServer(t *testing.T) {
	// after a restart an idle session counted as one that cannot get messages
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.ends(task, "ok")
		b.bForward(task.ID, "make the title shorter")
		time.Sleep(40 * time.Second)
		b.deaf[task.Pane], b.Since = true, b.now()
		b.round()
		assert.True(t, b.rowAt(task.ID).Sending)
		b.deaf[task.Pane] = false
		assert.Len(t, b.takes(task), 1)

		b.ends(task, "ok")
		b.Since = b.now()
		back := b.Since + 5
		b.hooks.TakesFunc = func(string, transcript.Turn) bool { return b.now() > back }
		require.NoError(t, b.bSend(b.bDraft(task.ID, "and the text too")))
		b.after(20 * time.Second)
		back = b.now() + 60
		require.ErrorIs(t, b.bSend(b.bDraft(task.ID, "and more")), errNotListening)
	})
}

func TestWindow_TextOfTheUserComesAfterWhatWasForwardedBefore(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.ends(task, "ok")
		b.bForward(task.ID, "first")
		b.rung = nil
		require.NoError(t, b.bSend(b.bDraft(task.ID, "second")))
		b.round()
		got := b.takes(task)
		require.Len(t, got, 2)
		assert.Contains(t, got[0], "first")
		assert.Contains(t, got[1], "second")
	})
}

func TestWindow_TextBehindADialogWaitsForIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.bTurn(task.Pane).Ask = &transcript.Ask{ID: "q", Questions: []transcript.Question{{Text: "Which?"}}}
		b.bForward(task.ID, "make the title shorter")
		b.after(10 * time.Minute)
		assert.Equal(t, []string{"make the title shorter"}, bTexts(b.bMail(task.Session)))
		assert.Empty(t, b.rowAt(task.ID).Unsent)
	})
}

func TestWindow_OnlyTheUsersOwnWordsWakeASessionThatWasCutOff(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		other := b.bPlain("other")
		entry := b.bTyped("and the footer")
		typed := b.now()
		time.Sleep(time.Second)
		b.bStops(task)
		asked := map[string]float64{}
		b.hooks.CutOffFunc = func(pane string, _ transcript.Turn, at float64) bool { asked[pane] = at; return true }
		woken := map[string]bool{}
		b.hooks.DeliverFunc = func(pane string, wake bool) { woken[pane] = woken[pane] || wake }
		time.Sleep(time.Second)
		require.NoError(t, b.Store.Forward(b.ctx(), store.Forwarding{Window: b.id, Entry: entry, Task: task.ID}))
		b.bAsk(other, "how far?")
		b.round()
		assert.InDelta(t, typed, asked[task.Pane], 0.1, "it counts from when the user typed it")
		assert.True(t, woken[task.Pane])
		assert.False(t, woken[other.Pane])
		assert.False(t, woken[b.pane(b.hub)])
		assert.NotContains(t, asked, other.Pane)
	})
}

func TestWindow_QuestionAskedRightBeforeARemarkIsKept(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.bForward(task.ID, "make the title shorter")
		time.Sleep(time.Second)
		b.ends(task, "Merge it?")
		kept := ""
		b.hooks.DeliverFunc = func(pane string, _ bool) {
			if pane == task.Pane && kept == "" {
				kept = b.bNewest(store.Filter{Tasks: []int64{task.ID}, Kinds: []string{store.KindTurn}}).Text
			}
		}
		b.round()
		assert.Equal(t, "Merge it?", kept)
	})
}

func TestWindow_QuestionSaidWhileTheOtherAgentWorksIsKeptBeforeATextGoes(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, way := range []string{"reply", "remark"} {
			task := b.task("fix by " + way)
			b.reports(task, store.Report{Kind: store.KindNeed, Text: "Merge it?", Context: `["yes"]`})
			time.Sleep(time.Second)
			b.bForward(task.ID, "make the title shorter")
			b.round()
			b.takes(task)
			time.Sleep(time.Second)
			b.works(task)
			time.Sleep(time.Second)
			b.ends(task, "Shorter. Delete the branch too?")
			b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
				s.Status, s.StatusPane, s.ActivePanes = statusActive, right, []string{right}
			})
			b.round()
			turns := store.Filter{Tasks: []int64{task.ID}, Kinds: []string{store.KindTurn}, States: []string{store.StateOpen}}
			assert.Zero(t, b.bNewest(turns).ID)
			if way == "reply" {
				require.ErrorIs(t, b.bSend(b.bDraft(task.ID, "yes")), errUnseen)
				assert.Empty(t, b.bMail(task.Session))
			} else {
				b.bForward(task.ID, "and the footer")
				b.round()
			}
			assert.Equal(t, "Shorter. Delete the branch too?", b.bNewest(turns).Text)
		}
	})
}

func TestWindow_RemarkToAFinishedTaskDoesNotReportItsLastTurnAgain(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.bFinished("fix the lexer", "done")
		b.bForward(task.ID, "and the footer")
		b.round()
		assert.Zero(t, b.bNewest(store.Filter{Kinds: []string{store.KindTurn}}).ID)
		assert.Len(t, b.bMail(task.Session), 1)
	})
}

func TestWindow_CompanionsAreToldOfEachOtherWhileBothWork(t *testing.T) {
	inWindow(t, func(b *bench) {
		first := b.task("fix the lexer")
		b.bAssignedDone("fix the parser")
		b.round()
		b.round()
		second := b.bTask(first.ID + 1)
		notes := func(session string) []store.Message {
			res := []store.Message{}
			for _, m := range b.bMail(session) {
				if m.Kind == store.MailNotice {
					res = append(res, m)
				}
			}
			return res
		}
		require.Len(t, notes(first.Session), 1)
		require.Len(t, notes(second.Session), 1)
		assert.Contains(t, notes(first.Session)[0].Text, "fix the parser")
		assert.Contains(t, notes(second.Session)[0].Text, "fix the lexer")
		b.round()
		assert.Contains(t, b.rung, first.Pane)

		b.app.Close(first.Session)
		b.round()
		b.round()
		assert.Empty(t, notes(first.Session))
		assert.Empty(t, notes(second.Session))
		assert.Zero(t, b.bNewest(store.Filter{States: []string{store.StateFailed}}).ID)
	})
}

func (b *bench) bAssignedDone(title string) {
	b.t.Helper()
	require.NoError(b.t, b.Store.FinishEntry(b.ctx(), b.id, bAssigned(b, title, title)))
}

func TestWindow_NoteNobodyListensForIsDroppedInSilence(t *testing.T) {
	inWindow(t, func(b *bench) {
		first := b.task("fix the lexer")
		b.task("fix the parser")
		require.Len(t, b.bMail(first.Session), 1)
		b.reports(first, store.Report{Kind: store.KindStage, Text: "reads", Context: store.StageAnalyzing})
		b.ends(first, "")
		b.deaf[first.Pane] = true
		b.after(31 * time.Second)
		assert.Empty(t, b.bMail(first.Session))
		assert.Empty(t, b.rowAt(first.ID).Unsent)
	})
}

func TestWindow_QuestionASessionAskedBeforeANoteIsKeptOnlyWhenTheUserCanAnswerIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, waits := range []string{"a question", "an offer", "nothing"} {
			task := b.task("with " + waits)
			switch waits {
			case "a question":
				b.reports(task, store.Report{Kind: store.KindNeed, Text: "Which file?"})
				time.Sleep(time.Second)
				b.bForward(task.ID, "and the footer")
				b.round()
				b.takes(task)
			case "an offer":
				b.bOffer(task.ID, "yes")
			}
			b.works(task)
			time.Sleep(time.Second)
			b.ends(task, "Delete the branch?")
			b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
				s.Status, s.StatusPane, s.ActivePanes = statusActive, right, []string{right}
			})
			_, err := b.Store.Post(b.ctx(), store.Message{Kind: store.MailNotice, Task: &task.ID, Routes: &task.ID, Text: "note", Session: task.Session, Pane: task.Pane, Conversation: task.Conversation})
			require.NoError(t, err)
			l, err := b.read(b.ctx())
			require.NoError(t, err)
			b.busy.Lock()
			err = b.deliver(b.ctx(), l)
			b.busy.Unlock()
			require.NoError(t, err)
			turn := b.bNewest(store.Filter{Tasks: []int64{task.ID}, Kinds: []string{store.KindTurn}})
			assert.Equal(t, waits != "nothing", turn.ID > 0, waits)
		}
	})
}

func TestWindow_SessionThatEndsItsTurnHasAnswered(t *testing.T) {
	const unclear = "(it was asked several things and ended its turn without an answer that can be told apart)"
	inWindow(t, func(b *bench) {
		saysFrom := func(to store.Caller, started float64, text string) {
			turn := &transcript.Turn{State: transcript.Ended, Started: started, Ended: b.now() + 1, Reply: text}
			if text != "" {
				turn.Said, turn.SaidAt = text, b.now()
			}
			b.turns[b.logs[to.Pane]] = turn
			b.after(2 * time.Second)
		}
		says := func(to store.Caller, text string) {
			time.Sleep(time.Second)
			saysFrom(to, b.now(), text)
		}
		one := b.bPlain("one")
		ask := b.bAsk(one, "done?")
		b.round()
		assert.Empty(t, b.bAnswerOf(ask))
		assert.Equal(t, []string{"done?"}, b.bRead(one))
		b.round()
		assert.Empty(t, b.bAnswerOf(ask), "the turn before it is no answer")
		says(one, "it is done")
		assert.Equal(t, "it is done", b.bAnswerOf(ask))
		ask = b.bAsk(one, "stuck?")
		b.bRead(one)
		time.Sleep(time.Second)
		turn := b.bTurn(one.Pane)
		turn.Started, turn.Ended = b.now(), b.now()
		b.round()
		assert.Equal(t, "(it ended its turn without an answer)", b.bAnswerOf(ask), "older words are no answer")

		silent := b.bPlain("silent")
		ask = b.bAsk(silent, "stuck?")
		b.bRead(silent)
		says(silent, "")
		assert.Equal(t, "(it ended its turn without an answer)", b.bAnswerOf(ask))

		cut := b.bPlain("cut")
		ask = b.bAsk(cut, "stuck?")
		b.bRead(cut)
		time.Sleep(time.Second)
		b.turns[b.logs[cut.Pane]] = &transcript.Turn{State: transcript.Stopped, Started: b.now(), Ended: b.now()}
		b.round()
		assert.Equal(t, "(its turn was cut off before it answered)", b.bAnswerOf(ask))

		closes := b.bPlain("closes")
		ask = b.bAsk(closes, "done?")
		b.app.Close(closes.Session)
		b.round()
		assert.Equal(t, "(that session ended before it answered)", b.bAnswerOf(ask))

		unheard := b.bPlain("unheard")
		ask = b.bAsk(unheard, "done?")
		b.logs[unheard.Pane] = ""
		b.after(29 * time.Second)
		assert.Empty(t, b.bAnswerOf(ask))
		b.after(2 * time.Second)
		b.round()
		assert.Equal(t, "(it could not be delivered)", b.bAnswerOf(ask))

		twice := b.bPlain("twice")
		first, second := b.bAsk(twice, "done?"), b.bAsk(twice, "stuck?")
		b.bRead(twice)
		says(twice, "it is done")
		assert.Equal(t, []string{unclear, unclear}, []string{b.bAnswerOf(first), b.bAnswerOf(second)})

		replies := b.bPlain("replies")
		first, second = b.bAsk(replies, "done?"), b.bAsk(replies, "stuck?")
		b.bRead(replies)
		time.Sleep(time.Second)
		_, err := b.Store.Answer(b.ctx(), replies, second, "not stuck")
		require.NoError(t, err)
		says(replies, "it is done")
		assert.Equal(t, []string{unclear, "not stuck"}, []string{b.bAnswerOf(first), b.bAnswerOf(second)})

		goesOn := b.bPlain("goes on")
		first = b.bAsk(goesOn, "done?")
		b.bRead(goesOn)
		time.Sleep(time.Second)
		started := b.now()
		b.turns[b.logs[goesOn.Pane]] = &transcript.Turn{State: transcript.Running, Started: started}
		time.Sleep(time.Second)
		_, err = b.Store.Answer(b.ctx(), goesOn, first, "yes")
		require.NoError(t, err)
		second = b.bAsk(goesOn, "stuck?")
		b.bRead(goesOn)
		time.Sleep(time.Second)
		saysFrom(goesOn, started, "that was the build")
		assert.Equal(t, unclear, b.bAnswerOf(second))
	})
}

func TestWindow_NewSupervisorGetsUnreadWork(t *testing.T) {
	inWindow(t, func(b *bench) {
		entry := b.bTyped("check the page")
		require.Len(t, b.bMail(b.hub), 1)
		b.runs(b.hub, "new")
		b.round()
		b.round()
		assert.NotEqual(t, store.StateFailed, b.bEntry(entry).State)
		mail := b.bRead(b.bBoss())
		require.Len(t, mail, 1)
		assert.Contains(t, mail[0], "check the page")
	})
}

func TestWindow_EscKeepsATellFromWakingCodex(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := codexTask(b)
		path := b.logs[task.Pane]
		b.turns[path] = &transcript.Turn{State: transcript.Stopped, Ended: 10, Cut: transcript.Interrupted}
		for _, tc := range []struct {
			kind string
			at   float64
			want bool
		}{
			{store.MailTell, 11, false}, {store.MailNotice, 11, false}, {store.MailUser, 9, false}, {store.MailUser, 11, true},
		} {
			m := store.Message{ID: "wake", Pane: task.Pane, Kind: tc.kind, Created: tc.at}
			ok, err := b.wakeCodex(b.ctx(), path, m, tc.kind == store.MailUser)
			require.NoError(t, err)
			assert.Equal(t, tc.want, ok, tc.kind)
		}
		forgot, retried := b.hooks.ForgetWakeCalls(), b.hooks.RetryCodexCalls()
		require.NotEmpty(t, forgot)
		require.NotEmpty(t, retried)
		assert.Equal(t, "wake", forgot[len(forgot)-1].ID)
		assert.Equal(t, "wake", retried[len(retried)-1].ID)
	})
}

func TestWindow_CodexReturnsTheTextStoppedByEsc(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{store.MailUser, store.MailTell, store.MailPilot} {
		t.Run(kind, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := codexTask(b)
				b.works(task)
				b.deaf[task.Pane] = false
				b.hooks.ListensFunc = func(string) bool { return false }
				b.launched[task.Pane] = task.Conversation
				id := b.aLine(store.Entry{Task: task.ID, Author: store.AuthorUser, Kind: store.KindText, Text: "old text", State: store.StateOpen})
				_, err := b.Store.Post(b.ctx(), store.Message{Kind: kind, Text: "old text", Task: &task.ID, Log: id, Session: task.Session, Pane: task.Pane, Conversation: task.Conversation})
				require.NoError(t, err)
				b.round()
				assert.Empty(t, b.bGets(task))
				b.bStops(task)
				b.hooks.ListensFunc = func(string) bool { return true }
				b.round()
				b.after(time.Second)
				b.works(task)
				b.after(time.Second)
				b.ends(task, "other work")
				b.round()
				mail, err := b.Store.Undelivered(b.ctx(), b.id)
				require.NoError(t, err)
				for _, m := range mail {
					assert.NotEqual(t, id, m.Log)
				}
				if kind == store.MailTell {
					return
				}
				for _, line := range b.bLines(task.ID) {
					if line.ID == id {
						assert.Equal(t, store.StateFailed, line.State)
						assert.NotEmpty(t, line.Reason)
						return
					}
				}
				t.Fatal("the text disappeared")
			})
		})
	}
}

func TestWindow_CodexDoesNotRejectMailAfterTheClockMovedBack(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := codexTask(b)
		path := b.logs[task.Pane]
		b.turns[path] = &transcript.Turn{State: transcript.Stopped, Ended: b.now() + 60}
		sent, err := b.wakeCodex(b.ctx(), path, store.Message{Pane: task.Pane, Kind: store.MailTell, Created: b.now()}, false)
		require.NoError(t, err)
		assert.False(t, sent)
		m := store.Message{Pane: task.Pane, Kind: store.MailUser, Created: b.now()}
		ok, err := b.wakeCodex(b.ctx(), path, m, true)
		require.NoError(t, err)
		assert.True(t, ok)
		b.turns[path] = &transcript.Turn{State: transcript.Ended, LastStop: b.now() - 20, Ended: b.now() - 10}
		m.Kind, m.Task = store.MailForward, &task.ID
		ok, err = b.wakeCodex(b.ctx(), path, m, true)
		require.NoError(t, err)
		assert.True(t, ok)
	})
}

func TestWindow_InterruptedWakeDoesNotRetryTheText(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := codexTask(b)
		path := b.logs[task.Pane]
		b.turns[path] = &transcript.Turn{State: transcript.Ended, Started: 1, Ended: 2, WakeStarted: 4, WakeEnded: 5, LastStop: 5}
		for _, m := range []store.Message{{Kind: store.MailUser, Created: 3}, {Kind: store.MailTell, Created: 6}} {
			ok, err := b.wakeCodex(b.ctx(), path, m, m.Kind == store.MailUser)
			require.NoError(t, err)
			assert.False(t, ok)
		}
	})
}
