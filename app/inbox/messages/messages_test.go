package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/messages/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

// desk is a Manager on a made-up clock with an adapter and a judge that say what the test gives them.
type desk struct {
	*Manager
	t       *testing.T
	set     Settings
	run     *mocks.RunnerMock
	judge   *mocks.AskerMock
	began   time.Time
	drafted []int64

	mu      sync.Mutex
	at      time.Time
	output  string
	runErr  error
	answers map[string]string // by the name of the chat
	askErr  error
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{t: t, at: time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC), output: `{"conversations":[]}`, answers: map[string]string{}}
	d.began = d.at
	d.run = &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		return []byte(d.output), d.runErr
	}}
	d.judge = &mocks.AskerMock{AskFunc: func(_ context.Context, p agents.Prompt) ([]byte, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		answer, ok := d.answers[d.asked(p).Chat.Name]
		if !ok {
			answer = `{"requests":[]}`
		}
		return []byte(answer), d.askErr
	}}
	d.set = Settings{Command: "chats", Minutes: 10, Wait: 5, Judge: d.judge, JudgeName: "Claude"}
	d.open(filepath.Join(t.TempDir(), "messages.db"))
	d.Check(listName, false)
	return d
}

func (d *desk) open(path string) {
	d.t.Helper()
	m, err := New(d.t.Context(), Options{
		Database: path,
		Run:      d.run,
		Settings: d.set,
		Places:   make(chan struct{}, 4),
		Text:     func(string) (string, error) { return "find them", nil },
		Drafted:  func() ([]int64, error) { return d.drafted, nil },
		Now: func() time.Time {
			d.mu.Lock()
			defer d.mu.Unlock()
			return d.at
		},
	})
	require.NoError(d.t, err)
	d.Manager = m
	d.t.Cleanup(func() { assert.NoError(d.t, m.Close()) })
	d.Settle("w1", []string{"/home/user/app", "/home/user/site"})
}

// question is what the judge was asked.
type question struct {
	User     string
	Chat     struct{ Kind, Name string }
	Projects []string
	Open     []struct {
		Number int64
		Posts  []string
	}
	Posts []struct {
		ID               string
		Text             string
		Settled, Deleted bool
	}
}

func (d *desk) asked(p agents.Prompt) question {
	var res question
	assert.NoError(d.t, json.Unmarshal(p.Input, &res))
	return res
}

// last is the last question the judge got.
func (d *desk) last() question {
	d.t.Helper()
	calls := d.judge.AskCalls()
	require.NotEmpty(d.t, calls)
	return d.asked(calls[len(calls)-1].P)
}

// pass lets the time go on and waits for what is due then.
func (d *desk) pass(by time.Duration) {
	d.t.Helper()
	d.mu.Lock()
	d.at = d.at.Add(by)
	d.mu.Unlock()
	d.Tick()
	d.wg.Wait()
}

// says has the adapter bring these messages of a chat, and the judge answer with these requests about it.
func (d *desk) says(chat string, posts []string, requests ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.output = fmt.Sprintf(`{"user":"ann","cursor":"c","conversations":[%s]}`, conversation(chat, posts...))
	d.answers[chat] = `{"requests":[` + strings.Join(requests, ",") + `]}`
}

func conversation(name string, posts ...string) string {
	return fmt.Sprintf(`{"id":%q,"name":%q,"kind":"direct","posts":[%s]}`, "id-"+name, name, strings.Join(posts, ","))
}

// said is a message, at minutes from the start of the test.
func (d *desk) said(id string, minute float64, author, text string) string {
	at := seconds(d.began) + minute*60
	return fmt.Sprintf(`{"id":%q,"author":%q,"mine":%t,"at":%f,"text":%q,"link":"https://chat.example.com/p/%s"}`, id, author, author == "ann", at, text, id)
}

