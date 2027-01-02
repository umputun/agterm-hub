package board

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/questions"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/store"
)

const tookText = "Autopilot answers here, the user has not seen this question: %s\n" +
	"This approves no merge, push, post, delete, release or deploy: when your next step needs one, ask for that alone, in a dialog or on a " +
	"review page, with the answer you recommend marked."

// cYes is the usual question of a review.
var cYes = agtermtest.Card{ID: "A1", Kind: "question", Text: "Go on?", Options: []agtermtest.Option{{Label: "No"}, {Label: "Yes", Recommended: true}}}

// cFlown is a task on autopilot.
func cFlown(b *bench) store.Task {
	b.t.Helper()
	t := b.task("fix the lexer")
	late, err := b.ChoosePilot(b.ctx(), t.ID, true)
	require.NoError(b.t, err)
	require.False(b.t, late)
	return cTask(b, t.ID)
}

func cTask(b *bench, id int64) store.Task {
	b.t.Helper()
	t, err := b.Store.Task(b.ctx(), b.id, id)
	require.NoError(b.t, err)
	return t
}

// cAsks has the session of a task report a question and end its turn, and is the question.
func cAsks(b *bench, t store.Task, text string, choices ...string) int64 {
	b.t.Helper()
	time.Sleep(time.Second)
	data, err := json.Marshal(choices)
	require.NoError(b.t, err)
	b.reports(t, store.Report{Kind: store.KindNeed, Text: text, Context: string(data)})
	b.ends(t, text)
	b.round()
	return cTask(b, t.ID).Need
}

// cDialog has the Claude of a task open a question dialog.
func cDialog(b *bench, t store.Task, asked ...agents.Question) {
	b.t.Helper()
	time.Sleep(time.Second)
	turn := b.turns[b.claudes[t.Pane]]
	turn.State, turn.Ended, turn.Ask = agents.Running, 0, &agents.Ask{ID: "ask1", Questions: asked}
	b.prompts[t.Pane] = screen.Prompt{Ask: &screen.Ask{Key: "dialog1"}}
	b.app.ChangeSession(t.Session, func(s *agtermtest.Session) {
		s.Status, s.StatusPane, s.ActivePanes = agterm.StatusBlocked, agterm.Left, nil
	})
	b.round()
}

func cQuestion(text string, labels ...string) agents.Question {
	res := agents.Question{Text: text}
	for _, l := range labels {
		res.Options = append(res.Options, agents.Option{Label: l})
	}
	return res
}

// cReview has the session of a task wait with a review, and is its id.
func cReview(b *bench, t store.Task, r agtermtest.Review) string {
	b.t.Helper()
	time.Sleep(time.Second)
	r.Session = t.Session
	if r.Title == "" {
		r.Title = "The plan"
	}
	if r.Kind == "" {
		r.Kind = "document"
	}
	if r.Path == "" {
		r.Path = "/tmp/plan.md"
	}
	if r.Content == "" {
		r.Content = "# Plan\n\nWe do it.\n"
	}
	id := b.app.AddReview(r)
	b.round()
	return id
}

// cClock is the state of the clock on the row of a task, "" for none.
func cClock(b *bench, id int64) string {
	b.t.Helper()
	r := b.rowAt(id)
	require.NotNil(b.t, r)
	if r.Clock == nil {
		return ""
	}
	return r.Clock.State
}

// cPass makes the rounds of so many seconds.
func cPass(b *bench, seconds int) {
	b.t.Helper()
	for range seconds {
		b.after(time.Second)
	}
}

// cOver has the running clock of a task end and its answer given.
func cOver(b *bench, id int64) *rows.Row {
	b.t.Helper()
	require.Equal(b.t, "running", cClock(b, id))
	cPass(b, 12)
	return b.rowAt(id)
}

// cAnswers is what autopilot answered for a task, each as its state and words.
func cAnswers(b *bench, id int64) []string {
	b.t.Helper()
	lines, err := b.Store.Lines(b.ctx(), b.id, id)
	require.NoError(b.t, err)
	res := []string{}
	for _, e := range lines {
		if e.Kind == store.KindPilot {
			assert.Equal(b.t, store.AuthorServer, e.Author)
			res = append(res, e.State+" "+e.Text)
		}
	}
	return res
}

func cMail(b *bench, kinds ...string) []store.Message {
	b.t.Helper()
	all, err := b.Store.Undelivered(b.ctx(), b.id)
	require.NoError(b.t, err)
	var res []store.Message
	for _, m := range all {
		for _, k := range kinds {
			if m.Kind == k {
				res = append(res, m)
			}
		}
	}
	return res
}

