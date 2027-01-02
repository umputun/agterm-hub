package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFind(t *testing.T) {
	dir := t.TempDir()
	one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")
	writeTo(t, filepath.Join(one, "projects", "-app", "C1.jsonl"), "")
	old := filepath.Join(two, "projects", "-app", "C1.jsonl")
	writeTo(t, old, "")
	require.NoError(t, os.Chtimes(old, time.Unix(100, 0), time.Unix(100, 0)))
	for name, at := range map[string]int64{"-a": 100, "-b": 300, "-c": 200} {
		path := filepath.Join(one, "projects", name, "C4.jsonl")
		writeTo(t, path, "")
		require.NoError(t, os.Chtimes(path, time.Unix(at, 0), time.Unix(at, 0)))
	}
	writeTo(t, filepath.Join(two, "projects", "-site", "C2.jsonl"), "")
	require.NoError(t, os.MkdirAll(filepath.Join(two, "projects", "-site", "C3.jsonl"), 0o750))
	folders := []string{filepath.Join(dir, "none"), one, two}
	for conversation, want := range map[string]string{"C1": "one/projects/-app/C1.jsonl", "C2": "two/projects/-site/C2.jsonl", "C4": "one/projects/-b/C4.jsonl",
		"C3": "", "": "", "*": "", "../-app/C1": "", "..": ""} {
		got, ok := Find(folders, conversation)
		assert.Equal(t, want != "", ok, conversation)
		if want != "" {
			assert.Equal(t, filepath.Join(dir, want), got)
		}
	}
}

func TestCwd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	silent := jsonl(t, fields{"text": "a row that names no folder, only the word \"cwd\""})
	writeTo(t, path, jsonl(t, fields{"cwd": "/a"}, fields{"cwd": "/b"}, fields{"cwd": ""})+strings.Repeat(silent, 50))
	got, err := lastCwd(path, 200)
	require.NoError(t, err)
	assert.Equal(t, "/b", got)

	appendTo(t, path, `{"cwd": "/c`)
	got, err = lastCwd(path, 200)
	require.NoError(t, err)
	assert.Equal(t, "/b", got)

	writeTo(t, path, jsonl(t, fields{"text": "x"}))
	got, err = Cwd(path)
	require.NoError(t, err)
	assert.Empty(t, got)

	_, err = Cwd(path + ".none")
	assert.ErrorIs(t, err, os.ErrNotExist)
}
