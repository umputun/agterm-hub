package board

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/autopilot"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// eDoes runs a command on tasks and gives the reasons of those it was refused for.
func eDoes(b *bench, name string, tasks ...int64) map[int64]string {
	b.t.Helper()
	res := map[int64]string{}
	for _, r := range b.Control(b.ctx(), Control{Name: name, Tasks: tasks, For: "4h", Front: true}) {
		res[r.Task] = r.Error
	}
	return res
}

func TestWindow_ControlSaysWhyATaskDoesNotFit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		task    func(b *bench) int64
		refused map[string]error
		done    string
		open    bool
	}{
		{"hidden", func(b *bench) int64 { return b.aAdded("PR 5", true).ID }, map[string]error{CtlSnooze: errHidden, CtlUnsnooze: errHidden,
			CtlPause: errHidden, CtlContinue: errHidden, CtlStop: errHidden, CtlRemove: errHidden, CtlFlag: errHidden, CtlUnflag: errHidden, CtlShow: errHidden}, "", true},
		{"no session yet", func(b *bench) int64 { return cAssigned(b, "fix the lexer") }, map[string]error{CtlPause: errNotBegun, CtlStop: errNotBegun,
			CtlRemove: errNotBegun, CtlSnooze: errNotBegun, CtlFlag: errNotBegun}, "", false},
		{"not begun", func(b *bench) int64 { cMute(b); return cGiven(b, "fix the lexer").ID }, map[string]error{CtlPause: errNotBegun,
			CtlStop: errNotBegun, CtlRemove: errNotBegun, CtlSnooze: errNotBegun, CtlContinue: errWorksAlready}, "", true},
		{"just continued", func(b *bench) int64 {
			task := cPaused(b, "fix the lexer")
			require.Empty(b.t, eDoes(b, CtlContinue, task.ID))
			return task.ID
		}, map[string]error{CtlPause: errNotBegun, CtlStop: errNotBegun, CtlRemove: errNotBegun, CtlSnooze: errNotBegun, CtlContinue: errWorksAlready}, "", true},
		{"never opened", func(b *bench) int64 {
			b.sessions.OpenFunc = func(context.Context, sessions.Opening) (sessions.Opened, error) {
				return sessions.Opened{}, errors.New("no room")
			}
			id := cAssigned(b, "fix the lexer")
			cPass(b, 5)
			return id
		}, map[string]error{CtlPause: errNoSession, CtlStop: errNoSession, CtlSnooze: errNoSnooze, CtlFlag: errNoFlag}, CtlRemove, false},
		{"at work", func(b *bench) int64 { return b.task("fix the lexer").ID }, map[string]error{CtlRemove: errStopFirst, CtlContinue: errWorksAlready}, CtlStop, false},
		{"paused", func(b *bench) int64 { return cPaused(b, "fix the lexer").ID }, map[string]error{CtlPause: errPaused, CtlStop: errPausedStop,
			CtlSnooze: errNoSnooze}, CtlRemove, false},
		{"stopped", func(b *bench) int64 {
			task := b.task("fix the lexer")
			require.Empty(b.t, eDoes(b, CtlStop, task.ID))
			return task.ID
		}, map[string]error{CtlPause: errStopped, CtlStop: errStopped, CtlSnooze: errNoSnooze}, CtlContinue, false},
		{"session closed", func(b *bench) int64 {
			task := b.task("fix the lexer")
			b.aCloses(task)
			b.round()
			return task.ID
		}, map[string]error{CtlPause: errNoSession, CtlStop: errNoSession}, CtlContinue, false},
		{"finished", func(b *bench) int64 { return b.bGone("fix the lexer", "done").ID }, map[string]error{CtlPause: errFinished, CtlStop: errFinished,
			CtlContinue: errFinished}, CtlRemove, false},
		{"filed", func(b *bench) int64 {
			task := b.bGone("fix the lexer", "done")
			require.Empty(b.t, eDoes(b, CtlRemove, task.ID))
			return task.ID
		}, map[string]error{CtlPause: errFiled, CtlStop: errFiled, CtlRemove: errFiled, CtlSnooze: errFiled, CtlContinue: errFiled, CtlFlag: errFiled,
			CtlUnsnooze: errFiled}, "", false},
		{"dropped", func(b *bench) int64 {
			task := cPaused(b, "fix the lexer")
			require.Empty(b.t, eDoes(b, CtlRemove, task.ID))
			return task.ID
		}, map[string]error{CtlStop: errNotListed, CtlRemove: errNotListed, CtlContinue: errNotListed, CtlUnsnooze: errNotListed}, "", false},
		{"a log that cannot be read", func(b *bench) int64 {
			task := b.task("fix the lexer")
			b.aReads(func(string, bool) (agents.Turn, error) { return agents.Turn{}, errors.New("no log") })
			require.NoError(b.t, b.refresh(b.ctx()))
			return task.ID
		}, map[string]error{CtlPause: errUnread, CtlStop: errUnread, CtlRemove: errUnread, CtlContinue: errUnread, CtlSnooze: errUnread}, "", true},
		{"an agent that does not start", func(b *bench) int64 {
			b.aOpens("claude")
			b.prompts = map[string]screen.Prompt{}
			task := b.aGives("fix the lexer")
			b.after(31 * time.Second)
			return task.ID
		}, map[string]error{CtlPause: errNoSession, CtlStop: errNoSession}, "", true},
		{"no hook told of its session", func(b *bench) int64 {
			task := b.task("fix the lexer")
			b.talks[task.Pane] = ""
			b.round()
			return task.ID
		}, map[string]error{CtlPause: errUnheard, CtlStop: errUnheard, CtlRemove: errUnheard, CtlContinue: errUnheard}, "", true},
		{"a session that was added", func(b *bench) int64 { return b.aAdded("PR 5", false).ID }, map[string]error{CtlPause: errNotToClose,
			CtlStop: errNotToClose, CtlContinue: errWorksAlready}, CtlRemove, true},
		{"an added session that closed", func(b *bench) int64 {
			task := b.aAdded("PR 5", false)
			b.aCloses(task)
			b.round()
			return task.ID
		}, map[string]error{CtlPause: errAddedGone, CtlStop: errAddedGone, CtlContinue: errNotFromHere}, CtlRemove, false},
		{"a session that was handed over", func(b *bench) int64 {
			task, yes := b.aAdded("PR 5", false), true
			require.NoError(b.t, b.Store.ChangeTask(b.ctx(), task.ID, store.Change{Opened: &yes}))
			b.round()
			return task.ID
		}, map[string]error{CtlRemove: errStopFirst}, CtlStop, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				id := tt.task(b)
				session := b.aTask(id).Session
				for name, why := range tt.refused {
					assert.Equal(t, map[int64]string{id: why.Error()}, eDoes(b, name, id), name)
				}
				if tt.done != "" {
					assert.Empty(t, eDoes(b, tt.done, id), tt.done)
				}
				if session != "" {
					assert.Equal(t, tt.open, cOpen(b, session))
				}
			})
		})
	}
}

