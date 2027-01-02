package forge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge/activity"
	"github.com/umputun/agterm-hub/app/inbox/forge/mocks"
	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/store"
)

type fakeReleases struct {
	ahead   map[string]int
	trouble string
}

var countedDay = regexp.MustCompile(`(d\d+): search`)

func (f *fakeReleases) answer(query, q, _ string) (any, error) {
	if f.trouble != "" && aliased.MatchString(query) {
		return nil, errors.New(f.trouble)
	}
	if q != "" {
		return object{"viewer": who("me"), "search": object{"issueCount": 0, "nodes": []object{}, "pageInfo": object{"hasNextPage": false}}}, nil
	}
	res := object{}
	for _, one := range countedDay.FindAllStringSubmatch(query, -1) {
		res[one[1]] = object{"issueCount": 0}
	}
	for _, one := range aliased.FindAllStringSubmatch(query, -1) {
		res[one[1]] = object{"latestRelease": object{"tagName": "v1", "publishedAt": time.Now().UTC().Format(time.RFC3339)},
			"defaultBranchRef": object{"name": "master", "target": object{}}, "ref": object{"compare": object{"aheadBy": f.ahead[one[2]+"/"+one[3]]}}}
	}
	return res, nil
}

type both struct {
	hub *fakeHub
	lab *fakeLab
}

func (b both) Run(ctx context.Context, cmd proc.Command) ([]byte, error) {
	if cmd.Args[0] == "glab" {
		return b.lab.Run(ctx, cmd)
	}
	return b.hub.Run(ctx, cmd)
}

func (b both) Ask(ctx context.Context, p agents.Prompt) ([]byte, error) {
	if strings.Contains(string(p.Input), `"ref":`) {
		return b.lab.Ask(ctx, p)
	}
	return b.hub.Ask(ctx, p)
}

// managerTest is a Manager with made-up forges and checkouts, whose clock stands.
type managerTest struct {
	*testing.T
	*Manager
	hub     *fakeHub
	repos   *fakeReleases
	lab     *fakeLab
	root    string
	at      time.Time
	drafted []int64
	noDraft error
	asked   sync.Mutex
	logins  []string // the hosts somebody looked for a login at
	away    map[string]error
}

func (m *managerTest) login(host string) ([]byte, error) {
	m.asked.Lock()
	defer m.asked.Unlock()
	m.logins = append(m.logins, host)
	return nil, m.away[host]
}

// looked are the hosts since the last call.
func (m *managerTest) looked() []string {
	m.asked.Lock()
	defer m.asked.Unlock()
	res := m.logins
	m.logins = nil
	return res
}

func newManagerTest(t *testing.T) *managerTest {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	m := &managerTest{T: t, hub: newFakeHub(), repos: &fakeReleases{ahead: map[string]int{}}, lab: newFakeLab(t), root: root, at: time.Now(), away: map[string]error{}}
	m.hub.month = m.repos.answer
	run := &mocks.RunnerMock{RunFunc: func(ctx context.Context, cmd proc.Command) ([]byte, error) {
		switch {
		case cmd.Args[0] == "git":
			return proc.Exec{}.Run(ctx, cmd)
		case len(cmd.Args) > 1 && cmd.Args[1] == "auth":
			return m.login(cmd.Args[len(cmd.Args)-1])
		}
		return both{hub: m.hub, lab: m.lab}.Run(ctx, cmd)
	}}
	made, err := New(t.Context(), Options{Places: make(chan struct{}, 4), Database: filepath.Join(m.root, "items.db"), Pictures: filepath.Join(m.root, "pictures"), Run: run, Client: noNet(), Text: builtIn,
		Settings: Settings{Agents: map[string]Asker{judgeClaude: both{hub: m.hub, lab: m.lab}}, Hosts: Hosts{GitLab: []string{labHost, "other.example.com"}}, Minutes: 10},
		Drafted:  func() ([]int64, error) { return m.drafted, m.noDraft }, Now: func() time.Time { return m.at }})
	require.NoError(t, err)
	m.Manager = made
	made.Check(GitHub, false)
	made.Check(GitLab, false)
	t.Cleanup(func() { assert.NoError(t, made.Close()) })
	return m
}

