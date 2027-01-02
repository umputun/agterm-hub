package forge

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/forge/mocks"
)

func testSheet(t *testing.T) sheet {
	t.Helper()
	text, err := builtIn(textJev)
	require.NoError(t, err)
	res, err := readSheet(text)
	require.NoError(t, err)
	return res
}

func yes(likely float64) reply { return reply{Type: typeNoul, Noul: &likely} }

func choose(name string) reply { return reply{Type: typeChoice, Choice: name, Confidence: 1} }

func unsure(name string) reply { return reply{Type: typeChoice, Choice: name, Confidence: 0.5} }

// quiet is what jev says of a thread that asks nothing, with some answers changed.
func quiet(more replies) replies {
	res := replies{"owner": choose("nobody"), "missing": choose(noneOfThem), "basis": choose("no_request"), "resolved": yes(0), "contributor_pending": yes(0),
		"maint_promise": yes(0), "act_maintainer": choose("answer"), "act_contributor": choose("submit"), "kind_opening": choose("information")}
	maps.Copy(res, more)
	return res
}

// thread is a candidate with entries by these people.
func thread(where bucket, authors ...string) candidate {
	c := candidate{Kind: kindIssue, Number: 5, Login: "me", Author: "alice", CreatedAt: day1, Bucket: where, AllowedDrops: ordinaryDrops}
	if slices.Contains([]bucket{ownPRs, unreviewedPRs, reviewedCommits, approvedOpen}, where) {
		c.Kind = kindPR
	}
	if where == ownPRs || where == ownIssues {
		c.Author = "me"
	}
	if where == ownPRs {
		c.AllowedDrops = nil
	}
	for i, who := range authors {
		c.Events = append(c.Events, judged{ID: "e" + strconv.Itoa(i+1), Kind: saidComment, Author: who, At: day2, Body: "x"})
	}
	return c
}

