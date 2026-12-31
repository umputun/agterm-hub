package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// env is a record with one window, W1, whose session S1 works in the pane P1 as the conversation C1.
type env struct {
	*Store
	t     *testing.T
	clock float64
}

var (
	caller  = Caller{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1"}
	address = caller.address()
)

func newEnv(t *testing.T) *env {
	t.Helper()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"), "mac")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, s.Close()) })
	e := &env{Store: s, t: t, clock: 500}
	s.now = func() float64 {
		e.clock += 0.001
		return e.clock
	}
	return e
}

func (e *env) ctx() context.Context { return e.t.Context() }

func (e *env) at(now float64, act func()) {
	e.t.Helper()
	before := e.now
	e.now = func() float64 { return now }
	act()
	e.now = before
}

func (e *env) add(line Entry) int64 {
	e.t.Helper()
	if line.Window == "" {
		line.Window = "W1"
	}
	id, err := e.Add(e.ctx(), line, nil)
	require.NoError(e.t, err)
	return id
}

func (e *env) typed(text string) int64 { return e.typedIn(ViewTasks, text) }

func (e *env) typedIn(view, text string) int64 {
	e.t.Helper()
	return e.add(Entry{View: view, Author: AuthorUser, Kind: KindText, Text: text, State: StateOpen})
}

func (e *env) assignment(entry int64, part int, session string) Assignment {
	t := Task{Window: "W1", Session: session, Pane: "P1", Project: "/p/app", Title: "fix"}
	if session != "" {
		t.Conversation = "C1"
	}
	return Assignment{Entry: entry, Part: part, Task: t, Words: "fix it", Brief: "the hook"}
}

// assigned is a new task whose first text still waits.
func (e *env) assigned(session string) Task {
	e.t.Helper()
	entry := e.typed("fix it")
	task, isNew, err := e.Assign(e.ctx(), e.assignment(entry, 1, session))
	require.NoError(e.t, err)
	require.True(e.t, isNew)
	_, err = e.SettleEntry(e.ctx(), "W1", entry)
	require.NoError(e.t, err)
	return task
}

// working is a new task whose session read its first text.
func (e *env) working() Task {
	e.t.Helper()
	task := e.assigned("S1")
	e.mustDeliver(e.waiting())
	return task
}

func (e *env) task(id int64) Task {
	e.t.Helper()
	res, err := e.Task(e.ctx(), "W1", id)
	require.NoError(e.t, err)
	return res
}

func (e *env) lines(anyOf ...Filter) []Entry {
	e.t.Helper()
	res, err := e.Entries(e.ctx(), "W1", anyOf...)
	require.NoError(e.t, err)
	return res
}

func (e *env) line(f Filter) Entry {
	e.t.Helper()
	res := e.lines(f)
	require.Len(e.t, res, 1)
	return res[0]
}

func (e *env) failed() []Entry { return e.lines(Filter{States: []string{StateFailed}}) }

// reasons is each text of a list of lines with its reason.
func reasons(lines []Entry) [][2]string {
	res := make([][2]string, 0, len(lines))
	for _, l := range lines {
		res = append(res, [2]string{l.Text, l.Reason})
	}
	return res
}

func (e *env) report(kind, text, about string) Task {
	e.t.Helper()
	return e.reportBy(caller, Report{Kind: kind, Text: text, Context: about})
}

func (e *env) reportBy(by Caller, r Report) Task {
	e.t.Helper()
	res, err := e.Report(e.ctx(), by, r)
	require.NoError(e.t, err)
	return res
}

func (e *env) refusedReport(kind, text, about string) error {
	_, err := e.Report(e.ctx(), caller, Report{Kind: kind, Text: text, Context: about})
	return err
}

func (e *env) steps(done, minutes int, items ...string) Task {
	e.t.Helper()
	res, err := e.Plan(e.ctx(), caller, Steps{Done: done, Items: items}, minutes)
	require.NoError(e.t, err)
	return res
}

func (e *env) endTurn(task int64, reply string) Entry {
	e.t.Helper()
	e.do(e.EndTurn(e.ctx(), Turn{Task: task, Reply: reply, Ended: e.now()}))
	return e.turn(task)
}

func (e *env) turn(task int64) Entry {
	e.t.Helper()
	res := e.lines(Filter{Tasks: []int64{task}, Kinds: []string{KindTurn}})
	require.NotEmpty(e.t, res)
	return res[len(res)-1]
}

func (e *env) do(err error) {
	e.t.Helper()
	require.NoError(e.t, err)
}

func (e *env) refused(err error, why string) {
	e.t.Helper()
	_, ok := errors.AsType[RefusedError](err)
	require.True(e.t, ok, "%v is no refusal", err)
	require.ErrorContains(e.t, err, why)
}

func textFor(task, need int64, text string) Draft {
	return Draft{Window: "W1", View: ViewTasks, Text: text, Task: task, Conversation: "C1", Need: need}
}

func (e *env) reply(d Draft) string {
	e.t.Helper()
	id, err := e.Reply(e.ctx(), d, "go on")
	require.NoError(e.t, err)
	return id
}

func (e *env) refusedReply(d Draft) error {
	_, err := e.Reply(e.ctx(), d, "go on")
	return err
}

func (e *env) forward(task int64, text string) {
	e.t.Helper()
	e.do(e.Forward(e.ctx(), Forwarding{Window: "W1", Entry: e.typed(text), Task: task}))
}

func (e *env) offered(task int64, text string) Entry {
	e.t.Helper()
	e.do(e.Offer(e.ctx(), "W1", e.typed(text), task))
	return e.line(Filter{States: []string{StateFailed}, Reason: ReasonOffered})
}

func (e *env) save(d Draft) {
	e.t.Helper()
	e.do(e.SaveDraft(e.ctx(), d))
}

func (e *env) draft(b Box) Draft {
	e.t.Helper()
	b.Window = "W1"
	res, err := e.Draft(e.ctx(), b)
	require.NoError(e.t, err)
	return res
}

func (e *env) drafts() []Draft {
	e.t.Helper()
	res, err := e.Drafts(e.ctx(), "W1")
	require.NoError(e.t, err)
	return res
}

// post is a message to the session of env.
func (e *env) post(m Message) string {
	e.t.Helper()
	m.Session, m.Pane, m.Conversation = address.Session, address.Pane, address.Conversation
	id, err := e.Post(e.ctx(), m)
	require.NoError(e.t, err)
	return id
}

func (e *env) mail() []Message {
	e.t.Helper()
	res, err := e.Undelivered(e.ctx(), "W1")
	require.NoError(e.t, err)
	return res
}

func (e *env) mailTexts() []string {
	e.t.Helper()
	mail := e.mail()
	res := make([]string, 0, len(mail))
	for _, m := range mail {
		res = append(res, m.Text)
	}
	return res
}

// waiting is the id of the newest message that waits.
func (e *env) waiting() string {
	e.t.Helper()
	res := e.mail()
	require.NotEmpty(e.t, res)
	return res[len(res)-1].ID
}

// letOut has every message go to its session, as a round does.
func (e *env) letOut() {
	e.t.Helper()
	e.do(e.tx(e.ctx(), "let out the mail", func(c *conn) error {
		c.exec("UPDATE messages SET out = 1 WHERE out = 0")
		return nil
	}))
}

// deliver shows one message to an address and is false when it did not get it.
func (e *env) deliver(id string, to Address) (Letter, bool) {
	e.t.Helper()
	e.letOut()
	d, err := e.Claim(e.ctx(), to)
	require.NoError(e.t, err)
	for _, letter := range d.Letters {
		if letter.ID == id {
			e.do(d.Commit(e.ctx(), id))
			return letter, true
		}
	}
	d.Release()
	return Letter{}, false
}

func (e *env) mustDeliver(id string) Letter {
	e.t.Helper()
	res, ok := e.deliver(id, address)
	require.True(e.t, ok)
	return res
}

// bindTo gives a task a new session with a conversation, none for "".
func (e *env) bindTo(task int64, session, conversation string) {
	e.t.Helper()
	e.do(e.BindSession(e.ctx(), task, Opened{Session: session, Pane: "P", Parent: "S0"}))
	if conversation != "" {
		e.do(e.BindConversation(e.ctx(), task, Bound{Conversation: conversation}))
	}
}

func (e *env) restart(task int64) {
	e.t.Helper()
	e.do(e.Restart(e.ctx(), again(task)))
}

func again(task int64) Again {
	return Again{Task: task, Words: func(_ []string, brief string) string { return brief }}
}

func (e *env) file(task int64) bool {
	e.t.Helper()
	res, err := e.Archive(e.ctx(), Filing{Window: "W1", Task: task, Result: e.task(task).Result, Unread: true})
	require.NoError(e.t, err)
	return res
}

func TestOpen_FilesAreForTheOwnerAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "with space?", "hub.db")
	s, err := Open(t.Context(), path, "mac")
	require.NoError(t, err)
	defer s.Close()

	dir, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dir.Mode().Perm())
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(name)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), name)
	}
}

