package board

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/store"
)

// aRow is a task on the page after a round.
func (b *bench) aRow(t store.Task) *rows.Row {
	b.t.Helper()
	b.round()
	r := b.rowAt(t.ID)
	require.NotNil(b.t, r, "no row of task %d", t.ID)
	return r
}

func TestWindow_ARowSaysWhatItsSessionReports(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindStage, Text: "writes the tests", Context: store.StageImplementing, Minutes: 30})
		r := b.aRow(task)
		assert.Equal(t, []any{store.StageImplementing, "writes the tests", true}, []any{r.State, r.Line, r.New})
		assert.JSONEq(t, `{}`, string(r.Steps))
		require.NoError(t, b.See(b.ctx(), task.ID, r.Last))
		assert.False(t, b.aRow(task).New)

		asked := b.aNeeds(task, "commit it?")
		r = b.aRow(task)
		assert.Equal(t, []any{rows.Needs, "commit it?", "", asked, true, true}, []any{r.State, r.Line, r.Dialog, r.Need, r.New, r.Free})
		b.reports(task, store.Report{Kind: store.KindStage, Text: "goes on", Context: store.StageReviewing})
		assert.Equal(t, "commit it?", b.aRow(task).Line, "a question stays through the progress after it")

		require.NoError(t, b.Store.Answered(b.ctx(), task.ID, asked))
		assert.Equal(t, store.StageReviewing, b.aRow(task).State)
		b.aFinishes(task, store.Report{Text: "committed"})
		b.round()
		r = b.aRow(task)
		assert.Equal(t, []any{rows.Completed, "committed"}, []any{r.State, r.Line}, r.Kept)
	})
}

func TestWindow_ADialogInTheSessionNeedsTheUser(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		blocked := func(slot string) {
			b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = agterm.StatusBlocked, slot })
		}
		shown := func() []any {
			r := b.aRow(task)
			return []any{r.State, r.Dialog, r.Prompt, r.Line}
		}
		b.aAsks(task, "Which size?", "Which color?")
		assert.Equal(t, []any{rows.Needs, agterm.Left, "q", "Which size? · Which color?"}, shown())

		b.aTurn(task).Ask = nil
		blocked(agterm.Right)
		assert.Equal(t, []any{rows.Needs, agterm.Right, "", "Its other agent waits for you"}, shown())

		blocked(agterm.Left)
		b.aTurn(task).Calls = []agents.Call{{ID: "c", Command: "make install"}}
		assert.Equal(t, []any{rows.Needs, agterm.Left, "c", "It wants to run: make install"}, shown())

		b.aTurn(task).Calls = append(b.aTurn(task).Calls, agents.Call{ID: "d"})
		assert.Equal(t, []any{rows.Needs, agterm.Left, "", screen.PermissionLine}, shown(), "nobody knows which of two calls asks")

		b.prompts[task.Pane] = screen.Prompt{Keys: &screen.Keys{Key: "k", Ask: "Turn it on?"}}
		assert.Equal(t, []any{rows.Needs, agterm.Left, "k", "Turn it on?"}, shown())

		b.aRuns(task)
		assert.Equal(t, rows.Working, b.aRow(task).State)
		b.dialogs.UnsaidFunc = func(context.Context, screen.Status) bool { return true }
		assert.Equal(t, []any{rows.Needs, agterm.Left, "k", "Turn it on?"}, shown(), "a prompt that no hook tells of")
	})
}

