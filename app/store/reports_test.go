package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_AReportIsAboutTheCallersOwnTask(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("S1")
	e.report(KindStage, "writing tests", StageImplementing)
	now := e.steps(1, 0, "read", "write")
	assert.Equal(t, [2]string{StageImplementing, "writing tests"}, [2]string{now.Stage, now.Line})
	assert.Equal(t, Steps{Done: 1, Items: []string{"read", "write"}}, now.Plan())
	now = e.report(KindNeed, "commit?", "")
	assert.Equal(t, StageImplementing, now.Stage)
	waits, err := e.Waiting(e.ctx(), caller)
	require.NoError(t, err)
	assert.Equal(t, "Question 4 still waits for the user:\n> commit?", waits.StillWaits())
	e.do(e.AnsweredHere(e.ctx(), caller, now.Need))
	_, err = e.Waiting(e.ctx(), caller)
	require.ErrorIs(t, err, ErrNotFound)
	e.steps(2, 0, "read", "write")
	now = e.report(KindResult, "committed", "")
	assert.Zero(t, now.Need)
	assert.NotZero(t, now.Result)
	assert.Equal(t, e.task(task.ID), now)

	told, err := e.Told(e.ctx(), caller)
	require.NoError(t, err)
	assert.Equal(t, e.lines(Filter{Tasks: []int64{task.ID}}), told)
	for _, other := range []Caller{{"W2", "S1", "P1", "C1"}, {"W1", "S1", "P1", "C2"}, {"W1", "S1", "P1", ""}} {
		_, err = e.Report(e.ctx(), other, Report{Kind: KindResult, Text: "x"})
		e.refused(err, "no task")
		_, err = e.Told(e.ctx(), other)
		e.refused(err, "no task")
	}
	_, err = e.Plan(e.ctx(), caller, Steps{Done: 3, Items: []string{"a"}}, 0)
	e.refused(err, "More steps are done than there are")
}

func TestStore_AQuestionWaitsThroughTheProgressAfterIt(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	asked := e.report(KindNeed, "Create it?", `["Yes"]`).Need
	e.report(KindStage, "Fixing the findings", StageReviewing)
	now := e.steps(0, 0, "commit")
	assert.Equal(t, [2]int64{asked, asked}, [2]int64{now.Need, now.Asked})
	assert.Equal(t, [2]string{"Create it?", StageReviewing}, [2]string{now.Line, now.Stage})

	e.do(e.FailMessage(e.ctx(), e.reply(textFor(task.ID, asked, "yes")), "no"))
	assert.Equal(t, asked, e.report(KindStage, "Fixing more", StageReviewing).Need)
	e.mustDeliver(e.reply(textFor(task.ID, asked, "yes")))
	now = e.report(KindStage, "Creating it", StageImplementing)
	assert.Zero(t, now.Need)
	assert.Equal(t, "Creating it", now.Line)
}

func TestStore_AQuestionAnsweredInTheSessionGoesByItsNumber(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	first := e.report(KindNeed, "Create it?", "").Need
	second := e.report(KindNeed, "Push it?", "").Need
	e.refused(e.AnsweredHere(e.ctx(), caller, first), "Question 3 does not wait, so nothing changed. Question 4 still waits for the user:\n> Push it?")
	e.refused(e.AnsweredHere(e.ctx(), caller, 0), "Question 0 does not wait")
	e.refused(e.AnsweredHere(e.ctx(), Caller{"W1", "S1", "P1", "C2"}, second), "no open task")
	assert.Equal(t, second, e.task(task.ID).Need)
	e.do(e.AnsweredHere(e.ctx(), caller, second))
	now := e.task(task.ID)
	assert.Equal(t, [2]int64{0, second}, [2]int64{now.Need, now.Asked})
	assert.Empty(t, now.Line)
	e.report(KindStage, "Pushing it", StageFinalizing)
	e.refused(e.AnsweredHere(e.ctx(), caller, second), "Question 4 does not wait, so nothing changed")
	e.refused(e.AnsweredHere(e.ctx(), caller, 0), "Question 0 does not wait")
	assert.Equal(t, "Pushing it", e.task(task.ID).Line)
}