func (m *managerTest) checkout(name, address string) string {
	return checkoutAt(m.T, filepath.Join(m.root, name), "https://"+address+".git")
}

// tick starts what is due and waits for its end.
func (m *managerTest) tick() {
	m.Tick()
	m.wg.Wait()
}

func (m *managerTest) state(drafted ...int64) []inbox.List {
	return m.State(m.Context(), "w1", drafted, func(string, float64) int64 { return 0 })
}

func forgesOf(lists []inbox.List) []string {
	res := make([]string, 0, len(lists))
	for _, one := range lists {
		res = append(res, one.ID)
	}
	return res
}

func TestManager_AWindowHasEachForgeOfItsSessions(t *testing.T) {
	m := newManagerTest(t)
	app, site, work := m.checkout("app", "github.com/owner/app"), m.checkout("site", "github.com/owner/site"), m.checkout("group/work", labHost+"/group/work")
	m.Settle(t.Context(), "w1", View{Sessions: []string{work, app, filepath.Join(site, ".git", ".."), "", "/nowhere", m.checkout("odd", "tea.example.com/a/b")}})
	assert.Equal(t, []string{GitHub, GitLab}, forgesOf(m.state()))
	m.Settle(t.Context(), "w1", View{Sessions: []string{work}})
	assert.Equal(t, []string{GitLab}, forgesOf(m.state()))
	m.Settle(t.Context(), "w2", View{Sessions: []string{m.root}, Projects: []string{app}})
	assert.Empty(t, m.State(t.Context(), "w2", nil, nil))
	assert.Empty(t, m.State(t.Context(), "w3", nil, nil))
	assert.Equal(t, "github.com/owner/app", m.Address(t.Context(), app))
	m.Leave("w1")
	assert.Empty(t, m.state())
}

func TestManager_ACheckoutThatGetsItsOriginLaterCountsFromThenOn(t *testing.T) {
	m := newManagerTest(t)
	folder := checkoutAt(t, filepath.Join(m.root, "app"), "")
	view := View{Sessions: []string{folder}}
	m.Settle(t.Context(), "w1", view)
	assert.Empty(t, m.state())
	checkoutAt(t, folder, "https://github.com/owner/app")
	m.Settle(t.Context(), "w1", view)
	assert.Empty(t, m.state())
	m.at = m.at.Add(settleAgain)
	m.Settle(t.Context(), "w1", view)
	m.tick()
	assert.Equal(t, []string{GitHub}, forgesOf(m.state()))
}

func TestManager_AForgeIsCheckedWhenItIsDue(t *testing.T) {
	m := newManagerTest(t)
	m.hub.repo("owner/app").add(kindPR, 5)
	m.tick()
	assert.Empty(t, m.hub.calls)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app")}})
	before := now()
	m.tick()
	list := m.state()[0]
	assert.Equal(t, 1, list.Watched)
	assert.GreaterOrEqual(t, list.Checked, before)
	assert.False(t, list.Checking)
	require.Len(t, list.Rows, 1)
	assert.Equal(t, filepath.Join(m.root, "app"), list.Rows[0].Cwd)
	assert.Equal(t, m.set.Hosts.Ref("github.com/owner/app", kindPR, "5"), list.Rows[0].Ref)

	asked := func() int {
		n := 0
		for _, line := range m.hub.calls {
			if strings.Contains(line, "viewerPermission") {
				n++
			}
		}
		return n
	}
	m.tick()
	assert.Equal(t, 1, asked())
	m.Check("elsewhere", false)
	m.Check(GitHub, false)
	m.tick()
	assert.Equal(t, 2, asked())
	m.at = m.at.Add(10 * time.Minute)
	m.tick()
	assert.Equal(t, 3, asked())
	m.Set(m.set)
	m.tick()
	assert.Equal(t, 4, asked())
}