func TestWindow_APanelOverTheSessionNeedsTheUser(t *testing.T) {
	// a script that asked for a password in one left its task at work, so the user took it for hung
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		shown := func() []any {
			r := b.aRow(task)
			return []any{r.State, r.Panel, r.Line}
		}
		b.reports(task, store.Report{Kind: store.KindStage, Text: "copies the key", Context: store.StageImplementing, Minutes: 5})
		works := []any{store.StageImplementing, false, "copies the key"}
		waits := []any{rows.Needs, true, "A panel open in its session waits for you"}

		b.aSession(task, func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{ID: "O1"}} })
		b.Window = New(b.Params)
		assert.Equal(t, works, shown(), "it can be gone in a moment, also right after the server started")
		time.Sleep(6 * time.Second)
		b.aTurn(task).Calls = []agents.Call{{ID: "c", Command: "./copy-key"}}
		assert.Equal(t, waits, shown())
		assert.Equal(t, agterm.StatusBlocked, b.aLight())

		b.aSession(task, func(s *agtermtest.Session) {
			s.Status, s.StatusPane, s.ActivePanes = agterm.StatusBlocked, agterm.Left, nil
		})
		assert.Equal(t, waits, shown(), "the status is from the prompt before the command that runs")

		b.ends(task, "type it there")
		b.aRuns(task)
		assert.Equal(t, waits, shown(), "its command went on behind the turn")
		b.aRests(task)
		assert.Equal(t, works, shown(), "nothing of the session runs, so the user opened it")

		b.aRuns(task)
		b.app.Select(task.Session)
		assert.Equal(t, works, shown(), "the user has it before them")
		b.app.Select(b.hub)
		b.round()
		time.Sleep(6 * time.Second)
		assert.Equal(t, waits, shown())
		b.app.Select(task.Session)
		assert.Equal(t, works, shown())
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) { s.Left.Lead, s.Mirrors = "follower", 1 })
		b.round()
		time.Sleep(6 * time.Second)
		assert.Equal(t, waits, shown(), "the user has the page on another Mac")
	})
}

func TestWindow_APromptBesideAPanelStaysOnThePage(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cSplit(b, task)
		shown := func() []any {
			r := b.aRow(task)
			return []any{r.Panel, r.Dialog}
		}
		asks := func(panel, pane string) {
			b.aSession(task, func(s *agtermtest.Session) {
				s.Overlays = []agtermtest.Overlay{{ID: "O1", Pane: panel}}
				s.Status, s.StatusPane = agterm.StatusBlocked, pane
			})
		}
		asks(agterm.Right, agterm.Left)
		b.round()
		time.Sleep(6 * time.Second)
		assert.Equal(t, []any{false, agterm.Left}, shown())
		asks(agterm.Left, agterm.Left)
		assert.Equal(t, []any{true, ""}, shown(), "the panel lies over the prompt")
		asks(agterm.Left, agterm.Right)
		assert.Equal(t, []any{false, agterm.Right}, shown())
	})
}

func TestWindow_APageOverABlockedSessionNeedsTheUser(t *testing.T) {
	// the row took the script that waited for an answer on its page for a permission prompt
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cSplit(b, task)
		shown := func() []any {
			r := b.aRow(task)
			return []any{r.State, r.Dialog, r.Prompt, r.Line}
		}
		over := func(page, blocked string) {
			b.aSession(task, func(s *agtermtest.Session) {
				s.Overlays = []agtermtest.Overlay{{ID: "O1", Pane: page, Kind: "url", Source: "file:///tmp/plan/page.html"}}
				s.Status, s.StatusPane = agterm.StatusBlocked, blocked
			})
		}
		waits := func(blocked string) []any {
			return []any{rows.Needs, blocked, "", "It waits for you in its session"}
		}

		over("", agterm.Left)
		assert.Equal(t, waits(agterm.Left), shown())
		b.aTurn(task).Calls = []agents.Call{{ID: "c", Command: "./ask plan.md"}}
		assert.Equal(t, waits(agterm.Left), shown(), "the command that opened it still runs")
		require.ErrorIs(t, b.bSend(b.bDraft(task.ID, "is it stuck?")), live.ErrWaitsThere)
		over(agterm.Right, agterm.Left)
		assert.Equal(t, []any{rows.Needs, agterm.Left, "c", "It wants to run: ./ask plan.md"}, shown(), "the page lies beside the blocked pane")
		b.aTurn(task).Calls = nil
		over(agterm.Right, agterm.Right)
		assert.Equal(t, waits(agterm.Right), shown())

		over("", agterm.Left)
		b.aAsks(task, "Which size?")
		assert.Equal(t, []any{rows.Needs, agterm.Left, "q", "Which size?"}, shown(), "the log tells what it asks")
		b.aTurn(task).Ask = nil

		b.ends(task, "answer on the page")
		over("", agterm.Left)
		assert.Equal(t, waits(agterm.Left), shown(), "a script in the background still waits")
		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = "", "" })
		assert.NotEqual(t, rows.Needs, b.aRow(task).State, "a page that nobody waits for is only there to read")
	})
}