func TestOpen_KeepsWhatIsThereAndRefusesANewerRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(t.Context(), path, "mac")
	require.NoError(t, err)
	_, err = s.write.Exec("INSERT INTO autopilot VALUES ('W1')")
	require.NoError(t, err)
	require.NoError(t, s.Close())

	s, err = Open(t.Context(), path, "mac")
	require.NoError(t, err)
	var n int
	require.NoError(t, s.read.Get(&n, "SELECT count(*) FROM autopilot"))
	assert.Equal(t, 1, n)
	_, err = s.write.Exec("PRAGMA user_version=99")
	require.NoError(t, err)
	require.NoError(t, s.Close())

	_, err = Open(t.Context(), path, "mac")
	require.ErrorIs(t, err, ErrNewer)
}

func TestUpgrade_KeepsACopyThatTheProgramBeforeCanRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(t.Context(), path, "mac")
	require.NoError(t, err)
	backup := fmt.Sprintf("%s.version-%d", path, len(versions))
	assert.NoFileExists(t, backup)
	for range 2 {
		require.NoError(t, s.upgrade(t.Context(), path, slices.Concat(versions, []string{"CREATE TABLE more (id INTEGER)"})))
		_, err = s.write.Exec(fmt.Sprintf("PRAGMA user_version=%d; DROP TABLE more", len(versions)))
		require.NoError(t, err)
	}
	require.NoError(t, s.Close())
	info, err := os.Stat(backup)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	old, err := OpenReadOnly(t.Context(), backup)
	require.NoError(t, err)
	require.NoError(t, old.Close())
}