func TestManager_NothingIsReadBeforeTheListWasOpened(t *testing.T) {
	m := newManagerTest(t)
	_, err := m.items.Exec(t.Context(), "forget it", "DELETE FROM checks")
	require.NoError(t, err)
	view := View{Sessions: []string{m.checkout("app", "github.com/owner/app"), m.checkout("lab", labHost+"/group/app")}}
	again := func() {
		require.NoError(t, m.Close())
		made, err := New(t.Context(), m.opts)
		require.NoError(t, err)
		m.Manager = made
		m.Settle(t.Context(), "w1", view)
	}
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	again()
	m.at = m.at.Add(time.Hour)
	m.tick()
	assert.Empty(t, m.hub.calls)
	assert.Empty(t, m.lab.asked)
	assert.False(t, m.state()[0].Opened)
	assert.Zero(t, m.state()[0].Checked)

	m.Check(GitHub, false)
	m.tick()
	assert.NotEmpty(t, m.hub.calls)
	assert.Empty(t, m.lab.asked)
	assert.Equal(t, []bool{true, false}, []bool{m.state()[0].Opened, m.state()[1].Opened})
	m.hub.calls = nil
	again()
	m.tick()
	assert.NotEmpty(t, m.hub.calls)
	assert.Empty(t, m.lab.asked)
}

func TestManager_TheListSaysWhoJudges(t *testing.T) {
	m := newManagerTest(t)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app"), m.checkout("lab", labHost+"/group/app")}})
	for _, tc := range []struct {
		public, private, gitlab string
		want                    []string
	}{
		{"", "", "", []string{"Claude (haiku)", "Claude (haiku)"}},
		{"jev", "same", "same", []string{"jev, private repos by Claude (haiku)", "Claude (haiku)"}},
		{"codex", "agy", "rules", []string{"Codex, private repos by Antigravity", "plain rules"}},
	} {
		set := m.set
		set.Models, set.Judge, set.JudgePrivate, set.JudgeGitLab = []string{"claude=haiku"}, tc.public, tc.private, tc.gitlab
		m.Set(set)
		assert.Equal(t, tc.want, []string{m.state()[0].Judge, m.state()[1].Judge})
	}
}

func TestManager_ACheckAskedForDuringOneRunsAfterIt(t *testing.T) {
	m := newManagerTest(t)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app")}})
	m.clocks[GitHub].running, m.clocks[GitHub].next = true, m.at.Add(time.Hour)
	assert.True(t, m.state()[0].Checking)
	m.Check(GitHub, false)
	m.checked(GitHub)
	assert.False(t, m.state()[0].Checking)
	assert.True(t, m.clocks[GitHub].next.IsZero())
}

func TestManager_ACheckThatBrokeShowsUntilAGoodOne(t *testing.T) {
	m := newManagerTest(t)
	m.hub.repo("owner/app").add(kindPR, 5)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app")}})
	m.hub.fails["gh api graphql"] = &proc.ExitError{Code: 4}
	m.tick()
	assert.Equal(t, "gh is not signed in. Run gh auth login", m.state()[0].Error)
	assert.Zero(t, m.state()[0].Checked)
	clear(m.hub.fails)
	m.noDraft = errors.New("no record")
	m.Check(GitHub, false)
	m.tick()
	assert.Empty(t, m.state()[0].Error)
	assert.Len(t, m.state()[0].Rows, 1)
}

func TestManager_TheReposAreThoseOfTheSettingOrOfTheSessions(t *testing.T) {
	m := newManagerTest(t)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app"), m.checkout("copy", "github.com/Owner/App")},
		Projects: []string{m.checkout("lib", "github.com/owner/lib")}})
	assert.Equal(t, []string{"owner/app"}, m.github().repos)
	set := m.set
	set.Repos = []string{"owner/lib", "no repo", "Owner/Lib", `a/b") { x`}
	m.Set(set)
	got := m.github()
	assert.Equal(t, []string{"owner/lib"}, got.repos)
	assert.True(t, got.own)
	assert.Equal(t, filepath.Join(m.root, "lib"), got.folder("owner/lib"))
	assert.Empty(t, got.folder("owner/site"))
}