func TestStore_WorkDoesNotFinishWhileItsQuestionWaits(t *testing.T) {
	for _, who := range []string{AuthorSession, AuthorSupervisor} {
		t.Run(who, func(t *testing.T) {
			e := newEnv(t)
			task := e.working()
			asked := e.report(KindNeed, "Create it?", `["Yes"]`).Need
			turn := e.endTurn(task.ID, "All done")
			finish := func() error {
				if who == AuthorSession {
					return e.refusedReport(KindResult, "done", "")
				}
				return e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindResult, Text: "done"})
			}
			lines, before := e.lines(), e.task(task.ID)
			err := finish()
			e.refused(err, "Not finished. Question 3 still waits for the user:\n> Create it?\n")
			if who == AuthorSession {
				e.refused(err, "`answered 3`")
			} else {
				e.refused(err, "Settle it as stage")
			}
			assert.Equal(t, lines, e.lines())
			assert.Equal(t, before, e.task(task.ID))
			e.do(e.AnsweredHere(e.ctx(), caller, asked))
			require.NoError(t, finish())
			assert.NotZero(t, e.task(task.ID).Result)
		})
	}
}

func TestStore_WorkDoesNotFinishWhileAStepOfItsPlanIsOpen(t *testing.T) {
	for _, about := range []string{"", KindAnswer} {
		e := newEnv(t)
		task := e.assigned("S1")
		e.steps(1, 0, "merge", "install after the release")
		lines, before := e.lines(), e.task(task.ID)
		e.refused(e.refusedReport(KindResult, "merged", about),
			"Your plan has 1 of 2 steps done:\n> 1. merge\n> 2. install after the release (open)\nIf the open ones are done")
		assert.Equal(t, lines, e.lines())
		assert.Equal(t, before, e.task(task.ID))
		e.report(KindStage, "For the release", StageWaiting)
		e.steps(2, 0, "merge", "install after the release")
		assert.NotZero(t, e.report(KindResult, "installed", about).Result)
	}
}

func TestStore_AnOpenStepHoldsUpNoResultButTheSessionsFirst(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("S1")
	e.steps(1, 0, "merge", "install")
	turn := e.endTurn(task.ID, "All done")
	e.do(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindResult, Text: "done"}))
	first := e.task(task.ID).Result
	assert.NotZero(t, first)
	assert.Greater(t, e.report(KindResult, "done again", "").Result, first)

	e = newEnv(t)
	e.assigned("S1")
	e.steps(1, 0, "merge", "install")
	assert.NotZero(t, e.report(KindResult, "S2 has it", StageMoved).Result)
}

func TestStore_WorkAnotherSessionTookOver(t *testing.T) {
	e := newEnv(t)
	e.working()
	e.report(KindNeed, "Create it?", "")
	now := e.report(KindResult, "S2 has it", StageMoved)
	assert.Zero(t, now.Need)
	assert.Equal(t, StageMoved, now.Stage)
	now = e.report(KindNeed, "Which branch?", `["master"]`)
	assert.Empty(t, now.Stage)
	assert.Zero(t, now.Result)
}

func TestStore_AnAnswerOnItsWayNeverReachesASessionWhoseWorkMovedOn(t *testing.T) {
	for _, delivered := range []bool{false, true} {
		e := newEnv(t)
		task := e.working()
		mid := e.reply(textFor(task.ID, e.report(KindNeed, "Push it?", "").Need, "yes"))
		if delivered {
			e.mustDeliver(mid)
		}
		e.report(KindResult, "The page session has it.", StageMoved)
		assert.Empty(t, e.mail())
		assert.Equal(t, delivered, e.file(task.ID))
		if delivered {
			assert.Empty(t, e.failed())
			continue
		}
		assert.Equal(t, [][2]string{{"yes", ReasonTakenOver}}, reasons(e.failed()))
		back := e.takeBack(e.failed()[0].ID)
		assert.False(t, e.file(task.ID), "the text is in its box")
		back.Text = ""
		e.save(back)
		assert.True(t, e.file(task.ID))
	}
}

