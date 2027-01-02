package forge

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/forge/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

func TestCandidate_RefersTo(t *testing.T) {
	c := candidate{Login: "me", Body: "see #1", Events: []judged{{Author: "alice", Body: "see #2"}, {Author: "me", Body: "see #3"}}}
	assert.Equal(t, []string{"#2"}, c.refersTo("owner/app"))
	for text, want := range map[string][]string{
		"see #5 and (#6).": {"#5", "#6"}, "moved to other/lib#7": nil, "same as https://github.com/Owner/App/issues/5": {"#5"},
		"https://github.com/owner/app/pull/5 and #5":     {"#5"},
		"https://github.com/other/lib/issues/9#comment1": {"other/lib#9"},
		"abc#5 x/#6":                                    nil,
		"https://github.com/../user?x=/issues/1":        nil,
		"https://github.com/owner/repo?x=/issues/1":     nil,
		"https://github.com/%s/%s/issues/1":             nil,
		"https://github.com/a/b%zz/pull/1":              nil,
		"https://github.com/../../issues/1":             nil,
		"https://github.com/a/../issues/1":              nil,
		"https://github.com/other/.github/issues/1":     {"other/.github#1"},
		"https://github.com/%s/%s/issues/5 is about #5": {"#5"},
	} {
		assert.Equal(t, want, candidate{Login: "me", Body: text}.refersTo("owner/app"), text)
	}
}

func TestHub_CandidatesKnowWhatTheyReferTo(t *testing.T) {
	fake := newFakeHub()
	app := fake.repo("owner/app")
	issue := app.add(kindIssue, 5)
	issue.body = "after #1, #2, #3, #4, #11 and #12"
	app.add(kindDiscussion, 12)
	linked := app.add(kindPR, 9)
	linked.comments = []object{comment("alice", day2, "done"), comment("me", day3, "almost")}
	linked.reviews = []object{review("me", day3, "CHANGES_REQUESTED")}
	own := app.add(kindPR, 10)
	own.author, own.body = "me", "fixes #5"
	issue.comments = []object{comment("bob", day2, "works for me")}
	own.created = day1
	app.other = map[string]any{
		"collaborators?affiliation=all&per_page=100": []object{who("Alice")},
		"issues/1": object{"title": "one", "state": "closed", "state_reason": "completed"},
		"issues/2": object{"title": "two", "state": "closed", "state_reason": "not_planned"},
		"issues/3": object{"title": "three", "state": "open", "pull_request": object{}},
		"pulls/3":  object{"state": "closed", "merged_at": day1},
		"issues/4": object{"title": "four", "state": "open", "pull_request": object{}},
		"pulls/4":  object{"state": "closed", "merged_at": nil},
		"issues/5/timeline": []object{
			{"event": "cross-referenced", "source": object{"issue": object{"number": 9, "state": "open", "pull_request": object{}, "repository": object{"full_name": "owner/app"}}}},
			{"event": "cross-referenced", "source": object{"issue": object{"number": 8, "state": "open", "pull_request": object{}, "repository": object{"full_name": "other/app"}}}},
			{"event": "labeled"},
		},
	}
	h := hub{run: fake, repo: "owner/app", viewer: "me", issues: true}
	open, err := h.open(t.Context())
	require.NoError(t, err)
	found, err := h.candidates(t.Context(), classify(open, "owner/app", "me"), open)
	require.NoError(t, err)
	byNumber := map[int]candidate{}
	for _, one := range found {
		byNumber[one.Number] = one
	}

	c := byNumber[5]
	assert.Equal(t, roleTeam, c.role())
	assert.Equal(t, []string{"thanks", "informational", "already_handled", "no_request"}, c.AllowedDrops)
	c = candidate{Kind: c.Kind, Number: 5, Bucket: c.Bucket, Login: "me", Body: issue.body, References: map[string]state{}}
	states := map[string]state{}
	for _, token := range c.refersTo("owner/app") {
		states[token], err = h.reference(t.Context(), token, map[int]bool{12: true})
		require.NoError(t, err)
	}
	require.NoError(t, h.enrich(t.Context(), &c, states))
	got := map[string]string{}
	for token, one := range c.References {
		got[token] = one.Kind + " " + one.Status
	}
	assert.Equal(t, map[string]string{"#1": "issue landed", "#2": "issue failed", "#3": "pr landed", "#4": "pr failed", "#11": "unknown unknown", "#12": "unknown unknown"}, got)
	assert.Contains(t, c.AllowedDrops, dropHandoff)
	require.Len(t, c.Linked, 1)
	assert.Equal(t, 9, c.Linked[0].Number)
	assert.Equal(t, "CHANGES_REQUESTED", c.Linked[0].ReviewState)
	assert.Len(t, c.Linked[0].Entries, 2)

	mine := byNumber[10]
	assert.Empty(t, mine.AllowedDrops)
	require.Len(t, mine.Events, 1)
	assert.Equal(t, "comment on issue #5", mine.Events[0].Kind)
}

func TestHub_AReferenceCanBeADiscussion(t *testing.T) {
	fake := newFakeHub()
	fake.repo("owner/app")
	fake.month = func(string, string, string) (any, error) {
		return object{"repository": object{"discussion": object{"title": "a talk"}}}, nil
	}
	h := hub{run: fake, repo: "owner/app", viewer: "me"}
	for awaiting, want := range map[bool]string{true: statusOpen, false: statusLanded} {
		got, err := h.reference(t.Context(), "#12", map[int]bool{12: awaiting})
		require.NoError(t, err)
		assert.Equal(t, state{Kind: kindDiscussion, Repo: "owner/app", Number: 12, Status: want, Title: "a talk"}, got)
	}
}

func TestHub_AReferenceThatCannotBeReadFailsTheRepo(t *testing.T) {
	fake := newFakeHub()
	fake.repo("owner/app").add(kindIssue, 5).body = "see #1"
	h := hub{run: fake, repo: "owner/app", viewer: "me", issues: true}
	open, err := h.open(t.Context())
	require.NoError(t, err)
	fake.fails["gh api repos/owner/app/issues/1"] = &proc.ExitError{Code: 1, Errors: "HTTP 502"}
	_, err = h.candidates(t.Context(), classify(open, "owner/app", "me"), open)
	require.Error(t, err)
}

// regression: a stranger who wrote a number GitHub does not take kept the whole repo from being read
func TestHub_ANumberNoItemCanHaveIsNotAskedFor(t *testing.T) {
	h := hub{run: &mocks.RunnerMock{}, repo: "owner/app"}
	for _, token := range []string{"#2147483648", "#99999999999999999999"} {
		got, err := h.reference(t.Context(), token, nil)
		require.NoError(t, err)
		assert.Equal(t, state{Kind: statusUnknown, Repo: "owner/app", Status: statusUnknown}, got)
	}
}
