package board

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

// aRow is a task on the page after a round.
func (b *bench) aRow(t store.Task) *Row {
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
		assert.Equal(t, []any{rowNeeds, "commit it?", "", asked, true, true}, []any{r.State, r.Line, r.Dialog, r.Need, r.New, r.Free})
		b.reports(task, store.Report{Kind: store.KindStage, Text: "goes on", Context: store.StageReviewing})
		assert.Equal(t, "commit it?", b.aRow(task).Line, "a question stays through the progress after it")

		require.NoError(t, b.Store.Answered(b.ctx(), task.ID, asked))
		assert.Equal(t, store.StageReviewing, b.aRow(task).State)
		b.aFinishes(task, store.Report{Text: "committed"})
		b.round()
		r = b.aRow(task)
		assert.Equal(t, []any{rowCompleted, "committed"}, []any{r.State, r.Line}, r.Kept)
	})
}

func TestWindow_ADialogInTheSessionNeedsTheUser(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		blocked := func(slot string) {
			b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = statusBlocked, slot })
		}
		shown := func() []any {
			r := b.aRow(task)
			return []any{r.State, r.Dialog, r.Prompt, r.Line}
		}
		b.aAsks(task, "Which size?", "Which color?")
		assert.Equal(t, []any{rowNeeds, left, "q", "Which size? · Which color?"}, shown())

		b.aTurn(task).Ask = nil
		blocked(right)
		assert.Equal(t, []any{rowNeeds, right, "", "Its other agent waits for you"}, shown())

		blocked(left)
		b.aTurn(task).Calls = []transcript.Call{{ID: "c", Name: "Bash", Input: map[string]any{"command": "make install"}}}
		assert.Equal(t, []any{rowNeeds, left, "c", "It wants to run: make install"}, shown())

		b.aTurn(task).Calls = append(b.aTurn(task).Calls, transcript.Call{ID: "d", Name: "Read"})
		assert.Equal(t, []any{rowNeeds, left, "", screen.PermissionLine}, shown(), "nobody knows which of two calls asks")

		b.prompts[task.Pane] = screen.Prompt{Keys: &screen.Keys{Key: "k", Ask: "Turn it on?"}}
		assert.Equal(t, []any{rowNeeds, left, "k", "Turn it on?"}, shown())

		b.aRuns(task)
		assert.Equal(t, rowWorking, b.aRow(task).State)
		b.dialogs.UnsaidFunc = func(context.Context, screen.Status) bool { return true }
		assert.Equal(t, []any{rowNeeds, left, "k", "Turn it on?"}, shown(), "a prompt that no hook tells of")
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
		waits := []any{rowNeeds, true, "A panel open in its session waits for you"}

		b.aSession(task, func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{ID: "O1"}} })
		b.Window = New(b.Params)
		assert.Equal(t, works, shown(), "it can be gone in a moment, also right after the server started")
		time.Sleep(6 * time.Second)
		b.aTurn(task).Calls = []transcript.Call{{ID: "c", Name: "Bash", Input: map[string]any{"command": "./copy-key"}}}
		assert.Equal(t, waits, shown())
		assert.Equal(t, statusBlocked, b.aLight())

		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane, s.ActivePanes = statusBlocked, left, nil })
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
				s.Status, s.StatusPane = statusBlocked, pane
			})
		}
		asks(right, left)
		b.round()
		time.Sleep(6 * time.Second)
		assert.Equal(t, []any{false, left}, shown())
		asks(left, left)
		assert.Equal(t, []any{true, ""}, shown(), "the panel lies over the prompt")
		asks(left, right)
		assert.Equal(t, []any{false, right}, shown())
	})
}

