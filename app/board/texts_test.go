package board

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
)

func (b *bench) bTask(id int64) store.Task {
	b.t.Helper()
	res, err := b.Store.Task(b.ctx(), b.id, id)
	require.NoError(b.t, err)
	return res
}

func (b *bench) bLines(id int64) []store.Entry {
	b.t.Helper()
	res, err := b.Store.Lines(b.ctx(), b.id, id)
	require.NoError(b.t, err)
	return res
}

// bDraft is a text begun at a task as that is now.
func (b *bench) bDraft(id int64, text string) store.Draft {
	b.t.Helper()
	t := b.bTask(id)
	return store.Draft{View: store.ViewTasks, Text: text, Task: id, Conversation: t.BoundTo(b.bLines(id)), Need: t.Asked}
}

func (b *bench) bSend(d store.Draft) error {
	_, err := b.Send(b.ctx(), mail.Send{Draft: d})
	return err
}

// bTyped is a text typed in Tasks, by its entry.
func (b *bench) bTyped(text string) int64 {
	b.t.Helper()
	require.NoError(b.t, b.bSend(store.Draft{View: store.ViewTasks, Text: text}))
	return b.bNewest(store.Filter{Authors: []string{store.AuthorUser}, NoTask: true}).ID
}

// bAsks is a text typed in a chat, 0 for a new one.
func (b *bench) bAsks(text string, chat int64) (entry, in int64) {
	b.t.Helper()
	line, err := b.Send(b.ctx(), mail.Send{View: store.ViewChat, Text: text, Chat: chat})
	require.NoError(b.t, err)
	return line.ID, line.Chat
}

func (b *bench) bNewest(f store.Filter) store.Entry {
	b.t.Helper()
	res, err := b.Store.Newest(b.ctx(), b.id, 1, f)
	require.NoError(b.t, err)
	if len(res) == 0 {
		return store.Entry{}
	}
	return res[0]
}

// bMail is what waits for a session.
func (b *bench) bMail(session string) []store.Message {
	b.t.Helper()
	all, err := b.Store.Undelivered(b.ctx(), b.id)
	require.NoError(b.t, err)
	res := []store.Message{}
	for _, m := range all {
		if m.Session == session {
			res = append(res, m)
		}
	}
	return res
}

func bTexts(texts []store.Message) []string {
	res := make([]string, len(texts))
	for i, m := range texts {
		res[i] = m.Text
	}
	return res
}

func (b *bench) bOffer(task int64, text string) int64 {
	b.t.Helper()
	require.NoError(b.t, b.Store.Offer(b.ctx(), b.id, b.bTyped(text), task))
	b.round()
	return b.bNewest(store.Filter{Tasks: []int64{task}, States: []string{store.StateFailed}, Reason: store.ReasonOffered}).ID
}

func (b *bench) bForward(task int64, text string) {
	b.t.Helper()
	require.NoError(b.t, b.Store.Forward(b.ctx(), store.Forwarding{Window: b.id, Entry: b.bTyped(text), Task: task}))
}

// bFinished is a finished task whose session is still open, since it is on screen.
func (b *bench) bFinished(title, result string) store.Task {
	b.t.Helper()
	t := b.task(title)
	b.app.ChangeSession(t.Session, func(s *agtermtest.Session) { s.Selected = true })
	b.reports(t, store.Report{Kind: store.KindResult, Text: result})
	time.Sleep(time.Second)
	b.ends(t, "ok")
	b.round()
	return b.bTask(t.ID)
}

// bGone is a finished task whose session closed.
func (b *bench) bGone(title, result string) store.Task {
	b.t.Helper()
	t := b.bFinished(title, result)
	b.app.Close(t.Session)
	b.round()
	return b.bTask(t.ID)
}

func (b *bench) bPaused(title string) store.Task {
	b.t.Helper()
	t := b.task(title)
	require.NoError(b.t, b.StopOne(b.ctx(), tasks.Stop{Task: t.ID, Session: t.Session, Conversation: t.Conversation, Parent: b.home}, tasks.PickPause))
	t = b.bTask(t.ID)
	require.Equal(b.t, store.StagePaused, t.Stage)
	return t
}

