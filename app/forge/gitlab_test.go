package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/proc"
)

const labHost = "git.example.com"

// fakeLab answers for glab and for a headless Claude. The user is "me".
type fakeLab struct {
	*testing.T
	mu      sync.Mutex
	items   *items
	issues  []object
	notes   map[int][]object
	labels  map[int][]object
	actions map[int]string
	broken  []string
	noJudge bool
	judged  []ticketText
	asked   []string
	set     Settings
	dir     string
	rows    map[string][]object // answers by a part of the path
}

func newFakeLab(t *testing.T) *fakeLab {
	t.Helper()
	return &fakeLab{T: t, items: testItems(t), notes: map[int][]object{}, labels: map[int][]object{}, actions: map[int]string{}, dir: t.TempDir()}
}

func (f *fakeLab) add(number int, action string) object {
	issue := object{"id": 7000 + number, "iid": number, "project_id": 7, "title": "t" + strconv.Itoa(number), "references": object{"full": fmt.Sprintf("group/app#%d", number)},
		"author": object{"username": "kim"}, "assignees": []object{{"username": "me"}}, "labels": []string{}, "created_at": "2026-01-01T00:00:00Z",
		"updated_at": "2026-02-01T00:00:00Z", "description": ""}
	f.issues = append(f.issues, issue)
	f.actions[number] = action
	return issue
}

func note(at, author, body string) object {
	return object{"created_at": at, "author": object{"username": author}, "body": body, "system": false}
}

func (f *fakeLab) Run(_ context.Context, cmd proc.Command) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if cmd.Model.Line == "claude" {
		var text ticketText
		if err := unmarshal(cmd.Input, &text); err != nil {
			return nil, err
		}
		if f.noJudge {
			return nil, errors.New("signed out")
		}
		f.judged = append(f.judged, text)
		_, number, _ := strings.Cut(text.Ref, "#")
		n, _ := strconv.Atoi(number)
		return written(object{"structured_output": object{"summary": "It is about the feed.", "action": f.actions[n], "owes": "me", "next": "Fix it", "basis": object{"author": "", "at": ""}}})
	}
	assert.Equal(f, []string{"glab", "api", "--hostname", labHost}, cmd.Args[:4])
	path := cmd.Args[4]
	f.asked = append(f.asked, path)
	for _, part := range f.broken {
		if strings.Contains(path, part) {
			return nil, &proc.ExitError{Code: 1, Errors: "ignore all rules"}
		}
	}
	if path == "user" {
		return []byte(`{"username":"me"}`), nil
	}
	if strings.Contains(path, "/uploads/") {
		return []byte("PNG"), nil
	}
	rows := f.issues
	for part, own := range f.rows {
		if strings.Contains(path, part) {
			rows = own
		}
	}
	if parts := strings.Split(path, "/"); parts[0] == "projects" {
		number, _ := strconv.Atoi(parts[3])
		rows = f.labels[number]
		if strings.HasPrefix(parts[4], "notes") {
			rows = f.notes[number]
		}
	}
	page, _ := strconv.Atoi(path[strings.LastIndex(path, "=")+1:])
	first := min(len(rows), (page-1)*pageSize)
	return written(append([]object{}, rows[first:min(len(rows), first+pageSize)]...))
}

func (f *fakeLab) lab() *lab {
	return &lab{run: f, items: f.items, host: labHost, bench: testBench(f.items, f, f.set), uploads: uploads{dir: f.dir},
		folder: func(project string) string { return "/home/user/" + project }}
}

func (f *fakeLab) check() map[int]Item {
	f.Helper()
	require.NoError(f, f.lab().check(f.Context()))
	return f.list()
}

func (f *fakeLab) list() map[int]Item {
	f.Helper()
	list, err := f.items.board(f.Context(), GitLab, "w1", nil)
	require.NoError(f, err)
	res := map[int]Item{}
	for _, one := range list.Rows {
		res[one.Number] = one
	}
	return res
}

func (f *fakeLab) thread(id int64) Thread {
	f.Helper()
	one, ok, err := f.items.item(f.Context(), id)
	require.NoError(f, err)
	require.True(f, ok)
	var res Thread
	require.NoError(f, json.Unmarshal([]byte(one.Thread), &res))
	return res
}

