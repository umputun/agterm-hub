package forge

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox"
)

func testShelf(t *testing.T) shelf {
	t.Helper()
	return shelf{mu: &sync.Mutex{}, folder: t.TempDir()}
}

func (s shelf) file(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(s.folder, "github.com", "owner", "app.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	if text != "" {
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
	return path
}

func holds(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, strings.Split(want, "\n"), strings.Split(string(data), "\n"))
}

func TestShelf_KeepsWhatIsHiddenInTheFileOfItsRepo(t *testing.T) {
	s := testShelf(t)
	path := s.file(t, oneHidden)
	require.NoError(t, os.Chmod(path, 0o400))
	pr := entry{Repo: "owner/app", Kind: kindPR, Number: 5}
	require.NoError(t, s.hide(pr, "2026-01-03T00:00:00Z"))
	holds(t, path, twoHidden)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o400), info.Mode().Perm())
	found, err := s.of("owner/app")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"issue:12": "2026-01-02T00:00:00Z", "pr:5": "2026-01-03T00:00:00Z"}, found)
	require.NoError(t, s.hide(pr, ""))
	holds(t, path, oneHidden)

	require.NoError(t, s.hide(entry{Repo: "other/lib", Kind: kindIssue, Number: 1}, day1))
	found, err = s.of("other/lib")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"issue:1": day1}, found)
	found, err = s.of("other/none")
	require.NoError(t, err)
	assert.Empty(t, found)
	left, err := filepath.Glob(filepath.Join(s.folder, "github.com", "*", ".*"))
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestShelf_ALinkStaysOne(t *testing.T) {
	s := testShelf(t)
	path := s.file(t, "")
	target := filepath.Join(t.TempDir(), "app.json")
	require.NoError(t, os.WriteFile(target, []byte(oneHidden), 0o600))
	require.NoError(t, os.Symlink(target, path))
	require.NoError(t, s.hide(entry{Repo: "owner/app", Kind: kindPR, Number: 5}, "2026-01-03T00:00:00Z"))
	holds(t, target, twoHidden)
	to, err := os.Readlink(path)
	require.NoError(t, err)
	assert.Equal(t, target, to)
}

func TestShelf_LeavesTheFolderForNoRepo(t *testing.T) {
	s := testShelf(t)
	for _, repo := range []string{"../app", "owner/..", "owner", "a/b/c", "owner/a b", "/etc/app", ""} {
		require.ErrorIs(t, s.hide(entry{Repo: repo, Kind: kindPR, Number: 1}, day1), errShelf, repo)
		_, err := s.of(repo)
		require.Error(t, err, repo)
	}
	left, err := os.ReadDir(s.folder)
	require.NoError(t, err)
	assert.Empty(t, left)
	_, err = shelf{folder: "state"}.of("owner/app")
	require.ErrorContains(t, err, "hidden-folder")
}

func TestShelf_ABrokenFileStays(t *testing.T) {
	s := testShelf(t)
	path := s.file(t, "<<<<<<< ours")
	require.ErrorIs(t, s.hide(entry{Repo: "owner/app", Kind: kindPR, Number: 1}, day1), errShelf)
	holds(t, path, "<<<<<<< ours")
}

func TestRewrite_NeverGoesOverTheTextOfAnother(t *testing.T) {
	for _, before := range []string{"", "old"} {
		s := testShelf(t)
		path := s.file(t, before)
		err := rewrite(path, func([]byte) ([]byte, error) {
			require.NoError(t, os.WriteFile(path, []byte("theirs"), 0o600))
			return []byte("ours"), nil
		})
		require.ErrorIs(t, err, errMoved)
		holds(t, path, "theirs")
	}
}

func TestShelf_TwoAtOnceLoseNothing(t *testing.T) {
	s := testShelf(t)
	path := s.file(t, plainFile)
	err := rewrite(path, func(data []byte) ([]byte, error) {
		require.NoError(t, s.hide(entry{Repo: "owner/app", Kind: kindIssue, Number: 12}, "2026-01-02T00:00:00Z"))
		return withHidden(data, "pr:5", "2026-01-03T00:00:00Z")
	})
	require.ErrorIs(t, err, errMoved)
	require.NoError(t, s.hide(entry{Repo: "owner/app", Kind: kindPR, Number: 5}, "2026-01-03T00:00:00Z"))
	holds(t, path, twoHidden)
}