func TestWindow_ReplyGoesOutUnchangedAndEmptiesItsBox(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		d := b.bDraft(task.ID, " use  two\nspaces ")
		require.NoError(t, b.SaveDraft(b.ctx(), d))
		b.rung = nil
		require.NoError(t, b.bSend(d))

		waiting := b.bMail(task.Session)
		require.Len(t, waiting, 1)
		assert.Equal(t, " use  two\nspaces ", waiting[0].Text)
		assert.Equal(t, store.MailUser, waiting[0].Kind)
		assert.Equal(t, task.Pane, waiting[0].Pane)
		assert.Equal(t, task.Conversation, waiting[0].Conversation)
		assert.Contains(t, b.rung, task.Pane)
		assert.NotContains(t, b.rung, b.pane(b.hub))
		assert.True(t, b.rowAt(task.ID).Sending)
		assert.Empty(t, b.shows(StateQuery{}).Drafts["task:1"].Text)

		assert.Equal(t, []string{" use  two\nspaces "}, b.takes(task))
		b.round()
		assert.False(t, b.rowAt(task.ID).Sending)
	})
}

func TestWindow_TaskOfAnotherWindowIsOutOfReach(t *testing.T) {
	inWindow(t, func(b *bench) {
		other, _, err := b.Store.Join(b.ctx(), store.Joining{Task: store.Task{Window: "other", Agent: "claude", Session: "S9", Pane: "P9", Conversation: "C9", Project: b.project, Title: "theirs"}, About: "theirs"})
		require.NoError(t, err)
		require.ErrorIs(t, b.bSend(store.Draft{View: store.ViewTasks, Text: "go", Task: other.ID, Conversation: "C9"}), store.ErrNotListed)
		_, err = b.Details(b.ctx(), other.ID)
		require.ErrorIs(t, err, store.ErrNotListed)
		require.ErrorIs(t, b.See(b.ctx(), other.ID, 1), store.ErrNotListed)
		waiting, err := b.Store.Undelivered(b.ctx(), "other")
		require.NoError(t, err)
		assert.Empty(t, waiting)
	})
}

func TestWindow_TextNoSessionCanGetIsRefused(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		for _, text := range []string{"", " \n", strings.Repeat("x", 64<<10+1)} {
			require.Error(t, b.bSend(b.bDraft(task.ID, text)))
			require.Error(t, b.bSend(store.Draft{View: store.ViewTasks, Text: text}))
		}
		assert.Empty(t, b.bMail(task.Session))
		assert.Empty(t, b.bMail(b.hub))
	})
}

func TestWindow_TextIsRefusedWhileItsSessionCannotTakeIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		var task store.Task
		cases := []struct {
			name, why string
			change    func()
		}{
			{"a question dialog", live.ErrWaitsThere.Error(), func() { b.turns[b.claudes[task.Pane]].Ask = &agents.Ask{ID: "q"} }},
			{"a permission", live.ErrWaitsThere.Error(), func() {
				b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Status, s.StatusPane = agterm.StatusBlocked, agterm.Left })
			}},
			{"a review", store.RefusedError("A review page waits for you there").Error(), func() {
				b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: agterm.Left, Kind: "document", Title: "Plan"})
			}},
			{"nobody listens", live.ErrNotListening.Error(), func() { b.ends(task, "ok"); b.deaf[task.Pane] = true }},
			{"no hook told of it yet", live.ErrUnheard.Error(), func() { b.claudes[task.Pane] = "" }},
			{"another conversation", live.ErrEnded.Error(), func() { b.runs(task.Session, "else") }},
			{"a shell", live.ErrEnded.Error(), func() {
				b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Left.Foreground, s.Left.Shell = nil, "zsh" })
			}},
			{"no session", live.ErrEnded.Error(), func() { b.app.Close(task.Session) }},
		}
		for _, tc := range cases {
			task = b.task(tc.name)
			tc.change()
			d := b.bDraft(task.ID, "go")
			require.NoError(t, b.SaveDraft(b.ctx(), d))
			require.EqualError(t, b.bSend(d), tc.why, tc.name)
			assert.Empty(t, b.bMail(task.Session), tc.name)
			kept, err := b.Store.Draft(b.ctx(), store.Box{Window: b.id, View: store.ViewTasks, Task: task.ID})
			require.NoError(t, err)
			assert.Equal(t, "go", kept.Text, tc.name)
		}
	})
}