// wants is a request as the judge gives it.
func wants(number int64, action, title string, posts ...string) string {
	ids, _ := json.Marshal(posts) //nolint:errchkjson // texts
	return fmt.Sprintf(`{"number":%d,"posts":%s,"title":%q,"summary":"","action":%q,"next":"","owes":"user","project":"","complete":true}`, number, ids, title, action)
}

func unfinished(request string) string {
	return strings.Replace(request, `"complete":true`, `"complete":false`, 1)
}

func (d *desk) list() inbox.List {
	d.t.Helper()
	found := d.State(d.t.Context(), "w1", d.drafted, func(string, float64) int64 { return 0 })
	require.Len(d.t, found, 1)
	return found[0]
}

// shown are the titles on the list with their sections.
func (d *desk) shown() []string {
	d.t.Helper()
	rows := d.list().Rows
	res := make([]string, len(rows))
	for i, one := range rows {
		res[i] = one.Section + ": " + one.Title
	}
	return res
}

func TestManager_TwoRequestsOfOneChatAreTwoRowsWithTheirMessages(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "carol", "the export has no last row"), d.said("p2", -2, "carol", "and can you look at the form?"), d.said("p3", -1, "carol", "the export is for friday")},
		strings.Replace(wants(0, "work", "Fix the export", "p1", "p3"), `"project":""`, `"project":"app"`, 1), wants(0, "respond", "Look at the form", "p2"))
	d.pass(0)
	got := d.list()
	assert.Equal(t, []string{"needs: Fix the export", "needs: Look at the form"}, d.shown())
	assert.Equal(t, []int{1, 1}, []int{got.Watched, len(d.judge.AskCalls())})
	first := got.Rows[0]
	assert.Equal(t, []any{inbox.ID("messages/1"), "carol", "/home/user/app", "https://chat.example.com/p/p3", true, "1"}, []any{first.ID, first.About, first.Cwd, first.URL, first.New, first.Changed})
	assert.Empty(t, got.Rows[1].Cwd)
	assert.Equal(t, []string{"ann", "direct", "app", "site"}, append([]string{d.last().User, d.last().Chat.Kind}, d.last().Projects...))
	details, err := d.Details(t.Context(), 1)
	require.NoError(t, err)
	own := map[string]bool{}
	for _, one := range details.Talk.Posts {
		own[one.ID] = one.Own
	}
	assert.Equal(t, map[string]bool{"p1": true, "p2": false, "p3": true}, own)
	assert.NotContains(t, first.Begin.Title+first.Begin.About, "carol")
}

func TestManager_ALaterMessageSettlesOneRequestAndAFollowUpIsANewOne(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "carol", "fix the export and the form")}, wants(0, "work", "Fix the export", "p1"), wants(0, "work", "Fix the form", "p1"))
	d.pass(0)
	d.says("carol", []string{d.said("p2", 5, "ann", "the export is fixed")}, wants(1, "done", "Fix the export", "p2"))
	d.pass(10 * time.Minute)
	assert.Equal(t, []string{"needs: Fix the form"}, d.shown())
	assert.Equal(t, "1", d.Version(1), "only the user wrote")
	d.says("carol", []string{d.said("p3", 15, "carol", "it is broken again")}, wants(0, "work", "Fix the export", "p1"), wants(0, "work", "Fix the export again", "p3", "p1"))
	d.pass(10 * time.Minute)
	assert.Equal(t, []string{"needs: Fix the export again", "needs: Fix the form"}, d.shown())
	assert.Equal(t, int64(3), d.list().Rows[0].Row)
}