func TestWindow_ControlGoesOnBesideARefusedTaskWithOneRound(t *testing.T) {
	inWindow(t, func(b *bench) {
		one, added, two := b.task("one"), b.aAdded("PR 5", false), b.task("two")
		rounds := len(b.forges.SettleCalls())
		assert.Equal(t, map[int64]string{added.ID: errNotToClose.Error(), 99: errNotListed.Error()}, eDoes(b, CtlStop, one.ID, added.ID, 99, two.ID))
		assert.Equal(t, []bool{false, true, false}, []bool{cOpen(b, one.Session), cOpen(b, added.Session), cOpen(b, two.Session)})
		assert.Len(t, b.forges.SettleCalls(), rounds+1)

		done := b.bGone("three", "done")
		assert.Empty(t, eDoes(b, CtlRemove, one.ID, done.ID, added.ID))
		assert.True(t, cOpen(b, added.Session), "its session is not the hub's to close")
		assert.Len(t, b.shows(StateQuery{}).Tasks, 1)
	})
}

func TestWindow_ControlSnoozesAndFlagsTheSession(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.Now = func() time.Time { return time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) }
		task := b.task("fix the lexer")
		for _, tt := range []struct {
			name             string
			snoozed, flagged bool
		}{{CtlSnooze, true, false}, {CtlFlag, true, true}, {CtlUnsnooze, false, true}, {CtlUnsnooze, false, true}, {CtlUnflag, false, false}} {
			require.Empty(t, eDoes(b, tt.name, task.ID), tt.name)
			s, _ := b.app.Session(task.Session)
			assert.Equal(t, []bool{tt.snoozed, tt.flagged}, []bool{b.TaskInfos()[0].Snoozed > 0, s.Flagged}, tt.name)
		}
	})
}