func TestWindow_TextWaitsForTheHookThatStartsRightAfterATurn(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.ends(task, "ok")
		began := time.Now()
		b.coder.TakesFunc = func(pane string, _ agents.Turn) bool { return pane != task.Pane || time.Since(began) > time.Second }
		require.NoError(t, b.bSend(b.bDraft(task.ID, "next")))
		assert.Len(t, b.bMail(task.Session), 1)
		assert.Less(t, time.Since(began), 2*time.Second)
	})
}

func TestWindow_TextToATurnThatWasCutOffWakesItsSession(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		turn := b.turns[b.claudes[task.Pane]]
		turn.State, turn.Ended, turn.Cut = agents.Stopped, b.live.Now(), agents.Interrupted
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Status, s.ActivePanes = "", nil })
		b.coder.TakesFunc = func(pane string, _ agents.Turn) bool { return pane != task.Pane }
		b.coder.CutOffFunc = func(pane string, turn agents.Turn, typed float64) bool {
			return pane == task.Pane && turn.State == agents.Stopped && typed > turn.Ended
		}
		woken := []string{}
		b.coder.NotifyFunc = func(pane string, wake bool) {
			if wake {
				woken = append(woken, pane)
			}
		}
		time.Sleep(time.Second)
		b.round()
		assert.Empty(t, woken)
		require.NoError(t, b.bSend(b.bDraft(task.ID, "use blue")))
		assert.Contains(t, woken, task.Pane)
	})
}

func TestWindow_TextAtMovedWorkIsNewWorkAfterASecondPress(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindNeed, Text: "Push it?", Context: `["yes"]`})
		pick := b.bDraft(task.ID, "yes")
		pick.Picked = true
		b.reports(task, store.Report{Kind: store.KindResult, Text: "the other session has it", Context: store.StageMoved})
		b.round()
		result := b.bTask(task.ID).Result
		d := b.bDraft(task.ID, "now the docs")
		require.NoError(t, b.SaveDraft(b.ctx(), d))
		require.NoError(t, b.SaveDraft(b.ctx(), store.Draft{View: store.ViewTasks, Text: "a new one"}))
		send := func(d store.Draft, after int64) error {
			_, err := b.Send(b.ctx(), mail.Send{Draft: d, After: after})
			return err
		}
		require.ErrorIs(t, send(d, 0), store.RefusedError("Another session took this work over. Enter now starts your text as a new task"))
		require.ErrorIs(t, send(pick, result), store.RefusedError("The question went away"))
		old := d
		old.Need = 99
		require.ErrorIs(t, send(old, result), store.RefusedError("The task moved on since you began this. Enter now starts your text as a new task"))
		assert.Empty(t, b.bMail(b.hub))

		d.Pilot = -1
		require.NoError(t, send(d, result))
		line := b.bNewest(store.Filter{Authors: []string{store.AuthorUser}})
		assert.Equal(t, int64(0), line.Task)
		assert.Equal(t, -1, line.Pilot)
		waiting := b.bMail(b.hub)
		require.Len(t, waiting, 1)
		assert.Contains(t, waiting[0].Text, "It follows task 1, fix the lexer in "+b.project)
		assert.Contains(t, waiting[0].Text, "> the other session has it")
		assert.Contains(t, waiting[0].Text, "\n\n> now the docs")
		drafts := b.shows(StateQuery{}).Drafts
		assert.Equal(t, "a new one", drafts["tasks"].Text)
		assert.Empty(t, drafts["task:1"].Text)

		other := b.task("fix the parser")
		require.ErrorIs(t, send(b.bDraft(other.ID, "go"), 5), store.RefusedError("This task is not with another session any more. Enter now sends your text to it"))
	})
}