func cDraft(b *bench, t store.Task, text string) store.Draft {
	return store.Draft{Window: b.id, View: store.ViewTasks, Task: t.ID, Text: text, Conversation: t.Conversation, Need: t.Need}
}

// cWrote has the user write something in a task that nobody has to read any more.
func cWrote(b *bench, id int64, text string) {
	b.t.Helper()
	_, err := b.Store.Add(b.ctx(), store.Entry{Window: b.id, View: store.ViewTasks, Author: store.AuthorUser, Kind: store.KindText, Text: text,
		Task: id, State: store.StateSettled}, nil)
	require.NoError(b.t, err)
}

func TestPilot_SwitchAndButton(t *testing.T) {
	inWindow(t, func(b *bench) {
		task, own := b.task("fix the lexer"), b.task("write the docs")
		cAsks(b, task, "Now?", "Yes (Recommended)", "No")
		cAsks(b, own, "Now?", "Yes (Recommended)", "No")
		clocks := func() []string { b.round(); return []string{cClock(b, task.ID), cClock(b, own.ID)} }
		assert.Equal(t, []string{"", ""}, clocks())

		require.NoError(t, b.SwitchPilot(b.ctx(), true))
		assert.Equal(t, []string{"running", "running"}, clocks())
		assert.Empty(t, b.ChoosePilots(b.ctx(), []int64{own.ID}, false))
		assert.Equal(t, []string{"running", ""}, clocks())
		assert.Empty(t, b.ChoosePilots(b.ctx(), []int64{own.ID}, true))
		require.NoError(t, b.SwitchPilot(b.ctx(), false))
		assert.Equal(t, []string{"", "running"}, clocks())
		assert.Equal(t, []tasks.Refusal{{Task: 999, Error: store.ErrNotListed.Error()}}, b.ChoosePilots(b.ctx(), []int64{999}, true))
	})
}

func TestPilot_ReportedQuestionIsAnsweredByMailOnce(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		choices []string
		choice  string
	}{
		{"the recommended answer", []string{"No", "Yes (Recommended)"}, "Yes"},
		{"nothing is recommended", []string{"Yes", "No"}, decidesItself},
		{"no likely answers", nil, decidesItself},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := cFlown(b)
				need := cAsks(b, task, "Now?", tt.choices...)
				require.NotNil(t, b.rowAt(task.ID).Clock)
				assert.Equal(t, tt.choice, b.rowAt(task.ID).Clock.Choice)
				cPass(b, 9)
				assert.Empty(t, cAnswers(b, task.ID))
				row := cOver(b, task.ID)
				assert.Equal(t, []string{"open " + tt.choice}, cAnswers(b, task.ID))
				assert.True(t, row.Sending && row.Answered)
				assert.Nil(t, row.Clock)

				texts := cMail(b, store.MailPilot)
				require.Len(t, texts, 1)
				assert.Equal(t, need, texts[0].Need)
				want := b.wordsFor("claude").Decide()
				if tt.choice == "Yes" {
					want = strings.Replace(tookText, "%s", "Yes", 1)
				}
				assert.Equal(t, want, texts[0].Text)
				late, err := b.ChoosePilot(b.ctx(), task.ID, false)
				require.NoError(t, err)
				assert.True(t, late)
				picked := cDraft(b, cTask(b, task.ID), "No")
				picked.Picked = true
				_, err = b.Send(b.ctx(), mail.Send{Draft: picked})
				require.Error(t, err, "it has its answer already")

				require.Len(t, b.takes(task), 1)
				b.works(task)
				cPass(b, 15)
				row = b.rowAt(task.ID)
				assert.Zero(t, row.Need)
				assert.False(t, row.Sending)
				assert.Equal(t, []string{"settled " + tt.choice}, cAnswers(b, task.ID))
			})
		})
	}
}