func TestWindow_ControlShowsATaskOnThePage(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) {
			s.Selected, s.Overlays = false, []agtermtest.Overlay{{ID: "PAGE", Pane: left, Kind: "url"}}
		})
		b.app.Select(b.home)
		res := b.Control(b.ctx(), Control{Name: CtlShow, Tasks: []int64{task.ID}})
		assert.Equal(t, []Refusal{{Task: task.ID, Error: errNotInFront.Error()}}, res)
		assert.Equal(t, b.home, cSelected(b))
	})
}

func TestWindow_TaskInfosAreWhatThePageLists(t *testing.T) {
	inWindow(t, func(b *bench) {
		assert.Equal(t, []TaskInfo{}, b.TaskInfos())
		task := b.task("fix PR 5")
		b.reports(task, store.Report{Kind: store.KindStage, Text: "the lexer", Context: store.StageImplementing})
		b.aAdded("PR 6", true)
		filed := b.bGone("older", "done")
		require.Empty(t, eDoes(b, CtlRemove, filed.ID))
		now := b.aTask(task.ID)
		infos := b.TaskInfos()
		require.Len(t, infos, 2)
		assert.Equal(t, TaskInfo{Task: task.ID, Title: "fix PR 5", Project: b.project, Window: b.id, State: "working", Stage: store.StageImplementing,
			Line: "the lexer", Link: infos[0].Link, Created: now.Created, Reported: now.Reported}, infos[0])
		assert.Equal(t, []any{filed.ID, "done", ""}, []any{infos[1].Task, infos[1].State, infos[1].Stage})
	})
}

func TestWindow_TaskDetailsHaveTheQuestionThePlanAndTheResult(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		details := func() TaskDetails {
			res, err := b.TaskDetails(b.ctx(), task.ID)
			require.NoError(t, err)
			return res
		}
		data, err := json.Marshal(details())
		require.NoError(t, err)
		assert.Contains(t, string(data), `"hidden":false,"question":null,"steps":[],"steps_done":0,"result":""}`)

		id := cAsks(b, task, "Merge it?", "Yes", "No")
		b.round()
		assert.Equal(t, &QuestionInfo{ID: id, Text: "Merge it?", Answers: []string{"Yes", "No"}}, details().Question)
		cDialog(b, task, cQuestion("Red?", "Yes"))
		b.round()
		assert.Equal(t, []any{"needs", (*QuestionInfo)(nil)}, []any{details().State, details().Question}, "a dialog comes before it")

		b.aCloses(task)
		b.round()
		assert.Equal(t, []any{"stopped", (*QuestionInfo)(nil)}, []any{details().State, details().Question}, "no session takes an answer")
		require.Empty(t, eDoes(b, CtlRemove, task.ID))
		assert.Equal(t, []any{"stopped", (*QuestionInfo)(nil)}, []any{details().State, details().Question}, "nothing waits for an answer any more")

		task = b.task("fix the parser")
		cAsks(b, task, "Merge it?", "Yes", "No")
		b.round()
		require.Empty(t, eDoes(b, CtlPause, task.ID))
		assert.Equal(t, []any{"paused", (*QuestionInfo)(nil)}, []any{details().State, details().Question})

		task = b.bGone("write the docs", "all done")
		assert.Equal(t, []any{"done", "all done"}, []any{details().State, details().Result})
		task = b.aAdded("PR 6", true)
		assert.True(t, details().Hidden)
	})
}

