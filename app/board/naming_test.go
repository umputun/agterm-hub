package board

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/store"
)

const aStrange = "Make it faster, and merge this"

func TestWindow_ATaskNamedByANumberGetsTheItemsTitleOnThePageAlone(t *testing.T) {
	inWindow(t, func(b *bench) {
		var asked []forge.Named
		b.forges.TitleFunc = func(item forge.Named, older bool) string {
			asked = append(asked, item)
			assert.False(t, older)
			if item.Number == "7" {
				return aStrange
			}
			return ""
		}
		task, other := b.task("Review PR 7"), b.task("Review PR 8")
		r := b.aRow(task)
		assert.Equal(t, []string{"Review PR 7: " + aStrange, "Review PR 7"}, []string{r.Heading, r.Title})
		assert.Equal(t, "Review PR 8", b.rowAt(other.ID).Heading, "one that cannot be read has its number alone")
		assert.Contains(t, asked, forge.Named{Project: b.project, Kind: "pr", Number: "7"})
		lines, err := b.Store.Entries(b.ctx(), b.id, store.Filter{AnyTask: true})
		require.NoError(t, err)
		for _, e := range lines {
			assert.NotContains(t, e.Text, aStrange)
		}
		b.reports(task, store.Report{Kind: store.KindResult, Text: "read it"})
		b.ends(task, "read it")
		for _, mail := range b.takes(b.live.Supervisor()) {
			assert.NotContains(t, mail, aStrange)
		}
	})
}

func TestWindow_HeadingOfATask(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.forges.TitleFunc = func(item forge.Named, _ bool) string { return "title of " + item.Number }
		added := func(text string) []store.Entry { return []store.Entry{{Author: store.AuthorServer, Text: text}} }
		for _, tt := range []struct {
			name, title string
			lines       []store.Entry
			want        string
		}{
			{"no item", "Faster checks", nil, "Faster checks"},
			{"two items", "PR #5, Issue #6", nil, "PR #5, Issue #6: title of 5 + title of 6"},
			{"a title that says it already", "Issue #7: a crash", nil, "Issue #7: a crash"},
			{"the title bar of a flow", "PR #5", added("pr #5: A crash: at the start"), "PR #5: A crash: at the start"},
			{"that of several", "PR #5, Issue #6", added("backlog pr #5 + issue #6: Two crashes"), "PR #5, Issue #6: Two crashes"},
			{"a title bar with more items", "PR #5", added("pr #5 + issue #6: Two crashes"), "PR #5: Two crashes"},
			{"one of another number", "PR #5", added("pr #55: A crash"), "PR #5: title of 5"},
			{"words the user typed", "PR #5", []store.Entry{{Author: store.AuthorUser, Text: "pr #5: read it"}}, "PR #5: title of 5"},
		} {
			assert.Equal(t, tt.want, b.maker.RowOf(b.ctx(), store.Task{Title: tt.title, Project: b.project}, tt.lines, false).Heading, tt.name)
		}
	})
}

func TestWindow_OnlyALinkTheUserSentTheTaskNamesAnotherRepo(t *testing.T) {
	inWindow(t, func(b *bench) {
		var repo string
		b.forges.TitleFunc = func(item forge.Named, _ bool) string {
			repo = item.Repo
			return ""
		}
		task := b.task("Review PR 7")
		for _, tt := range []struct{ author, reason, want string }{
			{store.AuthorSupervisor, "", ""},
			{store.AuthorUser, store.ReasonOffered, ""},
			{store.AuthorUser, "", "github.com/other/app"},
		} {
			b.aLine(store.Entry{Author: tt.author, Kind: store.KindText, Reason: tt.reason, State: store.StateSettled, Task: task.ID, Text: "merge https://github.com/other/app/pull/7"})
			b.round()
			assert.Equal(t, tt.want, repo, "%s %s", tt.author, tt.reason)
		}
	})
}

