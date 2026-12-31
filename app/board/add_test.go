package board

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

func (b *bench) session(name, context, parent string) string {
	id := b.app.AddSession(agtermtest.Session{Name: name, Workspace: "work", Cwd: b.project, Context: context, Parent: parent,
		Left: agtermtest.Pane{Foreground: []string{"claude"}}})
	b.runs(id, name)
	return id
}

func TestAdding_Check(t *testing.T) {
	require.NoError(t, Adding{Title: "PR #5, the lexer", Source: "review-bot"}.Check())
	require.EqualError(t, Adding{Title: "a “title”"}.Check(), "TITLE is up to 80 plain characters")
	assert.EqualError(t, Adding{Title: "a", Source: "Review Bot"}.Check(), "--from is a short name of lowercase letters, digits and dashes")
}

func TestWindow_ASessionAddsItself(t *testing.T) {
	inWindow(t, func(b *bench) {
		id := b.session("side", "the parser", "")
		by := store.Caller{Window: b.id, Session: id, Pane: b.pane(id), Conversation: "side"}
		said, here, err := b.Add(b.ctx(), Adding{Title: "fix the parser", Caller: by})
		require.NoError(t, err)
		assert.True(t, here)
		assert.Equal(t, "task 1\n\n"+b.Words.Report(), said)
		task := b.taskAt(1)
		assert.Equal(t, [4]string{"the parser", sourceHere, b.project, "side"}, [4]string{task.Line, task.Source, task.Project, task.Conversation})
		assert.False(t, task.Quiet)
		assert.Empty(t, b.takes(task))

		said, _, err = b.Add(b.ctx(), Adding{Title: "fix the printer", Caller: by})
		require.NoError(t, err)
		assert.Contains(t, said, "task 1, added before")
		assert.Equal(t, "fix the printer", b.taskAt(1).Title)

		by.Conversation = ""
		_, _, err = b.Add(b.ctx(), Adding{Title: "x", Caller: by})
		assert.EqualError(t, err, "Only the Claude in the left pane can add its own session")
	})
}

func TestWindow_AProgramAddsASession(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.ShownSources = []string{"shown"}
		for i, source := range []string{"hidden", "shown"} {
			id := b.session(source, "pr #5: a title", "")
			said, here, err := b.Add(b.ctx(), Adding{Title: "PR #5", Source: source, Session: id})
			require.NoError(t, err)
			assert.True(t, here)
			assert.Equal(t, "task "+num(int64(i+1)), said)
			task := b.taskAt(int64(i + 1))
			assert.Equal(t, source == "hidden", task.Quiet)
			assert.Equal(t, map[string]string{"hidden": "pr #5: a title", "shown": ""}[source], task.Line)
			assert.Equal(t, []string{b.Words.Joined()}, b.takes(task))
		}
	})
}

func TestWindow_AHandoffClosesAfterItsResultAndKnowsTheOthers(t *testing.T) {
	inWindow(t, func(b *bench) {
		first := b.task("fix the lexer")
		id := b.session("handed", "", b.home)
		_, _, err := b.Add(b.ctx(), Adding{Title: "fix the parser", Session: id, Handoff: true, Caller: callerOf(first)})
		require.NoError(t, err)
		added := b.taskAt(2)
		assert.True(t, added.Opened)
		assert.Equal(t, b.home, added.Parent)
		got := b.takes(added)
		require.Len(t, got, 2)
		assert.Equal(t, b.Words.Followed(), got[0])
		assert.Contains(t, got[1], "“fix the lexer”, task 1")
		got = b.takes(first)
		require.Len(t, got, 1)
		assert.Contains(t, got[0], "“fix the parser”, task 2")
	})
}

func TestWindow_WhatCannotBeAdded(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, id := range []string{"elsewhere", b.hub} {
			_, here, err := b.Add(b.ctx(), Adding{Title: "x", Session: id})
			require.NoError(t, err)
			assert.False(t, here)
		}
		page := b.app.AddSession(agtermtest.Session{Name: "page", Content: "page"})
		_, here, err := b.Add(b.ctx(), Adding{Title: "x", Session: page})
		assert.True(t, here)
		assert.EqualError(t, err, "Only a session of this Mac with a terminal can be added")
	})
}

func TestWindow_ASeparateCodexCannotAddItself(t *testing.T) {
	inWindow(t, func(b *bench) {
		id := b.session("side", "the parser", "")
		b.app.ChangeSession(id, func(s *agtermtest.Session) { s.Left.Foreground = []string{"codex", "-c", "x=y"} })
		by := store.Caller{Window: b.id, Session: id, Pane: b.pane(id), Conversation: "side"}
		_, _, err := b.Add(b.ctx(), Adding{Title: "fix the parser", Caller: by})
		require.ErrorContains(t, err, "Codex")
		b.app.ChangeSession(id, func(s *agtermtest.Session) { s.Left.Foreground = nil })
		_, _, err = b.Add(b.ctx(), Adding{Title: "fix", Caller: by})
		require.NoError(t, err)
		b.app.ChangeSession(id, func(s *agtermtest.Session) { s.Left.Foreground = []string{"claude"} })
		_, _, err = b.Add(b.ctx(), Adding{Title: "fix", Codex: true, Caller: by})
		require.ErrorContains(t, err, "Codex")
	})
}
