package forge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/forge/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

// checkoutAt makes a folder look like a checkout with that origin.
func checkoutAt(t *testing.T, folder, origin string) string {
	t.Helper()
	config := "[remote \"upstream\"]\n\turl = git@a:x.git\n"
	if origin != "" {
		config += "[remote \"origin\"]\n\turl = " + origin + "\n[branch \"master\"]\n\turl = no\n"
	}
	writeFile(t, filepath.Join(folder, ".git", "config"), config)
	return folder
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
}

func TestAddress(t *testing.T) {
	for origin, want := range map[string]string{
		"git@github.com:owner/app.git":                 "github.com/owner/app",
		"ssh://git@github.com/owner/app.git":           "github.com/owner/app",
		"ssh://git@git.example.com:2222/group/app.git": "git.example.com/group/app",
		"git@github.com:42/app.git":                    "github.com/42/app",
		"https://github.com/owner/app":                 "github.com/owner/app",
		"https://github.com/owner/app.git/":            "github.com/owner/app",
		"https://me:key@git.example.com/a/b/app.git":   "git.example.com/a/b/app",
		"":  "",
		"x": "x",
	} {
		assert.Equal(t, want, Address(origin), origin)
	}
}

func TestCheckout(t *testing.T) {
	root := t.TempDir()
	app := checkoutAt(t, filepath.Join(root, "app"), "")
	writeFile(t, filepath.Join(app, "pkg", "a.go"), "")
	writeFile(t, filepath.Join(root, "tree", ".git"), "gitdir: "+filepath.Join(app, ".git", "worktrees", "tree")+"\n")
	writeFile(t, filepath.Join(app, "sub", ".git"), "gitdir: ../.git/modules/sub\n")
	for folder, want := range map[string]string{
		app: app, filepath.Join(app, "pkg"): app, filepath.Join(app, "gone", "too"): app, filepath.Join(root, "tree"): app,
		filepath.Join(app, "sub"): filepath.Join(app, "sub"), root: "",
	} {
		assert.Equal(t, want, Checkout(folder), folder)
	}
	// regression: a task without a folder got the repo of the folder the command ran in
	t.Chdir(app)
	assert.Empty(t, Checkout(""))
}

func TestOrigin(t *testing.T) {
	root := t.TempDir()
	run := &mocks.RunnerMock{RunFunc: func(_ context.Context, cmd proc.Command) ([]byte, error) {
		if filepath.Base(cmd.Args[2]) == "sub" {
			return []byte("git@c:z.git\n"), nil
		}
		return nil, errors.New("no")
	}}
	assert.Equal(t, "git@a:app.git", origin(t.Context(), run, checkoutAt(t, filepath.Join(root, "app"), "git@a:app.git")))
	assert.Empty(t, origin(t.Context(), run, checkoutAt(t, filepath.Join(root, "bare"), "")))
	writeFile(t, filepath.Join(root, "url", ".git", "config"), "[remote \"origin\"]\n\tfetch = x\n[branch \"a\"]\n\turl = no\n")
	assert.Empty(t, origin(t.Context(), run, filepath.Join(root, "url")))
	assert.Empty(t, run.RunCalls())

	assert.Equal(t, "git@c:z.git", origin(t.Context(), run, filepath.Join(root, "sub")))
	assert.Empty(t, origin(t.Context(), run, filepath.Join(root, "gone")))
}
