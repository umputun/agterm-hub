package board

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/questions"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
)

const errNotClosed = store.RefusedError("The session shows something else now, so nothing was closed")

const errNoKey = store.RefusedError("The session shows something else now, so no key was sent")

const errAnswering = store.RefusedError("An answer is on its way there already")

// cPrompt has the session of a task show a prompt that is answered with keys, in one of its panes.
func cPrompt(b *bench, t store.Task, slot, key string) {
	b.t.Helper()
	time.Sleep(time.Second)
	at := t.Pane
	b.app.ChangeSession(t.Session, func(s *agtermtest.Session) {
		s.Status, s.StatusPane, s.ActivePanes = agterm.StatusBlocked, slot, nil
		if slot == agterm.Right {
			s.Right = &agtermtest.Pane{ID: "PEER", Foreground: []string{"codex"}}
			at = "PEER"
		}
	})
	b.prompts[at] = screen.Prompt{Keys: &screen.Keys{Key: key, Screen: "Trust it?\n1. Yes\n2. No"}}
	b.round()
	require.Equal(b.t, slot, b.rowAt(t.ID).Dialog)
}

func TestWindow_AnswerGoesToTheDialogOfTheTasksOwnConversation(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cDialog(b, task, cQuestion("Which?", "a", "b"))
		res, err := b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: "dialog1", Picks: []questions.Pick{{Choices: []int{1}}, {Text: "both"}}})
		require.NoError(t, err)
		assert.Equal(t, string(screen.Resolved), res)
		call := b.dialogs.AnswerCalls()[0]
		assert.Equal(t, "dialog1", call.Key)
		assert.Equal(t, task.Pane, call.Look.Pane.ID)
		assert.Equal(t, []screen.Pick{{Choices: []int{1}}, {Text: "both"}}, call.Picks)

		choice := 2
		_, err = b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: "run1", Choice: &choice})
		require.NoError(t, err)
		require.Len(t, b.dialogs.PermitCalls(), 1)
		assert.Equal(t, 2, b.dialogs.PermitCalls()[0].Choice)

		b.dialogs.AnswerFunc = func(context.Context, screen.Look, string, []screen.Pick) (screen.Result, error) {
			return "", errors.New("the session's question changed")
		}
		_, err = b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: "dialog1"})
		require.EqualError(t, err, "the session's question changed")
		assert.False(t, b.IsAnswered(task.ID))

		b.runs(task.Session, "else")
		_, err = b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: "dialog1"})
		require.ErrorIs(t, err, live.ErrEnded)
		_, err = b.Answer(b.ctx(), questions.Answer{Task: 999, Key: "dialog1"})
		require.ErrorIs(t, err, store.ErrNotListed)
		assert.Len(t, b.dialogs.AnswerCalls(), 2)
	})
}

func TestWindow_TaskTakesOneAnswerAtATime(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cPrompt(b, task, agterm.Left, "trust1")
		b.dialogs.PressFunc = func(ctx context.Context, _ screen.Look, _ string, _ int) (screen.Result, error) {
			_, err := b.Press(ctx, task.ID, "trust1", 0)
			require.ErrorIs(t, err, errAnswering)
			_, err = b.Answer(ctx, questions.Answer{Task: task.ID, Key: "trust1"})
			require.ErrorIs(t, err, errAnswering)
			require.ErrorIs(t, b.CloseCard(ctx, questions.Close{Task: task.ID, Key: "trust1"}), errAnswering)
			for _, pick := range []string{tasks.PickPause, tasks.PickStop, tasks.PickStopRemove, tasks.PickRemove} {
				require.ErrorIs(t, b.StopOne(ctx, cStop(b, task.ID), pick), store.RefusedError("Your answer is still on its way to it"))
			}
			return screen.Sent, nil
		}
		res, err := b.Press(b.ctx(), task.ID, "trust1", 0)
		require.NoError(t, err)
		assert.Equal(t, string(screen.Sent), res)
		assert.Len(t, b.dialogs.PressCalls(), 1)
		_, open := b.app.Session(task.Session)
		assert.True(t, open)
	})
}

// regression: an answer between the look of a pause and the end of its session counted as sent
func TestWindow_AnAnswerWaitsForAPauseThatHasBegun(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cDialog(b, task, cQuestion("Which?", "a", "b"))
		answers := make(chan error, 1)
		b.sessions.ReopenFunc = func(_ agterm.Session, t store.Task) (store.Reopen, error) {
			go func() {
				_, err := b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: "dialog1"})
				answers <- err
			}()
			for i := 0; i < 100_000 && !b.IsAnswered(task.ID); i++ {
				runtime.Gosched()
			}
			assert.False(b.t, b.IsAnswered(task.ID))
			return store.Reopen{Conversation: t.Conversation, Cwd: b.dir, Launcher: "claude"}, nil
		}
		require.NoError(t, b.StopOne(b.ctx(), cStop(b, task.ID), tasks.PickPause))
		require.ErrorIs(t, <-answers, live.ErrEnded)
		assert.Empty(t, b.dialogs.AnswerCalls())
	})
}