func TestStore_AWaitEndsWithAQuestionAndWithAWordOfTheSupervisor(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.report(KindStage, "Changing it", StageImplementing)
	e.report(KindStage, "For the nightly run", StageWaiting)
	asked := e.report(KindNeed, "Merge it?", "")
	assert.Equal(t, StageImplementing, asked.Stage)
	waits := e.report(KindStage, "For the nightly run", StageWaiting)
	assert.Equal(t, asked.Need, waits.Need)
	assert.Equal(t, [2]string{"Merge it?", StageImplementing}, [2]string{waits.Line, waits.Stage})
	e.do(e.AnsweredHere(e.ctx(), caller, asked.Need))
	assert.Equal(t, StageWaiting, e.report(KindStage, "For the nightly run", StageWaiting).Stage)
	turn := e.endTurn(task.ID, "It is in.")
	e.do(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindStage, Text: "Reading the numbers"}))
	now := e.task(task.ID)
	assert.Equal(t, [2]string{"Reading the numbers", StageImplementing}, [2]string{now.Line, now.Stage})
}

func TestStore_ATurnWithoutAReportIsSettledOnce(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("S1")
	settle := func(turn int64, kind string) error {
		return e.SettleTurn(e.ctx(), "W1", turn, Report{Kind: kind, Text: "which file?"})
	}
	for _, reply := range []string{"one", "two", "two"} {
		e.do(e.EndTurn(e.ctx(), Turn{Task: task.ID, Reply: reply, Ended: 7}))
	}
	turns := e.lines(Filter{Kinds: []string{KindTurn}})
	require.Len(t, turns, 3)
	assert.Equal(t, "one\n\ntwo", turns[2].Text)
	assert.InDelta(t, 7, turns[2].Ended(), 0)
	e.refused(settle(turns[0].ID, KindResult), "is settled")
	e.do(settle(turns[2].ID, KindNeed))
	now := e.task(task.ID)
	assert.InDelta(t, 7, now.Reported, 0)
	assert.NotZero(t, now.Need)
	for _, turn := range turns {
		e.refused(settle(turn.ID, KindResult), "is settled")
	}
	require.ErrorIs(t, e.EndTurn(e.ctx(), Turn{Task: 99}), ErrNotFound)

	e.endTurn(task.ID, "three")
	e.do(e.DropTurn(e.ctx(), task.ID))
	assert.Equal(t, StateSettled, e.turn(task.ID).State)
}

func TestStore_AnEndWithSomethingStillRunningKeepsThatMark(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.do(e.EndTurn(e.ctx(), Turn{Task: task.ID, Reply: "It runs.", Ended: e.now(), Reason: ReasonRuns}))
	turn := e.turn(task.ID)
	e.do(e.FailMessage(e.ctx(), e.post(Message{Kind: MailJob, Log: turn.ID}), "no"))
	assert.Equal(t, [2]string{StateFailed, ReasonRuns}, [2]string{e.turn(task.ID).State, e.turn(task.ID).Reason})

	e.do(e.EndTurn(e.ctx(), Turn{Task: task.ID, Reply: "It runs.", Ended: e.now(), Reason: ReasonRuns}))
	turn = e.turn(task.ID)
	e.refused(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindResult, Text: "done"}), "still runs")
	e.do(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindStage, Text: "The review runs"}))
	assert.Equal(t, ReasonRuns, e.line(Filter{Authors: []string{AuthorSupervisor}}).Reason)
}

func TestStore_AForwardedRemarkLeavesAQuestionOnlySaidWaiting(t *testing.T) {
	for _, state := range []string{StateOpen, StateFailed} {
		t.Run(state, func(t *testing.T) {
			e := newEnv(t)
			task := e.working()
			turn := e.endTurn(task.ID, "Merge it?")
			if state == StateFailed {
				e.do(e.FailMessage(e.ctx(), e.post(Message{Kind: MailJob, Log: turn.ID}), "no"))
			}
			e.forward(task.ID, "shorten the title")
			e.mustDeliver(e.waiting())
			e.report(KindStage, "Shortening it", StageImplementing)
			assert.Equal(t, [2]string{state, "Merge it?"}, [2]string{e.turn(task.ID).State, e.turn(task.ID).Text})
			e.report(KindResult, "done", "")
			assert.Equal(t, StateSettled, e.turn(task.ID).State)
		})
	}
}