func TestWindow_TextsWaitForASessionThatStarts(t *testing.T) {
	inWindow(t, func(b *bench) {
		go1, listens := make(chan struct{}), false
		b.sessions.OpenFunc = func(ctx context.Context, o sessions.Opening) (sessions.Opened, error) {
			<-go1
			return b.open(ctx, o)
		}
		b.coder.ListensFunc = func(string) bool { return listens }
		b.coder.TakesFunc = func(string, agents.Turn) bool { return listens }
		entry := b.bTyped("fix the lexer")
		task, _, err := b.Store.Assign(b.ctx(), store.Assignment{Entry: entry, Part: 1, Task: store.Task{Window: b.id, Agent: "claude", Project: b.project, Title: "lexer"}, Words: "fix the lexer"})
		require.NoError(t, err)
		require.NoError(t, b.Store.FinishEntry(b.ctx(), b.id, entry))
		b.round()
		require.NoError(t, b.bSend(b.bDraft(task.ID, "with no session yet")))
		close(go1)
		b.after(time.Second)
		require.NotEmpty(t, b.bTask(task.ID).Session)
		begun := b.bDraft(task.ID, "begun before it listened")
		require.NoError(t, b.bSend(b.bDraft(task.ID, "with no Claude yet")))
		offered := b.bOffer(task.ID, "and the footer")
		row := b.rowAt(task.ID)
		assert.Equal(t, rows.Assigning, row.State)
		require.Len(t, row.Unsent, 1)
		assert.Equal(t, row.Conversation, row.Unsent[0].Conversation)
		require.NoError(t, b.SendOffered(b.ctx(), offered, row.Unsent[0].Conversation, 0))
		assert.True(t, b.rowAt(task.ID).Sending)

		listens = true
		b.round()
		require.NoError(t, b.bSend(begun))
		waiting := b.bMail(b.bTask(task.ID).Session)
		assert.Equal(t, []string{"fix the lexer", "with no session yet", "with no Claude yet", "and the footer", "begun before it listened"}, bTexts(waiting))
		for _, m := range waiting {
			assert.Equal(t, "talk of lexer", m.Conversation)
		}
	})
}

func TestWindow_TextForASessionThatNeverStartedGoesWithTheNextOne(t *testing.T) {
	t.Parallel()
	for name, closes := range map[string]bool{"no Claude started": false, "closed before it did": true} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				b.sessions.OpenFunc = func(_ context.Context, o sessions.Opening) (sessions.Opened, error) {
					id := b.app.AddSession(agtermtest.Session{Name: o.Title, Cwd: o.Project, Parent: b.home, Left: agtermtest.Pane{Shell: "zsh"}})
					return sessions.Opened{Session: id, PaneID: b.pane(id), Parent: b.home}, nil
				}
				require.NoError(t, b.Store.FinishEntry(b.ctx(), b.id, bAssigned(b, "lexer", "fix the lexer")))
				b.round()
				b.round()
				task := b.bTask(1)
				require.NotEmpty(t, task.Session)
				require.NoError(t, b.bSend(b.bDraft(task.ID, "and the footer")))
				if closes {
					b.app.Close(task.Session)
				}
				b.after(time.Minute)
				b.round()
				row := b.rowAt(task.ID)
				assert.Equal(t, rows.WhyUnstarted, row.Why)
				require.Len(t, row.Unsent, 1)
				assert.Equal(t, "and the footer", row.Unsent[0].Text)
				assert.Equal(t, store.ReasonUnstarted, row.Unsent[0].Reason)
				require.EqualError(t, b.bSend(b.bDraft(task.ID, "one more")), store.ReasonUnstarted)

				b.sessions.OpenFunc = b.open
				require.NoError(t, b.StartAgain(b.ctx(), task.ID))
				d, err := b.TakeBack(b.ctx(), row.Unsent[0].ID, false)
				require.NoError(t, err)
				b.round()
				b.round()
				require.NoError(t, b.bSend(d))
				assert.Equal(t, []string{"fix the lexer", "and the footer"}, bTexts(b.bMail(b.bTask(task.ID).Session)))
			})
		})
	}
}