func TestWindow_KeyGoesOnlyToThePromptThatWasSeen(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(b *bench, t store.Task)
		want   error
	}{
		{"another prompt", func(b *bench, t store.Task) { b.prompts[t.Pane] = screen.Prompt{Keys: &screen.Keys{Key: "plan1"}} }, errNoKey},
		{"nothing that can be answered", func(b *bench, t store.Task) { b.prompts[t.Pane] = screen.Prompt{Error: "odd"} }, errNoKey},
		{"its work goes on", func(b *bench, t store.Task) { b.works(t) }, errNoKey},
		{"another conversation", func(b *bench, t store.Task) { b.runs(t.Session, "else") }, errNoKey},
		{"a closed session", func(b *bench, t store.Task) { b.app.Close(t.Session) }, errNoKey},
		{"a removed task", func(b *bench, t store.Task) { require.NoError(b.t, b.Store.Halt(b.ctx(), cTask(b, t.ID), true)) }, store.ErrNotListed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				cPrompt(b, task, agterm.Left, "trust1")
				tt.change(b, task)
				_, err := b.Press(b.ctx(), task.ID, "trust1", 0)
				require.ErrorIs(t, err, tt.want)
				assert.Empty(t, b.dialogs.PressCalls())
				if errors.Is(tt.want, errNoKey) {
					require.ErrorIs(t, b.CloseCard(b.ctx(), questions.Close{Task: task.ID, Key: "trust1"}), errNotClosed)
					assert.Empty(t, b.dialogs.CloseCalls())
				}
				assert.False(t, b.IsAnswered(task.ID))
			})
		})
	}
}

func TestWindow_PromptOfTheOtherAgentIsAnsweredInItsPane(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cPrompt(b, task, agterm.Right, "run1")
		_, err := b.Press(b.ctx(), task.ID, "run1", 2)
		require.NoError(t, err)
		require.Len(t, b.dialogs.PressCalls(), 1)
		call := b.dialogs.PressCalls()[0]
		assert.Equal(t, "PEER", call.Look.Pane.ID)
		assert.Equal(t, 2, call.Choice)
	})
}

func TestWindow_FolderIsTrustedFromThePage(t *testing.T) {
	inWindow(t, func(b *bench) {
		cMute(b)
		b.sessions.TrustFunc = func(context.Context, sessions.Place, string, string) (bool, error) { return true, nil }
		task := cGiven(b, "fix the lexer")
		b.prompts[task.Pane] = screen.Prompt{Keys: &screen.Keys{Key: "trust1"}}
		b.round()
		assert.Equal(t, rows.Needs, b.rowAt(task.ID).State)
		_, err := b.Press(b.ctx(), task.ID, "trust1", 0)
		require.NoError(t, err)
		require.Len(t, b.dialogs.PressCalls(), 1)
		assert.Empty(t, b.dialogs.PressCalls()[0].Look.Conversation, "it has no conversation yet")
	})
}

func TestWindow_ClosedQuestionStaysAsALineToAnswerInTheBox(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		need := cAsks(b, task, "Merge it?", "Yes (Recommended)", "No")
		require.NoError(t, b.SwitchPilot(b.ctx(), true))
		b.round()
		require.Equal(t, "running", cClock(b, task.ID))
		require.NoError(t, b.CloseCard(b.ctx(), questions.Close{Task: task.ID, Need: need}))
		row := b.rowAt(task.ID)
		assert.Equal(t, []any{rows.Needs, need, true}, []any{row.State, row.Need, row.Free})
		assert.Equal(t, -1, cTask(b, task.ID).Pilot, "or autopilot would answer what the user closed")
		cPass(b, 15)
		assert.Empty(t, cAnswers(b, task.ID))
		line, err := b.Store.Entry(b.ctx(), b.id, need)
		require.NoError(t, err)
		assert.Contains(t, line.Text, "Yes")
	})
}