func TestPilot_DialogIsAnsweredInItsSessionOnce(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		turn := b.turns[b.claudes[task.Pane]]
		turn.Said, turn.SaidAt = "Both are ripe.", b.live.Now()+0.5
		several := cQuestion("Which sizes?", "S (Recommended)", "M", "L (recommended)")
		several.Multi = true
		cDialog(b, task, cQuestion("Which fruit?", "Pear", "Apple (Recommended)"), several, cQuestion("Which color?", "Red", "Blue"))
		b.dialogs.AnswerFunc = func(ctx context.Context, _ screen.Look, _ string, _ []screen.Pick) (screen.Result, error) {
			assert.Equal(t, []string{"open Apple · S, L · " + decidesItself}, cAnswers(b, task.ID), "it is on record before the first key")
			late, err := b.ChoosePilot(ctx, task.ID, false)
			require.NoError(t, err)
			assert.True(t, late)
			require.NoError(t, b.Round(ctx))
			assert.Equal(t, &rows.Clock{State: "sending", Choice: "Apple · S, L · " + decidesItself}, b.rowAt(task.ID).Clock)
			_, err = b.Answer(ctx, questions.Answer{Task: task.ID, Key: "dialog1", Picks: []questions.Pick{{Choices: []int{0}}}})
			require.ErrorIs(t, err, errAnswering)
			require.ErrorIs(t, b.StopOne(ctx, cStop(b, task.ID), tasks.PickStop), store.RefusedError("Your answer is still on its way to it"))
			return screen.Resolved, nil
		}
		cOver(b, task.ID)
		require.Len(t, b.dialogs.AnswerCalls(), 1)
		call := b.dialogs.AnswerCalls()[0]
		assert.Equal(t, []screen.Pick{{Choices: []int{1}}, {Choices: []int{0, 2}}, {Text: b.wordsFor("claude").Decide()}}, call.Picks)
		assert.Equal(t, "dialog1", call.Key)
		lines, err := b.Store.Lines(b.ctx(), b.id, task.ID)
		require.NoError(t, err)
		last := lines[len(lines)-2:]
		assert.Equal(t, []string{store.KindSaid, store.KindPilot}, []string{last[0].Kind, last[1].Kind})
		assert.Equal(t, store.StateSettled, last[1].State)
		assert.Equal(t, store.About{ID: "ask1", Asked: "Which fruit? · Which sizes? · Which color?"}, last[1].About())
	})
}

func TestPilot_ReviewGetsTheRecommendedAnswers(t *testing.T) {
	t.Parallel()
	asks := []agtermtest.Card{cYes, {ID: "A2", Kind: "question", Text: "Which?", Multi: true, Options: []agtermtest.Option{{Label: "a", Checked: true}, {Label: "b"}}},
		{ID: "A3", Kind: "question", Text: "How?", Options: []agtermtest.Option{{Label: "x"}, {Label: "y"}}}}
	tests := []struct {
		name  string
		cards []agtermtest.Card
		tag   string
	}{
		{"a plan", nil, ""}, {"a draft", nil, "draft"}, {"decisions", asks, ""}, {"a draft with decisions", asks, "draft"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := cFlown(b)
				id := cReview(b, task, agtermtest.Review{Tag: tt.tag, Cards: tt.cards})
				cOver(b, task.ID)
				got, ok := b.app.Review(id)
				require.True(t, ok)
				assert.Equal(t, "submitted", got.State)
				assert.Len(t, b.app.Requests("review.submit"), 1)
				if len(tt.cards) > 0 {
					assert.Equal(t, []string{"Yes"}, got.Replies["A1"].Picks)
					assert.Equal(t, []string{"a"}, got.Replies["A2"].Picks)
					assert.Equal(t, b.wordsFor("claude").Decide(), got.Replies["A3"].Text)
				}
				require.Len(t, cAnswers(b, task.ID), 1)
				assert.True(t, strings.HasPrefix(cAnswers(b, task.ID)[0], "settled "))
				a, err := b.Store.Approval(b.ctx(), id)
				if tt.tag == "" {
					require.ErrorIs(t, err, store.ErrNotFound)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, store.ByAutopilot, a.By)
				assert.Equal(t, "approved", a.State)
				assert.EqualValues(t, got.Revision, a.Revision)
			})
		})
	}
}

