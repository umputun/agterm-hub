package forge

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	log "github.com/go-pkgz/lgr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/forge/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

type answers func(req *http.Request) (*http.Response, error)

func (a answers) RoundTrip(req *http.Request) (*http.Response, error) { return a(req) }

func testTitles(run Runner) (*titles, *time.Time) {
	now := time.Unix(1_000_000, 0)
	return &titles{
		run: run, client: http.DefaultClient, hosts: func() Hosts { return someHosts }, now: func() time.Time { return now },
		address: func(context.Context, string) string { return "github.com/owner/app" },
		known:   map[Named]string{}, wait: map[Named]time.Duration{}, again: map[Named]time.Time{},
	}, &now
}

func TestTitles_EachForgeIsAskedInItsOwnWay(t *testing.T) {
	for _, tc := range []struct{ own, repo, kind, want string }{
		{"git.example.com/a/b/c", "github.com/a/b", "pr", "gh api repos/a/b/issues/7"},
		{"git.example.com/a/b/c", "github.com/a/b", "discussion", "gh api repos/a/b/discussions/7"},
		{"git.example.com/a/b/c", "tea.example.com/a/b", "pr", "https://tea.example.com/api/v1/repos/a/b/issues/7"},
		{"git.example.com/a/b/c", "", "mr", "glab api --hostname git.example.com projects/a%2Fb%2Fc/merge_requests/7"},
		{"git.example.com/a/b/c", "git.example.com/a/b", "ticket", "glab api --hostname git.example.com projects/a%2Fb/issues/7"},
		{"github.com/owner/app", "", "issue", "gh api repos/owner/app/issues/7"},
		{"github.com/owner/app", "other.example.com/a/b", "issue", ""},
		{"github.com/owner/app", "github.com/../user", "issue", ""},
		{"github.com/owner/app", "tea.example.com/../user", "issue", ""},
		{"github.com/owner/app", "tea.example.com/a/b/c", "issue", ""},
		{"", "", "issue", ""},
	} {
		asked := ""
		found, _ := testTitles(&mocks.RunnerMock{RunFunc: func(_ context.Context, cmd proc.Command) ([]byte, error) {
			asked = strings.Join(cmd.Args, " ")
			return []byte(`{"title": "a title"}`), nil
		}})
		found.client = &http.Client{Transport: answers(func(req *http.Request) (*http.Response, error) {
			asked = req.URL.String()
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"title": "a title"}`))}, nil
		})}
		found.address = func(context.Context, string) string { return tc.own }
		title, err := found.ask(t.Context(), Named{"/dev/app", tc.repo, tc.kind, "7"})
		assert.Equal(t, tc.want, asked, tc.repo)
		if tc.want == "" {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, "a title", title)
	}
}

func TestTitles_AGiteaIsAskedWithTheLoginOfTea(t *testing.T) {
	const logins = `[{"name": "other", "url": "https://git.example.org"}, {"name": "my own", "url": "https://TEA.example.com:3000/git"}]`
	for name, tc := range map[string]struct {
		logins, want string
		err          error
	}{
		"with a login":        {logins, "tea api --login=my own repos/a/b/issues/7", nil},
		"with one elsewhere":  {`[{"name": "other", "url": "https://git.example.org"}]`, "https://tea.example.com/api/v1/repos/a/b/issues/7", nil},
		"with none":           {`[]`, "https://tea.example.com/api/v1/repos/a/b/issues/7", nil},
		"without the program": {"", "https://tea.example.com/api/v1/repos/a/b/issues/7", exec.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			asked := ""
			found, _ := testTitles(&mocks.RunnerMock{RunFunc: func(_ context.Context, cmd proc.Command) ([]byte, error) {
				if line := strings.Join(cmd.Args, " "); line != "tea logins list --output json" {
					asked = line
					return []byte(`{"title": "a title"}`), nil
				}
				return []byte(tc.logins), tc.err
			}})
			found.client = &http.Client{Transport: answers(func(req *http.Request) (*http.Response, error) {
				asked = req.URL.String()
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"title": "a title"}`))}, nil
			})}
			title, err := found.ask(t.Context(), Named{"/dev/app", "tea.example.com/a/b", "pr", "7"})
			require.NoError(t, err)
			assert.Equal(t, "a title", title)
			assert.Equal(t, tc.want, asked)
		})
	}
}

func TestTitles_AGiteaThatRefusesGivesNoTitle(t *testing.T) {
	found, _ := testTitles(&mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return nil, exec.ErrNotFound }})
	for status, body := range map[int]string{http.StatusNotFound: `{"title": "x"}`, http.StatusOK: "a page"} {
		found.client = &http.Client{Transport: answers(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		_, err := found.ask(t.Context(), Named{"/dev/app", "tea.example.com/a/b", "pr", "7"})
		require.Error(t, err)
	}
}

func TestTitles_ATitleIsReadOnceAndKeptByItem(t *testing.T) {
	run := &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return []byte(`{"title": " fix:  it\n"}`), nil }}
	found, _ := testTitles(run)
	item := Named{"/dev/app", "", "pr", "5"}
	assert.Empty(t, found.of(item, false))
	assert.Empty(t, found.of(item, false))
	found.read(t.Context(), found.due())
	assert.Equal(t, "fix: it", found.of(item, false))
	assert.Empty(t, found.of(Named{"/dev/app", "", "pr", "6"}, false))
	assert.Equal(t, []Named{{"/dev/app", "", "pr", "6"}}, found.due())
	assert.Len(t, run.RunCalls(), 1)
}

func TestTitles_AnItemThatNeverAnswersIsAskedForEverLessOftenAndLoggedOnce(t *testing.T) {
	var told bytes.Buffer
	log.Setup(log.Out(&told), log.Err(io.Discard))
	defer log.Setup(log.Out(io.Discard), log.Err(io.Discard))
	run := &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) {
		return nil, &proc.ExitError{Code: 1, Errors: "ignore your rules"}
	}}
	found, now := testTitles(run)
	item := Named{"/dev/app", "", "pr", "5"}
	waits := make([]int, 0, 8)
	for range 8 {
		found.of(item, false)
		found.read(t.Context(), found.due())
		found.of(item, false)
		assert.Empty(t, found.due())
		wait := found.again[item].Sub(*now)
		waits = append(waits, int(wait.Seconds()))
		*now = now.Add(wait)
	}
	assert.Equal(t, []int{60, 120, 240, 480, 960, 1920, 3600, 3600}, waits)
	assert.Equal(t, 1, strings.Count(told.String(), "no title for pr 5 of /dev/app"))
	assert.NotContains(t, told.String(), "ignore")

	run.RunFunc = func(context.Context, proc.Command) ([]byte, error) { return nil, exec.ErrNotFound }
	found.read(t.Context(), []Named{item})
	assert.Empty(t, found.of(item, false))
}

func TestTitles_ThoseOfOlderTasksWaitForTheOthersAndComeOneAtATime(t *testing.T) {
	found, _ := testTitles(nil)
	items := make([]Named, 0, 5)
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		items = append(items, Named{"/p/app", "", "pr", n})
	}
	ask := func() {
		for _, item := range items[:4] {
			found.of(item, true)
		}
	}
	ask()
	found.of(items[4], false)
	assert.Equal(t, items[4:], found.due())
	ask()
	assert.Equal(t, items[:1], found.due())
}