func TestOpenReadOnly_NeverWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	_, err := OpenReadOnly(t.Context(), path)
	require.Error(t, err)
	assert.NoFileExists(t, path)

	s, err := Open(t.Context(), path, "mac")
	require.NoError(t, err)
	defer s.Close()
	ro, err := OpenReadOnly(t.Context(), path)
	require.NoError(t, err)
	defer ro.Close()
	_, err = ro.read.Exec("INSERT INTO autopilot VALUES ('W1')")
	require.Error(t, err)
	require.ErrorIs(t, ro.SetAutopilot(t.Context(), "W1", true), errReadOnly)

	require.NoError(t, s.SetAutopilot(t.Context(), "W1", true))
	on, err := ro.Autopilot(t.Context(), "W1")
	require.NoError(t, err)
	assert.True(t, on)
	require.NoError(t, s.SetAutopilot(t.Context(), "W1", false))
	on, err = ro.Autopilot(t.Context(), "W1")
	require.NoError(t, err)
	assert.False(t, on)
}

func TestOpenReadOnly_RefusesAnotherVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(t.Context(), path, "mac")
	require.NoError(t, err)
	_, err = s.write.Exec("PRAGMA user_version=99")
	require.NoError(t, err)
	require.NoError(t, s.Close())
	_, err = OpenReadOnly(t.Context(), path)
	require.ErrorContains(t, err, "version 99")
}