func TestWindow_ClosedPromptBecomesAQuestionOnlyWhenItEndedTheTurn(t *testing.T) {
	t.Parallel()
	question := cQuestion("Which fruit?", "Apple", "Pear")
	tests := []struct {
		name       string
		ended      bool
		unanswered []agents.Question
		want       string
	}{
		{"a dialog", true, []agents.Question{question}, "**Question closed without an answer:** Which fruit?\n\n- Apple\n- Pear"},
		{"a prompt", true, nil, "**Closed without an answer:**\n\n    It wants to run: make *all*\n    now"},
		{"one that lets the turn go on", false, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				turn := b.turns[b.claudes[task.Pane]]
				time.Sleep(time.Second)
				turn.Said, turn.SaidAt = "Both are ripe.", b.live.Now()
				if tt.unanswered == nil {
					turn.Calls = []agents.Call{{ID: "c1", Command: "make *all*\nnow"}}
				}
				b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
					s.Status, s.StatusPane, s.ActivePanes = agterm.StatusBlocked, agterm.Left, nil
				})
				if tt.unanswered != nil {
					cDialog(b, task, question)
				}
				b.prompts[task.Pane] = screen.Prompt{Permission: &screen.Permission{Key: "p1"}}
				b.round()
				b.dialogs.CloseFunc = func(context.Context, screen.Look, string) (bool, error) {
					turn.Ask, turn.Calls, turn.Unanswered = nil, nil, tt.unanswered
					if tt.ended {
						turn.State, turn.Ended = agents.Stopped, b.live.Now()
					}
					b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Status = agterm.StatusIdle })
					return tt.ended, nil
				}
				require.NoError(t, b.CloseCard(b.ctx(), questions.Close{Task: task.ID, Key: "p1"}))
				row := b.rowAt(task.ID)
				if !tt.ended {
					assert.Zero(t, cTask(b, task.ID).Need)
					return
				}
				require.NotZero(t, row.Need)
				line, err := b.Store.Entry(b.ctx(), b.id, row.Need)
				require.NoError(t, err)
				assert.Equal(t, tt.want, line.Text)
				lines, err := b.Store.Lines(b.ctx(), b.id, task.ID)
				require.NoError(t, err)
				assert.Equal(t, "Both are ripe.", lines[len(lines)-2].Text)
				cPass(b, 3)
				assert.Equal(t, row.Need, b.rowAt(task.ID).Need, "it stays until the user answers")
			})
		})
	}
}

func TestWindow_CardThatAutopilotAnsweredCannotBeClosed(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		need := cAsks(b, task, "Now?", "Yes (Recommended)")
		cOver(b, task.ID)
		require.EqualError(t, b.CloseCard(b.ctx(), questions.Close{Task: task.ID, Need: need}), "Autopilot has answered this one already. The next one waits for you")
		assert.Len(t, cMail(b, store.MailPilot), 1)
	})
}

func TestWindow_RowIsAnewOnceAnAnswerReturns(t *testing.T) {
	goesOn := func(b *bench, task store.Task) { b.prompts[task.Pane] = screen.Prompt{}; b.works(task) }
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cDialog(b, task, cQuestion("Which?", "a", "b"))
		b.dialogs.AnswerFunc = func(context.Context, screen.Look, string, []screen.Pick) (screen.Result, error) {
			goesOn(b, task)
			return screen.Resolved, nil
		}
		_, err := b.Answer(b.ctx(), questions.Answer{Task: task.ID, Key: "dialog1", Picks: []questions.Pick{{Choices: []int{1}}}})
		require.NoError(t, err)
		assert.Equal(t, rows.Working, b.rowAt(task.ID).State)

		cPrompt(b, task, agterm.Left, "trust1")
		b.dialogs.PressFunc = func(context.Context, screen.Look, string, int) (screen.Result, error) {
			goesOn(b, task)
			return screen.Resolved, nil
		}
		_, err = b.Press(b.ctx(), task.ID, "trust1", 0)
		require.NoError(t, err)
		assert.Equal(t, rows.Working, b.rowAt(task.ID).State)
	})
}

func TestWindow_ClosedPromptStaysAQuestionWhenThePageGoesAway(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cDialog(b, task, cQuestion("Which?", "a", "b"))
		ctx, cancel := context.WithCancel(b.ctx())
		b.dialogs.CloseFunc = func(context.Context, screen.Look, string) (bool, error) {
			cancel()
			turn := b.turns[b.claudes[task.Pane]]
			turn.State, turn.Ended, turn.Unanswered, turn.Ask = agents.Stopped, b.live.Now(), turn.Ask.Questions, nil
			return true, nil
		}
		require.NoError(t, b.CloseCard(ctx, questions.Close{Task: task.ID, Key: "dialog1"}))
		assert.NotZero(t, cTask(b, task.ID).Need)
	})
}