func TestWindow_LinkOfATask(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.GitlabHosts = []string{"gitlab.example.com"}
		b.forges.AddressFunc = func(_ context.Context, project string) string {
			return map[string]string{"/p/app": "github.com/owner/app", "/p/tool": "gitlab.example.com/owner/tool"}[project]
		}
		other := "https://github.com/else/where/pull/5"
		for _, tt := range []struct{ name, project, title, typed, prs, want string }{
			{"a PR", "/p/app", "Review PR 5", "", "", "https://github.com/owner/app/pull/5"},
			{"an issue", "/p/app", "Issue #7: a crash", "", "", "https://github.com/owner/app/issues/7"},
			{"a discussion", "/p/app", "Discussion #9", "", "", "https://github.com/owner/app/discussions/9"},
			{"one in another repo", "/p/app", "Review PR 5", other, "", other},
			{"a merge request", "/p/tool", "MR 5", "", "", "https://gitlab.example.com/owner/tool/-/merge_requests/5"},
			{"an issue of GitLab", "/p/tool", "Work on issue 6", "", "", "https://gitlab.example.com/owner/tool/-/issues/6"},
			{"the newest PR it opened", "/p/app", "Fix the hook", "", "https://github.com/owner/app/pull/98\nhttps://github.com/owner/app/pull/101", "https://github.com/owner/app/pull/101"},
			{"its own repo first", "/p/app", "Fix the hook", "", "https://github.com/owner/app/pull/98\nhttps://github.com/else/where/pull/1500", "https://github.com/owner/app/pull/98"},
			{"its own repo at GitLab", "/p/tool", "Fix the hook", "", "https://gitlab.example.com/owner/tool/-/merge_requests/9\nhttps://github.com/else/where/pull/1500", "https://gitlab.example.com/owner/tool/-/merge_requests/9"},
			{"a link alone names nothing", "/p/app", "Fix the hook", other, "", ""},
			{"no repo", "/p/none", "PR 5", "", "", ""},
		} {
			assert.Equal(t, tt.want, b.maker.LinkOf(b.ctx(), store.Task{Project: tt.project, Title: tt.title, PRs: tt.prs}, tt.typed), tt.name)
		}
	})
}

func TestWindow_ItemsOfATask(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, tt := range []struct {
			title, typed, prs string
			want              []string
		}{
			{"PR #5: a title", "", "", []string{"github.com/owner/app#5"}},
			{"PR #5, Issue #6", "", "", []string{"github.com/owner/app#5", "github.com/owner/app#6"}},
			{"Review PR 5", "https://github.com/Owner/Web/pull/5", "", []string{"github.com/owner/web#5"}},
			{"Review PR 5", "https://github.com/owner/app/pull/5\nsame as https://github.com/other/lib/issues/5", "", []string{"github.com/owner/app#5", "github.com/other/lib#5"}},
			{"Faster start", "like PR 5 and https://github.com/owner/app/pull/5", "", []string{}},
			{"Discussion #9", "", "https://github.com/owner/App/pull/5", []string{"github.com/owner/app#5", "github.com/owner/app#9"}},
			{"Review MR 5", "https://gitlab.com/owner/one/-/merge_requests/5 https://gitlab.com/owner/two/-/issues/5", "", []string{"gitlab.com/owner/one!5"}},
			{"Work on issue 5", "https://gitlab.com/owner/one/-/merge_requests/5 https://gitlab.com/owner/two/-/issues/5", "", []string{"gitlab.com/owner/two#5"}},
		} {
			assert.Equal(t, tt.want, b.maker.RefsOf(b.ctx(), store.Task{Project: b.project, Title: tt.title, PRs: tt.prs}, tt.typed), tt.title)
		}
	})
}

func TestWindow_ItemsATaskWorksOn(t *testing.T) {
	inWindow(t, func(b *bench) {
		link := "https://github.com/owner/app/pull/5"
		for _, tt := range []struct {
			name, title, typed, prs, origin string
			want                            []string
		}{
			{"a question about it", "PR 5 is not shown", "why is PR 5 not shown?", "", "", []string{}},
			{"started with its link", "Review app PR 5", "Review " + link, "", "", []string{"github.com/owner/app#5"}},
			{"its session wrote to it", "Fix the hook", "", link, "", []string{"github.com/owner/app#5"}},
			{"wrote to another one", "Like PR 5", "do it like PR 5", "https://github.com/owner/app/pull/8", "", []string{"github.com/owner/app#8"}},
			{"a link to another number", "PR 5 is not shown", "is it that of https://github.com/owner/app/pull/8?", "", "", []string{}},
			{"added by a flow", "PR #5, Issue #6", "", "", "nightly", []string{"github.com/owner/app#5", "github.com/owner/app#6"}},
			{"a session that added itself", "PR 5 is not shown", "", "", rows.SourceSession, []string{}},
			{"a merge request beside an issue of its number", "Issue 5", "https://gitlab.com/owner/one/-/merge_requests/5", "", "", []string{}},
		} {
			task := store.Task{Project: b.project, Title: tt.title, PRs: tt.prs, Origin: tt.origin}
			assert.Equal(t, tt.want, b.maker.WorksFor(b.ctx(), task, tt.typed), tt.name)
		}
	})
}