func TestManager_CheckoutsAreFoundInTheFoldersOfTheSettings(t *testing.T) {
	m := newManagerTest(t)
	m.lab.add(5, actWork)
	m.checkout("old/copies/app", "github.com/owner/app")
	site, app := m.checkout("code/site", "github.com/owner/site"), m.checkout("code/app", "github.com/owner/app")
	m.checkout("code/app/vendor/inner", "github.com/owner/inner")
	m.checkout("code/1/2/3/4/5/6", "github.com/owner/deep")
	work := m.checkout("work/group/services/app", labHost+"/group/app")
	m.Settle(t.Context(), "w1", View{Sessions: []string{site, m.checkout("x", labHost+"/other/x")}})
	set := m.set
	set.CheckoutFolders = []string{filepath.Join(m.root, "code"), filepath.Join(m.root, "old"), filepath.Join(m.root, "gone"), filepath.Join(m.root, "work")}
	set.Repos = []string{"owner/app"}
	m.Set(set)
	m.tick()
	require.Len(t, m.state()[1].Rows, 1)
	assert.Equal(t, work, m.state()[1].Rows[0].Cwd)
	got := m.github()
	assert.Equal(t, app, got.folder("owner/app"))
	assert.Empty(t, got.folder("owner/inner"))
	assert.Empty(t, got.folder("owner/deep"))
	assert.Equal(t, filepath.Join(m.root, "work"), m.known().start(labHost, "none/new"), "work on an issue can begin without a checkout")
	assert.Empty(t, m.known().start("other.example.com", "none/new"))

	set.CheckoutFolders = nil
	m.Set(set)
	m.tick()
	assert.Empty(t, m.github().folder("owner/app"))
	assert.Empty(t, m.known().start(labHost, "none/new"))
}

func TestManager_OfSeveralCopiesTheOneInItsPlaceIsFound(t *testing.T) {
	m := newManagerTest(t)
	for _, name := range []string{"code/try", "code/more/app", "code/more/owner/copy", "code/more/deep/owner/app"} {
		m.checkout(name, "github.com/owner/app")
	}
	m.checkout("code/lib", "github.com/owner/lib")
	m.checkout("site", "github.com/owner/site")
	m.checkout("site/.cache/hidden", "github.com/owner/hidden")
	first := m.checkout("site/parts/lib", "github.com/owner/lib")
	set := m.set
	set.CheckoutFolders = []string{filepath.Join(m.root, "site"), filepath.Join(m.root, "code")}
	m.Set(set)
	m.search(t.Context())
	got := m.github()
	assert.Equal(t, first, got.folder("owner/lib"), "the folders of the settings count in their order, and one can be a checkout with others in it")
	assert.Equal(t, filepath.Join(m.root, "site"), got.folder("owner/site"))
	assert.Empty(t, got.folder("owner/hidden"))
	for _, want := range []string{"code/more/deep/owner/app", "code/more/owner/copy", "code/more/app", "code/try"} {
		at := filepath.Join(m.root, want)
		assert.Equal(t, at, m.github().folder("owner/app"))
		require.NoError(t, os.RemoveAll(at))
		m.search(t.Context())
	}
}

func TestManager_AHomeFolderWithTheNameOfTheOwnerSaysNothingAboutACopy(t *testing.T) {
	m := newManagerTest(t)
	m.checkout("owner/code/tmp/app", "github.com/owner/app")
	want := m.checkout("owner/code/owner/app", "github.com/owner/app")
	set := m.set
	set.CheckoutFolders = []string{filepath.Join(m.root, "owner", "code")}
	m.Set(set)
	m.search(t.Context())
	assert.Equal(t, want, m.github().folder("owner/app"))
}

