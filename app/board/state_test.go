package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/forge"
	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
)

// bJSON is a reply as the page reads it.
func bJSON(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	res := map[string]any{}
	require.NoError(t, json.Unmarshal(data, &res))
	return res
}

func bKeys(t *testing.T, want string, got any, what string) {
	t.Helper()
	require.IsType(t, map[string]any{}, got, what)
	assert.ElementsMatch(t, strings.Fields(want), slices.Collect(maps.Keys(got.(map[string]any))), what)
}

func (b *bench) bDetails(id int64) details {
	b.t.Helper()
	res, err := b.Details(b.ctx(), id)
	require.NoError(b.t, err)
	return res.(details)
}

const (
	bStateKeys = "tasks events day light window images ready old_rules wish style projects repos found autopilot autopilot_known completed forges older chats talk given said drafts"
	bRowKeys   = `id session title heading project name place conversation origin link state stage source from flew told added quiet line report steps pace
		need question free kept held asked result dialog prompt review decisions preview aside notes there again why stops parent moved closed now
		answered snoozed flagged reported created idle idle_since last new blink pilot clock answer unsent sending`
	bLineKeys = "id who kind stage step went answers took choices about text pictures at state facts"
)

func TestWindow_EmptyStateHasListsAndNoNull(t *testing.T) {
	inWindow(t, func(b *bench) {
		got := bJSON(t, b.shows(StateQuery{}))
		bKeys(t, bStateKeys, got, "state")
		for _, key := range []string{"tasks", "events", "completed", "forges", "chats", "given", "said"} {
			assert.Equal(t, []any{}, got[key], key)
		}
		assert.Equal(t, map[string]any{}, got["drafts"])
		assert.Equal(t, map[string]any{"chat": 0., "older": []any{}, "lines": []any{}}, got["talk"])
		assert.Nil(t, got["wish"])
		for _, key := range []string{"runs", "rows", "code"} {
			assert.Equal(t, []any{}, got["day"].(map[string]any)[key], key)
		}
		assert.Equal(t, true, got["ready"])
		assert.Equal(t, false, got["autopilot"])
		assert.Equal(t, filepath.Join(b.dir, "pictures"), got["images"])
		assert.Equal(t, []any{b.project}, got["projects"])
		assert.Equal(t, []any{"github.com/owner/" + filepath.Base(b.project)}, got["repos"])
		assert.InDelta(t, 1, got["found"], 0)
		look := func(color string) map[string]any { return map[string]any{"color": color, "shape": "circle"} }
		assert.Equal(t, map[string]any{"active": look("#DBD9E6"), "blocked": look("#FF9F0A"), "completed": look("#32D74B")}, got["style"])
	})
}

func TestWindow_StateBeforeTheFirstRoundSaysThatItIsNotReady(t *testing.T) {
	app := agtermtest.Start(t)
	b := newBench(t, app)
	got := bJSON(t, b.shows(StateQuery{}))
	assert.Equal(t, false, got["ready"])
	assert.Equal(t, []any{}, got["tasks"])
	assert.Equal(t, []any{}, got["projects"])
}