func bAssigned(b *bench, title, words string) int64 {
	b.t.Helper()
	entry := b.bTyped(words)
	_, _, err := b.Store.Assign(b.ctx(), store.Assignment{Entry: entry, Part: 1, Task: store.Task{Window: b.id, Agent: "claude", Project: b.project, Title: title}, Words: words})
	require.NoError(b.t, err)
	return entry
}

func TestWindow_ARowNamesTheTextItsTaskWasMadeFrom(t *testing.T) {
	inWindow(t, func(b *bench) {
		line, err := b.Send(b.ctx(), mail.Send{View: store.ViewTasks, Text: "fix the lexer"})
		require.NoError(t, err)
		assert.Equal(t, "fix the lexer", line.Text)
		task, _, err := b.Store.Assign(b.ctx(), store.Assignment{Entry: line.ID, Part: 2, Task: store.Task{Window: b.id, Project: b.project, Title: "lexer"}, Words: line.Text})
		require.NoError(t, err)
		b.round()
		assert.Equal(t, line.ID, b.rowAt(task.ID).From)

		line, err = b.Send(b.ctx(), mail.Send{Draft: b.bDraft(task.ID, "and the footer")})
		require.NoError(t, err)
		assert.Zero(t, line.ID)
	})
}

func TestWindow_TextAtACompletedTaskWhoseSessionClosedIsPlacedByTheSupervisor(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.bGone("fix the lexer", "The arrows work. "+strings.Repeat("x", 260)+" https://example.com/owner/app/pull/1924")
		assert.True(t, b.rowAt(task.ID).Closed)
		d := b.bDraft(task.ID, "pull both and restart")
		require.NoError(t, b.SaveDraft(b.ctx(), d))
		for why, change := range map[error]func(d *store.Draft){
			store.RefusedError("The question went away"): func(d *store.Draft) { d.Picked = true },
			live.ErrEnded: func(d *store.Draft) { d.Conversation = "old" },
			store.RefusedError("The task has a new question"): func(d *store.Draft) { d.Need++ },
		} {
			stale := d
			change(&stale)
			require.ErrorIs(t, b.bSend(stale), why)
		}
		assert.Empty(t, b.bMail(b.hub))

		sent, err := b.Send(b.ctx(), mail.Send{Draft: d})
		require.NoError(t, err)
		line := b.bNewest(store.Filter{Authors: []string{store.AuthorUser}})
		assert.Equal(t, line.ID, sent.ID)
		assert.Equal(t, int64(0), line.Task)
		assert.Equal(t, store.StateOpen, line.State)
		assert.Positive(t, b.bTask(task.ID).Result)
		waiting := b.bMail(b.hub)
		require.Len(t, waiting, 1)
		assert.Contains(t, waiting[0].Text, "It was typed with task 1, fix the lexer in "+b.project+", open")
		assert.Contains(t, waiting[0].Text, "\n> The arrows work. xxx")
		assert.Contains(t, waiting[0].Text, " ...\n\nThe words:\n\n> pull both and restart")
		assert.NotContains(t, waiting[0].Text, "https")
		assert.Empty(t, b.shows(StateQuery{}).Drafts["task:1"].Text)
	})
}

func TestWindow_CompletedTaskIsClosedOnlyWhenItsSessionIsKnownToBeGone(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.bFinished("fix the lexer", "done")
		log := b.claudes[task.Pane]
		b.claudes[task.Pane] = ""
		b.round()
		assert.False(t, b.rowAt(task.ID).Closed)
		require.ErrorIs(t, b.bSend(b.bDraft(task.ID, "now the docs")), live.ErrUnreadable)
		b.claudes[task.Pane] = log
		require.NoError(t, b.bSend(b.bDraft(task.ID, "now the docs")))
		assert.Equal(t, []string{"now the docs"}, b.takes(task))
		assert.Equal(t, int64(0), b.bTask(task.ID).Result)
	})
}

