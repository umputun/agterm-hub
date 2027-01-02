package hub

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/proc"
)

// chats is a program that brings no chat, or at its second run what cannot be read.
type chats struct{ broken, ran bool }

func (c *chats) Run(context.Context, proc.Command) ([]byte, error) {
	if c.broken && c.ran {
		return []byte("no json"), nil
	}
	c.ran = true
	return []byte(`{"conversations":[]}`), nil
}

// tickets answers for a GitLab with one issue, and for a Claude that repeats what it was told to go by.
type tickets struct{}

func (tickets) Run(_ context.Context, cmd proc.Command) ([]byte, error) {
	line := strings.Join(cmd.Args, " ")
	switch {
	case cmd.Model.Line != "" && strings.Contains(line, "all is done"):
		return []byte(`{"structured_output":{"summary":"","action":"done","owes":"","next":"All is done"}}`), nil
	case cmd.Model.Line != "":
		return []byte(`{"structured_output":{"summary":"It is about the feed.","action":"work","owes":"me","next":"Fix it"}}`), nil
	case strings.HasSuffix(line, " user"):
		return []byte(`{"username":"me"}`), nil
	case strings.Contains(line, "assigned_to_me"):
		return []byte(`[{"iid":5,"project_id":7,"title":"t","references":{"full":"group/app#5"}}]`), nil
	}
	return []byte("[]"), nil
}

func TestJudge_GoesByTheRulesOfTheUser(t *testing.T) {
	cfg, err := config.Load(t.TempDir())
	require.NoError(t, err)
	p := Params{Folder: t.TempDir(), Home: t.TempDir(), Config: cfg, Run: tickets{}}
	const link = "https://gitlab.com/group/app/-/issues/5"
	said, err := Judge(t.Context(), p, link)
	require.NoError(t, err)
	assert.Equal(t, "Judge: Claude (haiku)\nIt needs you: Fix it\nIt is about the feed.", said)
	require.NoError(t, cfg.SetText("texts/judge-gitlab.md", new("all is done")))
	said, err = Judge(t.Context(), p, link)
	require.NoError(t, err)
	assert.Equal(t, "Judge: Claude (haiku)\nIt needs nobody: All is done", said)
	_, err = Judge(t.Context(), p, "https://gitlab.com/group/app/-/issues/6")
	require.ErrorContains(t, err, "assigned to you")
	assert.NoFileExists(t, p.path("items.db"))
}

func TestTryMessages_RunsTheProgramOfTheSettingsOrAnotherOne(t *testing.T) {
	cfg, err := config.Load(t.TempDir())
	require.NoError(t, err)
	p := Params{Folder: t.TempDir(), Home: t.TempDir(), Config: cfg, Run: &chats{}}
	_, err = TryMessages(t.Context(), p, "")
	require.ErrorContains(t, err, "no program is set")
	require.NoError(t, cfg.Set("messages-command", new("chats")))
	for _, program := range []string{"", "other"} {
		said, failed := TryMessages(t.Context(), p, program)
		require.NoError(t, failed)
		assert.Contains(t, said, "The first run brought no post")
	}
	p.Run = &chats{broken: true}
	_, err = TryMessages(t.Context(), p, "")
	require.ErrorContains(t, err, "First run, with an empty cursor: 0 conversations", "what went right is said too")
	require.ErrorContains(t, err, "did not print what docs/messages.md says")
	assert.NoFileExists(t, p.path("messages.db"))
}