func TestManager_AHiddenRequestComesBackOnlyWhenOthersWriteOnIt(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "carol", "fix the export"), d.said("p2", -3, "carol", "fix the form")}, wants(0, "work", "Fix the export", "p1"), wants(0, "work", "Fix the form", "p2"))
	d.pass(0)
	require.NoError(t, d.Pick(t.Context(), 1, "/home/user/site"))
	require.NoError(t, d.Look(t.Context(), "w1", 1, "1"))
	require.ErrorIs(t, d.Hide(t.Context(), 1, "7", true), errChanged)
	require.NoError(t, d.Hide(t.Context(), 1, "1", true))
	d.says("carol", []string{d.said("p3", 1, "ann", "I will"), d.said("p4", 1, "carol", "the form is for friday")}, wants(1, "work", "Repair the export", "p3"), wants(2, "work", "Fix the form", "p4"))
	d.pass(10 * time.Minute)
	assert.Equal(t, []string{"needs: Fix the form", "hidden: Repair the export"}, d.shown())
	assert.Equal(t, []string{"1", "2"}, []string{d.Version(1), d.Version(2)})
	d.says("carol", []string{`{"id":"p3","deleted":true}`}, wants(1, "work", "Repair the export", "p3"))
	d.pass(10 * time.Minute)
	assert.Contains(t, d.shown(), "hidden: Repair the export")
	d.says("carol", []string{d.said("p5", 25, "carol", "the export first")}, strings.Replace(wants(1, "work", "Repair the export", "p5"), `"project":""`, `"project":"app"`, 1))
	d.pass(10 * time.Minute)
	assert.Equal(t, []string{"needs: Repair the export", "needs: Fix the form"}, d.shown())
	assert.Equal(t, []any{"/home/user/site", true}, []any{d.list().Rows[0].Cwd, d.list().Rows[0].New})
}

func TestManager_AnIncompleteRequestIsHeldUntilItsWaitIsOver(t *testing.T) {
	d := newDesk(t)
	d.pass(0)
	hi, form := d.said("p1", 9, "carol", "I have a question"), d.said("p2", 9, "carol", "fix the form")
	d.says("carol", []string{hi, form}, unfinished(wants(0, "respond", "A question", "p1")), wants(0, "work", "Fix the form", "p2"))
	d.pass(10 * time.Minute)
	assert.Equal(t, []string{"needs: Fix the form"}, d.shown())
	assert.Empty(t, d.Version(1))
	_, err := d.Item(t.Context(), 1)
	require.ErrorIs(t, err, errGone)
	d.runErr = errors.New("no network")
	d.pass(4 * time.Minute)
	assert.Len(t, d.run.RunCalls(), 2)
	d.pass(time.Minute)
	assert.Equal(t, []string{"needs: Fix the form", "needs: A question"}, d.shown())
	assert.Contains(t, d.list().Error, "Your program for the chats failed")
	d.pass(time.Minute)
	assert.Len(t, d.run.RunCalls(), 3)
	assert.Len(t, d.judge.AskCalls(), 1)
}

func TestManager_AHeldRequestShowsOnceItIsCompleteOrTheUserChecksAndNeverOnceSettled(t *testing.T) {
	tests := []struct {
		name   string
		answer string
		press  bool
		opens  bool
		want   []string
	}{
		{name: "complete", answer: wants(1, "respond", "Which color?", "p2"), want: []string{"needs: Which color?"}},
		{name: "settled", answer: wants(1, "done", "Nothing", "p2"), want: []string{}},
		{name: "still not complete", answer: unfinished(wants(1, "respond", "A question", "p2")), want: []string{}},
		{name: "pressed", answer: unfinished(wants(1, "respond", "A question", "p2")), press: true, want: []string{"needs: A question"}},
		{name: "opened again", answer: unfinished(wants(1, "respond", "A question", "p2")), opens: true, want: []string{}},
		{name: "pressed and opened again", answer: unfinished(wants(1, "respond", "A question", "p2")), press: true, opens: true, want: []string{"needs: A question"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDesk(t)
			d.pass(0)
			d.says("carol", []string{d.said("p1", 9, "carol", "I have a question")}, unfinished(wants(0, "respond", "A question", "p1")))
			d.pass(10 * time.Minute)
			require.Empty(t, d.shown())
			d.says("carol", []string{d.said("p2", 11, "carol", "which color?")}, tt.answer)
			d.Set(d.set)
			if tt.press {
				d.Check(listName, true)
			}
			if tt.opens {
				d.Check(listName, false)
			}
			d.pass(time.Minute)
			assert.Equal(t, tt.want, d.shown())
		})
	}
}