func TestRow_PublicState(t *testing.T) {
	tests := []struct {
		row  Row
		want string
	}{
		{Row{State: rowAssigning}, "starting"},
		{Row{State: store.StageOpening}, "starting"},
		{Row{State: rowWorking}, "working"},
		{Row{State: store.StageReviewing}, "working"},
		{Row{State: store.StageWaiting}, "waiting"},
		{Row{State: rowNeeds}, "needs"},
		{Row{State: rowNeeds, Need: 5, Answered: true}, "working"},
		{Row{State: rowNeeds, Answered: true}, "needs"},
		{Row{State: rowNeeds, Aside: true}, "waiting"},
		{Row{State: rowNeeds, Aside: true, Answered: true}, "waiting"},
		{Row{State: store.StagePaused}, "paused"},
		{Row{State: store.StageStopped}, "stopped"},
		{Row{State: store.StageHalted}, "stopped"},
		{Row{State: rowCompleted, Result: 5}, "done"},
		{Row{State: store.StageFinalizing, Result: 5}, "done"},
		{Row{State: store.StageMoved, Result: 5, Moved: true}, "moved"},
		{Row{State: rowUnknown}, "unknown"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, tt.row.publicState(), tt.row.State)
	}
}

// eSends has a program send a text to a task and gives the reason of a refusal.
func eSends(b *bench, task int64, text string) string {
	b.t.Helper()
	if err := b.SendText(b.ctx(), task, text); err != nil {
		return err.Error()
	}
	return ""
}

// eOpens is a task of a program before anything was done for it.
func eOpens(b *bench, title, text string) int64 {
	b.t.Helper()
	id, err := b.OpenTask(b.ctx(), NewTask{Project: b.project, Title: title, Text: text})
	require.NoError(b.t, err)
	return id
}

func TestWindow_AProgramOpensATask(t *testing.T) {
	inWindow(t, func(b *bench) {
		for why, n := range map[string]NewTask{
			ErrNoProject.Error(): {Project: "/nowhere", Title: "fix it", Text: "fix it"},
			"TITLE":              {Project: b.project, Title: "fix “it”", Text: "fix it"},
			"8000":               {Project: b.project, Title: "fix it", Text: strings.Repeat("x", sayMax+1)},
			"A text of 1 to":     {Project: b.project, Title: "fix it", Text: " \n"},
		} {
			_, err := b.OpenTask(b.ctx(), n)
			require.ErrorContains(t, err, why)
		}
		id := eOpens(b, "PR #5", "/release it, see https://github.com/owner/app/pull/5")
		b.round()
		b.round()
		task := cTask(b, id)
		row := b.rowAt(id)
		assert.Equal(t, []any{-1, rowAssigning, []Unsent{}}, []any{task.Pilot, row.State, row.Unsent})
		assert.Contains(t, row.Link, "owner/app/pull/5")
		assert.Equal(t, []string{"/release it, see https://github.com/owner/app/pull/5"}, b.takes(task))
		b.works(task)
		b.round()
		assert.Equal(t, rowWorking, b.rowAt(id).State)
		assert.Contains(t, b.says(task, "history"), "A program, not the user, ")
		assert.NotContains(t, b.says(task, "history"), "The user, ")

		require.Empty(t, eSends(b, id, "and https://github.com/owner/app/pull/6"))
		b.round()
		row = b.rowAt(id)
		assert.Equal(t, []bool{true, true}, []bool{row.Sending, row.Program})
		assert.Equal(t, []int64{id, 0}, []int64{b.aWorksOn("5", 0), b.aWorksOn("6", 0)})
		b.takes(task)
		b.says(task, "finish", "fixed")
		b.round()
		b.round()
		assert.Equal(t, "a program", factsOf(cTask(b, id), store.Entry{}, b.bLines(id), nil).Origin)
	})
}

func TestWindow_ATaskOfAProgramIsForTheAgentOfTheSettings(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.WorkerAgent = "robot"
		task := cTask(b, eOpens(b, "fix the lexer", "fix it"))
		assert.Equal(t, "robot", task.Agent)
		assert.Contains(t, b.bLines(task.ID)[0].Context, "--caller robot")
	})
}

