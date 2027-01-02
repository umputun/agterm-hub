package board

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/store"
)

func (b *bench) session(name, context, parent string) string {
	id := b.app.AddSession(agtermtest.Session{Name: name, Workspace: "work", Cwd: b.project, Context: context, Parent: parent,
		Left: agtermtest.Pane{Foreground: []string{"claude"}}})
	b.runs(id, name)
	return id
}

func TestAdding_Check(t *testing.T) {
	require.NoError(t, tasks.Adding{Title: "PR #5, the lexer", Source: "review-bot"}.Check())
	require.EqualError(t, tasks.Adding{Title: "a “title”"}.Check(), "TITLE is up to 80 plain characters")
	assert.EqualError(t, tasks.Adding{Title: "a", Source: "Review Bot"}.Check(), "--from is a short name of lowercase letters, digits and dashes")
}

func TestWindow_ASessionAddsItself(t *testing.T) {
	inWindow(t, func(b *bench) {
		id := b.session("side", "the parser", "")
		by := store.Caller{Window: b.id, Session: id, Pane: b.pane(id), Conversation: "side"}
		said, here, err := b.Add(b.ctx(), tasks.Adding{Title: "fix the parser", Caller: by, Agent: "claude"})
		require.NoError(t, err)
		assert.True(t, here)
		assert.Equal(t, "task 1\n\n"+b.wordsFor("claude").Report(), said)
		task := b.taskAt(1)
		assert.Equal(t, [4]string{"the parser", rows.SourceSession, b.project, "side"}, [4]string{task.Line, task.Source, task.Project, task.Conversation})
		assert.False(t, task.Quiet)
		assert.Empty(t, b.takes(task))

		said, _, err = b.Add(b.ctx(), tasks.Adding{Title: "fix the printer", Caller: by, Agent: "claude"})
		require.NoError(t, err)
		assert.Contains(t, said, "task 1, added before")
		assert.Equal(t, "fix the printer", b.taskAt(1).Title)

		by.Conversation = ""
		_, _, err = b.Add(b.ctx(), tasks.Adding{Title: "x", Caller: by, Agent: "claude"})
		assert.EqualError(t, err, "Only Claude Code in the left pane can add its own session")
	})
}

func TestWindow_AProgramAddsASession(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.ShownSources = []string{"shown"}
		for i, source := range []string{"hidden", "shown"} {
			id := b.session(source, "pr #5: a title", "")
			said, here, err := b.Add(b.ctx(), tasks.Adding{Title: "PR #5", Source: source, Session: id})
			require.NoError(t, err)
			assert.True(t, here)
			assert.Equal(t, "task "+num(int64(i+1)), said)
			task := b.taskAt(int64(i + 1))
			assert.Equal(t, source == "hidden", task.Quiet)
			assert.Equal(t, map[string]string{"hidden": "pr #5: a title", "shown": ""}[source], task.Line)
			assert.Equal(t, []string{b.wordsFor("claude").Joined()}, b.takes(task))
		}
	})
}

func TestWindow_AHandoffClosesAfterItsResultAndKnowsTheOthers(t *testing.T) {
	inWindow(t, func(b *bench) {
		first := b.task("fix the lexer")
		id := b.session("handed", "", b.home)
		_, _, err := b.Add(b.ctx(), tasks.Adding{Title: "fix the parser", Session: id, Handoff: true, Caller: callerOf(first)})
		require.NoError(t, err)
		added := b.taskAt(2)
		assert.True(t, added.Opened)
		assert.Equal(t, b.home, added.Parent)
		got := b.takes(added)
		require.Len(t, got, 2)
		assert.Equal(t, b.wordsFor("claude").Followed(), got[0])
		assert.Contains(t, got[1], "“fix the lexer”, task 1")
		got = b.takes(first)
		require.Len(t, got, 1)
		assert.Contains(t, got[0], "“fix the parser”, task 2")
	})
}

func TestWindow_WhatCannotBeAdded(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, id := range []string{"elsewhere", b.hub} {
			_, here, err := b.Add(b.ctx(), tasks.Adding{Title: "x", Session: id})
			require.NoError(t, err)
			assert.False(t, here)
		}
		page := b.app.AddSession(agtermtest.Session{Name: "page", Content: "page"})
		_, here, err := b.Add(b.ctx(), tasks.Adding{Title: "x", Session: page})
		assert.True(t, here)
		assert.EqualError(t, err, "Only a session of this Mac with a terminal can be added")
	})
}