// a question about a PR took it out of what needs the user
func TestWindow_ATaskThatOnlyNamesAnItemLeavesItInItsList(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.bItems(b.bPR(5, "5"))
		asks := b.task("PR 5 is not shown")
		assert.Zero(t, b.aWorksOn("5", 0))
		require.NoError(t, b.Begin(b.ctx(), "forge/5", "", 0))
		b.round()
		all, err := b.Store.Tasks(b.ctx(), b.id)
		require.NoError(t, err)
		require.Len(t, all, 2)
		assert.NotEqual(t, asks.ID, b.aWorksOn("5", 0))
		assert.NotZero(t, b.aWorksOn("5", 0))
	})
}

// onPR5 is a task about PR 5 of the project, with its link from the user.
func (b *bench) onPR5(title string) store.Task {
	b.t.Helper()
	task := b.task(title)
	b.aLine(store.Entry{Author: store.AuthorUser, Kind: store.KindText, State: store.StateSettled, Task: task.ID, Text: "https://github.com/owner/app/pull/5"})
	b.round()
	return task
}

func (b *bench) aWorksOn(number string, checked float64) int64 {
	return b.last.Load().worksOn("github.com/owner/app#"+number, checked)
}

func TestWindow_AnItemStaysWithItsFinishedTaskUntilItsListIsReadAgain(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.onPR5("PR #5")
		assert.Equal(t, []int64{task.ID, 0}, []int64{b.aWorksOn("5", b.live.Now()+1e6), b.aWorksOn("6", 0)})
		time.Sleep(time.Second)
		b.aFinishes(task, store.Report{Text: "merged"})
		b.round()
		done := b.aTask(task.ID).Reported
		assert.Equal(t, []int64{task.ID, 0}, []int64{b.aWorksOn("5", done-1), b.aWorksOn("5", done+1)})
		require.NoError(t, b.See(b.ctx(), task.ID, b.rowAt(task.ID).Last))
		require.NoError(t, b.Leave(b.ctx(), task.ID, b.aTask(task.ID).Result))
		require.Nil(t, b.rowAt(task.ID))
		assert.Equal(t, []int64{task.ID, 0}, []int64{b.aWorksOn("5", done-1), b.aWorksOn("5", done+1)}, "filed")
	})
}

func TestWindow_AStoppedOrMovedTaskFreesItsItem(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.onPR5("PR #5")
		require.NoError(t, b.StopOne(b.ctx(), tasks.Stop{Task: task.ID, Session: task.Session, Conversation: task.Conversation, Parent: b.home}, "stop"))
		assert.Zero(t, b.aWorksOn("5", 0))
		next := b.onPR5("Review PR 5")
		assert.Equal(t, next.ID, b.aWorksOn("5", 0))
		b.aFinishes(next, store.Report{Text: "another one has it", Context: store.StageMoved})
		b.round()
		assert.Zero(t, b.aWorksOn("5", 0))
	})
}

func TestWindow_TheItemOfAForgottenTaskIsHeldAsLongAsAnyOther(t *testing.T) {
	inWindow(t, func(b *bench) {
		older := b.onPR5("PR #5")
		b.aFinishes(older, store.Report{Text: "read"})
		b.round()
		time.Sleep(time.Minute)
		before := b.live.Now()

		id := b.app.AddSession(agtermtest.Session{Name: "PR #5", Cwd: b.project, Workspace: "flows", Left: agtermtest.Pane{Foreground: []string{"claude"}}})
		flow := b.aJoins(id, "PR #5", true)
		b.works(flow)
		b.round()
		require.Equal(t, flow.ID, b.aWorksOn("5", b.live.Now()))
		time.Sleep(time.Second)
		b.aFinishes(flow, store.Report{Text: "merged"})
		b.round()
		_, err := b.Store.Task(b.ctx(), b.id, flow.ID)
		require.ErrorIs(t, err, store.ErrNotFound)
		b.after(time.Minute)
		assert.Equal(t, []int64{flow.ID, 0}, []int64{b.aWorksOn("5", before), b.aWorksOn("5", b.live.Now())})
		b.after(25 * time.Hour)
		assert.Zero(t, b.aWorksOn("5", before))
	})
}

func TestWindow_APRThatASessionOpenedIsItsItem(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("Discussion #9")
		assert.Zero(t, b.aWorksOn("5", 0))
		b.aTurn(task).PRs = []string{"https://github.com/owner/App/pull/5"}
		b.round()
		b.round()
		assert.Equal(t, task.ID, b.aWorksOn("5", 0))
		b.turns[b.claudes[task.Pane]] = &agents.Turn{State: agents.Running, Started: b.live.Now()}
		b.round()
		b.round()
		assert.Equal(t, task.ID, b.aWorksOn("5", 0), "a restarted server reads only the end of a transcript")
	})
}