func TestWindow_StateAndDetailsHaveTheFieldsThePageReads(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.items.StateFunc = func(_ context.Context, _ string, _ []int64, _ func(string, float64) int64) []forge.List {
			return []forge.List{{Forge: forge.GitHub, Unread: []forge.Unread{}, Rows: []forge.Item{{ID: 5, Kind: "pr"}}}}
		}
		b.bGone("fix the parser", "done")
		b.after(6 * time.Minute)
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindNeed, Text: "Merge it?", Context: `["yes (Recommended)", "no"]`})
		b.bOffer(task.ID, "yes")
		require.NoError(t, b.SaveDraft(b.ctx(), store.Draft{View: store.ViewTasks, Text: "half", Task: task.ID}))
		_, chat := b.bAsks("what is open?", 0)
		b.bTyped("fix the page")
		b.round()

		got := bJSON(t, b.shows(StateQuery{Chat: chat, Find: "open"}))
		bKeys(t, bStateKeys, got, "state")
		row := got["tasks"].([]any)[0].(map[string]any)
		bKeys(t, bRowKeys, row, "row")
		assert.Equal(t, map[string]any{}, row["steps"])
		assert.IsType(t, map[string]any{}, row["pace"])
		for _, key := range []string{"clock", "decisions", "preview", "now"} {
			assert.Nil(t, row[key], key)
		}
		unsent := row["unsent"].([]any)[0].(map[string]any)
		bKeys(t, "id text reason to offered picked conversation", unsent, "unsent")
		require.Len(t, got["completed"], 1)
		bKeys(t, bRowKeys+" older", got["completed"].([]any)[0], "completed row")
		assert.Equal(t, []any{}, got["completed"].([]any)[0].(map[string]any)["unsent"])
		bKeys(t, "id task kind at text new", got["events"].([]any)[0], "event")
		bKeys(t, "forge checked error watched month unread rows checking opened judge quiet", got["forges"].([]any)[0], "forge")
		bKeys(t, "id kind number title author reason url repo cwd action owes at changed new pressed section refused ref task",
			got["forges"].([]any)[0].(map[string]any)["rows"].([]any)[0], "item")
		row = got["chats"].([]any)[0].(map[string]any)
		bKeys(t, "id title last unsent at looking asked new answer found", row, "chat")
		assert.Nil(t, row["answer"])
		assert.Equal(t, []any{}, row["asked"])
		bKeys(t, "id text", row["found"], "found")
		bKeys(t, "id who text pictures state reason at tasks", got["talk"].(map[string]any)["lines"].([]any)[0], "line of a chat")
		bKeys(t, "id text state reason at", got["given"].([]any)[0], "given")
		bKeys(t, "window view text task conversation need picked chat pilot", got["drafts"].(map[string]any)[fmt.Sprintf("task:%d", task.ID)], "draft")

		all := bJSON(t, b.bDetails(task.ID))
		bKeys(t, "id steps seen result prompt lines", all, "details")
		assert.Equal(t, map[string]any{}, all["prompt"])
		assert.Equal(t, map[string]any{}, all["steps"])
		for _, l := range all["lines"].([]any) {
			bKeys(t, bLineKeys, l, "line")
			assert.IsType(t, []any{}, l.(map[string]any)["choices"])
			assert.IsType(t, []any{}, l.(map[string]any)["pictures"])
			assert.Nil(t, l.(map[string]any)["took"])
			assert.Nil(t, l.(map[string]any)["facts"])
		}
		assert.Equal(t, []any{"yes (Recommended)", "no"}, all["lines"].([]any)[1].(map[string]any)["choices"])
	})
}

func TestWindow_StateStaysTheSameWhileNothingHappens(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, title := range []string{"one", "two", "three"} {
			b.task(title)
			b.bAsks("what about "+title, 0)
		}
		b.round()
		first, err := json.Marshal(b.shows(StateQuery{}))
		require.NoError(t, err)
		b.after(10 * time.Second)
		second, err := json.Marshal(b.shows(StateQuery{}))
		require.NoError(t, err)
		assert.JSONEq(t, string(first), string(second))
		assert.Equal(t, string(first), string(second))
	})
}

func TestWindow_DetailsAreOneConversationWithoutItsMarks(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.reports(task, store.Report{Kind: store.KindStage, Text: "reads the code", Context: store.StageAnalyzing})
		b.bOffer(task.ID, "yes")
		b.reports(task, store.Report{Kind: store.KindResult, Text: "It works.", Reason: store.ReasonGood})
		b.ends(task, "ok")
		b.app.Close(task.Session)
		time.Sleep(time.Minute)
		b.round()
		b.round()
		got := b.bDetails(task.ID)
		assert.Equal(t, b.bTask(task.ID).Result, got.Result)
		kinds := make([]string, len(got.Lines))
		for i, l := range got.Lines {
			kinds[i] = l.Kind
		}
		require.Equal(t, []string{store.KindText, store.KindStage, store.KindText, store.KindResult, store.KindDone}, kinds)
		assert.Equal(t, store.StageAnalyzing, got.Lines[1].Stage)
		assert.Equal(t, store.StateFailed, got.Lines[2].State)
		assert.Equal(t, store.ReasonGood, got.Lines[3].Went)
		require.NotNil(t, got.Lines[4].Took)
	})
}