func TestWindow_ATextOfAProgramGoesOnlyWhereASessionReadsIt(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		task func(b *bench) int64
		want error
	}{
		"at work":        {func(b *bench) int64 { return b.task("fix the lexer").ID }, nil},
		"no session yet": {func(b *bench) int64 { return cAssigned(b, "fix the lexer") }, nil},
		"hidden":         {func(b *bench) int64 { return b.aAdded("PR 5", true).ID }, errHidden},
		"paused":         {func(b *bench) int64 { return cPaused(b, "fix the lexer").ID }, errPausedText},
		"stopped": {func(b *bench) int64 {
			task := b.task("fix the lexer")
			require.Empty(b.t, eDoes(b, CtlStop, task.ID)[task.ID])
			return task.ID
		}, errStoppedText},
		"finished": {func(b *bench) int64 { return b.bFinished("fix the lexer", "done").ID }, errFinishedText},
		"cut off": {func(b *bench) int64 {
			task := b.task("fix the lexer")
			time.Sleep(time.Second)
			b.bStops(task)
			b.round()
			return task.ID
		}, errCutOffText},
		"cut off with a question": {func(b *bench) int64 {
			task := b.task("fix the lexer")
			cAsks(b, task, "Merge it?", "Yes", "No")
			time.Sleep(time.Second)
			b.works(task)
			b.bStops(task)
			b.round()
			details, err := b.TaskDetails(b.ctx(), task.ID)
			require.NoError(b.t, err)
			assert.Equal(b.t, []any{"needs", (*QuestionInfo)(nil)}, []any{details.State, details.Question})
			return task.ID
		}, errCutOffText},
		"closed": {func(b *bench) int64 {
			task := b.task("fix the lexer")
			b.aCloses(task)
			return task.ID
		}, errNoSession},
		"of no list": {func(*bench) int64 { return 99 }, errNotListed},
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				id := tt.task(b)
				got := eSends(b, id, "and the docs")
				sent := b.bNewest(store.Filter{Authors: []string{store.AuthorProgram}})
				if tt.want != nil {
					assert.Equal(t, tt.want.Error(), got)
					assert.Zero(t, sent.ID)
					return
				}
				require.Empty(t, got)
				assert.Equal(t, []any{id, store.StateOpen}, []any{sent.Task, sent.State})
			})
		})
	}
}

func TestWindow_ATextOfAProgramWaitsForATaskThatGoesOn(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cPaused(b, "fix the lexer")
		cReopens(b, "")
		require.Empty(t, eDoes(b, CtlContinue, task.ID))
		require.Empty(t, eSends(b, task.ID, "and the docs"))
		b.round()
		b.round()
		b.round()
		assert.Contains(t, b.takes(cTask(b, task.ID)), "and the docs")
	})
}

func TestWindow_ATextOfAProgramThatNobodyReadIsKeptAsThat(t *testing.T) {
	t.Parallel()
	for name, leaves := range map[string]func(b *bench, task store.Task){
		"paused": func(b *bench, task store.Task) {
			require.NoError(b.t, b.StopOne(b.ctx(), cStop(b, task.ID), pickPause))
		},
		"closed": func(b *bench, task store.Task) { b.aCloses(task) },
		"started again": func(b *bench, task store.Task) {
			b.aCloses(task)
			b.round()
			require.NoError(b.t, b.StartAgain(b.ctx(), task.ID))
		},
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				require.Empty(t, eSends(b, task.ID, "and the docs"))
				leaves(b, task)
				b.round()
				b.round()
				line := b.bNewest(store.Filter{Authors: []string{store.AuthorProgram}})
				assert.Equal(t, store.StateFailed, line.State)
				row := b.rowAt(task.ID)
				assert.Equal(t, []any{false, []Unsent{}}, []any{row.Program, row.Unsent})
				_, err := b.TakeBack(b.ctx(), line.ID, false)
				require.Error(t, err)
			})
		})
	}
}