func TestStore_RevChangesWithEachWriteThatChangesSomething(t *testing.T) {
	e := newEnv(t)
	entry := e.typed("fix it")
	rev := e.Rev()

	_, err := e.SettleEntry(e.ctx(), "W1", 99)
	require.NoError(t, err)
	e.lines()
	assert.Equal(t, rev, e.Rev())

	e.refused(e.FinishEntry(e.ctx(), "W1", entry), "Nothing came")
	assert.Equal(t, rev, e.Rev())

	closed, err := e.SettleEntry(e.ctx(), "W1", entry)
	require.NoError(t, err)
	assert.True(t, closed)
	assert.Greater(t, e.Rev(), rev)
}

func TestStore_EveryRowHasTheMachine(t *testing.T) {
	e := newEnv(t)
	task := e.assigned("S1")
	e.do(e.SaveHub(e.ctx(), Hub{Window: "W1"}))
	hub, err := e.Hub(e.ctx(), "W1")
	require.NoError(t, err)
	assert.Equal(t, []string{"mac", "mac", "mac"}, []string{hub.Machine, e.task(task.ID).Machine, e.mail()[0].Machine})
	for _, l := range e.lines() {
		assert.Equal(t, "mac", l.Machine)
	}
	assert.Equal(t, "mac", e.Machine())
}

func TestStore_AFailedStatementIsReported(t *testing.T) {
	e := newEnv(t)
	_, err := e.write.Exec("DROP TABLE works")
	require.NoError(t, err)
	e.working()
	_, err = e.Report(e.ctx(), caller, Report{Kind: KindStage, Text: "on it", Context: StageAnalyzing})
	require.ErrorContains(t, err, "record a report: read:")
	assert.Empty(t, e.lines(Filter{Kinds: []string{KindStage}}))

	_, err = e.write.Exec("DROP TABLE log")
	require.NoError(t, err)
	_, err = e.Entries(e.ctx(), "W2")
	require.ErrorContains(t, err, "read the record: read:")
	_, err = e.Told(e.ctx(), caller)
	require.ErrorContains(t, err, "read the lines of a task: read:")
}

func TestNow(t *testing.T) {
	assert.Greater(t, Now(), 1.7e9)
}

func TestUpgrade_ExistingTasksKeepClaude(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := connect(path, "_txlock=immediate")
	require.NoError(t, err)
	_, err = db.Exec(strings.Join(versions[:2], ";\n") + `; PRAGMA user_version=2;
        INSERT INTO tasks (window,machine,session,pane,conversation,project,title,created)
        VALUES ('W1','mac','S1','P1','C1','/p/app','Fix',1)`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	ro, err := OpenReadOnly(t.Context(), path)
	require.NoError(t, err)
	tasks, err := ro.Tasks(t.Context(), "W1")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Empty(t, tasks[0].Codex)
	task, err := ro.Task(t.Context(), "W1", tasks[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "C1", task.Conversation)
	_, err = ro.Approval(t.Context(), "review")
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, ro.Close())
	assert.NoFileExists(t, path+".version-2")
	s, err := Open(t.Context(), path, "mac")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	old, err := s.Task(t.Context(), "W1", 1)
	require.NoError(t, err)
	assert.Empty(t, old.Codex)
	assert.Equal(t, "C1", old.Conversation)
	assert.FileExists(t, path+".version-2")
}