func TestWindow_OfferedYesIsHeldByWhatThePageDoesNotShowYet(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		offered := b.bOffer(task.ID, "yes")
		time.Sleep(time.Second)
		b.ends(task, "Delete the branch?")
		require.ErrorIs(t, b.SendOffered(b.ctx(), offered, task.Conversation, 0), store.RefusedError("It said something that is not on the page yet. Press again once you see it"))
		assert.Empty(t, b.bMail(task.Session))
		assert.Len(t, b.rowAt(task.ID).Unsent, 1)

		b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: agterm.Left, Kind: "document", Title: "Plan"})
		other := b.task("fix the parser")
		offered = b.bOffer(other.ID, "yes")
		b.app.AddReview(agtermtest.Review{Session: other.Session, Pane: agterm.Left, Kind: "document", Title: "Plan"})
		require.ErrorIs(t, b.SendOffered(b.ctx(), offered, other.Conversation, 0), store.RefusedError("A review page waits for you there"))
	})
}

func TestWindow_OfferedTextForWorkThatIsOverGoesOnlyWhereItBelongs(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.bFinished("fix the lexer", "done")
		offered := b.bOffer(task.ID, "yes")
		turn := b.turns[b.claudes[task.Pane]]
		time.Sleep(time.Second)
		turn.Typed = []agents.Text{{Text: "now the docs", At: b.live.Now()}}
		turn.Started, turn.Ended = b.live.Now(), b.live.Now()
		require.ErrorIs(t, b.SendOffered(b.ctx(), offered, task.Conversation, 0), store.RefusedError("You went on with something else in its session, so start it as a new task"))

		moves := b.task("fix the parser")
		offered = b.bOffer(moves.ID, "yes")
		b.reports(moves, store.Report{Kind: store.KindResult, Text: "it has it", Context: store.StageMoved})
		require.ErrorIs(t, b.SendOffered(b.ctx(), offered, moves.Conversation, 0), store.RefusedError("Another session took this work over, so start it as a new task"))
	})
}

func TestWindow_OfferedTextForACompletedTaskWhoseSessionClosedGoesOnInANewOne(t *testing.T) {
	// regression: the text was lost to a session that is gone, since the new one got no instructions
	inWindow(t, func(b *bench) {
		task := b.bFinished("fix the lexer", "done")
		offered := b.bOffer(task.ID, "yes")
		b.app.Close(task.Session)
		require.NoError(t, b.SendOffered(b.ctx(), offered, task.Conversation, 0))
		b.round()
		now := b.bTask(task.ID)
		assert.NotEmpty(t, now.Session)
		assert.NotEqual(t, task.Session, now.Session)
		assert.Zero(t, now.Result)
		waiting := b.bMail(now.Session)
		require.Len(t, waiting, 1)
		assert.Equal(t, "yes", waiting[0].Text)
		assert.Equal(t, b.wordsFor("claude").Continues(), waiting[0].Brief)
	})
}

func TestWindow_TextForAPausedTaskHasItGoOn(t *testing.T) {
	// regression: the session read an empty message before the text
	inWindow(t, func(b *bench) {
		for _, way := range []string{"typed", "offered"} {
			task := b.bPaused("fix the lexer " + way)
			if way == "typed" {
				require.NoError(t, b.bSend(b.bDraft(task.ID, "use blue")))
			} else {
				offered := b.bOffer(task.ID, "use blue")
				assert.Equal(t, store.StagePaused, b.bTask(task.ID).Stage)
				require.NoError(t, b.SendOffered(b.ctx(), offered, b.rowAt(task.ID).Unsent[0].Conversation, 0))
			}
			b.round()
			opened := b.sessions.OpenCalls()
			require.NotNil(t, opened[len(opened)-1].O.How)
			got := slices.DeleteFunc(b.bMail(b.bTask(task.ID).Session), func(m store.Message) bool { return m.Kind == store.MailNotice })
			assert.Equal(t, []string{b.wordsFor("claude").Resumed(), "use blue"}, bTexts(got))
		}
	})
}