func TestManager_NoCheckoutsAreLookedForInAllOfTheHomeFolder(t *testing.T) {
	m := newManagerTest(t)
	m.checkout("home/dev/app", "github.com/owner/app")
	m.checkout("home/dev/group/app", labHost+"/group/app")
	require.NoError(t, os.Symlink(filepath.Join(m.root, "home"), filepath.Join(m.root, "all")))
	require.NoError(t, os.Symlink(filepath.Join(m.root, "home", "dev"), filepath.Join(m.root, "home", "link")))
	set := m.set
	set.Home = filepath.Join(m.root, "home")
	for folder, found := range map[string]bool{"~": false, "~/": false, m.root: false, filepath.Join(m.root, "all"): false, "~/dev": true, "~/link": true} {
		set.CheckoutFolders = []string{folder}
		m.Set(set)
		m.search(t.Context())
		assert.Equal(t, found, m.github().folder("owner/app") != "", folder)
		assert.Equal(t, found, m.known().start(labHost, "none/new") != "", folder)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	set.CheckoutFolders = []string{"~/dev"}
	m.Set(set)
	m.search(t.Context())
	m.search(ctx)
	assert.NotEmpty(t, m.github().folder("owner/app"), "a search that was cut short finds nothing less")
}

func TestManager_OneGitLabThatFailsStopsNoOther(t *testing.T) {
	m := newManagerTest(t)
	m.lab.add(5, actWork)
	app := m.checkout("group/services/app", labHost+"/group/app")
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("x", "github.com/owner/app"), app}})
	m.tick()
	list := m.state()[1]
	assert.Empty(t, list.Error)
	require.Len(t, list.Rows, 1)
	assert.Equal(t, app, list.Rows[0].Cwd)
	assert.Equal(t, filepath.Join(m.root, "group"), m.known().start(labHost, "group/new"))
	assert.Empty(t, m.known().start(labHost, "other/new"))
	assert.Empty(t, m.known().start("other.example.com", "group/new"))
	assert.Len(t, m.labs(), 1)

	require.NoError(t, m.items.fail(t.Context(), report{Forge: GitLab, Repo: "other.example.com"}, "x"))
	require.NoError(t, m.checkLabs(t.Context()))
	assert.Empty(t, m.state()[1].Unread)
	m.lab.broken = []string{"user"}
	m.Check(GitLab, false)
	m.tick()
	assert.Equal(t, "GitLab could not be read", m.state()[1].Error)
	assert.Len(t, m.state()[1].Rows, 1)
	m.Settle(t.Context(), "w1", View{})
	require.ErrorIs(t, m.checkLabs(t.Context()), errGitLab)
}

func TestManager_TheMonthIsCountedOnceTheReposAreKnown(t *testing.T) {
	m := newManagerTest(t)
	m.hub.repo("owner/app")
	m.repos.ahead["owner/app"] = 5
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app")}})
	m.clocks[GitHub].month = m.at.Add(time.Hour)
	m.checked(GitHub)
	assert.True(t, m.clocks[GitHub].month.IsZero())
	assert.Nil(t, m.state()[0].Month)
	require.NoError(t, m.month(t.Context(), GitHub))
	month := m.state()[0].Month
	require.NotNil(t, month)
	require.Len(t, month.Releases, 1)
	assert.Positive(t, m.state()[0].Tried)

	m.repos.ahead["owner/app"] = 0
	require.NoError(t, m.month(t.Context(), GitHub))
	assert.Len(t, m.state()[0].Month.Releases, 1)
	m.months.Lock()
	m.checked(GitHub)
	m.months.Unlock()
	assert.Len(t, m.state()[0].Month.Releases, 1)
	m.checked(GitHub)
	assert.Empty(t, m.state()[0].Month.Releases)
	assert.Equal(t, month.Year, m.state()[0].Month.Year)

	m.repos.ahead["owner/app"] = 3
	m.Leave("w1")
	m.checked(GitHub)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app")}})
	assert.NotEmpty(t, m.state()[0].Error)
	assert.Len(t, m.state()[0].Month.Releases, 1)

	m.repos.trouble = "RESOURCE_LIMITS_EXCEEDED"
	kept := m.state()[0].Month
	_, err := m.items.Exec(t.Context(), "age it", "UPDATE months SET tried = tried - 7200")
	require.NoError(t, err)
	require.ErrorIs(t, m.month(t.Context(), GitHub), errGitHub)
	assert.Equal(t, kept, m.state()[0].Month)
}

func TestManager_ADayBeginsWhereTheMacIsNow(t *testing.T) {
	m := newManagerTest(t)
	m.lab.add(5, actWork)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", labHost+"/group/app")}})
	m.checked(GitLab)
	for _, name := range []string{"America/Chicago", "Asia/Tokyo"} {
		m.at = m.at.In(zone(t, name))
		_, err := m.items.Exec(t.Context(), "age it", "UPDATE months SET tried = tried - 7200")
		require.NoError(t, err)
		require.NoError(t, m.month(t.Context(), GitLab))
		month := m.state()[0].Month
		require.NotNil(t, month)
		year := activity.YearDays(m.at)
		assert.InDelta(t, year[len(year)-31], month.Days[0], 0, name)
		assert.InDelta(t, year[0], month.Year.Start, 0, name)
	}
}