func TestStore_AQuestionOnlySaidAfterARemarkWaitsBesideTheReportedOne(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	asked := e.report(KindNeed, "Merge it?", "").Need
	e.forward(task.ID, "shorten the title")
	e.mustDeliver(e.waiting())
	e.endTurn(task.ID, "It is shorter. Delete the branch too?")
	assert.Equal(t, asked, e.report(KindStage, "Testing it", StageReviewing).Need)
	assert.Equal(t, StateOpen, e.turn(task.ID).State)
}

func TestStore_WorkAfterANoteLeavesWhatAnEndedTurnSaidWaiting(t *testing.T) {
	by := Caller{"W1", "S-first", "P1", "C-first"}
	tests := []struct {
		name                   string
		reported, late         bool
		kind, wantLine, wantAt string
		finished               bool
	}{
		{"a stage", true, false, KindStage, "Testing it", StageReviewing, false},
		{"a result", true, false, KindResult, "Testing it", StageReviewing, false},
		{"a turn that ended before the note", true, true, KindResult, "Testing it", StageReviewing, false},
		{"a stage with no report since", false, false, KindStage, "It waits", StageImplementing, false},
		{"a result with no report since", false, false, KindResult, "It waits", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			first := e.handed("first")
			ended := e.now()
			end := func() { e.do(e.EndTurn(e.ctx(), Turn{Task: first.ID, Reply: "Merge it?", Ended: ended})) }
			if !tt.late {
				end()
			}
			e.handed("second")
			d := e.claim(by.address())
			e.do(d.Commit(e.ctx(), d.ids()...))
			if tt.late {
				end()
			}
			if tt.reported {
				e.reportBy(by, Report{Kind: KindStage, Text: "Testing it", Context: StageReviewing})
			}
			stage := ""
			if tt.kind == KindStage {
				stage = StageImplementing
			}
			e.do(e.SettleTurn(e.ctx(), "W1", e.turn(first.ID).ID, Report{Kind: tt.kind, Text: "It waits", Context: stage}))
			now := e.task(first.ID)
			assert.Equal(t, [2]string{tt.wantLine, tt.wantAt}, [2]string{now.Line, now.Stage})
			assert.Equal(t, tt.finished, now.Result > 0)
			got := e.line(Filter{Authors: []string{AuthorSupervisor}})
			want := "It waits"
			if tt.reported {
				want = "Earlier: It waits"
			}
			assert.Equal(t, want, got.Text)
		})
	}
}

func TestStore_AQuestionSettledAfterARemarkWasReadWaitsThroughIt(t *testing.T) {
	for _, surfaced := range []bool{false, true} {
		e := newEnv(t)
		task := e.working()
		turn := e.endTurn(task.ID, "Merge it?")
		e.forward(task.ID, "shorten the title")
		e.mustDeliver(e.waiting())
		if surfaced {
			e.do(e.Surface(e.ctx(), turn, "Merge it?"))
			e.do(e.Surface(e.ctx(), turn, "Merge it?"))
		} else {
			e.do(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindNeed, Text: "Merge it?"}))
		}
		asked := e.line(Filter{Kinds: []string{KindNeed}}).ID
		for _, line := range []string{"Shortening it", "Testing it"} {
			now := e.report(KindStage, line, StageImplementing)
			assert.Equal(t, asked, now.Need)
			assert.Equal(t, "Merge it?", now.Line)
		}
	}
}

func TestStore_ASurfacedTurnJoinsTheQuestionThatWaits(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	e.report(KindNeed, "Merge it?", `["Yes","No"]`)
	e.do(e.ChangeTask(e.ctx(), task.ID, Change{Quiet: new(true)}))
	turn := e.endTurn(task.ID, "And delete it?")
	e.post(Message{Kind: MailJob, Log: turn.ID})
	e.do(e.Surface(e.ctx(), turn, "And delete it?"))
	now := e.task(task.ID)
	assert.Equal(t, "Merge it?\n- Yes\n- No\n\nAnd delete it?", now.Line)
	assert.False(t, now.Quiet)
	assert.Empty(t, e.mail())
}

