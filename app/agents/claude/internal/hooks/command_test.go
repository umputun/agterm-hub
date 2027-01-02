package hooks

import (
	"maps"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

func bash(hook string, at float64, command string, more fields) Event {
	all := fields{"tool_name": toolBash, "tool_input": fields{"command": command}, "cwd": "/p/app"}
	maps.Copy(all, more)
	return event(hook, at, all)
}

func (e *env) commands() []string {
	found := e.Permissions("C1")
	res := make([]string, 0, len(found))
	for _, c := range found {
		res = append(res, c.Text)
	}
	return res
}

func TestBroker_TheWholeCommandOfAPermissionIsKept(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	assert.Equal(t, []string{}, e.commands())
	assert.Equal(t, Reply{}, e.tell(bash(Permission, now-3, "make\ntest", nil)))
	e.tell(bash(Permission, now-1, "rm x", fields{"agent_id": "a1"}))
	e.tell(bash(Permission, now-2, "ls", nil))
	got := e.Permissions("C1")
	require.Len(t, got, 3)
	assert.Equal(t, []string{"rm x", "ls", "make\ntest"}, e.commands(), "newest first")
	assert.Equal(t, "/p/app", got[0].Folder)
	assert.InDelta(t, now-1, got[0].At, 0.001)
	assert.NotEqual(t, got[0].ID, got[1].ID)
	assert.Empty(t, e.Permissions("C2"))
	e.tell(event(Permission, now, fields{"tool_name": "Edit", "tool_input": fields{"command": "no"}}))
	assert.Len(t, e.commands(), 3)
}

func TestBroker_ACommandThatRanIsForgotten(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.tell(bash(Permission, now-9, "make", nil))
	e.tell(bash(Permission, now-8, "make", nil))
	newest := e.Permissions("C1")[0].ID
	e.tell(bash(Permission, now-7, "make", fields{"agent_id": "a1"}))
	e.tell(bash(ToolDone, now-6, "other", nil))
	assert.Len(t, e.commands(), 3)
	e.tell(bash(ToolDone, now-6, "make", nil))
	require.Len(t, e.Permissions("C1"), 2)
	assert.Equal(t, newest, e.Permissions("C1")[1].ID)

	e.tell(event(Stop, now-5, nil))
	assert.Len(t, e.commands(), 1, "a subagent goes on after the turn")
	e.tell(bash(ToolFailed, now-4, "make", fields{"agent_id": "a1"}))
	assert.Empty(t, e.commands())
}

func TestBroker_SoManyCommandsAreKept(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.tell(bash(Permission, now-keepSeconds-1, "old", nil))
	e.tell(bash(Permission, now, strings.Repeat("x", textMax+1), nil))
	assert.Equal(t, []string{"old"}, e.commands())
	for i := range commandsMax + 2 {
		e.tell(bash(Permission, now, strconv.Itoa(i), nil))
	}
	got := e.commands()
	assert.Len(t, got, commandsMax)
	assert.Equal(t, "9", got[0])
	assert.NotContains(t, got, "old")
}

func TestBroker_AClockSetBackDoesNotKeepACommandForGood(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.tell(bash(Permission, now+3600, "make", nil))
	e.tell(event(Prompt, now, nil))
	assert.Empty(t, e.commands())
}

func TestBroker_APermissionThatComesLateIsThatOfTheNextCallThatRan(t *testing.T) {
	// regression: the first of two calls alike took the end of the second, whose permission then stayed
	e := newEnv(t)
	now := store.Now()
	e.tell(bash(ToolDone, now-1, "make", nil))
	e.tell(bash(ToolDone, now-3, "make", nil))
	e.tell(bash(Permission, now-4, "make", nil))
	e.tell(bash(Permission, now-2, "make", nil))
	assert.Empty(t, e.commands())
}

func TestBroker_ACallThatRanEarlierLeavesALaterPermission(t *testing.T) {
	e := newEnv(t)
	now := store.Now()
	e.tell(bash(ToolDone, now-9, "make", nil))
	e.tell(bash(Permission, now-7, "make", nil))
	e.tell(bash(ToolDone, now-8, "make", nil))
	assert.Equal(t, []string{"make"}, e.commands())
	for range ranMax + 2 {
		e.tell(bash(ToolDone, now-6, "ls", nil))
	}
	assert.Len(t, e.panes["P1"].ran, ranMax)
}