func TestWindow_ATextGoesToATaskUnderAPanel(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: agterm.Left, Kind: "document", Title: "Plan", Later: b.live.Now()})
		b.aSession(task, func(s *agtermtest.Session) {
			s.Overlays = append(s.Overlays, agtermtest.Overlay{ID: "O1"})
			s.Status, s.StatusPane = agterm.StatusBlocked, agterm.Left
		})
		b.round()
		time.Sleep(6 * time.Second)
		require.True(t, b.aRow(task).Panel)
		require.NoError(t, b.bSend(b.bDraft(task.ID, "is it stuck?")))
	})
}

func TestWindow_AQuestionOfAClaudeComesBeforeAPanel(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.round()
		b.aSession(task, func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{ID: "O1"}} })
		b.round()
		time.Sleep(6 * time.Second)
		b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: agterm.Left, Kind: "document", Title: "Plan", Later: b.live.Now()})
		assert.True(t, b.aRow(task).Panel, "a review put aside waits for nobody")
		b.aAsks(task, "Which size?")
		r := b.aRow(task)
		assert.Equal(t, []any{false, agterm.Left, "Which size?"}, []any{r.Panel, r.Dialog, r.Line})
		b.aTurn(task).Ask = nil
		asked := b.aNeeds(task, "commit it?")
		r = b.aRow(task)
		assert.Equal(t, []any{true, int64(0), asked}, []any{r.Panel, r.Need, r.Question})
		require.ErrorIs(t, b.bSend(b.bDraft(task.ID, "yes")), store.RefusedError("A panel open in its session waits for you there"))
		b.aSession(task, func(s *agtermtest.Session) {
			s.Overlays = slices.DeleteFunc(s.Overlays, func(o agtermtest.Overlay) bool { return o.ID == "O1" })
		})
		require.NoError(t, b.bSend(b.bDraft(task.ID, "yes")), "it closed since the last round")
	})
}

func TestWindow_APromptKeepsItsRowWhenAgtermDropsTheStatusWithTheKey(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.dialogs.MidwayFunc = func(_ context.Context, panes []screen.Pane) (screen.Pane, bool) {
			return panes[1], panes[1].Session == task.Session
		}
		r := b.aRow(task)
		assert.Equal(t, []any{rows.Needs, agterm.Right}, []any{r.State, r.Dialog})
	})
}

func TestWindow_APromptThatNoStatusTellsOfShowsBesideTheOtherAgentsOne(t *testing.T) {
	// the status of the other pane kept this one out of sight
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = agterm.StatusBlocked, agterm.Right })
		b.dialogs.UnsaidFunc = func(_ context.Context, st screen.Status) bool { return st.Task == task.ID && !st.Blocked }
		r := b.aRow(task)
		assert.Equal(t, []any{rows.Needs, agterm.Left}, []any{r.State, r.Dialog})

		b.dialogs.MidwayFunc = func(_ context.Context, panes []screen.Pane) (screen.Pane, bool) {
			return panes[1], panes[1].Session == task.Session
		}
		r = b.aRow(task)
		assert.Equal(t, []any{rows.Needs, agterm.Right}, []any{r.State, r.Dialog}, "that one got a key and is still open")
	})
}

func TestWindow_APromptOfTheOtherAgentIsReadWithItsOwnLog(t *testing.T) {
	// its key was made from the log and the commands of the task's Claude, so the page could not answer it
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) {
			s.Right = &agtermtest.Pane{Foreground: []string{"claude"}}
			s.Status, s.StatusPane = agterm.StatusBlocked, agterm.Right
		})
		s, ok := b.app.Session(task.Session)
		require.True(t, ok)
		b.mu.Lock()
		b.claudes[s.Right.ID] = "other"
		b.mu.Unlock()
		b.coder.PermissionsFunc = func(conversation string) []agents.Permission {
			return []agents.Permission{{At: map[string]float64{"other": 7, task.Conversation: 5}[conversation]}}
		}
		var asked screen.Look
		b.dialogs.KeysFunc = func(_ context.Context, look screen.Look) *screen.Keys {
			asked = look
			return &screen.Keys{Key: look.Conversation}
		}
		r := b.aRow(task)
		assert.Equal(t, []string{agterm.Right, "other"}, []string{r.Dialog, r.Prompt})
		_, at, err := b.PromptOf(b.ctx(), b.aTask(task.ID), b.last.Load().look, agterm.Right)
		require.NoError(t, err)
		assert.Equal(t, at, asked, "the row and the page look at one prompt")

		b.aSession(task, func(s *agtermtest.Session) { s.Status = agterm.StatusActive })
		looked := map[string]float64{}
		b.dialogs.LookClearFunc = func(_ context.Context, panes []screen.Pane, newest float64) {
			for _, p := range panes {
				if p.Session == task.Session {
					looked[p.Slot] = newest
				}
			}
		}
		b.round()
		assert.Equal(t, map[string]float64{agterm.Left: 5, agterm.Right: 7}, looked)
	})
}