func TestPilot_WhatTheUserIsAtHasNoClock(t *testing.T) {
	t.Parallel()
	need := func(b *bench, t store.Task) { cAsks(b, t, "Now?", "Yes (Recommended)") }
	tests := []struct {
		name string
		ask  func(b *bench, t store.Task)
		at   func(b *bench, t store.Task)
	}{
		{"its session is on screen", need, func(b *bench, t store.Task) { b.app.Select(t.Session) }},
		{"its session is open over the page", need, func(b *bench, t store.Task) {
			b.app.Select(b.hub)
			b.app.ChangeSession(b.hub, func(s *agtermtest.Session) {
				s.Overlays = []agtermtest.Overlay{{Kind: "session", Source: t.Session}}
			})
		}},
		{"its session is open over the page on another Mac", need, func(b *bench, t store.Task) {
			b.app.ChangeSession(b.hub, func(s *agtermtest.Session) {
				s.Overlays = []agtermtest.Overlay{{Kind: "session", Source: t.Session, Remote: true}}
			})
		}},
		{"a text is in its box", need, func(b *bench, t store.Task) { require.NoError(b.t, b.SaveDraft(b.ctx(), cDraft(b, t, "but"))) }},
		{"a text is offered to it", need, func(b *bench, t store.Task) { cOffers(b, t, "merge it") }},
		{"an answer of the user is typed there", need, func(b *bench, t store.Task) {
			b.dialogs.PermitFunc = func(context.Context, screen.Look, string, int) (screen.Result, error) {
				<-b.running.Done()
				return "", b.running.Err()
			}
			first := 0
			b.jobs.Go(func() {
				_, err := b.Answer(b.ctx(), questions.Answer{Task: t.ID, Choice: &first})
				assert.ErrorIs(b.t, err, context.Canceled)
			})
			synctest.Wait()
			require.True(b.t, b.IsAnswered(t.ID))
		}},
		{"a dialog the user began", func(b *bench, t store.Task) { cDialog(b, t, cQuestion("Which?", "a (Recommended)", "b")) },
			func(b *bench, _ store.Task) {
				b.dialogs.BegunFunc = func(context.Context, screen.Status) (bool, error) { return true, nil }
			}},
		{"a dialog that cannot be looked at", func(b *bench, t store.Task) { cDialog(b, t, cQuestion("Which?", "a (Recommended)", "b")) },
			func(b *bench, _ store.Task) {
				b.dialogs.BegunFunc = func(context.Context, screen.Status) (bool, error) { return false, errors.New("no screen") }
			}},
		{"a review with something of the user", func(b *bench, t store.Task) {
			cReview(b, t, agtermtest.Review{ID: "R1", Cards: []agtermtest.Card{cYes}})
		},
			func(b *bench, _ store.Task) { b.app.ChangeReview("R1", func(*agtermtest.Review) {}) }},
		{"a review where a note is typed", func(b *bench, t store.Task) {
			cReview(b, t, agtermtest.Review{ID: "R1", Cards: []agtermtest.Card{cYes}})
		},
			func(b *bench, _ store.Task) {
				b.app.ChangeReview("R1", func(r *agtermtest.Review) { r.Unsaved = true; r.Revision = -1 })
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := cFlown(b)
				tt.ask(b, task)
				require.Equal(t, "running", cClock(b, task.ID))
				tt.at(b, cTask(b, task.ID))
				cPass(b, 15)
				assert.Empty(t, cClock(b, task.ID))
				assert.Equal(t, rows.Needs, b.rowAt(task.ID).State)
				assert.Empty(t, cAnswers(b, task.ID))
				assert.Empty(t, b.app.Requests("review.submit"))
				assert.Equal(t, tt.name == "an answer of the user is typed there", b.IsAnswered(task.ID))
			})
		})
	}
}

func TestPilot_PermissionsAndOtherPromptsWait(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		b.turns[b.claudes[task.Pane]].Calls = []agents.Call{{ID: "c1", Command: "make release"}}
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
			s.Status, s.StatusPane, s.ActivePanes = agterm.StatusBlocked, agterm.Left, nil
		})
		cPass(b, 15)
		assert.Equal(t, rows.Needs, b.rowAt(task.ID).State)
		assert.Empty(t, cClock(b, task.ID))
		assert.Empty(t, b.dialogs.PermitCalls())
		assert.Empty(t, b.dialogs.PressCalls())
	})
}