func TestManager_StartsNothingOnceItIsClosed(t *testing.T) {
	m := newManagerTest(t)
	app := m.checkout("app", "github.com/owner/app")
	m.Settle(t.Context(), "w1", View{Sessions: []string{app}})
	m.Title(Named{app, "", "pr", "7"}, false)
	m.Code("w1", activity.Day{Start: 1, End: 2, Projects: []string{app}, Newest: 1})
	require.NoError(t, m.Close())
	m.tick()
	assert.False(t, m.clocks[GitHub].running)
	assert.False(t, m.naming)
	assert.Empty(t, m.hub.calls)
}

func TestManager_TheMonthOfGitLab(t *testing.T) {
	m := newManagerTest(t)
	m.lab.add(5, actWork)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", labHost+"/group/app")}})
	m.checked(GitLab)
	require.NoError(t, m.month(t.Context(), GitLab))
	month := m.state()[0].Month
	require.NotNil(t, month)
	assert.Equal(t, 1, month.Open)
	assert.Nil(t, month.GitHubMonth)

	m.lab.broken = []string{"state=opened"}
	_, err := m.items.Exec(t.Context(), "age it", "UPDATE months SET tried = tried - 7200")
	require.NoError(t, err)
	require.ErrorIs(t, m.month(t.Context(), GitLab), errGitLab)
	assert.Equal(t, month, m.state()[0].Month)
}

func TestManager_TheOpenItem(t *testing.T) {
	m := newManagerTest(t)
	m.lab.add(5, actWork)["description"] = "see /uploads/" + secret + "/a.png"
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", labHost+"/group/app")}})
	m.checked(GitLab)
	row := m.state()[0].Rows[0]
	one, err := m.Item(t.Context(), row.Row)
	require.NoError(t, err)
	assert.Equal(t, row.Ref, one.Ref)
	details, err := m.Details(t.Context(), row.Row)
	require.NoError(t, err)
	assert.Equal(t, "It is about the feed.", details.More)
	assert.Equal(t, "kim", details.Thread.Opening.Author)
	address := "/uploads/" + secret + "/a.png"
	assert.Equal(t, []string{address}, details.Pictures)
	data, kind, err := m.Picture(t.Context(), row.Row, address)
	require.NoError(t, err)
	assert.Equal(t, "PNG", string(data))
	assert.Equal(t, "image/png", kind)

	refused := func(err error, want string) {
		t.Helper()
		own, ok := errors.AsType[store.RefusedError](err)
		require.True(t, ok)
		assert.Equal(t, want, own.Error())
	}
	_, _, err = m.Picture(t.Context(), row.Row, "/uploads/"+secret+"/b.png")
	refused(err, "There is no such picture")
	_, err = m.Details(t.Context(), 99)
	refused(err, "It is not in the list any more")
	_, err = m.Item(t.Context(), 99)
	refused(err, "It is not in the list any more")

	require.NoError(t, m.Look(t.Context(), "w1", row.Row, row.Changed))
	assert.False(t, m.state()[0].Rows[0].New)
	refused(m.Hide(t.Context(), row.Row, "older", true), "Not hidden. It changed since you saw it")
	require.NoError(t, m.Hide(t.Context(), row.Row, row.Changed, true))
	assert.Equal(t, sectionHidden, m.state()[0].Rows[0].Section)
	require.NoError(t, m.Hide(t.Context(), row.Row, row.Changed, false))
	assert.Equal(t, sectionNeeds, m.state()[0].Rows[0].Section)
	m.lab.issues = nil
	m.checked(GitLab)
	assert.Empty(t, m.state()[0].Rows)
	assert.Equal(t, sectionGone, m.state(row.Row)[0].Rows[0].Section)
	refused(m.Hide(t.Context(), row.Row, row.Changed, true), "It is not in the list any more")
}

func TestManager_TheTaskOfAnItemIsSaidByTheCaller(t *testing.T) {
	m := newManagerTest(t)
	m.hub.repo("owner/app").add(kindPR, 5)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app")}})
	m.checked(GitHub)
	first := m.State(t.Context(), "w1", nil, func(ref string, checked float64) int64 {
		assert.NotEmpty(t, ref)
		assert.Positive(t, checked)
		return 7
	})
	second := m.state()
	assert.Equal(t, int64(7), first[0].Rows[0].Task)
	assert.Zero(t, second[0].Rows[0].Task)
	require.NoError(t, m.items.Read.Close())
	require.NoError(t, m.Look(t.Context(), "w1", 1, day1))
	assert.Equal(t, inbox.List{Labels: labels[GitHub], Error: "The list could not be read", Unread: []inbox.Unread{}, Rows: []inbox.Item{}}, m.state()[0])
}