func TestWindow_AQuestionWaitsForItsDialog(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.after(time.Second)
		b.aSays(task, "Two sizes fit.")
		b.aAsks(task, "Which size?")
		b.drawn = false
		r := b.aRow(task)
		assert.Equal(t, []any{rows.Working, "", ""}, []any{r.State, r.Dialog, r.Prompt})
		assert.Nil(t, r.Now, "its card shows these words")
		b.drawn = true
		r = b.aRow(task)
		assert.Equal(t, []any{rows.Needs, "q"}, []any{r.State, r.Prompt})
		assert.Empty(t, b.aLines(task.ID, store.KindSaid))
		b.aTurn(task).Ask = nil
		b.round()
		assert.Equal(t, []string{"Two sizes fit."}, b.aLines(task.ID, store.KindSaid))
	})
}

func TestWindow_ABlockedStatusThatIsLeftOverHidesNoQuestion(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aNeeds(task, "push it?")
		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = agterm.StatusBlocked, agterm.Left })
		b.dialogs.LeftOverFunc = func(_ context.Context, st screen.Status) bool {
			assert.True(t, st.Reported)
			return true
		}
		r := b.aRow(task)
		assert.Equal(t, []any{"push it?", ""}, []any{r.Line, r.Dialog})
		b.dialogs.LeftOverFunc = func(context.Context, screen.Status) bool { return false }
		r = b.aRow(task)
		assert.Equal(t, []any{agterm.Left, int64(0)}, []any{r.Dialog, r.Need}, "a prompt comes before the question")
		assert.NotZero(t, r.Question)
	})
}

// the next command of a session whose permission had timed out was shown as one that waits for the user.
func TestWindow_ASessionThatWentOnAfterItsPromptWaitsForNobody(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = agterm.StatusBlocked, agterm.Left })
		b.aTurn(task).Calls = []agents.Call{{ID: "c", Command: "ls", At: b.live.Now() + 2}}
		b.aTurn(task).ResultAt = b.live.Now() + 1
		b.dialogs.LeftOverFunc = func(_ context.Context, st screen.Status) bool { return st.WentOn }
		assert.Equal(t, rows.Needs, b.aRow(task).State)
		asked := b.live.Now()
		b.coder.PromptedFunc = func(string) float64 { return asked }
		assert.Equal(t, rows.Working, b.aRow(task).State)
		b.aSession(task, func(s *agtermtest.Session) { s.StatusPane = "scratch" })
		assert.Equal(t, rows.Needs, b.aRow(task).State, "an agent in another terminal of it asks")
	})
}

func TestWindow_AReviewComesBeforeAQuestion(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aNeeds(task, "the draft is open, look at it")
		shown := func() []any {
			r := b.aRow(task)
			return []any{r.State, r.Review, r.Line, r.Aside, r.Blink}
		}
		id := b.app.AddReview(agtermtest.Review{Session: task.Session, Title: "a draft", Content: "text"})
		assert.Equal(t, []any{rows.Needs, id, "a draft", false, true}, shown())
		b.app.ChangeReview(id, func(r *agtermtest.Review) { r.Later = b.live.Now() })
		assert.Equal(t, []any{rows.Needs, "", "the draft is open, look at it", false, false}, shown(), "one put aside comes after all else")
		require.NoError(t, b.Store.Answered(b.ctx(), task.ID, b.aTask(task.ID).Need))
		assert.Equal(t, []any{rows.Needs, id, "a draft", true, false}, shown())
		b.app.EndReview(id, false)
		assert.Equal(t, rows.Working, b.aRow(task).State)
	})
}

