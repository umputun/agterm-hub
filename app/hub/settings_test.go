package hub

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/words"
)

func TestPreferences_JevIsOfferedOnceItHasAKey(t *testing.T) {
	home := t.TempDir()
	cfg, err := config.Load(t.TempDir())
	require.NoError(t, err)
	p := preferences{cfg.Origins(t.TempDir()), words.New(cfg, "/bin/agterm-hub"), home, func() {}}
	offers := func() (res []string) {
		for _, o := range p.Options() {
			if slices.Contains(o.Choices, "jev") {
				res = append(res, o.Name)
			}
		}
		return res
	}
	assert.Empty(t, offers())
	require.NoError(t, p.Set("jev-key-file", new("~/key")))
	assert.Empty(t, offers())
	require.NoError(t, p.Set("judge-gitlab", new("jev")))
	assert.Equal(t, []string{"judge-gitlab"}, offers())
	assert.Equal(t, "jev", cfg.Settings().JudgeGitlab)
	require.NoError(t, os.WriteFile(filepath.Join(home, "key"), []byte("k"), 0o600))
	assert.Equal(t, []string{"judge", "judge-private", "judge-gitlab"}, offers())
	require.NoError(t, p.Set("judge-gitlab", nil))
	require.NoError(t, os.Remove(filepath.Join(home, "key")))
	assert.Empty(t, offers())
	require.NoError(t, p.Set("jev-key-file", &home))
	assert.Empty(t, offers())
}

func TestPreferences_TheLocalModelIsOfferedOnceItHasAnAddressAndAName(t *testing.T) {
	cfg, err := config.Load(t.TempDir())
	require.NoError(t, err)
	p := preferences{cfg.Origins(t.TempDir()), words.New(cfg, "/bin/agterm-hub"), t.TempDir(), func() {}}
	offered := func() bool {
		return slices.ContainsFunc(p.Options(), func(o config.Option) bool { return o.Name == "judge-gitlab" && slices.Contains(o.Choices, "local") })
	}
	assert.False(t, offered())
	require.NoError(t, p.Set("local-url", new("http://127.0.0.1:8000/v1")))
	assert.False(t, offered())
	require.NoError(t, p.Set("judge-models", new("claude=haiku, local=small")))
	assert.True(t, offered())
}

func TestPreferences_ATextWithAnErrorIsNotTaken(t *testing.T) {
	cfg, err := config.Load(t.TempDir())
	require.NoError(t, err)
	p := preferences{cfg.Origins(t.TempDir()), words.New(cfg, "/bin/agterm-hub"), t.TempDir(), func() {}}
	for name, text := range map[string]string{
		"texts/report.md": "{{.Nobody}}", "texts/judge-github.md": "{{.User}}", "texts/judge-gitlab.md": "{{", "texts/judge-jev.yaml": "questions: {}",
	} {
		require.Error(t, p.SetText(name, &text), name)
		assert.NoFileExists(t, filepath.Join(cfg.Dir(), filepath.FromSlash(name)))
	}
	assert.Empty(t, p.Problems())
	for _, text := range cfg.Texts() {
		builtin, err := cfg.Builtin(text.Name)
		require.NoError(t, err)
		require.NoError(t, p.SetText(text.Name, &builtin), text.Name)
	}
	assert.Empty(t, p.Problems())

	require.NoError(t, os.WriteFile(filepath.Join(cfg.Dir(), "texts", "judge-gitlab.md"), []byte("{{"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cfg.Dir(), "texts", "chat.md"), []byte("{{.Nobody}}"), 0o600))
	assert.Len(t, p.Problems(), 2)
}
