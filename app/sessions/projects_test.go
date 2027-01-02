package sessions

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/store"
)

func TestCheckout(t *testing.T) {
	root := t.TempDir()
	app, sub := filepath.Join(root, "app"), filepath.Join(root, "app", "lib")
	tree := filepath.Join(app, ".claude", "worktrees", "fix")
	file(t, filepath.Join(app, ".git", "HEAD"), "ref")
	file(t, filepath.Join(tree, ".git"), "gitdir: "+app+"/.git/worktrees/fix\n")
	file(t, filepath.Join(sub, ".git"), "gitdir: ../.git/modules/lib\n")
	file(t, filepath.Join(root, "beside", ".git"), "gitdir: ../app/.git/worktrees/beside\n")
	file(t, filepath.Join(root, "odd", ".git"), "")
	file(t, filepath.Join(root, "plain", "x"), "")
	for folder, want := range map[string]string{
		app: app, filepath.Join(app, "docs", "gone"): app, tree: app, filepath.Join(tree, "docs"): app, sub: sub,
		filepath.Join(root, "beside"): app, filepath.Join(root, "odd"): filepath.Join(root, "odd"),
		filepath.Join(root, "plain"): "", "/": "",
	} {
		assert.Equal(t, want, Checkout(folder), folder)
	}
}

func TestCheckout_UnreadableLinkIsACheckoutOfItsOwn(t *testing.T) {
	at := t.TempDir()
	file(t, filepath.Join(at, ".git"), "gitdir: /home/user/app/.git/worktrees/fix")
	require.NoError(t, os.Chmod(filepath.Join(at, ".git"), 0))
	assert.Equal(t, at, Checkout(at))
}

func TestSessions_WorkFolderIsTheProjectOrOneOfItsWorktrees(t *testing.T) {
	r := newRig(t)
	app, other := r.repo(t, "app"), r.repo(t, "site")
	tree, beside := filepath.Join(app, ".claude", "worktrees", "fix"), filepath.Join(r.p.Home, "app-fix")
	for _, at := range []string{tree, beside} {
		file(t, filepath.Join(at, ".git"), "gitdir: "+app+"/.git/worktrees/fix")
	}
	plain := filepath.Join(r.p.Home, "notes")
	require.NoError(t, os.MkdirAll(filepath.Join(plain, "sub"), 0o700))
	link := filepath.Join(r.p.Home, "link")
	require.NoError(t, os.Symlink(app, link))
	for _, tt := range []struct{ name, claude, pane, project, want string }{
		{"a folder of the project", filepath.Join(app, "docs"), app, app, app},
		{"a worktree in the project", filepath.Join(tree, "docs"), app, app, tree},
		{"a worktree beside it", beside, app, app, beside},
		{"a project behind a link", tree, link, link, tree},
		{"a worktree that is gone", filepath.Join(app, ".claude", "worktrees", "gone"), app, app, app},
		{"no log", "", tree, app, tree},
		{"another project", other, app, app, app},
		{"a folder of the system", "/etc", app, app, app},
		{"a project outside of git", filepath.Join(plain, "sub"), plain, plain, plain},
		{"outside of a project without git", "/etc", plain, plain, plain},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conversation := ""
			if tt.claude != "" {
				conversation = "abab-1"
				r.talks = map[string]talk{"abab-1": {folder: tt.claude}}
			}
			assert.Equal(t, tt.want, r.WorkFolder(agterm.Session{Cwd: tt.pane}, store.Task{Agent: "claude", Project: tt.project, Conversation: conversation}))
		})
	}
	assert.Equal(t, tree, r.WorkFolder(agterm.Session{Cwd: tree}, store.Task{Agent: "claude", Project: app, Conversation: "gone"}), "a conversation that is gone")
}

func TestTopLevel_LeavesOutWhatIsNoProjectOfTheUser(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	add := func(s agtermtest.Session) string { return r.app.AddSession(s) }
	hub := add(agtermtest.Session{Cwd: "/tmp/router"})
	first := add(agtermtest.Session{Cwd: filepath.Join(app, "docs")})
	add(agtermtest.Session{Cwd: app, Parent: first})
	add(agtermtest.Session{Cwd: app, Content: "page"})
	add(agtermtest.Session{Cwd: app, RemoteHost: "mini"})
	add(agtermtest.Session{Cwd: app, Workspace: "reviews"})
	notes := add(agtermtest.Session{Cwd: "/tmp/notes", Workspace: "general"})
	tree, err := agterm.New(r.app.Socket()).Tree(t.Context(), r.app.Window())
	require.NoError(t, err)
	got := map[string]string{}
	for _, node := range topLevel(tree, hub, []string{"reviews"}) {
		got[node.ID] = projectOf(node)
	}
	assert.Equal(t, map[string]string{first: app, notes: "/tmp/notes"}, got)
	assert.Equal(t, "/", projectOf(agterm.Session{}))
}

