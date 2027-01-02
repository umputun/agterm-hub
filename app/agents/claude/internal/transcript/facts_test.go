package transcript

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
)

const testPage = "11111111-2222-3333-4444-555555555555"

type factsHome struct{ one, two string }

func newFactsHome(t *testing.T) factsHome {
	t.Helper()
	dir := t.TempDir()
	return factsHome{one: filepath.Join(dir, "one"), two: filepath.Join(dir, "two")}
}

func (h factsHome) write(t *testing.T, folder, conversation string, rows ...fields) {
	t.Helper()
	writeTo(t, filepath.Join(folder, "projects", "-p", conversation+".jsonl"), jsonl(t, rows...)+"cut off {")
}

func (h factsHome) work(conversations ...string) Work {
	return Work{Folders: []string{h.one, h.two}, Conversations: conversations, Spans: []agents.Span{{Since: base + 50, Until: base + 200}, {Since: base + 300, Until: base + 400}}}
}

func messageAt(second float64, id, model, effort string, tokens int, blocks ...any) fields {
	return rowAt(second, "assistant", fields{"effort": effort, "message": fields{"id": id, "model": model, "usage": fields{"output_tokens": tokens}, "content": blocks}})
}

func TestReadFacts_WhatALogTells(t *testing.T) {
	ask := func(id string) fields { return callBlock(id, "AskUserQuestion", fields{}) }
	run := func(id, command string) fields { return callBlock(id, "Bash", fields{"command": command}) }
	msg := func(id string, tokens int, blocks ...any) fields {
		return messageAt(100, id, "claude-opus", "high", tokens, blocks...)
	}
	result := func(id string, content any) fields {
		return userAt(100, []any{fields{"type": "tool_result", "tool_use_id": id, "content": content}})
	}
	link := rowAt(100, "pr-link", fields{"prUrl": "https://github.com/a/b/pull/9"})
	h := newFactsHome(t)
	h.write(t, h.two, "C1",
		msg("m1", 5, ask("q1")), msg("m1", 30, ask("q2")), msg("m2", 10, ask("q3"), run("b1", "cd /x && revmux --task pr-9 --run 01-initial --no-tui")),
		msg("m3", 10, run("b2", "revmux --run=01-initial \\\n  --task=pr-9"), run("b3", "revmux web --task pr-9 --run 02; revmux --help"),
			run("b4", "'/x y/launch-revmux.sh' --task pr-9 --run 02 > f.json")),
		result("q1", "Your questions have been answered: ..."), resultAt(100, "q2", true),
		result("b5", []any{textBlock("webrev: page " + testPage + "\n{}")}), result("b6", "webrev: page "+testPage),
		msg("m5", 0, run("c1", "cd /x && tea pulls create --title t"), run("c2", "tea pulls 7"), run("c3", "glab mr create")),
		result("c1", "like https://git.example.com/a/x/pulls/3\nhttps://git.example.com/a/x/pulls/8\n"), result("c2", "https://git.example.com/a/x/pulls/7"), result("c3", "failed"),
		link, link, rowAt(100, "pr-link", fields{"prUrl": "file:///x"}), messageAt(100, "m4", "<synthetic>", "low", 7),
		fields{"type": "assistant", "timestamp": nil}, rowAt(100, "assistant", fields{"message": "odd"}))
	got, found, err := ReadFacts(t.Context(), h.work("C1"))
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, Facts{Answered: []string{testPage, "q1"}, Rounds: 2, PRs: []string{"https://git.example.com/a/x/pulls/8", "https://github.com/a/b/pull/9"},
		Models: []string{"claude-opus"}, Efforts: []string{"high"}, Folders: []string{h.two}, Tokens: 50}, got)
}

func TestReadFacts_OnlyTheTimeOfTheTaskOverAllItsConversations(t *testing.T) {
	h := newFactsHome(t)
	h.write(t, h.two, "C1", messageAt(20, "m1", "claude-opus", "high", 1), messageAt(60, "m2", "claude-opus", "high", 2))
	h.write(t, h.one, "C2", messageAt(199, "m3", "claude-sonnet", "low", 4), messageAt(230, "m4", "claude-haiku", "max", 8), messageAt(350, "m5", "claude-opus", "high", 16))
	got, found, err := ReadFacts(t.Context(), h.work("C1", "C2", "gone"))
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, []any{22, []string{"claude-opus", "claude-sonnet"}, []string{"high", "low"}, []string{h.two, h.one}}, []any{got.Tokens, got.Models, got.Efforts, got.Folders})
}

func TestReadFacts_WithoutARowNothingIsKnown(t *testing.T) {
	h := newFactsHome(t)
	_, found, err := ReadFacts(t.Context(), h.work("C1"))
	require.NoError(t, err)
	assert.False(t, found)
	h.write(t, h.one, "C1", messageAt(250, "m1", "claude-opus", "high", 1))
	_, found, err = ReadFacts(t.Context(), h.work("C1"))
	require.NoError(t, err)
	assert.False(t, found)
}

func TestReadFacts_EndsWithItsContext(t *testing.T) {
	h := newFactsHome(t)
	h.write(t, h.one, "C1", messageAt(100, "m1", "claude-opus", "high", 1))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := ReadFacts(ctx, h.work("C1"))
	require.ErrorIs(t, err, context.Canceled)
}
