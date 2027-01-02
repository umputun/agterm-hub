package forge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/forge/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

func trialOf(run Runner, text func(string) (string, error)) Options {
	return Options{Run: run, Client: noNet(), Text: text, Settings: Settings{Claude: proc.Model{Line: "claude"}, Models: []string{"claude=haiku"},
		JudgePrivate: judgeRules, Hosts: Hosts{GitLab: []string{labHost}}}}
}

func TestTry_SaysWhatACheckOfGitHubWould(t *testing.T) {
	f := newFakeHub()
	repo := f.repo("owner/app")
	repo.add(kindPR, 1).author = "me"
	repo.add(kindPR, 2).requested = true
	draft := repo.add(kindPR, 3)
	draft.author, draft.draft = "me", true
	repo.add(kindIssue, 4).comments = []object{comment("me", day2, "done")}
	repo.add(kindDiscussion, 5)
	repo.add(kindIssue, 6)
	repo.add(kindIssue, 7)
	covering := repo.add(kindPR, 8)
	covering.author, covering.body, covering.created = "me", "fixes #7", day2
	closed := f.repo("owner/closed")
	closed.visibility = "PRIVATE"
	closed.add(kindIssue, 1).body = "a\x1b[2Jb"
	f.judge = func(c candidate) (object, error) {
		switch c.Number {
		case 1:
			return keepVerdict(byContributor, "Alice tests\x1b]0;x\x07 it", "say how it went"), nil
		case 5:
			return dropVerdict("thanks", openingID), nil
		}
		return keepVerdict(byMaintainer, "a crash", "review it"), nil
	}
	const claude = "Claude (haiku)"
	for link, want := range map[string]Trial{
		"https://github.com/owner/app/pull/1":              {Judge: claude, Waiting: true, Reason: "Alice tests ]0;x  it", More: "Contributor: say how it went"},
		"https://github.com/owner/app/pull/2/files":        {Needs: true, Reason: "Review requested"},
		"https://github.com/owner/app/pull/3":              {Reason: "It is a draft of yours"},
		"https://github.com/owner/app/issues/4":            {Reason: "Nobody wrote there after you"},
		"https://github.com/owner/app/discussions/5":       {Judge: claude, Reason: "nothing to do"},
		"https://github.com/owner/app/issues/6#issue-1234": {Judge: claude, Needs: true, Reason: "A crash", More: "You: review it"},
		"https://github.com/owner/app/issues/7":            {Waiting: true, Reason: "Your PR #8 addresses it"},
		"https://github.com/owner/closed/issues/1":         {Judge: "plain rules", Needs: true, Reason: "No answer from you yet"},
	} {
		got, err := Try(t.Context(), trialOf(f, builtIn), link)
		require.NoError(t, err, link)
		assert.Equal(t, want, got, link)
	}
	assert.ElementsMatch(t, []string{"pr 1", "discussion 5", "issue 6"}, f.judged)
}

func TestTry_ReadsOnlyTheThreadsItNeeds(t *testing.T) {
	f := newFakeHub()
	repo := f.repo("owner/app")
	own := repo.add(kindPR, 1)
	own.author, own.body = "me", "fixes #2"
	repo.add(kindIssue, 2).comments = []object{comment("alice", day3, "it works here")}
	repo.add(kindIssue, 3)
	repo.add(kindPR, 4)
	said := 0
	f.judge = func(c candidate) (object, error) {
		said = len(c.Events)
		return keepVerdict(byMaintainer, "it works", "merge it"), nil
	}
	_, err := Try(t.Context(), trialOf(f, builtIn), "https://github.com/owner/app/pull/1")
	require.NoError(t, err)
	assert.Equal(t, 1, said)
	read := []string{}
	for _, line := range f.calls {
		if fields := strings.Fields(line); len(fields) > 3 && fields[2] == "view" {
			read = append(read, fields[3])
		}
	}
	assert.ElementsMatch(t, []string{"1", "2"}, read)
}