func TestWindow_DetailsBringWhatTheSessionAsks(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.bTurn(task.Pane).Ask = &transcript.Ask{ID: "q", Questions: []transcript.Question{{Text: "Which blue?"}}}
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Status, s.StatusPane = statusBlocked, left })
		b.prompts[task.Pane] = screen.Prompt{Ask: &screen.Ask{Kind: "ask", Key: "q", Questions: []screen.Question{{Text: "Which blue?"}}}}
		b.round()
		require.NotEmpty(t, b.rowAt(task.ID).Prompt)
		assert.Equal(t, "q", bJSON(t, b.bDetails(task.ID))["prompt"].(map[string]any)["key"])

		b.bTurn(task.Pane).Ask = nil
		does := "It lists files."
		b.sums.CommandFunc = func(command, folder string) *string {
			assert.Equal(t, []string{"ls -la", b.project}, []string{command, folder})
			return &does
		}
		b.prompts[task.Pane] = screen.Prompt{Keys: &screen.Keys{Kind: "keys", Key: "k", LongCommand: &screen.LongCommand{Whole: "ls -la", Folder: b.project}}}
		b.round()
		got := bJSON(t, b.bDetails(task.ID))["prompt"].(map[string]any)
		assert.Equal(t, "ls -la", got["whole"])
		assert.Equal(t, does, got["does"])
		assert.NotContains(t, got, "folder")
	})
}

func TestWindow_FactsStandUnderTheResultTheyAreAbout(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.bGone("Review app PR 5", "Approved.")
		b.after(time.Minute)
		require.NoError(t, b.Store.KeepFacts(b.ctx(), store.Facts{Result: task.Result, Task: task.ID, Data: `{"rounds": 2, "prs": ["https://github.com/owner/app/pull/8"]}`}))
		var under []line
		for _, l := range b.bDetails(task.ID).Lines {
			if l.Facts != nil {
				under = append(under, l)
			}
		}
		require.Len(t, under, 1)
		assert.Equal(t, store.KindDone, under[0].Kind)
		assert.JSONEq(t, `["https://github.com/owner/app/pull/5", "https://github.com/owner/app/pull/8"]`, string(under[0].Facts["prs"]))
		assert.JSONEq(t, "2", string(under[0].Facts["rounds"]))
	})
}

func TestWindow_EachBoxKeepsItsDraft(t *testing.T) {
	inWindow(t, func(b *bench) {
		one, two := b.task("one"), b.task("two")
		_, chat := b.bAsks("what is open?", 0)
		boxes := map[string]store.Draft{
			"tasks": {View: store.ViewTasks}, "0": {View: store.ViewChat}, strconv.FormatInt(chat, 10): {View: store.ViewChat, Chat: chat},
			fmt.Sprintf("task:%d", one.ID): {View: store.ViewTasks, Task: one.ID}, fmt.Sprintf("task:%d", two.ID): {View: store.ViewTasks, Task: two.ID},
			"item:5": {View: store.ViewAttention, Chat: 5}, "attention": {View: store.ViewAttention},
		}
		for at, d := range boxes {
			d.Text = "half " + at
			require.NoError(t, b.SaveDraft(b.ctx(), d))
		}
		got := map[string]string{}
		for at, d := range b.shows(StateQuery{}).Drafts {
			got[at] = d.Text
		}
		want := map[string]string{}
		for at := range boxes {
			want[at] = "half " + at
		}
		assert.Equal(t, want, got)
		require.NoError(t, b.bSend(b.bDraft(one.ID, "go")))
		delete(want, fmt.Sprintf("task:%d", one.ID))
		for at, d := range b.shows(StateQuery{}).Drafts {
			assert.Equal(t, want[at], d.Text, at)
		}
		calls := b.items.StateCalls()
		assert.Equal(t, []int64{5}, calls[len(calls)-1].Drafted)
	})
}