func TestWindow_OfferedTextCanBeNewWorkOrDropped(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		id, err := b.Separate(b.ctx(), b.bOffer(task.ID, "search is slow"))
		require.NoError(t, err)
		assert.Equal(t, b.bNewest(store.Filter{Authors: []string{store.AuthorUser}, NoTask: true}).ID, id)
		line := b.bNewest(store.Filter{Authors: []string{store.AuthorUser}})
		assert.Equal(t, store.StateOpen, line.State)
		assert.Zero(t, line.Task)
		assert.Empty(t, b.rowAt(task.ID).Unsent)
		texts := bTexts(b.bMail(b.hub))
		assert.Contains(t, texts[len(texts)-1], store.ContextSeparate)
		require.ErrorIs(t, b.Store.Offer(b.ctx(), b.id, line.ID, task.ID), store.ErrSeparate)

		offered := b.bOffer(task.ID, "and push it")
		require.NoError(t, b.DropOffered(b.ctx(), offered))
		assert.Empty(t, b.rowAt(task.ID).Unsent)
		assert.Empty(t, b.bMail(task.Session))
		assert.Equal(t, store.StateDropped, b.bLines(task.ID)[len(b.bLines(task.ID))-1].State)

		_, err = b.Send(b.ctx(), mail.Send{View: store.ViewTasks, Text: "also the docs", Separate: true})
		require.NoError(t, err)
		assert.Equal(t, store.ContextSeparate, b.bNewest(store.Filter{Authors: []string{store.AuthorUser}}).Context)
	})
}

func TestWindow_LastWordsOfASessionStayAboveTheTextThatFollows(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, way := range []string{"reply", "offer", "program"} {
			task := b.task("fix by " + way)
			offered := int64(0)
			if way == "offer" {
				offered = b.bOffer(task.ID, "stop")
			}
			time.Sleep(time.Second)
			turn := b.turns[b.claudes[task.Pane]]
			turn.Said, turn.SaidAt = "Preparing the merge.", b.live.Now()
			at := b.live.Now()
			time.Sleep(time.Second)
			switch way {
			case "reply":
				stale := b.bDraft(task.ID, "stop")
				stale.Need = 99
				require.Error(t, b.bSend(stale))
				require.NoError(t, b.bSend(b.bDraft(task.ID, "stop")))
			case "offer":
				require.NoError(t, b.SendOffered(b.ctx(), offered, task.Conversation, 0))
			case "program":
				require.NoError(t, b.SendText(b.ctx(), task.ID, "stop"))
			}
			res, err := b.Details(b.ctx(), task.ID)
			require.NoError(t, err)
			lines := res.(details).Lines
			require.Len(t, lines, 3)
			assert.Equal(t, "Preparing the merge.", lines[1].Text)
			assert.InDelta(t, at, lines[1].At, 0.001)
			assert.Equal(t, "stop", lines[2].Text)
		}
	})
}

func TestWindow_TextBringsASnoozedTaskBack(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, way := range []string{"reply", "offer", "forward"} {
			task := b.task("fix by " + way)
			offered := int64(0)
			if way == "offer" {
				offered = b.bOffer(task.ID, "and the footer")
			}
			b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.SnoozedUntil = b.live.Now() + 3600 })
			b.round()
			require.Positive(t, b.rowAt(task.ID).Snoozed)
			switch way {
			case "reply":
				require.NoError(t, b.bSend(b.bDraft(task.ID, "and the footer")))
			case "offer":
				require.NoError(t, b.SendOffered(b.ctx(), offered, task.Conversation, 0))
			default:
				b.bForward(task.ID, "and the footer")
				b.round()
			}
			s, _ := b.app.Session(task.Session)
			assert.Zero(t, s.SnoozedUntil, way)
			assert.Zero(t, b.rowAt(task.ID).Snoozed, way)
		}
	})
}

