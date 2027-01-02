package hooks

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

func TestBroker_ANewServerKnowsWhatTheLastOneDid(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.tell(event(Prompt, now-10, nil))
	e.tell(ask(Tool, now-9, oneQuestion, nil))
	e.tell(bash(Permission, now-8, "make", nil))
	asked, commands := e.Asked("C1"), e.Permissions("C1")
	require.Len(t, commands, 1)
	e.restart()
	assert.Equal(t, "/logs/C1.jsonl", e.Log(e.Conversation("P1")))
	assert.InDelta(t, now-10, e.busy(), 0.001)
	assert.Equal(t, statusBlocked, e.Status("S1"))
	assert.Equal(t, asked, e.Asked("C1"))
	assert.Equal(t, commands, e.Permissions("C1"))
	assert.False(t, e.Listens("P1"))
	e.tell(event(Stop, now, nil))
	assert.Zero(t, e.busy())
}

func TestBroker_ANewServerKnowsThatASubagentWasAllowedBeforeTheLastTurnEnded(t *testing.T) {
	// regression: the file kept the prompt of a subagent, but not that a turn had ended the same way after it
	e := newEnv(t)
	now := store.Now()
	agent := fields{"agent_id": "a1"}
	e.tell(event(Stop, now-50, nil))
	e.tell(bash(Permission, now-30, "make", agent))
	e.tell(bash(ToolDone, now-20, "make", agent))
	require.Equal(t, statusActive, e.Status("S1"))
	e.tell(event(Stop, now, nil))
	require.Equal(t, statusCompleted, e.Status("S1"))
	e.restart()
	assert.Equal(t, statusCompleted, e.Status("S1"))
}

func TestBroker_TheFileIsForTheOwnerAloneAndReplacedInOneStep(t *testing.T) {
	e := newEnv(t)
	path := filepath.Join(e.folder, "panes.json")
	e.tell(event(Prompt, 0, nil))
	before, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), before.Mode().Perm())
	e.tell(event(ToolDone, 0, nil))
	same, err := os.Stat(path)
	require.NoError(t, err)
	assert.True(t, os.SameFile(before, same), "nothing changed")
	e.tell(event(Stop, 0, nil))
	after, err := os.Stat(path)
	require.NoError(t, err)
	assert.False(t, os.SameFile(before, after))
	left, err := filepath.Glob(path + ".*")
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestNew_AFileItCannotReadIsNone(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "deep", "panes.json")
	b := New(Params{Path: path, Now: store.Now, Serves: func(string) bool { return false }})
	_, _ = b.handle(t.Context(), event(Prompt, 0, nil))
	assert.FileExists(t, path)

	require.NoError(t, os.WriteFile(path, []byte(`{"panes":[`), 0o600))
	assert.Empty(t, New(Params{Path: path, Now: store.Now}).panes)
	require.NoError(t, os.WriteFile(path, []byte(`{"panes":[null,{"id":""},{"id":"P1","new":1}]}`), 0o600))
	assert.Len(t, New(Params{Path: path, Now: store.Now}).panes, 1)

	b = New(Params{Path: filepath.Join(path, "under a file"), Now: store.Now, Serves: func(string) bool { return false }})
	_, _ = b.handle(t.Context(), event(Prompt, 0, nil))
	assert.Equal(t, "/logs/C1.jsonl", b.Log(b.Conversation("P1")), "it goes on without the file")
}

func TestNew_AConversationInTwoPanesIsInTheNewestOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panes.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"panes":[{"id":"P1","conversation":"C1","since":1,"turned":3},{"id":"P2","conversation":"C1","since":5},
		{"id":"P3","conversation":"C1","since":2}]}`), 0o600))
	b := New(Params{Path: path, Now: store.Now})
	require.Len(t, b.panes, 1)
	assert.Contains(t, b.panes, "P2")
}