func TestSheet_Owner(t *testing.T) {
	s := testSheet(t)
	team := thread(unreviewed)
	team.OpenerRole = roleTeam
	reviewed := thread(unreviewed)
	reviewed.Linked = []change{{Number: 9, ReviewState: "CHANGES_REQUESTED", Entries: []judged{{Author: "me", At: day3}}}}
	long := thread(discussionNews, "me", "alice")
	long.Truncated = true
	pending := yes(0.9)
	for _, tc := range []struct {
		name string
		c    candidate
		said replies
		want string
	}{
		{"open request to the user", thread(issueUpdates, "me", "alice"), replies{"kind_e2": choose("request")}, byMaintainer},
		{"his answers came and the work is his", thread(issueUpdates, "me", "alice"), replies{"owner": choose("maintainer")}, byMaintainer},
		{"the same, a little unsure", thread(issueUpdates, "me", "alice"), replies{"owner": unsure("maintainer")}, byMaintainer},
		{"not sure that nobody is next", thread(issueUpdates, "me", "alice"), replies{"owner": unsure("nobody")}, "cannot_tell"},
		{"a part of the thread is missing", long, nil, "cannot_tell"},
		{"somebody else owes it", thread(discussionNews, "me", "alice"), replies{"owner": choose("contributor")}, byContributor},
		{"not sure, but he wrote last", thread(issueUpdates, "alice", "me"), replies{"owner": unsure("nobody")}, "nobody"},
		{"own plan nobody wrote on", thread(ownIssues), replies{"owner": choose("maintainer")}, "nobody"},
		{"note of the team that leaves him work", team, replies{"owner": choose("maintainer")}, "nobody"},
		{"opening answered by somebody", thread(issueUpdates, "bob"), replies{"kind_opening": choose("request"), "handled_opening": choose("settled")}, "nobody"},
		{"opening still open", thread(issueUpdates), replies{"kind_opening": choose("request")}, byMaintainer},
		{"contributor owes work", thread(issueUpdates, "me", "alice"), replies{"contributor_pending": pending, "kind_e2": choose("promise")}, byContributor},
		{"settled promise", thread(issueUpdates, "me", "alice", "bob"),
			replies{"contributor_pending": pending, "kind_e2": choose("promise"), "handled_e2": choose("settled")}, "nobody"},
		{"declined promise", thread(issueUpdates, "me", "alice", "bob"),
			replies{"contributor_pending": pending, "kind_e2": choose("promise"), "handled_e2": choose("declined")}, "nobody"},
		{"his entry is no request to himself", thread(issueUpdates, "alice", "me"), replies{"kind_e2": choose("request")}, "nobody"},
		{"replies challenge his answer", thread(issueUpdates, "alice", "me", "alice"), replies{"effect": choose("needs_followup")}, byMaintainer},
		{"replies leave work to the contributor", thread(issueUpdates, "alice", "me", "alice"), replies{"effect": choose("contributor_work")}, byContributor},
		{"an unsure effect does not count", thread(issueUpdates, "alice", "me", "alice"),
			replies{"effect": reply{Type: typeChoice, Choice: "needs_followup", Confidence: 0.1}}, "nobody"},
		{"request before his latest entry", thread(issueUpdates, "alice", "me", "bob"), replies{"kind_e1": choose("request"), "handled_e1": choose("unsettled")}, "nobody"},
		{"he promised work", thread(issueUpdates, "alice", "me"), replies{"maint_promise": yes(0.8)}, byMaintainer},
		{"request older than the entries asked about", thread(issueUpdates, "alice"), replies{"older_open": yes(0.9)}, byMaintainer},
		{"cannot tell comes first", thread(unreviewedPRs, "alice"), replies{"owner": choose("cannot_tell")}, "cannot_tell"},
		{"PR whose author says that all is fixed", thread(authorUpdates, "me", "alice"), nil, byMaintainer},
		{"PR whose author waits for somebody", thread(authorUpdates, "me", "alice"), replies{"owner": choose("contributor")}, byContributor},
		{"PR whose author still works on it", thread(authorUpdates, "me", "alice"), replies{"contributor_pending": pending, "kind_e2": choose("promise")}, byContributor},
		{"new PR with bots alone", thread(unreviewedPRs, "coveralls"), nil, byMaintainer},
		{"new PR still in work", thread(unreviewedPRs, "alice"), replies{"contributor_pending": pending, "kind_e1": choose("promise")}, byContributor},
		{"commits after his review", thread(reviewedCommits, "me", "alice"), nil, byMaintainer},
		{"new issue", thread(unreviewed), nil, byMaintainer},
		{"new issue that is done", thread(unreviewed, "alice"), replies{"resolved": yes(0.9)}, "nobody"},
		{"note of the team", team, nil, "nobody"},
		{"question of the team", team, replies{"kind_opening": choose("decision")}, byMaintainer},
		{"assigned issue", thread(assignedIssues, "alice"), nil, byMaintainer},
		{"own issue that asks somebody", thread(ownIssues), replies{"kind_opening": choose("delegates"), "contributor_pending": pending}, byContributor},
		{"own issue that asks himself", thread(ownIssues), replies{"kind_opening": choose("request")}, "nobody"},
		{"he asked for changes on the PR about it", reviewed, replies{"separate_ask": yes(0.1), "kind_opening": choose("decision")}, byContributor},
		{"and something else is asked", reviewed, replies{"separate_ask": yes(0.9), "kind_opening": choose("decision")}, byMaintainer},
		{"own PR", thread(ownPRs, "alice"), replies{"resolved": yes(0.9), "kind_e1": choose("thanks")}, byMaintainer},
		{"own PR, tester asked", thread(ownPRs, "alice", "me"), replies{"kind_e2": choose("delegates")}, byContributor},
		{"own PR, tester delivered", thread(ownPRs, "me", "alice"), replies{"kind_e1": choose("delegates"), "handled_e1": choose("settled")}, byMaintainer},
		{"own PR on hold", thread(ownPRs, "me"), replies{"hold": choose("held"), "kind_e1": choose("promise"), "maint_promise": yes(0.9)}, onHold},
		{"own PR on hold for a tester", thread(ownPRs, "me"), replies{"hold": choose("held"), "kind_e1": choose("delegates")}, byContributor},
		{"own PR on hold with a question", thread(ownPRs, "me", "alice"), replies{"hold": choose("held"), "kind_e2": choose("request")}, byMaintainer},
		{"own PR, hold after a request left open", thread(ownPRs, "alice", "me"), replies{"hold": choose("held"), "kind_e1": choose("request")}, byMaintainer},
		{"own PR, hold after a request he answered", thread(ownPRs, "alice", "me"),
			replies{"hold": choose("held"), "kind_e1": choose("request"), "handled_e1": choose("settled")}, onHold},
		{"own PR on hold with work left", thread(ownPRs), replies{"hold": choose("own_work"), "kind_opening": choose("delegates")}, byMaintainer},
	} {
		assert.Equal(t, tc.want, s.owner(tc.c, quiet(tc.said)), tc.name)
	}
}