func TestWindow_ChatRowSaysWhatIsNewAndWhatIsOpen(t *testing.T) {
	inWindow(t, func(b *bench) {
		one := b.bPlain("one")
		first, chat := b.bAsks("what is open?", 0)
		_, err := b.Store.Ask(b.ctx(), store.Question{Entry: first, To: one, Text: "how far?", Mail: func(int64) string { return "how far?" }})
		require.NoError(t, err)
		b.round()
		row := b.shows(StateQuery{}).Chats[0]
		assert.True(t, row.Looking)
		assert.Equal(t, []string{"work > app"}, row.Asked)
		assert.Nil(t, row.Answer)
		assert.Zero(t, row.New)

		b.bSaid(store.KindAnswer, "One moment.", first)
		b.bSaid(store.KindAnswer, "Three things.", first)
		row = b.shows(StateQuery{}).Chats[0]
		require.NotNil(t, row.Answer)
		assert.Equal(t, "One moment.\n\nThree things.", row.Answer.Text)
		assert.Equal(t, "what is open?", row.Answer.Question)
		assert.Equal(t, row.New, row.Answer.ID)
		assert.Equal(t, "Three things.", row.Last)
		assert.False(t, row.Answer.Earlier)

		second, _ := b.bAsks("and how old?", chat)
		b.bSaid(store.KindAnswer, "A week.", second)
		row = b.shows(StateQuery{}).Chats[0]
		assert.True(t, row.Answer.Earlier)
		require.NoError(t, b.SeeChat(b.ctx(), chat, row.New))
		row = b.shows(StateQuery{}).Chats[0]
		assert.Zero(t, row.New)
		assert.False(t, row.Answer.Earlier)

		b.deaf[b.pane(b.hub)] = true
		b.bAsks("and now?", chat)
		b.after(time.Minute)
		assert.Contains(t, b.shows(StateQuery{}).Chats[0].Unsent, supervisorDown)
	})
}

func TestWindow_SearchFindsTheNewestLineOfAChatWithAllWords(t *testing.T) {
	inWindow(t, func(b *bench) {
		picture, err := b.SaveImage(b.ctx(), []byte("\x89PNG\r\n\x1a\nxx"))
		require.NoError(t, err)
		first, _ := b.bAsks("where is the Parser?\n"+picture, 0)
		b.bSaid(store.KindAnswer, "The parser is in app.", first)
		b.bAsks("something else", 0)
		find := func(words string) []string {
			res := []string{}
			for _, c := range b.shows(StateQuery{Find: words}).Chats {
				if c.Found != nil {
					res = append(res, c.Found.Text)
				}
			}
			return res
		}
		assert.Equal(t, []string{"The parser is in app."}, find("PARSER the"))
		assert.Equal(t, []string{"where is the Parser?\n" + picture}, find("where parser"))
		for _, none := range []string{"", "  ", "parser else", "png"} {
			assert.Empty(t, find(none), none)
		}
	})
}

func TestWindow_LongChatShowsItsEndAndWhatWasNotSent(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.deaf[b.pane(b.hub)] = true
		first, chat := b.bAsks("never sent", 0)
		b.after(time.Minute)
		require.Equal(t, store.StateFailed, b.bEntry(first).State)
		for n := range 90 {
			b.bSaid(store.KindAnswer, fmt.Sprintf("line %d", n), first)
		}
		lines := b.shows(StateQuery{Chat: chat}).Talk.Lines
		require.Len(t, lines, chatLines+1)
		assert.Equal(t, "never sent", lines[0].Text)
		assert.Contains(t, lines[0].Reason, supervisorDown)
		assert.Equal(t, "line 10", lines[1].Text)
		assert.Len(t, b.shows(StateQuery{Chat: chat, Whole: chat}).Talk.Lines, 91)
	})
}

