package proc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExec_Run(t *testing.T) {
	run := func(limit time.Duration, input string, args ...string) (string, error) {
		out, err := Exec{}.Run(t.Context(), Command{Args: args, Dir: t.TempDir(), Input: []byte(input), Limit: limit})
		return string(out), err
	}
	out, err := run(time.Minute, "hello", "cat")
	require.NoError(t, err)
	assert.Equal(t, "hello", out)

	_, err = run(time.Minute, "", "sh", "-c", "echo part; echo why >&2; exit 4")
	exit, ok := errors.AsType[*ExitError](err)
	require.True(t, ok)
	assert.Equal(t, ExitError{Code: 4, Output: []byte("part\n"), Errors: "why\n"}, *exit)
	assert.Equal(t, "ended with 4: why", Tail(err))

	_, err = run(time.Minute, "", "no-such-program-here")
	require.ErrorIs(t, err, exec.ErrNotFound)
	_, err = run(time.Millisecond, "", "sleep", "30")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestExec_AProgramThatPrintsTooMuchIsEnded(t *testing.T) {
	run := func(script string) ([]byte, error) {
		return Exec{}.Run(t.Context(), Command{Args: []string{"sh", "-c", script}, Dir: t.TempDir(), Limit: time.Minute, Most: 5})
	}
	out, err := run("printf 12345; printf 12345 >&2")
	require.NoError(t, err)
	assert.Equal(t, "12345", string(out))
	for _, script := range []string{"printf 123456; exec sleep 30", "printf 123456 >&2; exec sleep 30"} {
		began := time.Now()
		_, err = run(script)
		require.EqualError(t, err, "run sh: it printed more than 5 bytes")
		assert.Less(t, time.Since(began), 20*time.Second)
	}
}

func TestExec_AModelRunsWithItsOwnEnvironment(t *testing.T) {
	t.Setenv("OTHER", "z")
	t.Setenv("OWN", "ours")
	const show = `printf '%s %s' "${OTHER-none}" "${OWN-none}"`
	for name, tt := range map[string]struct {
		model Model
		want  string
	}{
		"no model":         {Model{}, "z ours"},
		"none of its own":  {Model{Line: "sh"}, "z ours"},
		"its own":          {Model{Line: "sh", Env: []string{"OWN=a"}}, "none a"},
		"and its variable": {Model{Line: "OTHER='a b' sh", Env: []string{"OWN=a"}}, "a b a"},
	} {
		t.Run(name, func(t *testing.T) {
			args := []string{"-c", show}
			if tt.model.Line == "" {
				args = append([]string{"sh"}, args...)
			}
			out, err := Exec{}.Run(t.Context(), Command{Args: args, Model: tt.model, Limit: time.Minute})
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(out))
		})
	}
}

func TestExec_AModelRunsInANewEmptyFolder(t *testing.T) {
	run := func(dir, line string, args ...string) (string, error) {
		out, err := Exec{}.Run(t.Context(), Command{Args: args, Model: Model{Line: line}, Dir: dir, Input: []byte("input"), Limit: time.Minute})
		return string(out), err
	}
	out, err := run("", `sh -c 'pwd; ls -A; cat; printf " [%s]" "$@"' it`, "$HOME `id`", "", "it's")
	require.NoError(t, err)
	folder, said, _ := strings.Cut(out, "\n")
	assert.Equal(t, "input [$HOME `id`] [] [it's]", said)
	assert.NoDirExists(t, folder)
	other, err := run("", "pwd")
	require.NoError(t, err)
	assert.NotEqual(t, folder+"\n", other)

	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	out, err = run(dir, "pwd -P")
	require.NoError(t, err)
	assert.Equal(t, dir+"\n", out)
	assert.DirExists(t, dir)

	_, err = run("", "no-such-program-here")
	require.Error(t, err)
	assert.Contains(t, Tail(err), "not found")
}

func TestExec_AStoppedModelLeavesNoProcessBehind(t *testing.T) {
	pid := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := Exec{}.Run(ctx, Command{Args: []string{"-c", `sleep 30 & echo $! > "$0"; wait`, pid},
			Model: Model{Line: "A=1 sh"}, Limit: time.Minute})
		ended <- err
	}()
	var number int
	require.Eventually(t, func() bool {
		text, err := os.ReadFile(pid)
		if err != nil {
			return false
		}
		number, err = strconv.Atoi(strings.TrimSpace(string(text)))
		return err == nil
	}, 20*time.Second, 5*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-ended, context.Canceled)
	require.Eventually(t, func() bool { return errors.Is(syscall.Kill(number, 0), syscall.ESRCH) }, 20*time.Second, 5*time.Millisecond)
}