func TestPilot_WhatChangedRightBeforeTheAnswerStopsIt(t *testing.T) {
	t.Parallel()
	need := func(b *bench, t store.Task) { cAsks(b, t, "Now?", "Yes (Recommended)") }
	dialog := func(b *bench, t store.Task) { cDialog(b, t, cQuestion("Which?", "a (Recommended)", "b")) }
	plan := func(b *bench, t store.Task) {
		cReview(b, t, agtermtest.Review{ID: "R1", Cards: []agtermtest.Card{cYes}})
	}
	tests := []struct {
		name   string
		ask    func(b *bench, t store.Task)
		change func(b *bench, t store.Task)
		back   func(b *bench, t store.Task)
	}{
		{"a newer question", need, func(b *bench, t store.Task) {
			b.reports(t, store.Report{Kind: store.KindNeed, Text: "Another?", Context: `["Yes (Recommended)"]`})
		}, nil},
		{"its session is on screen", need, func(b *bench, t store.Task) { b.app.Select(t.Session) },
			func(b *bench, _ store.Task) { b.app.Select(b.home) }},
		{"a text in the box", need, func(b *bench, t store.Task) { require.NoError(b.t, b.Store.SaveDraft(b.ctx(), cDraft(b, t, "but"))) },
			func(b *bench, t store.Task) { require.NoError(b.t, b.Store.SaveDraft(b.ctx(), cDraft(b, t, ""))) }},
		{"a closed session", need, func(b *bench, t store.Task) { b.app.Close(t.Session) }, nil},
		{"new words of the user", need, func(b *bench, t store.Task) { cWrote(b, t.ID, "ask me") }, nil},
		{"words in the session", need, func(b *bench, t store.Task) {
			b.turns[b.claudes[t.Pane]].Typed = []agents.Text{{Text: "no", At: b.live.Now()}}
		}, nil},
		{"the task is opened", need, func(b *bench, t store.Task) { b.RestartClock(t.ID) }, func(*bench, store.Task) {}},
		{"the task asks the user again", need, func(b *bench, t store.Task) {
			asks := -1
			require.NoError(b.t, b.Store.ChangeTask(b.ctx(), t.ID, store.Change{Pilot: &asks}))
		}, func(b *bench, t store.Task) {
			on := 1
			require.NoError(b.t, b.Store.ChangeTask(b.ctx(), t.ID, store.Change{Pilot: &on}))
		}},
		{"another dialog", dialog, func(b *bench, t store.Task) {
			b.turns[b.claudes[t.Pane]].Ask = &agents.Ask{ID: "ask2", Questions: []agents.Question{cQuestion("Else?", "a (Recommended)")}}
		}, nil},
		{"a dialog the user answered", dialog, func(b *bench, t store.Task) { b.works(t) }, nil},
		{"a review with a new answer", plan, func(b *bench, _ store.Task) { b.app.ChangeReview("R1", func(*agtermtest.Review) {}) }, nil},
		{"a review that is closed", plan, func(b *bench, _ store.Task) { b.app.EndReview("R1", false) }, nil},
		{"a review that is open over the hub", plan, func(b *bench, _ store.Task) {
			b.app.ChangeReview("R1", func(r *agtermtest.Review) { r.ShownOver = b.hub })
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := cFlown(b)
				tt.ask(b, task)
				require.Equal(t, "running", cClock(b, task.ID))
				until, looks, changed := b.rowAt(task.ID).Clock.Until, 0, false
				b.beforeRead = func() {
					looks++
					if looks == 2 {
						changed = true
						assert.GreaterOrEqual(t, b.live.Now(), until, "only the answer looks after the round did")
						tt.change(b, cTask(b, task.ID))
					}
				}
				for range 15 {
					if looks = 0; !changed {
						b.after(time.Second)
					}
				}
				require.True(t, changed)
				b.beforeRead = nil
				assert.Empty(t, cAnswers(b, task.ID))
				assert.Empty(t, cMail(b, store.MailPilot))
				assert.Empty(t, b.dialogs.AnswerCalls())
				assert.Empty(t, b.app.Requests("review.submit"))
				b.round()
				assert.NotEqual(t, "failed", cClock(b, task.ID), "the user came first, which is no failure")
				if tt.back == nil {
					return
				}
				tt.back(b, cTask(b, task.ID))
				cPass(b, 15)
				assert.Len(t, cAnswers(b, task.ID), 1)
			})
		})
	}
}

func TestPilot_PressDuringTheLastLookAtADialogStopsTheAnswer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		press func(b *bench, id int64)
	}{
		{"Take over", func(b *bench, id int64) { b.TakeOver(id) }},
		{"the switch", func(b *bench, _ int64) { require.NoError(b.t, b.SwitchPilot(b.ctx(), false)) }},
		{"the button of the task", func(b *bench, id int64) {
			late, err := b.ChoosePilot(b.ctx(), id, false)
			require.NoError(b.t, err)
			assert.False(b.t, late)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				require.NoError(t, b.SwitchPilot(b.ctx(), true))
				task := b.task("fix the lexer")
				cDialog(b, task, cQuestion("Which?", "a (Recommended)", "b"))
				looks := 0
				b.dialogs.ReadFunc = func(_ context.Context, look screen.Look) (screen.Prompt, error) {
					looks++
					tt.press(b, task.ID)
					return b.prompts[look.Pane.ID], nil
				}
				cPass(b, 15)
				assert.Equal(t, 1, looks)
				assert.Empty(t, b.dialogs.AnswerCalls())
				assert.Empty(t, cAnswers(b, task.ID))
				assert.Empty(t, cClock(b, task.ID))
				_, err := b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: "dialog1", Picks: []questions.Pick{{Choices: []int{1}}}})
				require.NoError(t, err, "the user can answer at once")
			})
		})
	}
}