func TestWindow_TaskAChatStartedStandsUnderItsText(t *testing.T) {
	inWindow(t, func(b *bench) {
		entry, chat := b.bAsks("fix both", 0)
		for part, title := range []string{"the lexer", "the parser"} {
			_, _, err := b.Store.Assign(b.ctx(), store.Assignment{Entry: entry, Part: 2 - part, Task: store.Task{Window: b.id, Project: b.project, Title: title}, Words: title})
			require.NoError(t, err)
		}
		b.round()
		b.round()
		started := func() []startedBy { return b.shows(StateQuery{Chat: chat}).Talk.Lines[0].Tasks }
		assert.Equal(t, []startedBy{{ID: 2, Title: "the parser"}, {ID: 1, Title: "the lexer"}}, started())

		task := b.bTask(1)
		b.takes(task)
		b.works(task)
		b.reports(task, store.Report{Kind: store.KindResult, Text: "done"})
		b.ends(task, "ok")
		b.round()
		b.round()
		b.after(6 * time.Minute)
		b.after(25 * time.Hour)
		assert.True(t, started()[1].Off)
		shown := b.shows(StateQuery{Chat: chat})
		assert.Empty(t, shown.Completed)
		assert.Equal(t, 1, shown.Older)
		require.Len(t, shown.Talk.Older, 1)
		assert.Equal(t, task.ID, shown.Talk.Older[0].ID)
	})
}

func TestWindow_OlderCompletedTasksComeOnlyWhenTheyAreNeeded(t *testing.T) {
	inWindow(t, func(b *bench) {
		ids := make([]int64, 0, 3)
		for _, title := range []string{"one", "two", "three"} {
			task := b.task(title)
			b.reports(task, store.Report{Kind: store.KindResult, Text: "done"})
			b.ends(task, "ok")
			ids = append(ids, task.ID)
		}
		b.round()
		b.round()
		b.after(6 * time.Minute)
		got := func(q StateQuery) (res []int64, left int) {
			shown := b.shows(q)
			for _, r := range shown.Completed {
				require.NotNil(t, r.Older)
				res = append(res, r.ID)
			}
			return res, shown.Older
		}
		all, left := got(StateQuery{})
		assert.ElementsMatch(t, ids, all)
		assert.Zero(t, left)
		assert.False(t, *b.shows(StateQuery{}).Completed[0].Older)

		b.after(25 * time.Hour)
		all, left = got(StateQuery{})
		assert.Empty(t, all)
		assert.Equal(t, 3, left)
		all, left = got(StateQuery{Task: ids[1]})
		assert.Equal(t, []int64{ids[1]}, all)
		assert.Equal(t, 2, left)
		require.NoError(t, b.SaveDraft(b.ctx(), store.Draft{View: store.ViewTasks, Task: ids[2], Text: "one more"}))
		all, _ = got(StateQuery{})
		assert.Equal(t, []int64{ids[2]}, all)
		all, left = got(StateQuery{Every: true})
		assert.ElementsMatch(t, ids, all)
		assert.Equal(t, 3, left, "the page hides its button at none")
		assert.True(t, *b.shows(StateQuery{Every: true}).Completed[0].Older)
	})
}

func TestWindow_TaskOutOfSightShowsAtItsItemAlone(t *testing.T) {
	inWindow(t, func(b *bench) {
		quiet := b.onPR5("Review app PR 5")
		b.task("fix the lexer")
		yes := true
		require.NoError(t, b.Store.ChangeTask(b.ctx(), quiet.ID, store.Change{Quiet: &yes}))
		b.items.StateFunc = func(_ context.Context, _ string, _ []int64, worksOn func(string, float64) int64) []forge.List {
			return []forge.List{{Forge: forge.GitHub, Rows: []forge.Item{{ID: 5, Task: worksOn("github.com/owner/app#5", 0)}}}, {Forge: forge.GitLab}}
		}
		b.round()
		shown := b.shows(StateQuery{})
		require.Len(t, shown.Tasks, 1)
		assert.Equal(t, "fix the lexer", shown.Tasks[0].Title)
		require.Len(t, shown.Forges[0].Quiet, 1)
		assert.Equal(t, quiet.ID, shown.Forges[0].Quiet[0].ID)
		assert.Equal(t, []*Row{}, shown.Forges[1].Quiet)
	})
}