func TestManager_WithNothingNewTheAdapterRunsOnceAndNobodyIsAsked(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "carol", "fix the export"), d.said("p2", -15*24*60, "carol", "an old one")}, wants(0, "work", "Fix the export", "p1"))
	d.pass(0)
	before := d.list()
	d.pass(10 * time.Minute)
	after := d.list()
	assert.Equal(t, before.Rows, after.Rows)
	assert.Greater(t, after.Checked, before.Checked)
	assert.Len(t, d.run.RunCalls(), 2)
	assert.Len(t, d.judge.AskCalls(), 1)
	assert.JSONEq(t, `{"cursor":""}`, string(d.run.RunCalls()[0].Cmd.Input))
	assert.JSONEq(t, `{"cursor":"c"}`, string(d.run.RunCalls()[1].Cmd.Input))
	d.output = `{"conversations":[]}`
	d.pass(10 * time.Minute)
	d.pass(10 * time.Minute)
	assert.JSONEq(t, `{"cursor":"c"}`, string(d.run.RunCalls()[3].Cmd.Input), "a run that gives no cursor leaves the last one")
	d.set.Command = "other chats"
	d.Set(d.set)
	d.pass(time.Minute)
	assert.JSONEq(t, `{"cursor":""}`, string(d.run.RunCalls()[4].Cmd.Input))
	d.Settle("w2", nil)
	d.set.Command = ""
	d.Set(d.set)
	d.pass(time.Hour)
	assert.Len(t, d.run.RunCalls(), 5)
	assert.Empty(t, d.State(t.Context(), "w1", nil, nil))
}

func TestManager_AChatWithALotOfNewsIsReadFromTheOldestToTheNewest(t *testing.T) {
	d := newDesk(t)
	posts := make([]string, 250)
	for i := range posts {
		posts[i] = d.said(fmt.Sprintf("p%03d", i), float64(i-300), "carol", "a line")
	}
	d.says("carol", posts)
	d.pass(0)
	calls := d.judge.AskCalls()
	parts := make([]string, len(calls))
	for i, call := range calls {
		given := d.asked(call.P).Posts
		assert.Len(t, given, postsMost)
		parts[i] = given[0].ID + " to " + given[len(given)-1].ID
	}
	assert.Equal(t, []string{"p000 to p099", "p100 to p199", "p150 to p249"}, parts)
	d.pass(10 * time.Minute)
	assert.Len(t, d.judge.AskCalls(), 3)
}

func TestManager_NobodyIsAskedForWhatWasTakenBackOrGotTooOld(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "carol", "fix the export"), d.said("p2", -2, "carol", "hello")}, wants(0, "work", "Fix the export", "p1"))
	d.pass(0)
	d.says("carol", []string{`{"id":"p2","deleted":true}`})
	d.pass(10 * time.Minute)
	assert.Len(t, d.judge.AskCalls(), 1)
	d.says("carol", []string{`{"id":"p1","deleted":true}`}, wants(1, "done", "Fix the export", "p1"))
	d.pass(10 * time.Minute)
	assert.Len(t, d.judge.AskCalls(), 2, "it was part of an open request")
	assert.Empty(t, d.shown())
	d.says("bob", []string{d.said("p1", 21, "bob", "fix the form")})
	d.askErr = errors.New("signed out")
	d.pass(10 * time.Minute)
	d.says("bob", nil)
	d.pass(8 * 24 * time.Hour)
	d.pass(10 * time.Minute)
	assert.Len(t, d.judge.AskCalls(), 3)
}