func TestManager_WhatIsHiddenAtGitHubIsShared(t *testing.T) {
	m := newManagerTest(t)
	s := testShelf(t)
	set := m.set
	set.HiddenFolder = s.folder
	m.Set(set)
	pr := m.hub.repo("owner/app").add(kindPR, 5)
	pr.updated = day2
	m.hub.repo("owner/app").add(kindIssue, 6).updated = day2
	m.lab.add(7, actWork)
	app, lab := m.checkout("app", "github.com/owner/app"), m.checkout("lab", labHost+"/group/app")
	path := s.file(t, `{"hidden": {"issue:6": {"hiddenAt": "`+day3+`"}, "pr:5": {"hiddenAt": "`+day1+`"}}}`)
	m.Settle(t.Context(), "w1", View{Sessions: []string{app, lab}})
	m.tick()
	sections := func(at int) map[int]string {
		res := map[int]string{}
		for _, one := range m.State(t.Context(), "w1", nil, func(string, float64) int64 { return 0 })[at].Rows {
			res[one.Number] = one.Section
		}
		return res
	}
	row := func(at, number int) inbox.Item {
		for _, one := range m.State(t.Context(), "w1", nil, func(string, float64) int64 { return 0 })[at].Rows {
			if one.Number == number {
				return one
			}
		}
		t.Fatalf("no item %d", number)
		return inbox.Item{}
	}
	again := func() {
		m.Check(GitHub, false)
		m.tick()
	}
	keeps := func(want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.JSONEq(t, want, string(data))
	}
	assert.Equal(t, map[int]string{5: sectionNeeds, 6: sectionHidden}, sections(0))

	own := row(0, 5)
	require.ErrorIs(t, m.Hide(t.Context(), own.Row, day1, true), errChanged)
	require.NoError(t, m.Hide(t.Context(), own.Row, own.Changed, true))
	keeps(`{"hidden": {"issue:6": {"hiddenAt": "` + day3 + `"}, "pr:5": {"hiddenAt":"` + day2 + `"}}}`)
	again()
	assert.Equal(t, map[int]string{5: sectionHidden, 6: sectionHidden}, sections(0))
	require.NoError(t, m.Hide(t.Context(), row(0, 6).Row, day2, false))
	keeps(`{"hidden": {"pr:5": {"hiddenAt":"` + day2 + `"}}}`)
	assert.Equal(t, map[int]string{5: sectionHidden, 6: sectionNeeds}, sections(0))

	pr.updated = day4
	again()
	assert.Equal(t, map[int]string{5: sectionNeeds, 6: sectionNeeds}, sections(0))
	require.NoError(t, m.Hide(t.Context(), row(0, 6).Row, day2, true))
	require.NoError(t, os.WriteFile(path, []byte("<<<<<<< ours"), 0o600))
	again()
	assert.Equal(t, map[int]string{5: sectionNeeds, 6: sectionHidden}, sections(0))
	require.ErrorIs(t, m.Hide(t.Context(), row(0, 6).Row, day2, false), errShelf)
	assert.Equal(t, map[int]string{5: sectionNeeds, 6: sectionHidden}, sections(0))
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	again()
	assert.Equal(t, map[int]string{5: sectionNeeds, 6: sectionNeeds}, sections(0))

	issue := row(1, 7)
	require.NoError(t, m.Hide(t.Context(), issue.Row, issue.Changed, true))
	assert.Equal(t, map[int]string{7: sectionHidden}, sections(1))
	files := []string{}
	require.NoError(t, filepath.WalkDir(s.folder, func(path string, d os.DirEntry, err error) error {
		if !d.IsDir() {
			files = append(files, strings.TrimPrefix(path, s.folder))
		}
		return err
	}))
	assert.Equal(t, []string{"/github.com/owner/app.json"}, files)
}

const (
	plainFile = `{
  "forge": "github",
  "issues": {
    "12": {
      "title": "caf\u00e9 <b>",
      "updatedAt": "2026-01-02T00:00:00Z"
    }
  },
  "prs": {}
}
`
	oneHidden = `{
  "forge": "github",
  "hidden": {
    "issue:12": {
      "hiddenAt": "2026-01-02T00:00:00Z"
    }
  },
  "issues": {
    "12": {
      "title": "caf\u00e9 <b>",
      "updatedAt": "2026-01-02T00:00:00Z"
    }
  },
  "prs": {}
}
`
	twoHidden = `{
  "forge": "github",
  "hidden": {
    "issue:12": {
      "hiddenAt": "2026-01-02T00:00:00Z"
    },
    "pr:5": {
      "hiddenAt": "2026-01-03T00:00:00Z"
    }
  },
  "issues": {
    "12": {
      "title": "caf\u00e9 <b>",
      "updatedAt": "2026-01-02T00:00:00Z"
    }
  },
  "prs": {}
}
`
)

func TestWithHidden_ChangesNothingElse(t *testing.T) {
	const two, three = "2026-01-02T00:00:00Z", "2026-01-03T00:00:00Z"
	for name, tc := range map[string]struct{ from, key, at, want string }{
		"the first one":     {plainFile, "issue:12", two, oneHidden},
		"one more":          {oneHidden, "pr:5", three, twoHidden},
		"the last goes":     {twoHidden, "pr:5", "", oneHidden},
		"the only one goes": {oneHidden, "issue:12", "", plainFile},
		"a new file":        {"", "issue:1", two, "{\n  \"hidden\": {\n    \"issue:1\": {\n      \"hiddenAt\": \"" + two + "\"\n    }\n  }\n}\n"},
		"nothing to take":   {plainFile, "pr:5", "", plainFile},
		"none of these":     {oneHidden, "pr:5", "", oneHidden},
		"hidden already":    {oneHidden, "issue:12", two, oneHidden},
		"a later version":   {twoHidden, "issue:12", three, strings.Replace(twoHidden, two, three, 1)},
		"an empty object":   {"{\n  \"hidden\": {}\n}\n", "pr:5", two, "{\n  \"hidden\": {\n    \"pr:5\": {\n      \"hiddenAt\": \"" + two + "\"\n    }\n  }\n}\n"},
	} {
		got, err := withHidden([]byte(tc.from), tc.key, tc.at)
		require.NoError(t, err, name)
		assert.Equal(t, tc.want, string(got), name)
	}
}

func TestWithHidden_RefusesWhatItCannotRead(t *testing.T) {
	for _, text := range []string{"[]", "{", `{"hidden": {}} x`, `{"hidden": []}`, "<<<<<<< ours\n{}"} {
		_, err := withHidden([]byte(text), "pr:5", day1)
		require.Error(t, err, text)
	}
}