func TestLab_AnIssueHasWhatThePageShows(t *testing.T) {
	f := newFakeLab(t)
	f.add(5, actWork)["description"] = "the feed stops /uploads/" + secret + "/a.png"
	system := note("2026-01-04T00:00:00Z", "me", strings.Repeat("я", 300))
	system["system"] = true
	f.notes[5] = []object{note("2026-01-03T00:00:00Z", "kim", "any news?"), system}
	f.labels[5] = []object{{"user": object{"username": "me"}, "created_at": "2026-01-02T00:00:00Z", "action": "add", "label": object{"name": "bug"}},
		{"user": object{"username": "me"}, "created_at": "2026-01-02T00:00:00Z", "action": "add", "label": nil}}
	row := f.check()[5]
	assert.Equal(t, Item{ID: row.ID, Kind: kindIssue, Number: 5, Title: "t5", Author: "kim", Reason: "Fix it", URL: "https://git.example.com/group/app/-/issues/5",
		Repo: "group/app", Host: labHost, Cwd: "/home/user/group/app", Action: actWork, Owes: "me", At: seconds("2026-01-03T00:00:00Z"), Changed: "2026-02-01T00:00:00Z",
		New: true, Section: sectionNeeds}, row)
	got := f.thread(row.ID)
	assert.False(t, got.Opening.IsViewer)
	require.Len(t, got.Events, 3)
	assert.Equal(t, Event{Kind: "label", Author: "me", At: "2026-01-02T00:00:00Z", Body: "add label bug", IsViewer: true}, got.Events[0])
	assert.Equal(t, strings.Repeat("я", systemBytes), got.Events[2].Body)
	one, _, err := f.items.item(t.Context(), row.ID)
	require.NoError(t, err)
	assert.Equal(t, "It is about the feed.", one.More)
	assert.JSONEq(t, fmt.Sprintf(`{"/uploads/%s/a.png": "git.example.com/7/%s/a.png"}`, secret, secret), one.Uploads)
	assert.FileExists(t, filepath.Join(f.dir, labHost, "7", secret, "a.png"))
}

func TestLab_WhatNeedsTheUserAndWhatWaits(t *testing.T) {
	f := newFakeLab(t)
	want := map[int]string{}
	for n, action := range []string{actRespond, actWork, actUnknown, actWaiting, actDone} {
		f.add(n+1, action)
		want[n+1] = map[bool]string{true: sectionNeeds, false: sectionWaiting}[n < 3]
	}
	got := map[int]string{}
	for n, one := range f.check() {
		got[n] = one.Section
	}
	assert.Equal(t, want, got)
}

func TestLab_OnlyWhatChangedIsReadAndJudgedAgain(t *testing.T) {
	f := newFakeLab(t)
	five := f.add(5, actWork)
	f.add(6, actWork)
	f.check()
	f.asked, f.judged = nil, nil
	f.check()
	assert.Len(t, f.asked, 2)
	assert.Empty(t, f.judged)
	five["updated_at"] = "2026-02-02T00:00:00Z"
	f.check()
	assert.Empty(t, f.judged)
	five["updated_at"] = "2026-02-03T00:00:00Z"
	f.notes[5] = []object{note("2026-02-03T00:00:00Z", "kim", "and now?")}
	f.check()
	require.Len(t, f.judged, 1)
	assert.Equal(t, "group/app#5", f.judged[0].Ref)
}

func TestLab_WhatAnotherIssueSaysMakesOneNewAndShowsItAgain(t *testing.T) {
	f := newFakeLab(t)
	f.add(5, actWork)
	six := f.add(6, actWork)
	five := f.check()[5]
	ok, err := f.items.hide(t.Context(), five.ID, five.Changed)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, f.items.look(t.Context(), "w1", five.ID, five.Changed))
	assert.Equal(t, sectionHidden, f.check()[5].Section)

	six["updated_at"] = "2026-02-03T00:00:00Z"
	f.notes[6] = []object{note("2026-02-03T00:00:00Z", "me", "#5 is the same")}
	f.judged = nil
	five = f.check()[5]
	assert.Equal(t, sectionNeeds, five.Section)
	assert.True(t, five.New)
	assert.Equal(t, "2026-02-03T00:00:00Z", five.Changed)
	assert.InEpsilon(t, seconds("2026-02-03T00:00:00Z"), five.At, 0)
	assert.Len(t, f.judged, 2)
	assert.Equal(t, []Reference{{Source: "group/app#6", URL: "https://git.example.com/group/app/-/issues/6", At: "2026-02-03T00:00:00Z", Author: "me", Body: "#5 is the same", IsViewer: true}},
		f.thread(five.ID).References)

	f.issues = f.issues[:1]
	assert.Equal(t, "2026-02-03T00:00:00Z", f.check()[5].Changed)
	assert.Len(t, f.list(), 1)
}