func TestManager_WhatOnlyTheUserWroteAsksNobodyUnlessSomethingIsOpen(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "ann", "hello")})
	d.pass(0)
	assert.Empty(t, d.judge.AskCalls())
	d.says("carol", []string{d.said("p2", 1, "carol", "fix it")}, wants(0, "work", "Fix it", "p2"))
	d.pass(10 * time.Minute)
	d.says("carol", []string{d.said("p3", 11, "ann", "done")}, wants(1, "done", "Fix it", "p3"))
	d.pass(10 * time.Minute)
	assert.Len(t, d.judge.AskCalls(), 2)
	assert.Empty(t, d.shown())
	d.says("carol", []string{d.said("p4", 21, "carol", "thanks")})
	d.pass(10 * time.Minute)
	settled := map[string]bool{}
	for _, one := range d.last().Posts {
		settled[one.ID] = one.Settled
	}
	assert.Equal(t, map[string]bool{"p1": false, "p2": true, "p3": true, "p4": false}, settled)
}

func TestManager_AJudgeThatIsDownLosesNothingAndABadAnswerIsTriedThreeTimes(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "carol", "fix the export")}, wants(0, "work", "Fix the export", "p1"))
	d.askErr = errors.New("signed out")
	d.pass(0)
	for range 4 {
		d.pass(10 * time.Minute)
	}
	assert.Equal(t, "Claude could not be asked about the chats", d.list().Error)
	d.askErr = nil
	d.says("carol", nil, wants(0, "work", "Fix the export", "p9"))
	for range 5 {
		d.pass(10 * time.Minute)
	}
	assert.Len(t, d.judge.AskCalls(), 8)
	assert.Empty(t, d.list().Error)
	assert.Equal(t, []inbox.Unread{{Repo: "carol", Error: errUnread.Error()}}, d.list().Unread)
	d.says("carol", nil, wants(0, "work", "Fix the export", "p1"))
	d.Check(listName, true)
	d.pass(time.Minute)
	assert.Equal(t, []string{"needs: Fix the export"}, d.shown())
	assert.Empty(t, d.list().Unread)
}

func TestManager_AChatTheJudgeAlwaysFailsAtHoldsUpNoOther(t *testing.T) {
	d := newDesk(t)
	answer := d.judge.AskFunc
	d.judge.AskFunc = func(ctx context.Context, p agents.Prompt) ([]byte, error) {
		if d.asked(p).Chat.Name == "bob" {
			return nil, errors.New("it refused")
		}
		return answer(ctx, p)
	}
	d.says("bob", []string{d.said("p1", -3, "bob", "fix the form")})
	d.pass(0)
	d.says("carol", []string{d.said("p1", 5, "carol", "fix the export")}, wants(0, "work", "Fix the export", "p1"))
	require.NoError(t, d.book.save(t.Context(), batch{chats: []talk{{id: "id-carol", name: "carol", kind: kindDirect, posts: []post{{Chat: "id-carol", ID: "p1", Author: "carol", At: seconds(d.at), Text: "fix it", Files: "[]"}}}}}, seconds(d.at)))
	due, err := d.book.due(t.Context(), seconds(d.at))
	require.NoError(t, err)
	require.Len(t, due, 2)
	assert.Equal(t, []string{"carol", "bob"}, []string{due[0].Name, due[1].Name})
	d.pass(10 * time.Minute)
	d.pass(10 * time.Minute)
	assert.Equal(t, []string{"needs: Fix the export"}, d.shown())
}

