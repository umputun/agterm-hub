package forge

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var someHosts = Hosts{GitLab: []string{"git.example.com"}, Gitea: []string{"tea.example.com"}}

func TestHosts_NamedLeavesATitleThatSaysItselfWhatItIsAbout(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"app", "lib"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, name, ".git"), 0o700))
	}
	project, other := filepath.Join(root, "app"), filepath.Join(root, "lib")
	link := "see https://git.example.com/g/app/-/work_items/256#note_1 and https://github.com/a/b/pull/7/files"
	for _, tc := range []struct {
		title, words string
		want         []Named
	}{
		{"Review app PR 1396", "", []Named{{project, "", "pr", "1396"}}},
		{"Review PR 1396 in the morning", "", []Named{{project, "", "pr", "1396"}}},
		{"PR #413, Issue #417", "", []Named{{project, "", "pr", "413"}, {project, "", "issue", "417"}}},
		{"Check lib discussion 5", "", []Named{{other, "", "discussion", "5"}}},
		{"app: rebase merge request 3", "", []Named{{project, "", "merge request", "3"}}},
		{"Ticket 256", link, []Named{{project, "git.example.com/g/app", "ticket", "256"}}},
		{"Merge PR 7", link, []Named{{project, "github.com/a/b", "pr", "7"}}},
		{"Merge PR 8", link, []Named{{project, "", "pr", "8"}}},
		{"Review PR 1350: status after an end", "", []Named{}},
		{"Review PR 1350 (draft): status", "", []Named{}},
		{"Restart the hub after tasks 167, 169 and 170", "", []Named{}},
	} {
		assert.Equal(t, tc.want, someHosts.Named(Titled{Title: tc.title, Words: tc.words, Project: project, Home: "/home/user"}, false), tc.title)
	}
	assert.Equal(t, []Named{{project, "", "pr", "1350"}}, someHosts.Named(Titled{Title: "Review PR 1350: status", Project: project}, true))
}

func TestHosts_NamedLooksIntoNoFolderOfTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, "Desktop", ".git"), 0o700))
	project := filepath.Join(home, "app")
	assert.Equal(t, []Named{{project, "", "issue", "1"}}, someHosts.Named(Titled{Title: "Desktop issue 1", Project: project, Home: home}, false))
}

func TestHosts_AMergeRequestAndAnIssueOfGitLabAreTwoItems(t *testing.T) {
	links := "https://git.example.com/a/one/-/merge_requests/5 https://git.example.com/a/two/-/issues/5 https://github.com/O/r/issues/6"
	for title, want := range map[string]string{
		"Review MR 5": "git.example.com/a/one!5", "Work on issue 5": "git.example.com/a/two#5", "Review PR 6": "github.com/o/r#6",
	} {
		found := someHosts.Named(Titled{Title: title, Words: links, Project: "/dev/app"}, false)
		require.Len(t, found, 1)
		assert.Equal(t, want, someHosts.Ref(found[0].Repo, found[0].Kind, found[0].Number))
	}
	assert.Equal(t, []string{"git.example.com/a/one!5", "git.example.com/a/two#5", "github.com/o/r#6"}, someHosts.Refs(links))
}

func TestHosts_Link(t *testing.T) {
	for _, tc := range []struct{ address, kind, want string }{
		{"github.com/o/app", "pr", "https://github.com/o/app/pull/5"},
		{"github.com/o/app", "discussion", "https://github.com/o/app/discussions/5"},
		{"github.com/o/app", "ticket", "https://github.com/o/app/issues/5"},
		{"tea.example.com/o/app", "pull request", "https://tea.example.com/o/app/pulls/5"},
		{"tea.example.com/o/app", "issue", "https://tea.example.com/o/app/issues/5"},
		{"git.example.com/g/s/app", "mr", "https://git.example.com/g/s/app/-/merge_requests/5"},
		{"git.example.com/g/s/app", "issue", "https://git.example.com/g/s/app/-/issues/5"},
		{"", "issue", ""},
	} {
		assert.Equal(t, tc.want, someHosts.Link(tc.address, tc.kind, "5"), tc.address+" "+tc.kind)
	}
}

func TestHosts_Forge(t *testing.T) {
	for host, want := range map[string]string{"github.com": GitHub, "git.example.com": GitLab, "tea.example.com": "", "": ""} {
		assert.Equal(t, want, someHosts.forge(host), host)
	}
}