func TestWindow_APageOverABlockedSessionNeedsTheUser(t *testing.T) {
	// the row took the script that waited for an answer on its page for a permission prompt
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cSplit(b, task)
		shown := func() []any {
			r := b.aRow(task)
			return []any{r.State, r.Panel, r.Dialog, r.Prompt, r.Line}
		}
		over := func(page, asks string) {
			b.aSession(task, func(s *agtermtest.Session) {
				s.Overlays = []agtermtest.Overlay{{ID: "O1", Pane: page, Kind: "url", Source: "file:///tmp/plan/page.html"}}
				s.Status, s.StatusPane = statusBlocked, asks
			})
		}
		waits := []any{rowNeeds, true, "", "", "A page open in its session waits for you"}
		permission := []any{rowNeeds, false, left, "", screen.PermissionLine}

		over("", left)
		assert.Equal(t, waits, shown())
		b.aTurn(task).Calls = []transcript.Call{{ID: "c", Name: "Bash", Input: map[string]any{"command": "./ask plan.md"}}}
		assert.Equal(t, waits, shown(), "the command that opened it still runs")
		b.aTurn(task).Calls = nil
		over(right, right)
		assert.Equal(t, waits, shown())
		over(right, left)
		assert.Equal(t, waits, shown(), "a script can open its page over the other pane")

		asks := left
		b.dialogs.AsksFunc = func(_ context.Context, p screen.Pane) bool { return p.Slot == asks }
		assert.Equal(t, permission, shown(), "a prompt is on the screen beside the page")
		over("", left)
		assert.Equal(t, permission, shown(), "a prompt is on the screen under the page")
		asks = right
		over("", right)
		assert.Equal(t, []any{rowNeeds, false, right, "", "Its other agent waits for you"}, shown())
		b.dialogs.AsksFunc = func(context.Context, screen.Pane) bool { return false }

		b.aAsks(task, "Which size?")
		assert.Equal(t, []any{rowNeeds, false, left, "q", "Which size?"}, shown(), "the question can be answered here")
		b.aTurn(task).Ask = nil

		b.ends(task, "answer on the page")
		over("", left)
		assert.Equal(t, waits, shown(), "a script in the background still waits")
		require.NoError(t, b.bSend(b.bDraft(task.ID, "is it stuck?")))
		b.aTurn(task).State = transcript.Running
		b.aNeeds(task, "commit it?")
		assert.Equal(t, waits, shown())
		require.ErrorIs(t, b.bSend(b.bDraft(task.ID, "yes")), errWaitsThere)

		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = "", "" })
		assert.Equal(t, "commit it?", b.aRow(task).Line, "a page that nobody waits for is only there to read")
	})
}

func TestWindow_ATextGoesToATaskUnderAPanel(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: left, Kind: "document", Title: "Plan", Later: b.now()})
		b.aSession(task, func(s *agtermtest.Session) {
			s.Overlays = append(s.Overlays, agtermtest.Overlay{ID: "O1"})
			s.Status, s.StatusPane = statusBlocked, left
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
		b.app.AddReview(agtermtest.Review{Session: task.Session, Pane: left, Kind: "document", Title: "Plan", Later: b.now()})
		assert.True(t, b.aRow(task).Panel, "a review put aside waits for nobody")
		b.aAsks(task, "Which size?")
		r := b.aRow(task)
		assert.Equal(t, []any{false, left, "Which size?"}, []any{r.Panel, r.Dialog, r.Line})
		b.aTurn(task).Ask = nil
		asked := b.aNeeds(task, "commit it?")
		r = b.aRow(task)
		assert.Equal(t, []any{true, int64(0), asked}, []any{r.Panel, r.Need, r.Question})
		require.ErrorIs(t, b.bSend(b.bDraft(task.ID, "yes")), errPanelOpen)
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
		assert.Equal(t, []any{rowNeeds, right}, []any{r.State, r.Dialog})
	})
}

func TestWindow_APromptThatNoStatusTellsOfShowsBesideTheOtherAgentsOne(t *testing.T) {
	// the status of the other pane kept this one out of sight
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = statusBlocked, right })
		b.dialogs.UnsaidFunc = func(_ context.Context, st screen.Status) bool { return st.Task == task.ID && !st.Blocked }
		r := b.aRow(task)
		assert.Equal(t, []any{rowNeeds, left}, []any{r.State, r.Dialog})

		b.dialogs.MidwayFunc = func(_ context.Context, panes []screen.Pane) (screen.Pane, bool) {
			return panes[1], panes[1].Session == task.Session
		}
		r = b.aRow(task)
		assert.Equal(t, []any{rowNeeds, right}, []any{r.State, r.Dialog}, "that one got a key and is still open")
	})
}