func TestManager_AFailureAtOneChatLeavesTheAnswersAboutTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		answer := d.judge.AskFunc
		d.judge.AskFunc = func(ctx context.Context, p agents.Prompt) ([]byte, error) {
			if d.asked(p).Chat.Name == "bob" {
				return nil, errors.New("it refused")
			}
			time.Sleep(time.Second)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return answer(ctx, p)
		}
		d.says("carol", nil, wants(0, "work", "Fix the export", "p1"))
		d.output = `{"conversations":[` + conversation("bob", d.said("p1", -3, "bob", "fix the form")) + "," +
			conversation("carol", d.said("p1", -3, "carol", "fix the export")) + `]}`
		d.pass(0)
		assert.Equal(t, []string{"needs: Fix the export"}, d.shown())
		assert.Equal(t, "Claude could not be asked about the chats", d.list().Error)
		got, err := d.Details(t.Context(), 1)
		require.NoError(t, err)
		assert.InDelta(t, seconds(d.at), got.Talk.Checked, 0.001, "the chat was read all the same")
	})
}

func TestManager_AJudgeThatIsDownIsNotAskedAboutEachChat(t *testing.T) {
	d := newDesk(t)
	chats := make([]string, 20)
	for i := range chats {
		chats[i] = conversation(fmt.Sprintf("chat %d", i), d.said("p1", -3, "carol", "fix the export"))
	}
	d.output = `{"conversations":[` + strings.Join(chats, ",") + `]}`
	d.askErr = errors.New("signed out")
	d.pass(0)
	assert.LessOrEqual(t, len(d.judge.AskCalls()), judgeGivesUp+chatsAtOnce-1)
}

func TestManager_AChangedSettingEndsTheCheckThatRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		chats := make([]string, 20)
		for i := range chats {
			chats[i] = conversation(fmt.Sprintf("chat %d", i), d.said("p1", -3, "carol", "fix the export"))
		}
		d.output = `{"conversations":[` + strings.Join(chats, ",") + `]}`
		old := &mocks.AskerMock{AskFunc: func(ctx context.Context, _ agents.Prompt) ([]byte, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Second):
				return []byte(`{"requests":[` + unfinished(wants(0, "respond", "A question", "p1")) + `]}`), nil
			}
		}}
		now := d.set
		d.set.Judge = old
		d.Set(d.set)
		d.Check(listName, true)
		d.Tick()
		synctest.Wait()
		d.Set(now)
		d.wg.Wait()
		assert.Len(t, old.AskCalls(), chatsAtOnce)
		assert.Empty(t, d.list().Error)
		for i := range chats {
			d.answers[fmt.Sprintf("chat %d", i)] = `{"requests":[` + unfinished(wants(0, "respond", "A question", "p1")) + `]}`
		}
		d.pass(0)
		assert.Len(t, old.AskCalls(), chatsAtOnce)
		assert.Len(t, d.judge.AskCalls(), 20)
		assert.Len(t, d.shown(), 20, "the press still counts")
	})
}

func TestManager_ATaskThatIsOverLeavesItsRequestOnceItsOwnChatWasRead(t *testing.T) {
	d := newDesk(t)
	d.says("bob", []string{d.said("p1", -3, "bob", "fix the form")}, wants(0, "work", "Fix the form", "p1"))
	d.pass(0)
	d.says("carol", []string{d.said("p1", 5, "carol", "fix the export")}, wants(0, "work", "Fix the export", "p1"))
	d.pass(10 * time.Minute)
	ended := seconds(d.at) + 1
	answer := d.judge.AskFunc
	d.judge.AskFunc = func(ctx context.Context, p agents.Prompt) ([]byte, error) {
		if d.asked(p).Chat.Name == "bob" {
			return nil, errors.New("it refused")
		}
		return answer(ctx, p)
	}
	d.says("carol", nil, wants(2, "work", "Fix the export again", "p2"))
	d.output = `{"conversations":[` + conversation("bob", d.said("p2", 15, "bob", "and the page")) + "," +
		conversation("carol", d.said("p2", 15, "carol", "it is back")) + `]}`
	works := func() map[string]bool {
		res := map[string]bool{}
		d.State(t.Context(), "w1", nil, func(ref string, checked float64) int64 { res[ref] = ended > checked; return 0 })
		return res
	}
	assert.Equal(t, map[string]bool{"messages/1": true, "messages/2": true}, works())
	d.pass(10 * time.Minute)
	assert.Equal(t, map[string]bool{"messages/1": true, "messages/2": false}, works(), "only the chat of the first has news nobody read")
	d.says("carol", nil)
	d.judge.AskFunc = answer
	d.pass(10 * time.Minute)
	assert.Equal(t, map[string]bool{"messages/1": false, "messages/2": false}, works())
}