func TestWindow_ADialogBelongsToTheTaskAtWork(t *testing.T) {
	inWindow(t, func(b *bench) {
		old := b.aAdded("PR #7", false)
		b.aFinishes(old, store.Report{Text: "fixed"})
		b.round()
		task, _, err := b.Store.Join(b.ctx(), store.Joining{About: "PR #8", Task: store.Task{Window: b.id, Agent: "claude", Session: old.Session, Pane: old.Pane,
			Conversation: old.Conversation, Project: b.project, Title: "PR #8", Source: "flow"}})
		require.NoError(t, err)
		b.works(old)
		b.aAsks(old, "Which size?")
		assert.Equal(t, rows.Needs, b.aRow(task).State)
		assert.Equal(t, []string{rows.Completed, "fixed"}, []string{b.rowAt(old.ID).State, b.rowAt(old.ID).Line})
	})
}

func TestWindow_WhatASessionSaysShowsUntilItReportsAndStays(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		assert.Nil(t, b.aRow(task).Now)
		time.Sleep(time.Second)
		b.aSays(task, "All tests pass.\nThen the rest.")
		b.round()
		assert.Equal(t, "All tests pass.\nThen the rest.", b.aRow(task).Now.Text)
		time.Sleep(time.Second)
		b.aSays(task, "*← no findings*\n\nCommits it.")
		assert.Equal(t, "Commits it.", b.aRow(task).Now.Text)
		b.aSays(task, "*← no findings*")
		assert.Nil(t, b.aRow(task).Now, "the mail of its other agent alone")
		time.Sleep(time.Second)
		b.aSays(task, "Nearly there.")
		time.Sleep(time.Second)
		b.reports(task, store.Report{Kind: store.KindStage, Text: "tests it", Context: store.StageReviewing})
		assert.Nil(t, b.aRow(task).Now)
		assert.Equal(t, []string{"All tests pass.\nThen the rest.", "Commits it."}, b.aLines(task.ID, store.KindSaid))
	})
}

func TestWindow_ATurnThatWasCutOff(t *testing.T) {
	inWindow(t, func(b *bench) {
		for name, tt := range map[string]struct {
			cut        agents.Cut
			unanswered []agents.Question
			line       string
			said       []string
		}{
			"by the user":     {agents.Interrupted, nil, "Its turn was cut off: interrupted", []string{"Reads it."}},
			"by an error":     {agents.APIError, nil, "Its turn was cut off: Not logged in · Please run /login", []string{}},
			"with a question": {agents.Interrupted, []agents.Question{{Text: "How is it?", Options: []agents.Option{{Label: "Good"}, {Label: "Bad"}}}}, "Its question was closed without an answer", []string{"Reads it.", "**Question closed without an answer:** How is it?\n\n- Good\n- Bad"}},
		} {
			task := b.task(name)
			time.Sleep(time.Second)
			b.aSays(task, "Reads it.")
			time.Sleep(time.Second)
			turn := b.aTurn(task)
			turn.State, turn.Cut, turn.Ended, turn.Unanswered = agents.Stopped, tt.cut, b.live.Now(), tt.unanswered
			if tt.cut == agents.APIError {
				turn.Failure = "Not logged in · Please run /login"
			}
			b.aRests(task)
			b.round()
			r := b.aRow(task)
			assert.Equal(t, []any{store.StageStopped, rows.WhyCut, tt.line, false}, []any{r.State, r.Why, r.Line, r.Again}, name)
			assert.Equal(t, tt.said, b.aLines(task.ID, store.KindSaid), name)
			assert.Empty(t, b.aLines(task.ID, store.KindTurn), name)
		}
	})
}

func TestWindow_AClosedQuestionStaysBesideAnotherOneAndAfterAResult(t *testing.T) {
	inWindow(t, func(b *bench) {
		for name, kind := range map[string]string{"a question": store.KindNeed, "a result": store.KindResult} {
			task := b.task(name)
			b.reports(task, store.Report{Kind: kind, Text: "look"})
			time.Sleep(time.Second)
			turn := b.aTurn(task)
			turn.State, turn.Cut, turn.Ended, turn.Unanswered = agents.Stopped, agents.Interrupted, b.live.Now(), []agents.Question{{Text: "How is it?"}}
			b.aRests(task)
			b.round()
			b.round()
			said := b.aLines(task.ID, store.KindSaid)
			require.Len(t, said, 1, name)
			assert.Contains(t, said[0], "How is it?", name)
		}
	})
}