func TestPilot_ReviewTheUserChangesDuringTheSubmitStaysOpen(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		id := cReview(b, task, agtermtest.Review{Tag: "draft"})
		b.app.Fail(agtermtest.Fault{Cmd: "review.submit", Refuse: "revision 1 is newer"})
		row := cOver(b, task.ID)
		require.NotNil(t, row.Clock)
		assert.Equal(t, "failed", row.Clock.State)
		assert.Len(t, cAnswers(b, task.ID), 1)
		_, err := b.Store.Approval(b.ctx(), id)
		require.ErrorIs(t, err, store.ErrNotFound)
		cPass(b, 30)
		assert.Len(t, b.app.Requests("review.submit"), 1)
	})
}

func TestPilot_AnswerThatFailsIsNotTriedAgain(t *testing.T) {
	t.Parallel()
	dialog := func(b *bench, t store.Task) { cDialog(b, t, cQuestion("Which?", "a (Recommended)", "b")) }
	tests := []struct {
		name  string
		ask   func(b *bench, t store.Task)
		fault func(b *bench)
		tries func(b *bench) int
		want  []string
	}{
		{"a dialog that took a key", dialog, func(b *bench) {
			b.dialogs.AnswerFunc = func(context.Context, screen.Look, string, []screen.Pick) (screen.Result, error) {
				return "", errors.New("no key")
			}
		}, func(b *bench) int { return len(b.dialogs.AnswerCalls()) }, []string{"failed a"}},
		{"a dialog that refused before", dialog, func(b *bench) {
			b.dialogs.AnswerFunc = func(context.Context, screen.Look, string, []screen.Pick) (screen.Result, error) {
				return "", &screen.RefusedError{}
			}
		}, func(b *bench) int { return len(b.dialogs.AnswerCalls()) }, []string{}},
		{"a dialog that cannot be read", dialog, func(b *bench) {
			b.dialogs.ReadFunc = func(context.Context, screen.Look) (screen.Prompt, error) {
				return screen.Prompt{Error: "its text differs"}, nil
			}
		}, func(b *bench) int { return len(b.dialogs.ReadCalls()) }, []string{}},
		{"a review nobody confirms", func(b *bench, t store.Task) { cReview(b, t, agtermtest.Review{Cards: []agtermtest.Card{cYes}}) },
			func(b *bench) { b.app.Fail(agtermtest.Fault{Cmd: "review.submit", Drop: true, Undone: true}) },
			func(b *bench) int { return len(b.app.Requests("review.submit")) }, []string{"failed Yes"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := cFlown(b)
				tt.ask(b, task)
				tt.fault(b)
				row := cOver(b, task.ID)
				require.NotNil(t, row.Clock)
				assert.Equal(t, "failed", row.Clock.State)
				assert.Equal(t, tt.want, cAnswers(b, task.ID))
				assert.Equal(t, agterm.StatusBlocked, b.shows(StateQuery{}).Light)

				b.app.Select(task.Session)
				b.round()
				b.app.Select(b.hub)
				b.round()
				assert.Equal(t, "failed", cClock(b, task.ID))
				cWrote(b, task.ID, "and now?")
				cPass(b, 15)
				assert.Equal(t, "failed", cClock(b, task.ID))
				assert.Equal(t, tt.want, cAnswers(b, task.ID))
				assert.Equal(t, 1, tt.tries(b))
			})
		})
	}
}

func TestPilot_SessionThatTakesNoMailLeavesTheQuestionToTheUser(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		need := cAsks(b, task, "Now?", "Yes (Recommended)")
		b.deaf[task.Pane] = true
		row := cOver(b, task.ID)
		require.NotNil(t, row.Clock)
		assert.Equal(t, "failed", row.Clock.State)
		assert.Equal(t, need, row.Need)
		assert.Empty(t, cAnswers(b, task.ID))
		assert.Empty(t, cMail(b, store.MailPilot))
	})
}

func TestPilot_InterruptedSessionIsNotWoken(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		cAsks(b, task, "Now?", "Yes (Recommended)")
		b.coder.TakesFunc = func(string, agents.Turn) bool { return false }
		b.coder.CutOffFunc = func(string, agents.Turn, float64) bool { return true }
		cOver(b, task.ID)
		assert.Empty(t, cAnswers(b, task.ID))
		assert.Empty(t, cMail(b, store.MailPilot))
	})
}