func TestManager_OfALongMessageTheJudgeGetsItsStartAndItsEnd(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "carol", "a log "+strings.Repeat("é", 2*textMost)+" can you look?")})
	d.pass(0)
	text := d.last().Posts[0].Text
	assert.Equal(t, textMost, utf8.RuneCountInString(text))
	assert.True(t, strings.HasPrefix(text, "a log é"))
	assert.Contains(t, text, "é\n[… left out …]\né")
	assert.True(t, strings.HasSuffix(text, "é can you look?"))
}

func TestManager_AnEditCanAddARequestToTheMessageOfAnother(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "carol", "fix the export")}, wants(0, "work", "Fix the export", "p1"))
	d.pass(0)
	both := []string{wants(1, "work", "Fix the export", "p1"), wants(0, "work", "Fix the form", "p1")}
	d.says("carol", []string{d.said("p1", -3, "carol", "fix the export and the form")}, both...)
	d.pass(10 * time.Minute)
	assert.Equal(t, []string{"needs: Fix the form", "needs: Fix the export"}, d.shown())
}

func TestManager_NoChatIsReadWhileNoWindowHasToldItsProjects(t *testing.T) {
	d := newDesk(t)
	d.Leave("w1")
	d.pass(0)
	assert.Empty(t, d.run.RunCalls())
	d.Settle("w1", []string{"/home/user/app"})
	d.pass(time.Second)
	assert.Len(t, d.run.RunCalls(), 1)
}

func TestManager_TheOldStartOfAThreadAsksNobodyAndStaysWithItsRequest(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p0", -40*24*60, "carol", "about the export"), d.said("p1", -41*24*60, "carol", "hello")})
	d.pass(0)
	assert.Empty(t, d.judge.AskCalls())
	d.says("carol", []string{strings.Replace(d.said("p2", 5, "carol", "can you fix it?"), `"author"`, `"thread":"p0","author"`, 1)}, wants(0, "work", "Fix the export", "p2"), wants(0, "respond", "Say hello", "p0"))
	d.pass(10 * time.Minute)
	assert.Len(t, d.last().Posts, 2)
	assert.Equal(t, []string{"needs: Fix the export"}, d.shown(), "no request comes from an old message alone")
	d.pass(25 * time.Hour)
	details, err := d.Details(t.Context(), 1)
	require.NoError(t, err)
	require.Len(t, details.Talk.Posts, 2)
	assert.Equal(t, []string{"p0", "p2"}, []string{details.Talk.Posts[0].ID, details.Talk.Posts[1].ID})
}

func TestManager_TheOldStartOfAThreadStaysForItsLaterAnswers(t *testing.T) {
	d := newDesk(t)
	answer := func(id string, minute float64) string {
		return strings.Replace(d.said(id, minute, "carol", "what about it?"), `"author"`, `"thread":"p0","author"`, 1)
	}
	d.says("carol", []string{d.said("p0", -40*24*60, "carol", "about the export"), answer("p1", -3)})
	d.pass(0)
	d.says("carol", nil)
	d.pass(25 * time.Hour)
	d.says("carol", []string{answer("p2", 25*60)})
	d.pass(10 * time.Minute)
	assert.Len(t, d.last().Posts, 3)
}