func TestWindow_OnlyTheUsersOwnWordsInTheSessionAnswerAQuestion(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aTurn(task).Typed = []agents.Text{{Text: "go", At: b.live.Now()}}
		time.Sleep(time.Second)
		asked := b.aNeeds(task, "merge it?")
		b.ends(task, "merge it?")
		assert.Equal(t, asked, b.aRow(task).Need)

		time.Sleep(time.Minute)
		b.aTurn(task).Typed = append(b.aTurn(task).Typed, agents.Text{Text: "yes", At: b.live.Now()})
		time.Sleep(time.Second)
		b.reports(task, store.Report{Kind: store.KindStage, Text: "merges it", Context: store.StageFinalizing})
		r := b.aRow(task)
		assert.Equal(t, []any{store.StageFinalizing, int64(0)}, []any{r.State, r.Need}, "a report since then is no reason to miss it")

		time.Sleep(time.Second)
		next := b.aNeeds(task, "delete the branch?")
		assert.Equal(t, next, b.aRow(task).Need)
	})
}

func TestWindow_AnAnswerOnItsWayIsToldFromAnyOtherText(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		asked := b.aNeeds(task, "push it?")
		b.ends(task, "push it?")
		assert.False(t, b.aRow(task).Answered)
		id := b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "and the parser", Task: task.ID, State: store.StateOpen})
		r := b.aRow(task)
		assert.Equal(t, []bool{true, false}, []bool{r.Sending, r.Answered})
		_, err := b.Store.FailEntry(b.ctx(), b.id, id, "nobody was there")
		require.NoError(t, err)
		b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "yes", Task: task.ID, State: store.StateOpen, ReplyTo: asked})
		r = b.aRow(task)
		assert.Equal(t, []bool{true, true}, []bool{r.Sending, r.Answered})
		require.Len(t, r.Unsent, 1)
		assert.Equal(t, []string{"and the parser", "nobody was there"}, []string{r.Unsent[0].Text, r.Unsent[0].Reason})
	})
}

func TestWindow_AnOfferedTextIsBoundToTheConversationItWasMadeFor(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "merge it", Task: task.ID, State: store.StateFailed, Reason: store.ReasonOffered, Context: task.Conversation})
		b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, Text: "yes", Task: task.ID, State: store.StateFailed, Reason: store.ReasonLost, Context: store.ContextPick})
		r := b.aRow(task)
		require.Len(t, r.Unsent, 2)
		assert.Equal(t, []any{true, false, task.Conversation}, []any{r.Unsent[0].Offered, r.Unsent[0].Picked, r.Unsent[0].Conversation})
		assert.Equal(t, []any{false, true, ""}, []any{r.Unsent[1].Offered, r.Unsent[1].Picked, r.Unsent[1].Conversation})
	})
}

func TestWindow_ATaskWhoseSessionIsGoneSaysWhy(t *testing.T) {
	inWindow(t, func(b *bench) {
		closed, other, done := b.task("fix the lexer"), b.task("fix the parser"), b.task("fix the printer")
		b.aSession(done, func(s *agtermtest.Session) { s.Selected = true })
		b.aFinishes(done, store.Report{Text: "fixed"})
		b.aCloses(closed)
		b.claudes[other.Pane] = "another"
		b.claudes[done.Pane] = ""
		b.round()
		shown := func(t store.Task) []any {
			r := b.rowAt(t.ID)
			return []any{r.State, r.Why, r.Line, r.Again, r.There, r.Closed}
		}
		assert.Equal(t, []any{store.StageStopped, rows.WhyClosed, "Its session was closed", true, false, false}, shown(closed))
		assert.Equal(t, []any{store.StageStopped, rows.WhyConversation, "Its session runs another conversation now", true, true, false}, shown(other))
		assert.Equal(t, []any{store.StageFinalizing, "", "fixed", false, true, false}, shown(done), "it cannot be read right now")
		assert.Equal(t, "is still open", b.rowAt(done.ID).Kept)
		b.aCloses(done)
		b.round()
		assert.Equal(t, []any{rows.Completed, "", "fixed", false, false, true}, shown(done))
	})
}