func TestWindow_ATaskOfAProgramThatNeverStartedKeepsItsFirstText(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.aOpens("zsh")
		id := eOpens(b, "fix the lexer", "fix it")
		b.round()
		require.Empty(t, eSends(b, id, "and the docs"))
		b.after(time.Minute)
		b.round()
		assert.Equal(t, whyUnstarted, b.rowAt(id).Why)
		failed := b.bNewest(store.Filter{Tasks: []int64{id}, States: []string{store.StateFailed}})
		assert.Equal(t, []string{"and the docs", store.ReasonUnstarted}, []string{failed.Text, failed.Reason})
		assert.Equal(t, errNoSession.Error(), eSends(b, id, "once more"))

		b.sessions.OpenFunc = b.open
		require.Empty(t, eDoes(b, CtlContinue, id)[id])
		b.round()
		b.round()
		mail := b.bMail(cTask(b, id).Session)
		require.Len(t, mail, 1)
		assert.Equal(t, []string{store.MailProgram, "fix it"}, []string{mail[0].Kind, mail[0].Text})
	})
}

func TestWindow_StartAgainSaysWhatAProgramSent(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.Empty(t, eSends(b, task.ID, "merge it"))
		require.Equal(t, []string{"merge it"}, b.takes(task))
		b.aCloses(task)
		b.round()
		require.NoError(t, b.StartAgain(b.ctx(), task.ID))
		b.round()
		mail := cMail(b, store.MailUser)
		require.Len(t, mail, 1)
		assert.Contains(t, mail[0].Brief, "\n\n"+words.LaterProgram+"\n> merge it\n\nthe brief")
		assert.NotContains(t, mail[0].Brief, words.Later)
	})
}

func TestWindow_ATurnBeforeTheTextOfAProgramIsKept(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindStage, Text: "reads", Context: store.StageAnalyzing})
		time.Sleep(time.Second)
		b.ends(task, "Delete the branch?")
		require.Empty(t, eSends(b, task.ID, "and the docs"))
		b.round()
		assert.Equal(t, []string{"Delete the branch?"}, b.aLines(task.ID, store.KindTurn))

		b.takes(task)
		b.works(task)
		time.Sleep(time.Second)
		b.ends(task, "Which docs?")
		b.round()
		assert.Equal(t, []string{"Delete the branch?", "Delete the branch?\n\nWhich docs?"}, b.aLines(task.ID, store.KindTurn))
		told := b.takes(b.supervisor())
		require.NotEmpty(t, told)
		assert.Contains(t, told[len(told)-1], "What a program, not the user, sent there last:\n\n> and the docs")
	})
}

// eAnswers has a program answer a question and gives the reason of a refusal.
func eAnswers(b *bench, task, question int64, text string) string {
	b.t.Helper()
	if err := b.AnswerNeed(b.ctx(), ProgramAnswer{Task: task, Question: question, Text: text}); err != nil {
		return err.Error()
	}
	return ""
}

func TestWindow_AProgramAnswersTheQuestionThatWaits(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		asked := cAsks(b, task, "Merge it?", "Yes (Recommended)", "No")
		require.Equal(t, string(autopilot.Running), cClock(b, task.ID))
		assert.Equal(t, errOtherAsk.Error(), eAnswers(b, task.ID, asked-1, "yes"))
		require.Equal(t, string(autopilot.Running), cClock(b, task.ID), "a refused answer leaves the clock")

		require.Empty(t, eAnswers(b, task.ID, asked, "not yet"))
		row := b.rowAt(task.ID)
		assert.Equal(t, []any{true, true, ""}, []any{row.Answered, row.Program, cClock(b, task.ID)})
		cPass(b, 15)
		assert.Empty(t, cAnswers(b, task.ID))
		assert.Equal(t, "An answer to it is on its way already", eAnswers(b, task.ID, asked, "yes"))
		assert.Equal(t, []string{"not yet"}, b.takes(task))
		b.works(task)
		b.round()
		assert.Equal(t, rowWorking, b.rowAt(task.ID).State)
		assert.Equal(t, errOtherAsk.Error(), eAnswers(b, task.ID, asked, "yes"))

		cAsks(b, task, "And now?", "Yes (Recommended)", "No")
		assert.Equal(t, 1, cTask(b, task.ID).Pilot)
		cOver(b, task.ID)
		assert.Len(t, cAnswers(b, task.ID), 1, "autopilot has the next question")
	})
}

