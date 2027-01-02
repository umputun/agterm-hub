package setup

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProgram_SurvivesAnUpgrade(t *testing.T) {
	root := t.TempDir()
	put := func(parts ...string) string {
		path := filepath.Join(append([]string{root}, parts...)...)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, nil, 0o600))
		return path
	}
	formula := put("one", "Cellar", "agterm-hub", "1.0.0", "bin", "agterm-hub")
	cask := put("two", "Caskroom", "agterm-hub", "1.0.0", "agterm-hub")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "one", "bin"), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "two", "bin"), 0o750))
	require.NoError(t, os.Symlink(formula, filepath.Join(root, "one", "bin", "agterm-hub")))
	require.NoError(t, os.Symlink(cask, filepath.Join(root, "two", "bin", "agterm-hub")))
	loose := put("three", "Cellar", "agterm-hub", "1.0.0", "bin", "agterm-hub")

	assert.Equal(t, filepath.Join(root, "one", "bin", "agterm-hub"), Program(formula))
	assert.Equal(t, filepath.Join(root, "two", "bin", "agterm-hub"), Program(cask))
	assert.Equal(t, loose, Program(loose))
	assert.Equal(t, "/usr/local/bin/agterm-hub", Program("/usr/local/bin/agterm-hub"))
	assert.Equal(t, "/gone/Cellar/x/agterm-hub", Program("/gone/Cellar/x/agterm-hub"))
}

func TestPrograms_Run(t *testing.T) {
	t.Setenv("HUB_TEST", "/of/this/process")
	show := []string{"-c", `printf %s "${HUB_TEST-none}"`}

	out, err := Programs{}.Run(t.Context(), []string{"HUB_TEST="}, "/bin/sh", show)
	require.NoError(t, err)
	assert.Equal(t, "none", string(out))
	out, err = Programs{}.Run(t.Context(), []string{"HUB_TEST=/a b"}, "/bin/sh", show)
	require.NoError(t, err)
	assert.Equal(t, "/a b", string(out))

	out, err = Programs{}.Run(t.Context(), []string{"HUB_TEST="}, "/bin/sh", []string{"-c", "echo out; echo why >&2; exit 3"})
	require.ErrorContains(t, err, "why")
	assert.Equal(t, "out\n", string(out))
	_, err = Programs{}.Run(t.Context(), []string{"HUB_TEST="}, "/bin/sh", []string{"-c", "exit 3"})
	require.ErrorContains(t, err, "exit status 3")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = Programs{}.Run(ctx, []string{"HUB_TEST="}, "/bin/sh", show)
	require.ErrorIs(t, err, context.Canceled)
}

func TestQuote(t *testing.T) {
	assert.Equal(t, "/opt/bin/agterm-hub", Quote("/opt/bin/agterm-hub"))
	assert.Equal(t, `'/it'\''s here/hub'`, Quote("/it's here/hub"))
	assert.Equal(t, "''", Quote(""))
}