func TestWindow_AnOpenSessionNoHookToldOfHasNotEnded(t *testing.T) {
	// it said that another conversation runs there and offered to start the task again, beside the session it had
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.claudes[task.Pane] = ""
		b.round()
		r := b.rowAt(task.ID)
		assert.Equal(t, []any{store.StageStopped, rows.WhyUnheard, false, true}, []any{r.State, r.Why, r.Again, r.There})
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Left.Foreground, s.Left.Shell = nil, "zsh" })
		b.round()
		r = b.rowAt(task.ID)
		assert.Equal(t, []any{rows.WhyConversation, true}, []any{r.Why, r.Again}, "its Claude has ended")
	})
}

func TestWindow_ATaskThatWaitsShowsItsWorkWhileATurnRuns(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindStage, Text: "writes it", Context: store.StageImplementing})
		time.Sleep(time.Second)
		b.reports(task, store.Report{Kind: store.KindStage, Text: "the nightly run", Context: store.StageWaiting})
		shown := func() []string {
			r := b.aRow(task)
			return []string{r.State, r.Stage, r.Line}
		}
		waits := []string{store.StageWaiting, store.StageImplementing, "the nightly run"}
		assert.Equal(t, waits, shown(), "the turn that reported it")
		b.ends(task, "")
		b.aRuns(task)
		assert.Equal(t, waits, shown())
		time.Sleep(time.Minute)
		b.works(task)
		assert.Equal(t, []string{store.StageImplementing, store.StageImplementing, ""}, shown())
		b.aTurn(task).Noticed = true
		assert.Equal(t, waits, shown(), "a turn that a note started")
		b.ends(task, "")
		b.aRuns(task)
		assert.Equal(t, waits, shown())
	})
}

func TestWindow_ATurnWhoseStartIsOutOfSightIsReadFurtherBackForAWait(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindStage, Text: "the nightly run", Context: store.StageWaiting})
		looks := 0
		full := agents.Turn{State: agents.Ended, Started: b.live.Now() - 5, Ended: b.live.Now()}
		b.aReads(func(conversation string, typed bool) (agents.Turn, error) {
			if conversation != b.claudes[task.Pane] {
				return b.turnOf(conversation, typed)
			}
			if !typed {
				return agents.Turn{State: agents.Ended, Ended: b.live.Now(), Since: b.live.Now()}, nil
			}
			looks++
			return full, nil
		})
		b.aRuns(task)
		assert.Equal(t, store.StageWaiting, b.aRow(task).State)
		assert.NotZero(t, looks)
	})
}

func TestWindow_AFailureInOneRowLeavesTheOthers(t *testing.T) {
	inWindow(t, func(b *bench) {
		first, second := b.task("fix the lexer"), b.task("fix the parser")
		b.aReads(func(conversation string, typed bool) (agents.Turn, error) {
			if conversation == b.claudes[first.Pane] {
				return agents.Turn{}, errors.New("no such permission")
			}
			return b.turnOf(conversation, typed)
		})
		require.NoError(t, b.refresh(b.ctx()))
		assert.Equal(t, rows.Unknown, b.rowAt(first.ID).State)
		assert.Contains(t, b.rowAt(first.ID).Line, "no such permission")
		assert.Equal(t, rows.Working, b.rowAt(second.ID).State)
	})
}

func TestWindow_WhatALogShowsOutlivesIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		turn := b.aTurn(task)
		turn.Reply, turn.PRs = "it is ready", []string{"https://github.com/owner/app/pull/8", "https://github.com/owner/app/pull/9"}
		b.round()
		turn.Reply, turn.PRs = "", []string{"https://github.com/owner/app/pull/7"}
		b.round()
		now := b.aTask(task.ID)
		assert.Equal(t, "it is ready", now.Reply)
		assert.Equal(t, "https://github.com/owner/app/pull/7 https://github.com/owner/app/pull/8 https://github.com/owner/app/pull/9", now.PRs)
	})
}
