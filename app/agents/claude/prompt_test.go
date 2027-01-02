package claude

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/words"
)

func TestAgent_SkillUseFindsASkillAndNoPath(t *testing.T) {
	a := with(config.Settings{})
	tests := []struct {
		text  string
		calls bool
	}{
		{"/commit", true},
		{"fix it, then /action:copy", true},
		{"look\n/pr-done now", true},
		{"run /commit.", true},
		{"run /commit, then rest", true},
		{"look\u00a0/commit", true},
		{"see /tmp/a.png and /commit", true},
		{"see /tmp/a.png", false},
		{"see /my-app/x.y", false},
		{"see /über/x", false},
		{"and/or", false},
		{"fix it", false},
		{"/Commit", false},
		{"$commit", false},
		{"https://x.y/commit", false},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			_, calls := a.SkillUse(tt.text)
			assert.Equal(t, tt.calls, calls)
		})
	}
}

func TestAgent_AddPromptIsForOneRole(t *testing.T) {
	a := with(config.Settings{})
	assert.Contains(t, a.AddPrompt(agents.Working), "AskUserQuestion")
	assert.NotContains(t, a.AddPrompt(agents.Working), "subagent")
	assert.Contains(t, a.AddPrompt(agents.Supervising), "Agent tool, `subagent_type` chat")
	assert.NotContains(t, a.AddPrompt(agents.Chatting), "Agent tool")
	assert.Empty(t, a.AddPrompt(agents.Role(9)))
}

// regression: a text of the user from before the head was added here would get a second one
func TestAgent_TheHeadOfTheChatsStandsOnce(t *testing.T) {
	a := with(config.Settings{Claude: []string{"claude"}})
	for text, want := range map[string]string{
		"# Chats":                              chatHead + "# Chats",
		"---\nname: chat\nmodel: x\n---\nMine": "---\nname: chat\nmodel: x\n---\nMine",
		"---\r\nname: chat\r\n---\r\nMine":     "---\r\nname: chat\r\n---\r\nMine",
	} {
		got, err := a.Supervisor("claude", agents.Brief{Chats: text})
		require.NoError(t, err)
		assert.Equal(t, want, got.Files[".claude/agents/chat.md"])
	}
}

func TestName_IsThatOfACommandWithoutOne(t *testing.T) { assert.Equal(t, words.Usual, Name) }
