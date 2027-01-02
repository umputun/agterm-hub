package activity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/forge/activity/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

// repo is a git checkout of a test.
type repo struct {
	t      *testing.T
	folder string
}

func (r repo) git(at int64, args ...string) {
	r.t.Helper()
	//nolint:gosec // git of a test on its own folder
	cmd := exec.CommandContext(r.t.Context(), "git", append([]string{"-C", r.folder, "-c", "user.name=a", "-c", "user.email=a@example.com",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	when := fmt.Sprintf("%d +0000", at)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+when, "GIT_COMMITTER_DATE="+when, "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	require.NoError(r.t, err, string(out))
}

func (r repo) commit(at int64, files map[string]string) {
	r.t.Helper()
	for name, text := range files {
		path := filepath.Join(r.folder, name)
		require.NoError(r.t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(r.t, os.WriteFile(path, []byte(text), 0o600))
	}
	r.git(at, "add", "-A")
	r.git(at, "commit", "-q", "-m", "x")
}

func lines(n int) string { return strings.Repeat("x\n", n) }

func TestChanges_CountWhatChangedOnTheMainBranch(t *testing.T) {
	root := t.TempDir()
	r := repo{t: t, folder: filepath.Join(root, "code")}
	require.NoError(t, os.MkdirAll(filepath.Join(r.folder, "web"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "plain"), 0o700))
	const start, end = 1_790_000_000, 1_790_086_400
	const noon = start + 43_200
	r.git(start, "init", "-q", "-b", "master")
	r.commit(start-1, map[string]string{"a.py": "1\n2\n3\n"})
	r.commit(start, map[string]string{"a.py": "1\n2\nthree\nfour\n", "go.sum": lines(90), "web/vendor/b.js": lines(90), "c.bin": "\x00\x00"})
	r.commit(noon+3600, map[string]string{"block.go": "1\n"})
	r.commit(end, map[string]string{"a.py": ""})
	r.git(noon, "switch", "-q", "-c", "other", "HEAD~1")
	r.commit(noon+7200, map[string]string{"d.py": lines(50)})
	r.commit(noon+7300, map[string]string{"d.py": ""})

	now := time.Unix(end, 0)
	checkout := func(folder string) string {
		if strings.HasPrefix(folder, r.folder) {
			return r.folder
		}
		return ""
	}
	c := Changes{Run: proc.Exec{}, Checkout: checkout, Now: func() time.Time { return now }}
	day := Day{Start: start, End: end, Projects: []string{r.folder, filepath.Join(r.folder, "web"), filepath.Join(root, "plain")}, Newest: noon}
	count := func() []Code {
		c.Of(day)
		if due, ok := c.Due(); ok {
			c.Keep(due, c.Read(t.Context(), due))
		}
		rows, due := c.Of(day)
		assert.False(t, due)
		return rows
	}
	assert.Equal(t, []Code{{r.folder, 2, 3, 1}}, count())

	r.commit(noon+7400, map[string]string{"e.py": lines(7)})
	r.git(noon, "update-ref", "refs/remotes/origin/master", "master~1")
	r.git(noon, "switch", "-q", "--detach", "master~1")
	r.git(noon+7500, "merge", "-q", "--no-ff", "-m", "merge", "other")
	r.git(noon, "update-ref", "refs/remotes/origin/master", "HEAD")
	assert.Equal(t, []Code{{r.folder, 2, 3, 1}}, count())
	day.Newest += 60
	assert.Equal(t, []Code{{r.folder, 3, 10, 1}}, count())

	r.git(noon, "switch", "-q", "-C", "master", "HEAD")
	r.commit(noon+7600, map[string]string{"f.py": "1\n"})
	assert.Equal(t, []Code{{r.folder, 3, 10, 1}}, count())
	now = now.Add(codeAgain)
	assert.Equal(t, []Code{{r.folder, 4, 11, 1}}, count())
}

func TestChanges_ACountThatFailedIsNotToCome(t *testing.T) {
	c := Changes{Checkout: strings.Clone, Now: time.Now, Run: &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return nil, errors.New("slow") }}}
	day := Day{Start: 1, End: 2, Projects: []string{"/home/user/app"}}
	rows, due := c.Of(day)
	assert.Equal(t, []Code{}, rows)
	assert.True(t, due)
	wanted, ok := c.Due()
	require.True(t, ok)
	_, due = c.Of(day)
	assert.True(t, due)
	_, ok = c.Due()
	assert.False(t, ok)
	c.Keep(wanted, c.Read(t.Context(), wanted))
	rows, due = c.Of(day)
	assert.Equal(t, []Code{}, rows)
	assert.False(t, due)
}