func TestWindow_AProgramAnswersNothingElse(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		before func(b *bench, task store.Task)
		want   error
	}{
		"a dialog comes first": {func(b *bench, task store.Task) { cDialog(b, task, cQuestion("Red?", "Yes")) }, errOthersFirst},
		"a review comes first": {func(b *bench, task store.Task) { cReview(b, task, agtermtest.Review{Cards: []agtermtest.Card{cYes}}) }, errOthersFirst},
		"paused":               {func(b *bench, task store.Task) { require.Empty(b.t, eDoes(b, CtlPause, task.ID)[task.ID]) }, errPausedText},
		"closed":               {func(b *bench, task store.Task) { b.aCloses(task) }, errNoSession},
		"answered there": {func(b *bench, task store.Task) {
			time.Sleep(time.Second)
			b.works(task)
			b.aTurn(task).Typed = []agents.Text{{Text: "no", At: b.now()}}
		}, errOtherAsk},
		"starting again": {func(b *bench, task store.Task) {
			require.Empty(b.t, eDoes(b, CtlPause, task.ID)[task.ID])
			cMute(b)
			require.Empty(b.t, eDoes(b, CtlContinue, task.ID)[task.ID])
			require.Equal(b.t, rowAssigning, b.rowAt(task.ID).State)
		}, errNotBegun},
	} {
		t.Run(name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				asked := cAsks(b, task, "Merge it?", "Yes", "No")
				tt.before(b, task)
				assert.Equal(t, tt.want.Error(), eAnswers(b, task.ID, asked, "yes"))
				assert.Zero(t, b.bNewest(store.Filter{Authors: []string{store.AuthorProgram}}).ID)
			})
		})
	}
	t.Run("autopilot was first", func(t *testing.T) {
		inWindow(t, func(b *bench) {
			task := cFlown(b)
			asked := cAsks(b, task, "Merge it?", "Yes (Recommended)", "No")
			cOver(b, task.ID)
			require.Len(t, cAnswers(b, task.ID), 1)
			require.NotEmpty(t, eAnswers(b, task.ID, asked, "no"))
			assert.Zero(t, b.bNewest(store.Filter{Authors: []string{store.AuthorProgram}}).ID)
		})
	})
}

func TestWindow_AProgramAnswersOnlyWhatTheSessionAskedWithNeed(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.ends(task, "ok")
		b.round()
		require.NoError(t, b.Store.AskAgain(b.ctx(), cTask(b, task.ID), "Push it?", b.now()))
		b.round()
		asked := cTask(b, task.ID).Need
		require.NotZero(t, asked)
		details, err := b.TaskDetails(b.ctx(), task.ID)
		require.NoError(t, err)
		assert.Equal(t, []any{"needs", (*QuestionInfo)(nil)}, []any{details.State, details.Question})
		assert.Equal(t, errUsersAlone.Error(), eAnswers(b, task.ID, asked, "yes"))
	})
}

func TestWindow_AProgramDoesNotAnswerOnceTheSessionSaidMore(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		asked := cAsks(b, task, "Merge it?", "Yes", "No")
		time.Sleep(time.Second)
		require.Empty(t, eSends(b, task.ID, "and the docs"))
		b.takes(task)
		b.works(task)
		b.round()
		time.Sleep(time.Second)
		b.ends(task, "Which docs?")
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.ActivePanes = []string{left} })
		assert.Equal(t, errSaidMore.Error(), eAnswers(b, task.ID, asked, "yes"))
		turn := b.bNewest(store.Filter{Kinds: []string{store.KindTurn}})
		assert.Equal(t, []any{"Which docs?", store.StateOpen}, []any{turn.Text, turn.State}, "it is on the page at the first try")
	})
}

func TestWindow_UnsnoozeLeavesTheNextTaskOfTheSessionAlone(t *testing.T) {
	inWindow(t, func(b *bench) {
		done := b.aAdded("PR 5", false)
		b.reports(done, store.Report{Kind: store.KindResult, Text: "done"})
		next := b.aJoins(done.Session, done.Title, false)
		b.works(next)
		b.round()
		cSnooze(b, next.ID)
		b.round()
		require.NotZero(t, b.rowAt(next.ID).Snoozed)
		assert.Empty(t, eDoes(b, CtlUnsnooze, done.ID)[done.ID])
		assert.NotZero(t, b.rowAt(next.ID).Snoozed)
	})
}