func TestManager_AJudgeThatBreaksGivesItsPlaceBack(t *testing.T) {
	d := newDesk(t)
	d.judge.AskFunc = func(context.Context, agents.Prompt) ([]byte, error) { panic("odd") }
	d.says("carol", []string{d.said("p1", -3, "carol", "fix the export")})
	d.pass(0)
	require.Len(t, d.judge.AskCalls(), 1)
	assert.Empty(t, d.opts.Places)
}

func TestManager_OldOnesAreDeletedButWithATextInTheirBox(t *testing.T) {
	d := newDesk(t)
	d.says("carol", []string{d.said("p1", -3, "carol", "one"), d.said("p2", -3, "carol", "two"), d.said("p3", -3, "carol", "three"), d.said("p4", -3, "carol", "four")},
		wants(0, "work", "One", "p1"), wants(0, "work", "Two", "p2"), wants(0, "work", "Three", "p3"), wants(0, "work", "Four", "p4"))
	d.pass(0)
	d.says("carol", []string{d.said("p5", 5, "carol", "forget one and two")}, wants(1, "done", "One", "p5"), wants(2, "done", "Two", "p5"))
	d.pass(10 * time.Minute)
	require.NoError(t, d.Hide(t.Context(), 4, "1", true))
	d.says("carol", nil)
	d.drafted = []int64{2}
	assert.Equal(t, []string{"gone: Two", "hidden: Four", "needs: Three"}, d.shown())
	d.pass(29 * 24 * time.Hour)
	one, err := d.Item(t.Context(), 1)
	require.NoError(t, err)
	assert.Equal(t, "gone: One", one.Section+": "+one.Title)
	d.pass(2 * 24 * time.Hour)
	assert.Equal(t, []string{"gone: Two", "needs: Three"}, d.shown())
	assert.Equal(t, []string{"", "2"}, []string{d.Version(1), d.Version(2)})
	talk, err := d.Details(t.Context(), 3)
	require.NoError(t, err)
	ids := make([]string, len(talk.Talk.Posts))
	for i, one := range talk.Talk.Posts {
		ids[i] = one.ID
	}
	assert.Equal(t, []string{"p2", "p3", "p5"}, ids)
}

func TestManager_ProjectsWithTheSameFolderNameHaveTheOneAboveToo(t *testing.T) {
	d := newDesk(t)
	d.Settle("w2", []string{"/home/user/old/app", "/home/user/site"})
	assert.Equal(t, map[string]string{"user/app": "/home/user/app", "old/app": "/home/user/old/app", "site": "/home/user/site"}, d.projects())
	d.says("carol", []string{d.said("p1", -3, "carol", "fix it")}, strings.Replace(wants(0, "work", "Fix it", "p1"), `"project":""`, `"project":"old/app"`, 1))
	d.pass(0)
	assert.Empty(t, d.list().Rows[0].Cwd)
	other := d.State(t.Context(), "w2", nil, func(ref string, _ float64) int64 { return map[string]int64{"messages/1": 7}[ref] })
	assert.Equal(t, []any{"/home/user/old/app", int64(7)}, []any{other[0].Rows[0].Cwd, other[0].Rows[0].Task})
}

func TestManager_TheListIsThereAfterARestartAndNotReadBeforeItWasOpened(t *testing.T) {
	d := newDesk(t)
	path := filepath.Join(t.TempDir(), "messages.db")
	d.open(path)
	d.says("carol", []string{d.said("p1", -3, "carol", "fix it")}, wants(0, "work", "Fix it", "p1"))
	d.pass(0)
	assert.Empty(t, d.run.RunCalls())
	assert.False(t, d.list().Opened)
	d.Check("github", false)
	d.pass(0)
	assert.Empty(t, d.run.RunCalls())
	d.Check(listName, false)
	d.pass(0)
	d.open(path)
	assert.Equal(t, []string{"needs: Fix it"}, d.shown())
	assert.Equal(t, "1", d.Version(1))
	d.pass(time.Minute)
	assert.Len(t, d.run.RunCalls(), 2)
}