func TestStore_AResultOlderThanARemarkDoesNotEndTheWorkOnIt(t *testing.T) {
	for _, forwarded := range []bool{true, false} {
		e := newEnv(t)
		task := e.working()
		if forwarded {
			e.forward(task.ID, "shorten the title")
		} else {
			e.reply(textFor(task.ID, 0, "shorten the title"))
		}
		mid := e.waiting()
		e.report(KindResult, "All done", "")
		e.mustDeliver(mid)
		now := e.task(task.ID)
		assert.Zero(t, now.Result)
		assert.Empty(t, now.Stage)
	}
	for _, kind := range []string{KindResult, KindStage} {
		e := newEnv(t)
		task := e.working()
		turn := e.endTurn(task.ID, "All done")
		e.forward(task.ID, "shorten the title")
		e.mustDeliver(e.waiting())
		e.report(KindStage, "Shortening it", StageImplementing)
		e.do(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: kind, Text: "All done", Context: StageReviewing}))
		now := e.task(task.ID)
		assert.Zero(t, now.Result)
		assert.Equal(t, [2]string{"Shortening it", StageImplementing}, [2]string{now.Line, now.Stage})
		lines := e.lines(Filter{Kinds: []string{KindStage}, Tasks: []int64{task.ID}})
		assert.Equal(t, "Before your last message: All done", lines[1].Text)
		assert.Empty(t, lines[1].Context)
		assert.Equal(t, StateSettled, e.turn(task.ID).State)
	}
}

func TestStore_ATurnSettledAfterTheTextOfAProgramLeavesTheNewerWork(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	turn := e.endTurn(task.ID, "All done")
	e.program(task.ID, "shorten the title")
	e.mustDeliver(e.waiting())
	e.report(KindStage, "Shortening it", StageImplementing)
	e.do(e.SettleTurn(e.ctx(), "W1", turn.ID, Report{Kind: KindResult, Text: "All done"}))
	now := e.task(task.ID)
	assert.Zero(t, now.Result)
	assert.Equal(t, [2]string{"Shortening it", StageImplementing}, [2]string{now.Line, now.Stage})
	assert.Equal(t, "Before the last message of a program: All done", e.lines(Filter{Kinds: []string{KindStage}, Tasks: []int64{task.ID}})[1].Text)
}

func TestStore_AReportGoesToTheLastFinishedTaskFiledOrNot(t *testing.T) {
	for _, last := range []int{1, 0} {
		e := newEnv(t)
		tasks := make([]Task, 0, 2)
		for range 2 {
			tasks = append(tasks, e.working())
			e.report(KindResult, "done", "")
		}
		if last == 0 {
			e.mustDeliver(e.reply(textFor(tasks[0].ID, 0, "and the footer")))
			e.report(KindResult, "done", "")
		}
		require.True(t, e.file(tasks[1].ID))
		now := e.report(KindStage, "the header", StageImplementing)
		assert.Equal(t, tasks[last].ID, now.ID)
		assert.Zero(t, now.Archived)
		assert.Equal(t, "done", e.task(tasks[1-last].ID).Line)
	}
}

func TestStore_AFiledTaskWhoseWorkMovedTakesNoReportAndBringsNoOlderOneBack(t *testing.T) {
	e := newEnv(t)
	old := e.working()
	e.report(KindResult, "done", "")
	moved := e.working()
	e.report(KindResult, "S2 has it", StageMoved)
	require.True(t, e.file(old.ID))
	require.True(t, e.file(moved.ID))
	e.refused(e.refusedReport(KindNeed, "Which branch?", ""), "no task from agterm-hub")
	e.refused(e.Offer(e.ctx(), "W1", e.typed("and push it"), moved.ID), "There is no task")
	assert.Positive(t, e.task(old.ID).Archived)
}

func TestStore_APlanReplacesAQuestionAnsweredInTheSessionOnly(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	asked := e.report(KindNeed, "Commit it?", "").Need
	assert.Equal(t, "Commit it?", e.steps(0, 0, "commit").Line)
	e.do(e.Answered(e.ctx(), task.ID, asked))
	assert.Empty(t, e.steps(0, 0, "commit").Line)
	e.report(KindStage, "writing", StagePlanning)
	assert.Equal(t, "writing", e.steps(0, 0, "commit").Line)
}