func TestSessions_ProjectsAreThoseBesideTheOpenOnes(t *testing.T) {
	r := newRig(t)
	open, beside := r.repo(t, "site"), r.repo(t, "app")
	file(t, filepath.Join(r.code, "plain", "x"), "")
	require.NoError(t, os.Symlink(open, filepath.Join(r.code, "link")))
	other := filepath.Join(r.p.Home, "more", "lib")
	file(t, filepath.Join(other, ".git", "HEAD"), "ref")
	assert.Equal(t, []string{open, beside}, r.Projects([]string{open, open}))
	r.set.ProjectFolders = []string{"~/more", filepath.Join(r.code, "gone")}
	assert.Equal(t, []string{open, beside, other}, r.Projects([]string{open}))
	r.set.ProjectFolders = nil
	assert.Equal(t, []string{}, r.Projects(nil))
}

func TestSessions_AFolderOfTheSettingsCanBeAProjectItself(t *testing.T) {
	r := newRig(t)
	own := r.repo(t, "app")
	inside := filepath.Join(own, "lib")
	file(t, filepath.Join(inside, ".git", "HEAD"), "ref")
	file(t, filepath.Join(r.p.Home, ".git", "HEAD"), "ref")
	r.set.ProjectFolders = []string{own, "~"}
	assert.Equal(t, []string{own, inside}, r.Projects(nil))
}

func TestSessions_ProjectFolder(t *testing.T) {
	r := newRig(t)
	repo := r.repo(t, "app")
	file(t, filepath.Join(r.p.Home, "dev", "lib", ".git", "HEAD"), "ref")
	file(t, filepath.Join(r.code, "a,b", ".git", "HEAD"), "ref")
	file(t, filepath.Join(r.code, "notes", "x"), "")
	for _, tt := range []struct{ name, folder, want, refused string }{
		{"a project", repo + "/", repo, ""},
		{"a folder with projects", r.code, r.code, ""},
		{"one in the home folder", filepath.Join(r.p.Home, "dev"), "~/dev", ""},
		{"the home folder", r.p.Home + "/", "", "home folder"},
		{"above the home folder", "/", "", "home folder"},
		{"without a project", filepath.Join(r.code, "notes"), "", "no git project in notes"},
		{"a comma", filepath.Join(r.code, "a,b"), "", "comma"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := r.ProjectFolder(tt.folder)
			assert.Equal(t, tt.want, got)
			if tt.refused != "" {
				require.ErrorContains(t, err, tt.refused)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestSessions_APlainFolderIsAProjectWithNoneBesideIt(t *testing.T) {
	r := newRig(t)
	plain := filepath.Join(r.code, "notes")
	file(t, filepath.Join(plain, "x"), "")
	r.repo(t, "app")
	assert.Equal(t, []string{plain}, r.Projects([]string{plain, r.p.Home, "/"}))
}

func TestSessions_ProjectsLeaveTheHomeFolderAlone(t *testing.T) {
	r := newRig(t)
	open := filepath.Join(r.p.Home, "app")
	file(t, filepath.Join(open, ".git", "HEAD"), "ref")
	file(t, filepath.Join(r.p.Home, "photos", ".git", "HEAD"), "ref")
	r.set.ProjectFolders = []string{"~", filepath.Dir(r.p.Home), "/"}
	assert.Equal(t, []string{open}, r.Projects([]string{open}))
}

func TestSessions_UnreadableFolderHidesNoOther(t *testing.T) {
	r := newRig(t)
	open, beside := r.repo(t, "app"), r.repo(t, "site")
	locked := filepath.Join(r.code, "locked")
	require.NoError(t, os.Mkdir(locked, 0))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) //nolint:gosec // the folder has to be removed
	r.set.ProjectFolders = []string{locked}
	assert.Equal(t, []string{open, beside}, r.Projects([]string{open}))
}

func TestTop(t *testing.T) {
	dir := t.TempDir()
	at := func(rel string) string { return filepath.Join(dir, rel) }
	for _, folder := range []string{"app/.claude/worktrees/fix/.git", "app/.claude/worktrees/fix/docs", "app/web/src", "notes"} {
		require.NoError(t, os.MkdirAll(at(folder), 0o750))
	}
	assert.Equal(t, at("app/.claude/worktrees/fix"), topOf(at("app/.claude/worktrees/fix/docs"), at("app")))
	assert.Equal(t, at("app/web"), topOf(at("app/web/src"), at("app/web")))
	assert.Equal(t, at("notes"), topOf(at("notes"), at("app")))
}