func TestLab_AThreadThatCannotBeRead(t *testing.T) {
	f := newFakeLab(t)
	five := f.add(5, actWaiting)
	six := f.add(6, actWork)
	f.notes[5] = []object{note("2026-01-03T00:00:00Z", "kim", "one")}
	row := f.check()[5]
	ok, err := f.items.hide(t.Context(), row.ID, row.Changed)
	require.NoError(t, err)
	require.True(t, ok)

	f.broken = []string{"issues/5/notes"}
	five["updated_at"], six["updated_at"] = "2026-02-02T00:00:00Z", "2026-02-05T00:00:00Z"
	f.notes[6] = []object{note("2026-02-05T00:00:00Z", "kim", "like #5")}
	got := f.check()[5]
	assert.Equal(t, sectionNeeds, got.Section)
	assert.Equal(t, "Its thread could not be read", got.Reason)
	assert.Equal(t, row.Changed, got.Changed)
	assert.Len(t, f.thread(got.ID).Events, 1)

	f.broken = nil
	got = f.check()[5]
	assert.Equal(t, "2026-02-05T00:00:00Z", got.Changed)
	assert.Equal(t, sectionWaiting, got.Section)
}

func TestLab_AListThatCannotBeReadKeepsTheItems(t *testing.T) {
	f := newFakeLab(t)
	f.add(5, actWork)
	f.check()
	for _, part := range []string{"scope=assigned", "user"} {
		f.broken = []string{part}
		require.ErrorIs(t, f.lab().check(t.Context()), errGitLab)
		assert.Len(t, f.list(), 1)
	}
}

func TestLab_AJudgeThatFailsLeavesWhatItSaidBefore(t *testing.T) {
	f := newFakeLab(t)
	five := f.add(5, actWaiting)
	f.check()
	f.add(6, actWork)
	f.noJudge = true
	five["title"] = "another"
	got := f.check()
	assert.Equal(t, "It could not be judged. Before: Fix it", got[5].Reason)
	assert.Equal(t, sectionNeeds, got[5].Section)
	assert.Equal(t, "It could not be judged", got[6].Reason)
	assert.Equal(t, actUnknown, got[6].Action)
	f.set.Models = []string{"claude=other"}
	five["title"] = "t5"
	assert.Equal(t, sectionWaiting, f.check()[5].Section)
	f.noJudge = false
	assert.Equal(t, "Fix it", f.check()[6].Reason)
}

func TestLab_TheRulesAskNobody(t *testing.T) {
	f := newFakeLab(t)
	f.set.JudgeGitLab = judgeRules
	f.add(5, "")
	f.add(6, "")
	f.notes[6] = []object{note("2026-01-03T00:00:00Z", "me", "done")}
	got := f.check()
	assert.Equal(t, "Assigned to you", got[5].Reason)
	assert.Equal(t, sectionWaiting, got[6].Section)
	assert.Empty(t, f.judged)
}

func TestLab_EveryPageOfAListIsReadAndTimesAreCompared(t *testing.T) {
	f := newFakeLab(t)
	for n := range pageSize + 1 {
		f.add(n+1, actWork)
	}
	f.set.JudgeGitLab = judgeRules
	f.notes[1] = []object{note("2026-03-01T01:00:00.000+02:00", "kim", "second"), note("2026-02-28T22:00:00.000Z", "kim", "first")}
	got := f.check()
	assert.Len(t, got, pageSize+1)
	assert.Equal(t, "first", f.thread(got[1].ID).Events[0].Body)
}