func TestPilot_RestartInTheMiddleOfAnAnswerGivesNoSecondOne(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		_, err := b.Store.BeginAnswer(b.ctx(), task.ID, store.AutoAnswer{ID: "ask1", Asked: "Which?", Choice: "a"})
		require.NoError(t, err)
		require.NoError(t, b.Store.LoseAnswers(b.ctx(), b.id))
		cDialog(b, task, cQuestion("Which?", "a (Recommended)", "b"))
		cPass(b, 15)
		assert.Equal(t, "failed", cClock(b, task.ID))
		assert.Empty(t, b.dialogs.AnswerCalls())
	})
}

func TestPilot_TimeStartsAgain(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		what func(b *bench, id int64)
	}{
		{"the task went off and on", func(b *bench, id int64) {
			for _, on := range []bool{false, true} {
				_, err := b.ChoosePilot(b.ctx(), id, on)
				require.NoError(b.t, err)
			}
		}},
		{"the switch went off and on", func(b *bench, _ int64) {
			require.NoError(b.t, b.SwitchPilot(b.ctx(), false))
			require.NoError(b.t, b.SwitchPilot(b.ctx(), true))
		}},
		{"the task was opened", func(b *bench, id int64) { b.RestartClock(id) }},
		{"the user wrote something", func(b *bench, id int64) { cWrote(b, id, "and the docs") }},
		{"no round for a while", func(_ *bench, _ int64) { time.Sleep(time.Minute) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				require.NoError(t, b.SwitchPilot(b.ctx(), true))
				task := b.task("fix the lexer")
				cAsks(b, task, "Now?", "Yes (Recommended)")
				cPass(b, 8)
				tt.what(b, task.ID)
				cPass(b, 8)
				assert.Equal(t, "running", cClock(b, task.ID))
				assert.Empty(t, cAnswers(b, task.ID))
				cPass(b, 4)
				assert.Len(t, cAnswers(b, task.ID), 1)
			})
		})
	}
}

func TestPilot_ShownClockFollowsTheUserAtOnce(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		b.TakeOver(task.ID)
		assert.Equal(t, 1, cTask(b, task.ID).Pilot, "nothing runs that could be taken over")

		cAsks(b, task, "Now?", "Yes (Recommended)")
		cPass(b, 5)
		shown := func() *rows.Clock { return b.shows(StateQuery{}).Tasks[0].Clock }
		before := shown()
		require.NotNil(t, before)
		b.RestartClock(task.ID)
		assert.InDelta(t, before.Until+5, shown().Until, 0.1)
		b.TakeOver(task.ID)
		assert.Nil(t, shown())
		assert.Equal(t, -1, cTask(b, task.ID).Pilot)
		cPass(b, 15)
		assert.Empty(t, cAnswers(b, task.ID))
		assert.Equal(t, agterm.StatusBlocked, b.shows(StateQuery{}).Light)
	})
}

func TestPilot_AnAnsweredQuestionDoesNotAskTheUserBeforeTheRoundEnds(t *testing.T) {
	// the page read the state between the end of the clock and the new row, and showed the question as the user's
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		need := cAsks(b, task, "Now?", "Yes (Recommended)")
		cPass(b, 5)
		var shown *rows.Clock
		b.center.OldRulesFunc = func() string { shown = b.shows(StateQuery{}).Tasks[0].Clock; return "" }
		require.NoError(t, b.Store.AnsweredHere(b.ctx(), store.Caller{Window: b.id, Session: task.Session, Pane: task.Pane, Conversation: task.Conversation}, need))
		b.works(task)
		b.round()
		assert.NotNil(t, shown)
		assert.Nil(t, b.shows(StateQuery{}).Tasks[0].Clock)
	})
}

func TestPilot_PressAfterTheSwitchWentOffLeavesTheTaskWithIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		require.NoError(t, b.SwitchPilot(b.ctx(), true))
		task := b.task("fix the lexer")
		cAsks(b, task, "Now?", "Yes (Recommended)")
		require.NoError(t, b.SwitchPilot(b.ctx(), false))
		b.TakeOver(task.ID)
		assert.Zero(t, cTask(b, task.ID).Pilot)
	})
}