func TestWindow_APromptOfTheOtherAgentIsReadWithItsOwnLog(t *testing.T) {
	// its key was made from the log and the commands of the task's Claude, so the page could not answer it
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) {
			s.Right = &agtermtest.Pane{Foreground: []string{"claude"}}
			s.Status, s.StatusPane = statusBlocked, right
		})
		s, ok := b.app.Session(task.Session)
		require.True(t, ok)
		b.mu.Lock()
		b.logs[s.Right.ID] = "/logs/other.jsonl"
		b.mu.Unlock()
		b.hooks.CommandsFunc = func(conversation string) []screen.Command {
			return []screen.Command{{At: map[string]float64{"other": 7, task.Conversation: 5}[conversation]}}
		}
		var asked screen.Look
		b.dialogs.KeysFunc = func(_ context.Context, look screen.Look) *screen.Keys {
			asked = look
			return &screen.Keys{Key: look.Log}
		}
		r := b.aRow(task)
		assert.Equal(t, []string{right, "/logs/other.jsonl"}, []string{r.Dialog, r.Prompt})
		_, at, err := b.promptOf(b.ctx(), b.aTask(task.ID), b.last.Load().look, right)
		require.NoError(t, err)
		assert.Equal(t, at, asked, "the row and the page look at one prompt")

		b.aSession(task, func(s *agtermtest.Session) { s.Status = statusActive })
		looked := map[string]float64{}
		b.dialogs.LookClearFunc = func(_ context.Context, panes []screen.Pane, newest float64) {
			for _, p := range panes {
				if p.Session == task.Session {
					looked[p.Slot] = newest
				}
			}
		}
		b.round()
		assert.Equal(t, map[string]float64{left: 5, right: 7}, looked)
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
		assert.Equal(t, []any{rowWorking, "", ""}, []any{r.State, r.Dialog, r.Prompt})
		assert.Nil(t, r.Now, "its card shows these words")
		b.drawn = true
		r = b.aRow(task)
		assert.Equal(t, []any{rowNeeds, "q"}, []any{r.State, r.Prompt})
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
		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = statusBlocked, left })
		b.dialogs.LeftOverFunc = func(_ context.Context, st screen.Status) bool {
			assert.True(t, st.Reported)
			return true
		}
		r := b.aRow(task)
		assert.Equal(t, []any{"push it?", ""}, []any{r.Line, r.Dialog})
		b.dialogs.LeftOverFunc = func(context.Context, screen.Status) bool { return false }
		r = b.aRow(task)
		assert.Equal(t, []any{left, int64(0)}, []any{r.Dialog, r.Need}, "a prompt comes before the question")
		assert.NotZero(t, r.Question)
	})
}

// the next command of a session whose permission had timed out was shown as one that waits for the user.
func TestWindow_ASessionThatWentOnAfterItsPromptWaitsForNobody(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.aSession(task, func(s *agtermtest.Session) { s.Status, s.StatusPane = statusBlocked, left })
		b.aTurn(task).Calls = []transcript.Call{{ID: "c", Name: "Bash", Input: map[string]any{"command": "ls"}, At: b.now() + 2}}
		b.aTurn(task).ResultAt = b.now() + 1
		b.dialogs.LeftOverFunc = func(_ context.Context, st screen.Status) bool { return st.WentOn }
		assert.Equal(t, rowNeeds, b.aRow(task).State)
		asked := b.now()
		b.hooks.PromptedFunc = func(string) float64 { return asked }
		assert.Equal(t, rowWorking, b.aRow(task).State)
		b.aSession(task, func(s *agtermtest.Session) { s.StatusPane = "scratch" })
		assert.Equal(t, rowNeeds, b.aRow(task).State, "an agent in another terminal of it asks")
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
		assert.Equal(t, []any{rowNeeds, id, "a draft", false, true}, shown())
		b.app.ChangeReview(id, func(r *agtermtest.Review) { r.Later = b.now() })
		assert.Equal(t, []any{rowNeeds, "", "the draft is open, look at it", false, false}, shown(), "one put aside comes after all else")
		require.NoError(t, b.Store.Answered(b.ctx(), task.ID, b.aTask(task.ID).Need))
		assert.Equal(t, []any{rowNeeds, id, "a draft", true, false}, shown())
		b.app.EndReview(id, false)
		assert.Equal(t, rowWorking, b.aRow(task).State)
	})
}

