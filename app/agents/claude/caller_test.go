package claude

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoginEnv_StaysOnTheAccountOfItsFolder(t *testing.T) {
	env := []string{"ANTHROPIC_BASE_URL=x", "CLAUDE_CONFIG_DIR=y", "OTHER=z"}
	for name, tt := range map[string]struct {
		folder string
		want   []string
	}{
		"no folder":        {"", []string{"OTHER=z"}},
		"the usual folder": {"/home/user/.claude", []string{"OTHER=z"}},
		"its own folder":   {"/srv/own", []string{"OTHER=z", "CLAUDE_CONFIG_DIR=/srv/own"}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, LoginEnv(env, tt.folder, "/home/user"))
		})
	}
	assert.Equal(t, []string{"ANTHROPIC_BASE_URL=x", "CLAUDE_CONFIG_DIR=y", "OTHER=z"}, env)
}
