package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/claude/internal/hooks"
	"github.com/umputun/agterm-hub/app/agents/claude/internal/transcript"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	said   = `{"type":"assistant","timestamp":"2026-01-02T03:04:05Z","cwd":"/home/user/app","message":{"id":"m1","model":"opus"}}` + "\n"
	listed = `{"attachment":{"type":"skill_listing","isInitial":true,"content":"- %s: x","names":["%s"]}}` + "\n"
)

func logOf(t *testing.T, folder, conversation, text string) string {
	t.Helper()
	path := filepath.Join(folder, "projects", "app", conversation+".jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}

type nobody struct{ hooks.Store }

func told(t *testing.T, p Params, logs map[string]string, asked string) *Agent {
	t.Helper()
	panes := make([]map[string]any, 0, len(logs))
	for conversation, log := range logs {
		pane := map[string]any{"id": "P-" + conversation, "conversation": conversation, "log": log}
		if conversation == asked {
			pane["asked"] = transcript.Asked{ID: "ask", At: 2e9, Input: json.RawMessage(`{"questions":[{"question":"Which?"}]}`)}
		}
		panes = append(panes, pane)
	}
	data, err := json.Marshal(map[string]any{"panes": panes})
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "panes.json")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	p.Live = &Live{Store: nobody{}, Words: func(agents.Agent) Words { return nil }, Path: path,
		Serves: func(string) bool { return true }, Now: func() float64 { return 2e9 }}
	return New(p)
}

func TestAgent_FindsConversationsOnAllAccounts(t *testing.T) {
	home := t.TempDir()
	set := config.Settings{Claude: []string{"claude"}}
	a := New(Params{Settings: func() config.Settings { return set }, Home: home})
	path := logOf(t, filepath.Join(home, ".claude2"), "abab-1", said)
	assert.Empty(t, a.Record("abab-1"))

	set.Claude = append(set.Claude, "claude2=~/.claude2", "fast=~/.claude2")
	assert.Equal(t, path, a.Record("abab-1"), "changed settings count at once")
	assert.Empty(t, a.Record("abab-2"))
	facts, ok, err := a.Facts(t.Context(), []string{"abab-1"}, []agents.Span{{Until: 1e12}})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, agents.Facts{Accounts: []string{"claude2"}, Models: []string{"opus"}}, facts)
}

func TestAgent_TurnOfAConversation(t *testing.T) {
	home := t.TempDir()
	path := logOf(t, filepath.Join(home, "elsewhere"), "abab-1", `{"type":"user","timestamp":"2026-01-02T03:04:05Z","message":{"role":"user","content":"go"}}`+"\n")
	a := told(t, Params{Settings: func() config.Settings { return config.Settings{} }, Home: home}, map[string]string{"abab-1": path}, "abab-1")
	turn, err := a.Turn("abab-1", false)
	require.NoError(t, err)
	assert.Equal(t, agents.Running, turn.State, "where the hooks say it is")
	require.NotNil(t, turn.Ask, "a hook tells of a question before the log")
	assert.Equal(t, "ask", turn.Ask.ID)
	for _, none := range []string{"", "abab-2"} {
		turn, err = a.Turn(none, true)
		require.NoError(t, err)
		assert.Equal(t, agents.None, turn.State)
	}
}

func TestAgent_LaunchersAndFolderOfAConversation(t *testing.T) {
	home := t.TempDir()
	path := logOf(t, filepath.Join(home, ".claude2"), "abab-1", said)
	require.NoError(t, os.Symlink(filepath.Join(home, ".claude2"), filepath.Join(home, "linked")))
	logs := map[string]string{"abab-1": path, "abab-2": logOf(t, filepath.Join(home, "elsewhere"), "abab-2", said),
		"abab-3": filepath.Join(filepath.Dir(path), "abab-3.jsonl")}
	set := config.Settings{Claude: []string{"claude", "claude2=~/.claude2", "fast=~/linked"}}
	a := told(t, Params{Settings: func() config.Settings { return set }, Home: home}, logs, "")
	for _, tt := range []struct {
		name, conversation string
		accounts           []string
		folder             string
		gone               bool
	}{
		{"all commands of its account", "abab-1", []string{"claude2", "fast"}, "/home/user/app", false},
		{"with no account", "abab-2", nil, "/home/user/app", false},
		{"gone", "abab-3", nil, "", true},
		{"unknown", "abab-4", nil, "", false},
		{"none", "", nil, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.accounts, a.Launchers(tt.conversation))
			folder, err := a.Folder(tt.conversation)
			assert.Equal(t, tt.gone, err != nil)
			assert.Equal(t, tt.folder, folder)
		})
	}
}

func TestAgent_SkillsOfTheFirstThatHasAny(t *testing.T) {
	home := t.TempDir()
	folder := filepath.Join(home, ".claude")
	list := func(name string) string { return strings.ReplaceAll(listed, "%s", name) }
	logOf(t, folder, "none", "{}\n")
	logOf(t, folder, "boss", list("ship"))
	logOf(t, filepath.Join(home, ".claude2"), "new", "{}\n")
	logOf(t, filepath.Join(home, ".claude2"), "before", list("older"))
	set := config.Settings{Claude: []string{"claude", "claude2=~/.claude2"}}
	a := New(Params{Settings: func() config.Settings { return set }, Home: home})
	for _, tt := range []struct {
		name string
		of   []string
		want []agents.Skill
	}{
		{"a later one", []string{"none", "boss"}, []agents.Skill{{Name: "ship", About: "x"}}},
		{"the one before the last", []string{"none", "new"}, []agents.Skill{{Name: "older", About: "x"}}},
		{"no conversation", nil, []agents.Skill{}},
		{"unknown ones", []string{"", "gone"}, []agents.Skill{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := a.Skills(tt.of...)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestAgent_SubagentSeen(t *testing.T) {
	home := t.TempDir()
	path := logOf(t, filepath.Join(home, ".claude"), "abab-1", "{}\n")
	own := filepath.Join(filepath.Dir(path), "abab-1", "subagents", "agent-a1.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(own), 0o750))
	require.NoError(t, os.WriteFile(own, nil, 0o600))
	require.NoError(t, os.Chtimes(own, time.Unix(100, 0), time.Unix(100, 0)))
	a := New(Params{Settings: func() config.Settings { return config.Settings{Claude: []string{"claude"}} }, Home: home})
	assert.InDelta(t, 100, a.SubagentSeen("abab-1", "a1"), 0)
	for _, of := range [][2]string{{"abab-1", "a2"}, {"abab-1", ""}, {"abab-1", "../agent-a1"}, {"abab-2", "a1"}} {
		assert.Zero(t, a.SubagentSeen(of[0], of[1]), of)
	}
}

func TestLabels_HaveTheWordingOfOlderLogs(t *testing.T) {
	assert.Equal(t, []string{words.LabelForwarded, words.LabelForwardedOnce}, labels.Forward)
	assert.Subset(t, labels.Other, []string{words.LabelAsk, words.LabelAskOnce, words.LabelProgram})
}