func TestWindow_ADialogBelongsToTheTaskAtWork(t *testing.T) {
	inWindow(t, func(b *bench) {
		old := b.aAdded("PR #7", false)
		b.aFinishes(old, store.Report{Text: "fixed"})
		b.round()
		task, _, err := b.Store.Join(b.ctx(), store.Joining{About: "PR #8", Task: store.Task{Window: b.id, Session: old.Session, Pane: old.Pane,
			Conversation: old.Conversation, Project: b.project, Title: "PR #8", Source: "flow"}})
		require.NoError(t, err)
		b.works(old)
		b.aAsks(old, "Which size?")
		assert.Equal(t, rowNeeds, b.aRow(task).State)
		assert.Equal(t, []string{rowCompleted, "fixed"}, []string{b.rowAt(old.ID).State, b.rowAt(old.ID).Line})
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
			cut        transcript.Cut
			unanswered []transcript.Question
			line       string
			said       []string
		}{
			"by the user":     {transcript.Interrupted, nil, "Its turn was cut off: interrupted", []string{"Reads it."}},
			"by an error":     {transcript.APIError, nil, "Its turn was cut off: Not logged in · Please run /login", []string{}},
			"with a question": {transcript.Interrupted, []transcript.Question{{Text: "How is it?", Options: []transcript.Option{{Label: "Good"}, {Label: "Bad"}}}}, "Its question was closed without an answer", []string{"Reads it.", "**Question closed without an answer:** How is it?\n\n- Good\n- Bad"}},
		} {
			task := b.task(name)
			time.Sleep(time.Second)
			b.aSays(task, "Reads it.")
			time.Sleep(time.Second)
			turn := b.aTurn(task)
			turn.State, turn.Cut, turn.Ended, turn.Unanswered = transcript.Stopped, tt.cut, b.now(), tt.unanswered
			if tt.cut == transcript.APIError {
				turn.Failure = "Not logged in · Please run /login"
			}
			b.aRests(task)
			b.round()
			r := b.aRow(task)
			assert.Equal(t, []any{store.StageStopped, whyCut, tt.line, false}, []any{r.State, r.Why, r.Line, r.Again}, name)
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
			turn.State, turn.Cut, turn.Ended, turn.Unanswered = transcript.Stopped, transcript.Interrupted, b.now(), []transcript.Question{{Text: "How is it?"}}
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
		b.aTurn(task).Typed = []transcript.Text{{Text: "go", At: b.now()}}
		time.Sleep(time.Second)
		asked := b.aNeeds(task, "merge it?")
		b.ends(task, "merge it?")
		assert.Equal(t, asked, b.aRow(task).Need)

		time.Sleep(time.Minute)
		b.aTurn(task).Typed = append(b.aTurn(task).Typed, transcript.Text{Text: "yes", At: b.now()})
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
		b.logs[other.Pane] = filepath.Join(b.dir, "another.jsonl")
		b.logs[done.Pane] = ""
		b.round()
		shown := func(t store.Task) []any {
			r := b.rowAt(t.ID)
			return []any{r.State, r.Why, r.Line, r.Again, r.There, r.Closed}
		}
		assert.Equal(t, []any{store.StageStopped, whyClosed, "Its session was closed", true, false, false}, shown(closed))
		assert.Equal(t, []any{store.StageStopped, whyConversation, "Its session runs another conversation now", true, true, false}, shown(other))
		assert.Equal(t, []any{store.StageFinalizing, "", "fixed", false, true, false}, shown(done), "it cannot be read right now")
		assert.Equal(t, keptOpen, b.rowAt(done.ID).Kept)
		b.aCloses(done)
		b.round()
		assert.Equal(t, []any{rowCompleted, "", "fixed", false, false, true}, shown(done))
	})
}

func TestWindow_AnOpenSessionNoHookToldOfHasNotEnded(t *testing.T) {
	// it said that another conversation runs there and offered to start the task again, beside the session it had
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.logs[task.Pane] = ""
		b.round()
		r := b.rowAt(task.ID)
		assert.Equal(t, []any{store.StageStopped, whyUnheard, false, true}, []any{r.State, r.Why, r.Again, r.There})
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Left.Foreground, s.Left.Shell = nil, "zsh" })
		b.round()
		r = b.rowAt(task.ID)
		assert.Equal(t, []any{whyConversation, true}, []any{r.Why, r.Again}, "its Claude has ended")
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
		full := transcript.Turn{State: transcript.Ended, Started: b.now() - 5, Ended: b.now()}
		b.aReads(func(path string, look transcript.Look) (transcript.Turn, error) {
			if path != b.logs[task.Pane] {
				return b.turnOf(path, look)
			}
			if !look.Typed {
				return transcript.Turn{State: transcript.Ended, Ended: b.now(), Since: b.now()}, nil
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
		b.aReads(func(path string, look transcript.Look) (transcript.Turn, error) {
			if path == b.logs[first.Pane] {
				return transcript.Turn{}, errors.New("no such permission")
			}
			return b.turnOf(path, look)
		})
		require.NoError(t, b.refresh(b.ctx()))
		assert.Equal(t, rowUnknown, b.rowAt(first.ID).State)
		assert.Contains(t, b.rowAt(first.ID).Line, "no such permission")
		assert.Equal(t, rowWorking, b.rowAt(second.ID).State)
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

func TestPausedLine(t *testing.T) {
	paused := func(reason string) []store.Entry {
		return []store.Entry{{Kind: store.KindPaused, Reason: "an old one"}, {Kind: store.KindPaused, Reason: reason}}
	}
	assert.Equal(t, "writes it", pausedLine(store.Task{Line: "writes it"}, paused("")))
	assert.Equal(t, "No session", pausedLine(store.Task{Line: "writes it"}, paused("No session")))
	assert.Equal(t, "No session. It asks: Merge it?", pausedLine(store.Task{Line: "Merge it?", Need: 3}, paused("No session")))
}

func TestClip(t *testing.T) {
	assert.Equal(t, "ab", clip(" ab ", 2))
	assert.Equal(t, "ä…", clip("ä bc", 3))
	assert.Equal(t, "éb", lastRunes("aéb", 2))
	assert.Len(t, []rune(clip(strings.Repeat("é", 50), 20)), 20)
}