func TestSheet_AVerdictIsOneTheCheckTakes(t *testing.T) {
	s := testSheet(t)
	landed := func(c candidate) candidate {
		c.AllowedDrops = append(slices.Clone(ordinaryDrops), dropHandoff)
		c.References = map[string]state{"#10": {Kind: kindPR, Status: statusLanded}}
		return c
	}
	handedOn, handedOnAtOnce := landed(thread(issueUpdates, "me", "alice", "me")), landed(thread(issueUpdates, "me"))
	handedOn.Events[1].Body, handedOnAtOnce.Body = "Fixed in #10", "Fixed in #10"
	for _, tc := range []struct {
		name string
		c    candidate
		said replies
		want verdict
	}{
		{"drop", thread(issueUpdates, "me", "alice"), nil, verdict{Verdict: "drop", Reason: "no_request", DropBasis: "no_request", Evidence: "e2"}},
		{"handoff the user answered", handedOn, replies{"basis": choose(dropHandoff)},
			verdict{Verdict: "drop", Reason: dropHandoff, DropBasis: dropHandoff, Evidence: "e2"}},
		{"handoff in the opening", handedOnAtOnce, replies{"basis": choose(dropHandoff)},
			verdict{Verdict: "drop", Reason: dropHandoff, DropBasis: dropHandoff, Evidence: openingID}},
		{"no basis fits", thread(issueUpdates, "me", "alice"), replies{"basis": choose(noneOfThem)}, verdict{Verdict: "uncertain", Reason: cannotTell, Unsettled: cannotTell}},
		{"cut off", thread(issueUpdates), replies{"owner": choose("cannot_tell"), "missing": choose("cut_off")},
			verdict{Verdict: "uncertain", Reason: lacking["cut_off"], Unsettled: lacking["cut_off"]}},
		{"cannot say why", thread(issueUpdates), replies{"owner": choose("cannot_tell")}, verdict{Verdict: "uncertain", Reason: cannotTell, Unsettled: cannotTell}},
		{"keep", thread(unreviewed), nil, verdict{Verdict: "keep", OwedBy: byMaintainer, Reason: "answer", Action: "answer"}},
		{"action outside the menu", thread(unreviewed), replies{"act_maintainer": choose("other")}, verdict{Verdict: "uncertain", Reason: cannotTell, Unsettled: cannotTell}},
		{"commits are reviewed", thread(reviewedCommits, "me"), nil,
			verdict{Verdict: "keep", OwedBy: byMaintainer, Reason: "review new commits since your last comment or review", Action: "review"}},
		{"own PR is merged", thread(ownPRs), replies{"act_maintainer": choose("other")},
			verdict{Verdict: "keep", OwedBy: byMaintainer, Reason: "merge or release", Action: "merge or release"}},
		{"contributor", thread(ownIssues), replies{"kind_opening": choose("delegates"), "contributor_pending": yes(1), "act_contributor": choose("verify")},
			verdict{Verdict: "keep", OwedBy: byContributor, Reason: "waiting on contributor: test or confirm", Action: "test or confirm"}},
	} {
		got := s.verdict(tc.c, quiet(tc.said))
		assert.Equal(t, tc.want, got, tc.name)
		data, err := json.Marshal(got)
		require.NoError(t, err)
		_, err = verdictOn(tc.c, data)
		require.NoError(t, err, tc.name)
	}
	held := s.verdict(thread(ownPRs), quiet(replies{"hold": choose("held")}))
	assert.Equal(t, byContributor, held.OwedBy)
}