func TestWindow_PastedPictureIsDeletedOnceNoTextNamesIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		png := []byte("\x89PNG\r\n\x1a\nxx")
		kept, err := b.SaveImage(b.ctx(), png)
		require.NoError(t, err)
		gone, err := b.SaveImage(b.ctx(), png)
		require.NoError(t, err)
		_, err = b.SaveImage(b.ctx(), []byte("no picture"))
		require.Error(t, err)
		require.NoError(t, b.SaveDraft(b.ctx(), store.Draft{View: store.ViewChat, Text: "look\n" + kept}))
		require.NoError(t, b.SaveDraft(b.ctx(), store.Draft{View: store.ViewTasks, Text: "look\n" + kept + "\n" + gone}))
		require.NoError(t, b.SaveDraft(b.ctx(), store.Draft{View: store.ViewTasks, Text: "look"}))
		_, err = os.Stat(kept)
		require.NoError(t, err)
		_, err = os.Stat(gone)
		require.ErrorIs(t, err, os.ErrNotExist)
	})
}

// a text that was saved came back as not saved
func TestWindow_TextIsSavedAlsoWhenItsPictureCannotBeDeleted(t *testing.T) {
	inWindow(t, func(b *bench) {
		picture, err := b.SaveImage(b.ctx(), []byte("\x89PNG\r\n\x1a\nxx"))
		require.NoError(t, err)
		require.NoError(t, b.SaveDraft(b.ctx(), store.Draft{View: store.ViewTasks, Text: "look\n" + picture}))
		require.NoError(t, os.Remove(picture))
		require.NoError(t, os.MkdirAll(filepath.Join(picture, "full"), 0o700))
		require.NoError(t, b.SaveDraft(b.ctx(), store.Draft{View: store.ViewTasks, Text: "look"}))
		assert.Equal(t, "look", b.shows(StateQuery{}).Drafts[store.ViewTasks].Text)
	})
}

func TestWindow_TextThatWentNowhereComesBackIntoItsBox(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindNeed, Text: "Merge it?", Context: `["yes"]`})
		d := b.bDraft(task.ID, "and the footer")
		d.Pilot = 1
		require.NoError(t, b.bSend(d))
		b.app.Close(task.Session)
		b.round()
		row := b.rowAt(task.ID)
		require.Len(t, row.Unsent, 1)
		assert.Equal(t, live.ErrEnded.Error(), row.Unsent[0].Reason)
		assert.False(t, row.Sending)

		back, err := b.TakeBack(b.ctx(), row.Unsent[0].ID, true)
		require.NoError(t, err)
		assert.Equal(t, "and the footer", back.Text)
		assert.Equal(t, d.Need, back.Need)
		assert.Equal(t, "and the footer", b.shows(StateQuery{}).Drafts["task:1"].Text)
		assert.Empty(t, b.rowAt(task.ID).Unsent)
		_, err = b.TakeBack(b.ctx(), row.Unsent[0].ID, false)
		require.Error(t, err)
	})
}

func TestWindow_FinishedTaskStaysFinishedWhenItsFollowUpWasNotTaken(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.bFinished("fix the lexer", "done")
		b.deaf[task.Pane] = true
		require.ErrorIs(t, b.bSend(b.bDraft(task.ID, "now the docs")), live.ErrNotListening)
		b.bForward(task.ID, "and the footer")
		b.after(time.Minute)
		assert.Equal(t, task.Result, b.bTask(task.ID).Result)
		row := b.rowAt(task.ID)
		require.Len(t, row.Unsent, 1)
		assert.Equal(t, "and the footer", row.Unsent[0].Text)
	})
}

func TestWindow_OlderAnswerIsStoppedByAQuestionSaidBesideAReviewThatWasPutAside(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindNeed, Text: "Merge it?", Context: `["yes"]`})
		time.Sleep(time.Second)
		b.bForward(task.ID, "make the title shorter")
		b.takes(task)
		b.works(task)
		b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: agterm.Left, Kind: "document", Title: "Plan", Later: b.live.Now()})
		b.round()
		time.Sleep(time.Second)
		b.ends(task, "Shorter. Delete the branch too?")
		require.ErrorIs(t, b.bSend(b.bDraft(task.ID, "yes")), store.RefusedError("It said something that is not on the page yet. Press again once you see it"))
		assert.Empty(t, b.bMail(task.Session))
	})
}