func TestPilot_ReviewTakenUpAgainStaysTheUsers(t *testing.T) {
	// agterm forgets that a review was put aside as it opens, and it was approved once the user closed it
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		id := cReview(b, task, agtermtest.Review{Cards: []agtermtest.Card{cYes}, Later: b.live.Now()})
		assert.Empty(t, cClock(b, task.ID))
		require.NoError(t, b.OpenReview(b.ctx(), questions.OnReview{Task: task.ID, Review: id}))
		b.app.ChangeReview(id, func(r *agtermtest.Review) { r.ShownOver, r.Later, r.Revision = "", 0, -1 })
		cPass(b, 15)
		assert.Empty(t, cClock(b, task.ID))
		assert.False(t, b.rowAt(task.ID).Aside)
		assert.Empty(t, b.app.Requests("review.submit"))
	})
}

func TestPilot_SessionOfAFinishedTaskGoesOn(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		b.reports(task, store.Report{Kind: store.KindResult, Text: "fixed"})
		id := cReview(b, task, agtermtest.Review{Cards: []agtermtest.Card{cYes}})
		cOver(b, task.ID)
		got, _ := b.app.Review(id)
		assert.Equal(t, "submitted", got.State)
	})
}

func TestPilot_SnoozedTaskStaysSnoozed(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		cSnooze(b, task.ID)
		cAsks(b, task, "Now?", "Yes (Recommended)")
		cOver(b, task.ID)
		assert.Len(t, cAnswers(b, task.ID), 1)
		assert.NotZero(t, b.rowAt(task.ID).Snoozed)
	})
}

func TestPilot_AnswerGoesWithTheTaskItWasFor(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		cAsks(b, task, "Now?", "Yes (Recommended)")
		cOver(b, task.ID)
		require.Len(t, cMail(b, store.MailPilot), 1)
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), tasks.PickStop))
		assert.Empty(t, cMail(b, store.MailPilot))
		assert.Equal(t, []string{"failed Yes"}, cAnswers(b, task.ID))
		assert.Empty(t, b.rowAt(task.ID).Unsent, "it is no text of the user")
	})
}

func TestPilot_MailNobodyTookLeavesTheQuestionToTheUser(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		need := cAsks(b, task, "Now?", "Yes (Recommended)")
		row := cOver(b, task.ID)
		require.Len(t, cMail(b, store.MailPilot), 1)
		assert.True(t, row.Sending)
		b.deaf[task.Pane] = true
		cPass(b, rows.StartSeconds+5)
		row = b.rowAt(task.ID)
		require.NotNil(t, row.Clock)
		assert.Equal(t, []any{"failed", need, false}, []any{row.Clock.State, row.Need, row.Sending})
		assert.Empty(t, row.Unsent, "it is no text of the user")
		assert.Empty(t, cMail(b, store.MailPilot))
	})
}

func TestPilot_ReviewPutAsideHoldsUpNoOtherQuestion(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		cSplit(b, task)
		aside := cReview(b, task, agtermtest.Review{Pane: agterm.Left, Cards: []agtermtest.Card{cYes}, Later: 5})
		other := cReview(b, task, agtermtest.Review{Pane: agterm.Right, Cards: []agtermtest.Card{cYes}})
		cOver(b, task.ID)
		cPass(b, 15)
		got, _ := b.app.Review(aside)
		assert.Equal(t, "open", got.State)
		got, _ = b.app.Review(other)
		assert.Equal(t, "submitted", got.State)
	})
}

func TestPilot_ReviewThatCannotBeReadForAMomentIsNoFailure(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		id := cReview(b, task, agtermtest.Review{Cards: []agtermtest.Card{cYes}})
		cPass(b, 5)
		b.app.Fail(agtermtest.Fault{Cmd: "review.show", Times: -1, Refuse: "busy"})
		b.after(time.Second)
		assert.Empty(t, cClock(b, task.ID))
		b.app.Recover()
		b.after(time.Second)
		cOver(b, task.ID)
		got, _ := b.app.Review(id)
		assert.Equal(t, "submitted", got.State)
	})
}

// the next question can open between two looks, and its key went out with the picks of the one before.
func TestPilot_PicksOfOneQuestionNeverGoToTheNext(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		cDialog(b, task, cQuestion("Which?", "a (Recommended)", "b"))
		b.dialogs.ReadFunc = func(_ context.Context, look screen.Look) (screen.Prompt, error) {
			b.turns[look.Conversation].Ask = &agents.Ask{ID: "ask2", Questions: []agents.Question{cQuestion("Delete it?", "Yes", "No (Recommended)")}}
			return screen.Prompt{Ask: &screen.Ask{Key: "dialog2"}}, nil
		}
		cPass(b, 12)
		for _, call := range b.dialogs.AnswerCalls() {
			assert.Equal(t, []screen.Pick{{Choices: []int{1}}}, call.Picks)
		}
		assert.NotContains(t, cAnswers(b, task.ID), "settled a")
	})
}