func TestStore_EachNewlyFinishedStepIsALineOfTheConversation(t *testing.T) {
	const a, b, c, d = "read", "write", "check", "ship"
	tests := []struct {
		name        string
		done        int
		before, now []string
		then        int
		want        [][2]string
	}{
		{"one more", 1, []string{a, b, c}, []string{a, b, c}, 2, [][2]string{{b, "2 of 3"}}},
		{"several at once", 1, []string{a, b, c, d}, []string{a, b, c, d}, 4, [][2]string{{b, "2 of 4"}, {c, "3 of 4"}, {d, "4 of 4"}}},
		{"the same count", 2, []string{a, b, c}, []string{a, b, c}, 2, [][2]string{}},
		{"a lower count", 2, []string{a, b, c}, []string{a, b, c}, 1, [][2]string{}},
		{"a finished step renamed", 1, []string{a, b, c}, []string{"look", b, c}, 2, [][2]string{}},
		{"the step just finished renamed", 1, []string{a, b, c}, []string{a, "build", c}, 2, [][2]string{}},
		{"another list", 1, []string{a, b}, []string{c, d}, 2, [][2]string{}},
		{"only later steps changed", 1, []string{a, b, c}, []string{a, b, d, c}, 2, [][2]string{{b, "2 of 4"}}},
		{"a step added and finished", 1, []string{a, b}, []string{a, b, c}, 3, [][2]string{}},
		{"two steps with one name", 1, []string{a, a, b}, []string{a, a, b}, 2, [][2]string{{a, "2 of 3"}}},
		{"a first plan partway", 0, nil, []string{a, b, c}, 2, [][2]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.assigned("S1")
			if tt.before != nil {
				e.steps(tt.done, 0, tt.before...)
			}
			seen := e.Rev()
			now := e.steps(tt.then, 0, tt.now...)
			assert.Greater(t, e.Rev(), seen)
			assert.Equal(t, Steps{Done: tt.then, Items: tt.now}, now.Plan())
			got := make([][2]string, 0, len(tt.want))
			for _, l := range e.lines(Filter{Kinds: []string{KindStep}}) {
				got = append(got, [2]string{l.Text, l.Context})
				assert.Equal(t, AuthorSession, l.Author)
				assert.InDelta(t, now.Reported, l.Created, 0)
			}
			assert.Equal(t, tt.want, got)
		})
	}

	e := newEnv(t)
	e.assigned("S1")
	for _, done := range []int{0, 2, 1, 2} {
		e.steps(done, 0, a, b)
	}
	assert.Equal(t, [][2]string{{a, ""}, {b, ""}, {b, ""}}, reasons(e.lines(Filter{Kinds: []string{KindStep}})))
}

func TestStore_CloseCard(t *testing.T) {
	e := newEnv(t)
	task := e.working()
	asked := e.report(KindNeed, "Which one?", `["A","B"]`).Need
	e.do(e.CloseCard(e.ctx(), task.ID, asked))
	line := e.line(Filter{Kinds: []string{KindNeed}})
	assert.Equal(t, "Which one?\n- A\n- B", line.Text)
	assert.Empty(t, line.Choices())
	assert.Equal(t, asked, e.task(task.ID).Need)
	e.do(e.Answered(e.ctx(), task.ID, asked))
	e.refused(e.CloseCard(e.ctx(), task.ID, asked), "does not wait any more")
	e.refused(e.CloseCard(e.ctx(), 99, asked), "does not wait any more")
}

func TestStore_AskAgain(t *testing.T) {
	e := newEnv(t)
	seen := e.working()
	e.report(KindStage, "on it", StageAnalyzing)
	e.do(e.AskAgain(e.ctx(), seen, "Which one?", 7))
	assert.Zero(t, e.task(seen.ID).Need, "it reported since")
	e.do(e.AskAgain(e.ctx(), e.task(seen.ID), "Which one?", 7))
	now := e.task(seen.ID)
	assert.NotZero(t, now.Need)
	assert.InDelta(t, 7, now.Reported, 0)
	e.do(e.AskAgain(e.ctx(), now, "Another?", 8))
	assert.Equal(t, now, e.task(seen.ID))
}