func TestWindow_ASessionThatAddsItselfKeepsItsAgent(t *testing.T) {
	inWindow(t, func(b *bench) {
		id := b.app.AddSession(agtermtest.Session{Name: "side", Cwd: b.project, Left: agtermtest.Pane{Foreground: []string{"robot"}}})
		b.robots[b.pane(id)] = "robot/side"
		by := store.Caller{Window: b.id, Session: id, Pane: b.pane(id), Conversation: "robot/side"}
		_, _, err := b.Add(b.ctx(), tasks.Adding{Title: "x", Caller: by, Agent: "claude"})
		require.Error(t, err, "it is another agent")
		_, here, err := b.Add(b.ctx(), tasks.Adding{Title: "fix the parser", Caller: by, Agent: "robot"})
		require.NoError(t, err)
		assert.True(t, here)
		task := b.taskAt(1)
		assert.Equal(t, []string{"robot", "robot/side"}, []string{task.Agent, task.Conversation})
	})
}

// regression: a session added again while agterm names no program in it got a second task
func TestWindow_ASessionWhoseProgramIsNotKnownYetKeepsItsTask(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, agent, conversation, shell string
		front                            []string
		pane                             bool
		want                             []string
	}{
		{"claude", "claude", "C9", "", nil, true, []string{"claude", "C9"}},
		{"another agent", "robot", "robot/side", "", nil, true, []string{"robot", "robot/side"}},
		{"its agent is suspended", "robot", "robot/side", "zsh", nil, true, []string{"robot", "robot/side"}},
		{"Codex in front of it", "robot", "robot/side", "", []string{"codex"}, true, []string{"robot", "robot/side"}},
		{"a shell alone", "robot", "", "zsh", nil, true, []string{"claude", ""}},
		{"no conversation", "robot", "", "", nil, true, []string{"claude", ""}},
		{"no pane", "robot", "robot/side", "", nil, false, []string{"claude", ""}},
	} {
		for _, before := range []bool{false, true} {
			if before && tt.want[1] == "" {
				continue
			}
			t.Run(fmt.Sprintf("%s, added before %t", tt.name, before), func(t *testing.T) {
				inWindow(t, func(b *bench) {
					id := b.app.AddSession(agtermtest.Session{Name: "side", Cwd: b.project, Left: agtermtest.Pane{Foreground: []string{tt.agent}}})
					map[string]map[string]string{"claude": b.claudes, "robot": b.robots}[tt.agent][b.pane(id)] = tt.conversation
					a := tasks.Adding{Title: "x", Session: id}
					if before {
						_, _, err := b.Add(b.ctx(), a)
						require.NoError(t, err)
					}
					b.app.ChangeSession(id, func(s *agtermtest.Session) {
						s.Left.Foreground, s.Left.Shell = tt.front, tt.shell
						s.Left.Unnamed = tt.front == nil && tt.shell == ""
						if !tt.pane {
							s.Left.Settles = 100
						}
					})
					said, here, err := b.Add(b.ctx(), a)
					require.NoError(t, err)
					assert.True(t, here)
					assert.Equal(t, before, strings.Contains(said, "added before"))
					all, err := b.Store.Tasks(b.ctx(), b.id)
					require.NoError(t, err)
					require.Len(t, all, 1)
					assert.Equal(t, tt.want, []string{all[0].Agent, all[0].Conversation})
				})
			})
		}
	}
}

func TestWindow_AnAddedSessionIsBriefedForTheAgentThatComes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, source string
		again        func(b *bench, id string) tasks.Adding
	}{
		{"a round finds it", "", nil},
		{"a round finds that of a program", "watch", nil},
		{"a round finds that of a program with the name for a person", rows.SourceSession, nil},
		{"it is added again by another", "", func(_ *bench, id string) tasks.Adding {
			return tasks.Adding{Title: "x", Source: "watch", Session: id}
		}},
		{"it adds itself", "watch", func(b *bench, id string) tasks.Adding {
			by := store.Caller{Window: b.id, Session: id, Pane: b.pane(id), Conversation: "robot/side"}
			return tasks.Adding{Title: "x", Caller: by, Agent: "robot"}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				id := b.app.AddSession(agtermtest.Session{Name: "side", Cwd: b.project})
				_, _, err := b.Add(b.ctx(), tasks.Adding{Title: "x", Source: tt.source, Session: id})
				require.NoError(t, err)
				require.Equal(t, "claude", b.taskAt(1).Agent)

				b.app.ChangeSession(id, func(s *agtermtest.Session) { s.Left.Foreground = []string{"robot"} })
				b.robots[b.pane(id)] = "robot/side"
				if tt.again != nil {
					_, _, err = b.Add(b.ctx(), tt.again(b, id))
					require.NoError(t, err)
				}
				b.round()
				task := b.taskAt(1)
				assert.Equal(t, []string{"robot", "robot/side"}, []string{task.Agent, task.Conversation})
				want := b.wordsFor("robot").Followed()
				if tt.source != "" {
					want = b.wordsFor("robot").Joined()
				}
				assert.Equal(t, []string{want}, b.takes(task))
			})
		})
	}
}