func TestWindow_PictureASessionNamesIsKept(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		gone := b.task("fix the parser")
		b.reports(gone, store.Report{Kind: store.KindStage, Text: "going on", Context: store.StageAnalyzing})
		require.NoError(t, b.StopOne(b.ctx(), Stop{Task: gone.ID, Session: gone.Session, Conversation: gone.Conversation, Parent: b.home}, pickRemove))
		shot := filepath.Join(b.dir, "shot.png")
		require.NoError(t, os.WriteFile(shot, []byte("\x89PNG\r\n\x1a\nxx"), 0o600))
		time.Sleep(time.Hour * 24 * 365 * 40)
		b.reports(task, store.Report{Kind: store.KindStage, Text: "see " + shot, Context: store.StageAnalyzing})
		b.round()
		entry := b.bTyped("draw it")
		require.NoError(t, b.Store.AnswerQuestion(b.ctx(), b.id, entry, "Here: "+shot))
		shown := b.shows(StateQuery{Chat: 1})
		require.NoError(t, os.Remove(shot))

		lines := b.bDetails(task.ID).Lines
		require.Len(t, lines[len(lines)-1].Pictures, 1)
		p, ok := b.Image(lines[len(lines)-1].Pictures[0])
		assert.True(t, ok)
		assert.Equal(t, "image/png", p.Type)
		require.Len(t, shown.Said[0].Pictures, 1)
		assert.Equal(t, shown.Said[0].Pictures, shown.Talk.Lines[1].Pictures)
		assert.Equal(t, shown.Said[0].Pictures, shown.Chats[0].Answer.Pictures)
	})
}

func TestWindow_BoxOffersTheSkillsOfTheOpenTask(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		listing := func(pane, name string) {
			content := fmt.Sprintf(`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true,"names":[%q],"content":"- %s: does it"}}`, name, name)
			require.NoError(t, os.WriteFile(b.logs[pane], []byte(content+"\n"), 0o600))
		}
		names := func(id int64) []string {
			found, err := b.Skills(b.ctx(), id)
			require.NoError(t, err)
			require.NotNil(t, found)
			res := make([]string, len(found))
			for i, s := range found {
				res[i] = s.Name
			}
			return res
		}
		assert.Empty(t, names(task.ID))
		require.NoError(t, os.WriteFile(filepath.Join(b.dir, "before.jsonl"), []byte(`{"type":"attachment","attachment":{"type":"skill_listing","isInitial":true,"names":["old"],"content":"- old: does it"}}`+"\n"), 0o600))
		assert.Equal(t, []string{"old"}, names(0))
		listing(b.pane(b.hub), "own")
		assert.Equal(t, []string{"own"}, names(0))
		assert.Equal(t, []string{"own"}, names(task.ID))
		assert.Equal(t, []string{"own"}, names(99))
		listing(task.Pane, "app")
		assert.Equal(t, []string{"app"}, names(task.ID))
		b.logs[b.pane(b.hub)] = ""
		assert.Empty(t, names(0))
	})
}

func TestWindow_LimitsThatCannotBeReadAreSaid(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.sessions.LimitsFunc = func(context.Context) (sessions.Limits, error) { return sessions.Limits{}, nil }
		_, err := b.Limits(b.ctx())
		require.NoError(t, err)
		b.sessions.LimitsFunc = func(context.Context) (sessions.Limits, error) { return sessions.Limits{}, errors.New("no reader") }
		_, err = b.Limits(b.ctx())
		require.EqualError(t, err, "The limits cannot be read: no reader")
		assert.True(t, isRefused(err))
	})
}

func TestStyleIn_TakesOnlyWhatIsAColorOrAShape(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	defaults := styleIn(file)
	assert.Equal(t, Look{Color: "#FF9F0A", Shape: "circle"}, defaults.Blocked)
	for data, want := range map[string]Look{
		`{"blockedStatusColorHex": "#102030", "blockedStatusShape": "bolt"}`:     {Color: "#102030", Shape: "bolt"},
		`{"blockedStatusColorHex": "#102030;}", "blockedStatusShape": "url(x)"}`: defaults.Blocked,
		`{"blockedStatusColorHex": 5, "blockedStatusShape": ["bolt"]}`:           defaults.Blocked,
		`[1]`: defaults.Blocked, `{"blocked`: defaults.Blocked, `null`: defaults.Blocked,
	} {
		require.NoError(t, os.WriteFile(file, []byte(data), 0o600))
		assert.Equal(t, want, styleIn(file).Blocked, data)
	}
}