// service answers as jev does, with statuses in turn and good answers after them.
func service(t *testing.T, said replies, statuses ...int) *mocks.DoerMock {
	t.Helper()
	left := statuses
	return &mocks.DoerMock{DoFunc: func(req *http.Request) (*http.Response, error) {
		answer := func(status int, body string) *http.Response {
			return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {"0.001"}}, Body: io.NopCloser(strings.NewReader(body))}
		}
		if len(left) > 0 {
			status := left[0]
			left = left[1:]
			return answer(status, "the item again"), nil
		}
		var asked struct {
			Questions map[string]struct {
				Type     string            `json:"type"`
				Criteria map[string]string `json:"criteria"`
			} `json:"questions"`
		}
		if err := json.NewDecoder(req.Body).Decode(&asked); err != nil {
			return nil, fmt.Errorf("no question: %w", err)
		}
		answers := object{}
		for id, q := range asked.Questions {
			own, ok := said[id]
			switch {
			case ok:
				answers[id] = object{"type": own.Type, "choice": own.Choice, "noul": own.Noul, "confidence": own.Confidence}
			case q.Type == typeNoul:
				answers[id] = object{"type": typeNoul, "noul": 0}
			default:
				answers[id] = object{"type": typeChoice, "choice": sorted(q.Criteria)[0], "confidence": 1}
			}
		}
		data, err := json.Marshal(object{"answers": answers})
		return answer(http.StatusOK, string(data)), err
	}}
}

func TestJev_AsksOnceMoreWhenItIsBusy(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	writeFile(t, key, "secret\n")
	payload, err := json.Marshal(thread(unreviewed, "alice"))
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		statuses []int
		calls    int
		ok       bool
	}{
		{"works", nil, 1, true}, {"busy once", []int{http.StatusTooManyRequests}, 2, true}, {"busy twice", []int{statusOverloaded, statusOverloaded}, 2, false},
		{"broken", []int{http.StatusInternalServerError}, 1, false}, {"refused", []int{http.StatusUnauthorized}, 1, false},
	} {
		client := service(t, quiet(nil), tc.statuses...)
		j := jev{client: client, keyFile: key, model: jevModel, sheet: testSheet(t)}
		said, err := j.ask(t.Context(), payload)
		assert.Len(t, client.DoCalls(), tc.calls, tc.name)
		assert.Equal(t, "Bearer secret", client.DoCalls()[0].Req.Header.Get("Authorization"), tc.name)
		assert.Equal(t, jevURL, client.DoCalls()[0].Req.URL.String(), tc.name)
		if !tc.ok {
			require.Error(t, err, tc.name)
			assert.NotContains(t, err.Error(), "the item again", tc.name)
			continue
		}
		require.NoError(t, err, tc.name)
		assert.JSONEq(t, `{"verdict":"keep","reason":"answer","dropBasis":"","evidence":"","owedBy":"maintainer","action":"answer","unsettled":""}`, string(said), tc.name)
	}
}

func TestJev_WithoutAKeyNothingIsSent(t *testing.T) {
	client := noNet()
	empty := filepath.Join(t.TempDir(), "key")
	writeFile(t, empty, " \n")
	long, pipe := filepath.Join(t.TempDir(), "key"), filepath.Join(t.TempDir(), "pipe")
	writeFile(t, long, strings.Repeat("k", 4097))
	require.NoError(t, syscall.Mkfifo(pipe, 0o600))
	for _, file := range []string{"", empty, empty + "-missing", long, pipe, "/dev/zero", t.TempDir()} {
		_, err := jev{client: client, keyFile: file, sheet: testSheet(t)}.ask(t.Context(), []byte(`{}`))
		require.ErrorIs(t, err, errNoKey)
	}
	assert.Empty(t, client.DoCalls())
}

func TestJev_ItsKeyCanBeInTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeFile(t, filepath.Join(home, "keys", "jev"), "secret\n")
	key, err := jev{keyFile: "~/keys/jev"}.key()
	require.NoError(t, err)
	assert.Equal(t, "secret", key)
}

func TestCheck_AMissingAnswerIsNoNo(t *testing.T) {
	asked := map[string]question{"a": {Type: typeNoul}, "b": {Type: typeChoice, Criteria: criteria{{Name: "x"}}}}
	require.NoError(t, check(replies{"a": yes(1), "b": choose("x")}, asked))
	for _, said := range []replies{{"a": yes(1)}, {"b": choose("x")}, {"a": yes(1.1), "b": choose("x")}, {"a": yes(1), "b": choose("y")}, {"a": reply{Type: typeNoul}, "b": choose("x")}} {
		require.Error(t, check(said, asked))
	}
}
