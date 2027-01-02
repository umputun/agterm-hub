package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_ARepeatedStartIsTheSameTask(t *testing.T) {
	e := newEnv(t)
	entry := e.typed("fix it")
	assign := func(part int, project string) (Task, bool, error) {
		a := e.assignment(entry, part, "")
		a.Task.Project = project
		return e.Assign(e.ctx(), a)
	}
	first, isNew, err := assign(1, "/p/app")
	require.NoError(t, err)
	assert.True(t, isNew)
	same, isNew, err := assign(1, "/p/app")
	require.NoError(t, err)
	assert.False(t, isNew)
	assert.Equal(t, first, same)
	second, isNew, err := assign(2, "/p/app")
	require.NoError(t, err)
	assert.True(t, isNew)
	assert.NotEqual(t, first.ID, second.ID)
	_, _, err = assign(1, "/p/site")
	e.refused(err, "already task 1 in /p/app")

	_, err = e.SettleEntry(e.ctx(), "W1", entry)
	require.NoError(t, err)
	_, _, err = assign(3, "/p/app")
	e.refused(err, "not open")
	same, _, err = assign(1, "/p/app")
	require.NoError(t, err)
	assert.Equal(t, first.ID, same.ID)
}

func TestStore_WindowOfATask(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("")
	window, err := e.WindowOf(e.ctx(), task.ID)
	require.NoError(t, err)
	assert.Equal(t, "W1", window)
	_, err = e.WindowOf(e.ctx(), 99)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestStore_ATaskGetsTheChoiceOfItsText(t *testing.T) {
	for _, chosen := range []int{1, 0, -1} {
		e := newEnv(t)
		entry := e.add(Entry{View: ViewTasks, Author: AuthorUser, Kind: KindText, Text: "both", State: StateOpen, Pilot: chosen})
		for _, part := range []int{1, 2} {
			task, _, err := e.Assign(e.ctx(), e.assignment(entry, part, ""))
			require.NoError(t, err)
			assert.Equal(t, chosen, task.Pilot)
		}
	}
}

func TestStore_ASessionHasOneUnfinishedTask(t *testing.T) {
	e := newEnv(t)
	e.assigned("S1")
	_, _, err := e.Assign(e.ctx(), e.assignment(e.typed("more"), 1, "S1"))
	e.refused(err, "has a task already")
	e.report(KindResult, "done", "")
	e.assigned("S1")
}

func TestStore_ASessionOpenedForATaskGetsItsFirstMessage(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("")
	e.do(e.ChangeTask(e.ctx(), task.ID, Change{Stage: new(StageOpening)}))
	e.bindTo(task.ID, "S5", "C5")
	e.do(e.BindConversation(e.ctx(), task.ID, Bound{Conversation: "C6"}))
	got, ok := e.deliver(e.waiting(), Address{"S5", "P", "C5"})
	require.True(t, ok)
	assert.Equal(t, [2]string{"fix it", "the hook"}, [2]string{got.Text, got.Brief})
	now := e.task(task.ID)
	assert.Equal(t, Task{Session: "S5", Pane: "P", Parent: "S0", Conversation: "C5", Opened: true},
		Task{Session: now.Session, Pane: now.Pane, Parent: now.Parent, Conversation: now.Conversation, Opened: now.Opened})
	assert.Empty(t, now.Stage, "it opens no more")

	require.ErrorIs(t, e.BindSession(e.ctx(), 99, Opened{}), ErrNotFound)
	require.ErrorIs(t, e.BindConversation(e.ctx(), 99, Bound{}), ErrNotFound)
	require.ErrorIs(t, e.ChangeTask(e.ctx(), 99, Change{}), ErrNotFound)
}

func (e *env) begin(item string, there int64) (Task, bool) {
	e.t.Helper()
	task, isNew, err := e.Begin(e.ctx(), Beginning{Task: Task{Window: "W1", Project: "/p/app", Title: "Review app PR 5", Item: "forge/1"}, Box: item,
		Words: "/rr LINK", Brief: "the hook", There: there})
	require.NoError(e.t, err)
	return task, isNew
}

func TestStore_ATaskFromAnItemBeginsWithItsWordsAndEmptiesTheBoxOfThatItemAlone(t *testing.T) {
	for item, other := range map[string]string{"forge/1": "", "": "forge/1"} {
		e := newEnv(t)
		kept := []Draft{{Window: "W1", View: ViewTasks, Text: "a"}, {Window: "W1", View: ViewAttention, Text: "b", Item: other},
			{Window: "W1", View: ViewAttention, Text: "c", Item: "other/1"}}
		for _, d := range kept {
			e.save(d)
		}
		e.save(Draft{Window: "W1", View: ViewAttention, Text: "d", Item: item})
		task, isNew := e.begin(item, 0)
		assert.True(t, isNew)
		assert.Nil(t, task.Assignment)
		assert.Equal(t, "forge/1", e.task(task.ID).Item)
		assert.Empty(t, e.draft(Box{View: ViewAttention, Item: item}).Text)
		assert.Subset(t, e.drafts(), kept)
		line, mail := e.line(Filter{Tasks: []int64{task.ID}}), e.mail()[0]
		assert.Equal(t, [4]string{"/rr LINK", "the hook", StateSettled, AuthorUser}, [4]string{line.Text, line.Context, line.State, line.Author})
		assert.Equal(t, [2]string{"/rr LINK", "the hook"}, [2]string{mail.Text, mail.Brief})
		assert.Equal(t, line.ID, mail.Log)
	}
}

func TestStore_AnItemHasOneUnfinishedTask(t *testing.T) {
	e := newEnv(t)
	first, _ := e.begin("forge/1", 0)
	e.do(e.ChangeTask(e.ctx(), first.ID, Change{Quiet: new(true)}))
	e.save(Draft{Window: "W1", View: ViewAttention, Text: "and the tests", Item: "forge/1"})
	there, isNew := e.begin("forge/1", first.ID)
	assert.False(t, isNew)
	assert.Equal(t, first.ID, there.ID)
	assert.False(t, e.task(first.ID).Quiet)
	assert.Equal(t, "and the tests", e.draft(Box{View: ViewAttention, Item: "forge/1"}).Text)

	e.do(e.ChangeTask(e.ctx(), first.ID, Change{Stage: new(StageHalted)}))
	second, isNew := e.begin("forge/1", first.ID)
	assert.True(t, isNew)
	require.True(t, e.file(second.ID))
	_, isNew = e.begin("forge/1", second.ID)
	assert.True(t, isNew)
	_, isNew = e.begin("forge/1", 99)
	assert.True(t, isNew)
}

func TestStore_ATaskFromAnItemStartsAgainWithItsWordsAndItsBrief(t *testing.T) {
	e := newEnv(t)
	task, _ := e.begin("forge/1", 0)
	e.do(e.Unopened(e.ctx(), task.ID, "no session"))
	now := e.task(task.ID)
	assert.Equal(t, [2]string{StageStopped, "no session"}, [2]string{now.Stage, now.Line})
	_, err := e.TakeBack(e.ctx(), "W1", e.line(Filter{Tasks: []int64{task.ID}}).ID, false)
	e.refused(err, "not waiting")
	e.restart(task.ID)
	mail := e.mail()
	assert.Equal(t, [2]string{"/rr LINK", "the hook"}, [2]string{mail[len(mail)-1].Text, mail[len(mail)-1].Brief})
}

func TestStore_TheListsOfOneMomentAreOrdered(t *testing.T) {
	e := newEnv(t)
	tasks := make([]Task, 0, 4)
	for _, session := range []string{"S1", "S2", "S3", "S4"} {
		tasks = append(tasks, e.assigned(session))
		e.reportBy(tasks[len(tasks)-1].caller(), Report{Kind: KindResult, Text: "done"})
	}
	// two filed in one moment, and one after them
	e.at(900, func() {
		require.True(t, e.file(tasks[1].ID))
		require.True(t, e.file(tasks[2].ID))
	})
	e.at(901, func() { require.True(t, e.file(tasks[0].ID)) })
	current, filed, err := e.Lists(e.ctx(), "W1")
	require.NoError(t, err)
	ids := make([]int64, 0, 4)
	for _, task := range append(current, filed...) {
		ids = append(ids, task.ID)
	}
	assert.Equal(t, []int64{tasks[3].ID, tasks[0].ID, tasks[2].ID, tasks[1].ID}, ids)
	only, err := e.Tasks(e.ctx(), "W1")
	require.NoError(t, err)
	assert.Equal(t, current, only)
	current, filed, err = e.Lists(e.ctx(), "W2")
	require.NoError(t, err)
	assert.NotNil(t, current)
	assert.NotNil(t, filed)
	_, err = e.Task(e.ctx(), "W2", tasks[0].ID)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestStore_AForgottenTaskLeavesNothing(t *testing.T) {
	e := newEnv(t)
	joined, _, err := e.Join(e.ctx(), Joining{Task: Task{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1", Quiet: true, Source: "watch"},
		About: "app PR 5", Brief: "how to finish"})
	require.NoError(t, err)
	e.restAt(1000, joined.ID, true)
	e.restAt(1100, joined.ID, false)
	e.do(e.KeepFacts(e.ctx(), Facts{Result: 7, Task: joined.ID, Data: "{}"}))
	gone, err := e.Forget(e.ctx(), joined.ID)
	require.NoError(t, err)
	assert.True(t, gone)
	assert.Empty(t, e.lines())
	assert.Empty(t, e.mail())
	assert.Empty(t, e.pauses(joined.ID))
	facts, err := e.WithFacts(e.ctx())
	require.NoError(t, err)
	assert.Empty(t, facts)

	task := e.assigned("S1")
	e.do(e.ChangeTask(e.ctx(), task.ID, Change{Quiet: new(true)}))
	gone, err = e.Forget(e.ctx(), task.ID)
	require.NoError(t, err)
	assert.False(t, gone, "the user wrote for it")
}

func TestStore_ASessionThatIsAddedAgainIsShownAndRenamed(t *testing.T) {
	e := newEnv(t)
	joining := Joining{Task: Task{Window: "W1", Session: "S1", Title: "first", Source: "watch", Quiet: true}, About: "first"}
	first, isNew, err := e.Join(e.ctx(), joining)
	require.NoError(t, err)
	assert.True(t, isNew)
	assert.Empty(t, e.mail())
	joining.Task.Title, joining.Rename = "second", true
	for _, tt := range []struct {
		quiet bool
		title string
	}{{true, "first"}, {false, "second"}} {
		joining.Task.Quiet = tt.quiet
		joining.Task.Pane, joining.Task.Conversation = "P1", "C1"
		again, isNew, err := e.Join(e.ctx(), joining)
		require.NoError(t, err)
		assert.False(t, isNew)
		assert.Equal(t, e.task(first.ID), again)
		assert.Equal(t, [3]string{tt.title, "P1", "C1"}, [3]string{again.Title, again.Pane, again.Conversation})
		assert.Equal(t, tt.quiet, again.Quiet)
	}
}

func TestStore_OnlyTheWaitingBriefOfAnAddedTaskIsWrittenAnew(t *testing.T) {
	rebrief := func(task Task, agent, waiting string) string { return task.Source + " " + waiting + ", now " + agent }
	tests := []struct {
		name, agent string
		repeat      bool
		want        []string
	}{
		{"the agent it was written for", "claude", false, []string{"for claude", "other"}},
		{"another one", "robot", false, []string{"watch for claude, now robot", "other"}},
		{"another one that is added again", "robot", true, []string{"watch for claude, now robot", "other"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			j := Joining{Task: Task{Window: "W1", Session: "S1", Agent: "claude", Title: "x", Source: "watch"}, About: "x", Brief: "for claude", Rebrief: rebrief}
			task, _, err := e.Join(e.ctx(), j)
			require.NoError(t, err)
			_, err = e.Post(e.ctx(), Message{Kind: MailTell, Task: &task.ID, Session: "S1", Text: "other"})
			require.NoError(t, err)
			if tt.repeat {
				j.Task.Agent, j.Task.Pane, j.Task.Conversation, j.Task.Source, j.Brief = tt.agent, "P1", "C1", "session", ""
				_, _, err = e.Join(e.ctx(), j)
			} else {
				err = e.BindConversation(e.ctx(), task.ID, Bound{Conversation: "C1", Agent: tt.agent, Pane: "P1", Rebrief: rebrief})
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, e.mailTexts())
			assert.Equal(t, tt.agent, e.task(task.ID).Agent)
		})
	}
}

func TestStore_ATaskThatGoesOnKeepsItsMailAndItsAgent(t *testing.T) {
	e := newEnv(t)
	task, _, err := e.Join(e.ctx(), Joining{Task: Task{Window: "W1", Session: "S1", Pane: "P1", Agent: "claude", Title: "x", Source: "session"}, About: "x"})
	require.NoError(t, err)
	by := Caller{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1"}
	another, err := e.WithAnother(e.ctx(), by, "robot")
	require.NoError(t, err)
	assert.False(t, another, "nobody knows yet who is there")

	e.add(Entry{View: ViewTasks, Author: AuthorServer, Kind: KindContinued, Text: textContinued, Task: task.ID, Context: "{}"})
	_, err = e.Post(e.ctx(), Message{Kind: MailJob, Task: &task.ID, Session: "S1", Pane: "P1", Text: "go on"})
	require.NoError(t, err)
	another, err = e.WithAnother(e.ctx(), by, "robot")
	require.NoError(t, err)
	assert.True(t, another)
	again := func(agent string) Task {
		res, isNew, err := e.Join(e.ctx(), Joining{Task: Task{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1", Agent: agent, Source: "watch"},
			Rebrief: func(Task, string, string) string { return "anew" }})
		require.NoError(t, err)
		assert.False(t, isNew)
		assert.Equal(t, []string{"go on"}, e.mailTexts())
		assert.Equal(t, res.Conversation, e.mail()[0].Conversation)
		return res
	}
	now := again("robot")
	assert.Equal(t, [2]string{"claude", ""}, [2]string{now.Agent, now.Conversation})
	now = again("claude")
	assert.Equal(t, [2]string{"claude", "C1"}, [2]string{now.Agent, now.Conversation})
}

func TestStore_WithAnother(t *testing.T) {
	tests := []struct {
		name   string
		change func(task *Task, by *Caller)
		want   bool
	}{
		{"its conversation", func(*Task, *Caller) {}, true},
		{"its conversation in a filed task", func(task *Task, _ *Caller) { task.Archived = 5 }, true},
		{"a task without a pane", func(task *Task, _ *Caller) { task.Pane = "" }, true},
		{"a task that waits for its conversation", func(task *Task, _ *Caller) { task.Conversation = "" }, true},
		{"a filed task that never had one", func(task *Task, _ *Caller) { task.Conversation, task.Archived = "", 5 }, false},
		{"neither has one, and it is filed", func(task *Task, by *Caller) { task.Conversation, task.Archived, by.Conversation = "", 5, "" }, false},
		{"the same agent", func(task *Task, _ *Caller) { task.Agent = "robot" }, false},
		{"a task without an agent", func(task *Task, _ *Caller) { task.Agent = "" }, false},
		{"another conversation", func(_ *Task, by *Caller) { by.Conversation = "C2" }, false},
		{"another pane", func(_ *Task, by *Caller) { by.Pane = "P2" }, false},
		{"another session", func(_ *Task, by *Caller) { by.Session = "S2" }, false},
		{"another window", func(_ *Task, by *Caller) { by.Window = "W2" }, false},
		{"no session", func(task *Task, by *Caller) { task.Session, by.Session = "", "" }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, by := newEnv(t), Caller{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1"}
			task := Task{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1", Agent: "claude", Title: "x"}
			tt.change(&task, &by)
			e.do(e.tx(e.ctx(), "add a task", func(c *conn) error {
				c.saveTask(c.addTask(task))
				return nil
			}))
			got, err := e.WithAnother(e.ctx(), by, "robot")
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func everyone(Task) bool { return true }

func noted(to, about Task, joins bool) (text, brief string) {
	text = "at work: " + about.Title
	if joins {
		text = "new: " + about.Title
	}
	return "all of it for " + to.Title + ", " + text, text
}

// handed is a companion opened for a task, at work in the session S-NAME as the conversation C-NAME.
func (e *env) handed(name string, change ...func(*Joining)) Task {
	e.t.Helper()
	j := Joining{Task: Task{Window: "W1", Session: "S-" + name, Pane: "P1", Conversation: "C-" + name, Title: name, Opened: true, Source: "session"},
		About: name, Brief: "how to report", Companions: Companions{Alive: everyone, Note: noted}}
	for _, c := range change {
		c(&j)
	}
	task, _, err := e.Join(e.ctx(), j)
	require.NoError(e.t, err)
	return task
}

func (e *env) notes() [][3]any {
	e.t.Helper()
	res := [][3]any{}
	for _, m := range e.mail() {
		if m.Kind == MailNotice {
			res = append(res, [3]any{*m.Task, *m.Routes, m.Brief})
		}
	}
	return res
}

func TestStore_ANewCompanionAndEachOneAtWorkAreToldOfEachOther(t *testing.T) {
	e := newEnv(t)
	e.handed("elsewhere", func(j *Joining) { j.Task.Window = "W2" })
	first, second := e.handed("first"), e.handed("second")
	assert.Equal(t, [][3]any{{second.ID, first.ID, "at work: first"}, {first.ID, second.ID, "new: second"}}, e.notes())
	third := e.handed("third")
	assert.Equal(t, [][3]any{{third.ID, first.ID, "at work: first"}, {first.ID, third.ID, "new: third"},
		{third.ID, second.ID, "at work: second"}, {second.ID, third.ID, "new: third"}}, e.notes()[2:])

	kinds := []string{}
	for _, m := range e.mail() {
		if *m.Task == second.ID {
			kinds = append(kinds, m.Kind)
		}
	}
	assert.Equal(t, []string{MailJob, MailNotice, MailNotice}, kinds, "its own instructions come first")
}

func TestStore_ACompanionWhoseConversationIsKnownLaterIsToldThenAndOnce(t *testing.T) {
	e := newEnv(t)
	e.handed("first")
	second := e.handed("second", func(j *Joining) { j.Task.Conversation = "" })
	assert.Empty(t, e.notes())
	for range 2 {
		e.do(e.BindConversation(e.ctx(), second.ID, Bound{Conversation: "C2", Companions: Companions{Alive: everyone, Note: noted}}))
		assert.Len(t, e.notes(), 2)
	}
	e.handed("second", func(j *Joining) { j.Task.Conversation = "C2" })
	e.reportBy(Caller{"W1", "S-second", "P1", "C2"}, Report{Kind: KindResult, Text: "done"})
	again := e.handed("second", func(j *Joining) { j.Task.Conversation = "C2" })
	assert.NotEqual(t, second.ID, again.ID)
	assert.Len(t, e.notes(), 2, "its conversation had a task before")
}

func TestStore_OnlyWhatIsAliveIsToldOrNamed(t *testing.T) {
	for _, dead := range []string{"first", "second"} {
		e := newEnv(t)
		e.handed("first")
		e.handed("second", func(j *Joining) { j.Companions.Alive = func(task Task) bool { return task.Title != dead } })
		assert.Empty(t, e.notes())
	}
}

func TestStore_ASessionTheUserLetGoJoinsAgainWhenItIsAdded(t *testing.T) {
	tests := []struct {
		name, conversation string
		why                string
	}{
		{"its own conversation", "C1", ""},
		{"another conversation", "C2", "took this task off the page"},
		{"one not known", "", "has no task"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			task := e.working()
			e.do(e.Halt(e.ctx(), task, true))
			joined, isNew, err := e.Join(e.ctx(), Joining{Task: Task{Window: "W1", Session: "S1", Pane: "P1", Conversation: tt.conversation, Source: "session"}})
			require.NoError(t, err)
			assert.True(t, isNew)
			got, err := e.Report(e.ctx(), caller, Report{Kind: KindStage, Text: "on it", Context: StageImplementing})
			if tt.why != "" {
				e.refused(err, tt.why)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, joined.ID, got.ID)
			assert.Positive(t, e.task(task.ID).Archived)
		})
	}
}

func TestStore_ATaskKeepsWhoStartedIt(t *testing.T) {
	e := newEnv(t)
	task := e.handed("first", func(j *Joining) { j.Task.Source, j.Task.Session, j.Task.Conversation = "watch", "S1", "C1" })
	e.report(KindResult, "merged", "")
	e.do(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: e.typed("and the docs"), Task: task.ID, Brief: "go on"}))
	now := e.task(task.ID)
	assert.Equal(t, [2]string{"", "watch"}, [2]string{now.Source, now.Origin})
}