func TestManager_TitlesAndCodeAreReadInTheBackground(t *testing.T) {
	m := newManagerTest(t)
	m.hub.repo("owner/app").other["issues/7"] = object{"title": "a title"}
	app := m.checkout("app", "github.com/owner/app")
	m.Settle(t.Context(), "w1", View{Sessions: []string{app}})
	m.checked(GitHub)
	item := Named{app, "", "pr", "7"}
	assert.Empty(t, m.Title(item, false))
	m.tick()
	assert.Equal(t, "a title", m.Title(item, false))
	day := activity.Day{Start: 1, End: 2, Projects: []string{app}, Newest: 1}
	_, due := m.Code("w1", day)
	assert.True(t, due)
	m.tick()
	rows, due := m.Code("w1", day)
	assert.False(t, due)
	assert.Empty(t, rows)
	rows, due = m.Code("w9", day)
	assert.Equal(t, []activity.Code{}, rows)
	assert.False(t, due)
}

// regression: a list that is null in JSON broke the page of every item at GitHub with a picture in its thread
func TestManager_AnItemWithoutCopiesOfPicturesHasAnEmptyList(t *testing.T) {
	m := newManagerTest(t)
	m.hub.repo("owner/app").add(kindPR, 5).body = "![](https://example.com/a.png)"
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app")}})
	m.checked(GitHub)
	details, err := m.Details(t.Context(), m.state()[0].Rows[0].Row)
	require.NoError(t, err)
	assert.Equal(t, []string{}, details.Pictures)
}

// regression: the origin of a submodule without one was asked of git at every round, also inside a write of the record
func TestManager_GitIsAskedOnceAMinuteForACheckoutWithoutAnOrigin(t *testing.T) {
	m := newManagerTest(t)
	folder, asked, out := filepath.Join(m.root, "sub"), 0, ""
	writeFile(t, filepath.Join(folder, ".git"), "gitdir: ../.git/modules/sub\n")
	m.opts.Run = &mocks.RunnerMock{RunFunc: func(ctx context.Context, _ proc.Command) ([]byte, error) {
		asked++
		return []byte(out), ctx.Err()
	}}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	assert.Empty(t, m.Address(gone, folder))
	assert.Empty(t, m.Address(t.Context(), folder))
	assert.Equal(t, 2, asked)
	out = "https://github.com/owner/sub.git"
	assert.Empty(t, m.Address(t.Context(), folder))
	assert.Equal(t, 2, asked)
	m.at = m.at.Add(settleAgain)
	for range 2 {
		assert.Equal(t, "github.com/owner/sub", m.Address(t.Context(), folder))
	}
	assert.Equal(t, 3, asked)
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	require.NoError(t, err)
	return loc
}

func TestManager_OnlyAnItemAtGitHubAsksForAReview(t *testing.T) {
	m := newManagerTest(t)
	m.hub.repo("owner/app").add(kindPR, 5)
	m.lab.add(5, actWork)
	m.Settle(t.Context(), "w1", View{Sessions: []string{m.checkout("app", "github.com/owner/app"), m.checkout("lab", labHost+"/group/app")}})
	m.checked(GitHub)
	m.checked(GitLab)
	lists := m.state()
	require.Len(t, lists, 2)
	for _, list := range lists {
		one, err := m.Item(t.Context(), list.Rows[0].Row)
		require.NoError(t, err)
		want := inbox.Begin{Title: "Work on app issue 5", About: "app issue 5", Text: "work-item", Typed: "typed-item", NoFolder: one.Begin.NoFolder}
		if list.ID == GitHub {
			want.Title, want.About, want.Text = "Review app PR 5", "app PR 5", "review-item"
		}
		assert.Equal(t, want, one.Begin)
		assert.Contains(t, one.Begin.NoFolder, "There is no checkout of "+one.Repo)
		assert.Equal(t, inbox.NewID("forge", list.Rows[0].Row), list.Rows[0].ID)
		assert.Equal(t, list.Rows[0].ID, one.ID)
	}
}