func TestTry_SaysWhatACheckOfGitLabWould(t *testing.T) {
	f := newFakeLab(t)
	f.add(5, actWork)
	f.add(6, actWaiting)["description"] = "see #5"
	f.add(7, actDone)
	for link, want := range map[string]Trial{
		"https://" + labHost + "/group/app/-/issues/5":     {Judge: "Claude (haiku)", Needs: true, Reason: "Fix it", More: "It is about the feed."},
		"https://" + labHost + "/group/app/-/work_items/6": {Judge: "Claude (haiku)", Waiting: true, Reason: "Fix it", More: "It is about the feed."},
		"https://" + labHost + "/Group/App/-/issues/7":     {Judge: "Claude (haiku)", Reason: "Fix it", More: "It is about the feed."},
	} {
		got, err := Try(t.Context(), trialOf(f, builtIn), link)
		require.NoError(t, err, link)
		assert.Equal(t, want, got, link)
	}
	require.Len(t, f.judged, 3)
	for _, one := range f.judged {
		if one.Ref == "group/app#5" {
			assert.Len(t, one.References, 1)
		}
	}
	set := trialOf(f, builtIn)
	set.Settings.JudgeGitLab = judgeRules
	got, err := Try(t.Context(), set, "https://"+labHost+"/group/app/-/issues/5")
	require.NoError(t, err)
	assert.Equal(t, Trial{Judge: "plain rules", Needs: true, Reason: "Assigned to you"}, got)
}

func TestTry_SaysWhyItCannot(t *testing.T) {
	f, l := newFakeHub(), newFakeLab(t)
	f.repo("owner/app").add(kindPR, 1)
	l.add(5, actWork)
	f.judge = func(candidate) (object, error) { return nil, errors.New("signed out") }
	l.noJudge = true
	run := &mocks.RunnerMock{RunFunc: func(ctx context.Context, cmd proc.Command) ([]byte, error) {
		if cmd.Args[0] == "glab" || strings.Contains(string(cmd.Input), `"ref":`) {
			return l.Run(ctx, cmd)
		}
		return f.Run(ctx, cmd)
	}}
	for link, want := range map[string]error{
		"": errNoLink, "owner/app#1": errNoLink, "see https://github.com/owner/app/pull/1": errNoLink, "https://github.com/../app/pull/1": errNoLink,
		"https://github.com/owner/app/pull/99999999999999999999": errNoLink, "https://code.example.com/owner/app/issues/1": errNoHost,
		"https://" + labHost + "/group/app/-/merge_requests/5": errMerge, "https://" + labHost + "/group/app/-/issues/9": errNotYours,
		"https://github.com/owner/none/pull/1": errNothing, "https://github.com/owner/app/pull/9": errNotOpen,
		"https://github.com/owner/app/pull/1": errJudge, "https://" + labHost + "/group/app/-/issues/5": errJudge,
	} {
		_, err := Try(t.Context(), trialOf(run, builtIn), link)
		require.ErrorIs(t, err, want, link)
	}
	_, err := Try(t.Context(), trialOf(run, func(string) (string, error) { return "{{.Nobody}}", nil }), "https://github.com/owner/app/pull/1")
	require.ErrorIs(t, err, errText)
}

func TestTry_LeavesNothingBehind(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("TMPDIR", folder)
	f := newFakeLab(t)
	f.add(5, actWork)["description"] = "see /uploads/" + secret + "/a.png"
	_, err := Try(t.Context(), trialOf(f, builtIn), "https://"+labHost+"/group/app/-/issues/5")
	require.NoError(t, err)
	left, err := os.ReadDir(folder)
	require.NoError(t, err)
	assert.Empty(t, left)
	for _, path := range f.asked {
		assert.NotContains(t, path, "uploads")
	}
	assert.NoDirExists(t, filepath.Join(f.dir, "pictures"))
}
