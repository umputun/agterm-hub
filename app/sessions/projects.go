package sessions

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/store"
)

// Checkout is the main checkout that holds a folder, also for one of its worktrees, "" outside of git.
func Checkout(folder string) string {
	for at := filepath.Clean(folder); ; at = filepath.Dir(at) {
		git := filepath.Join(at, ".git")
		if isDir(git) {
			return at
		}
		if isFile(git) {
			return linked(at, git)
		}
		if at == filepath.Dir(at) {
			return ""
		}
	}
}

// linked is the checkout behind a .git that is a file: the main one of a worktree, while a submodule is one of its own.
func linked(at, git string) string {
	text, err := os.ReadFile(git) //nolint:gosec // the .git of a project
	if err != nil {
		return at
	}
	link := strings.TrimSpace(strings.TrimPrefix(string(text), "gitdir:"))
	if !filepath.IsAbs(link) {
		link = filepath.Join(at, link)
	}
	trees := filepath.Dir(filepath.Clean(link))
	if repo := filepath.Dir(trees); filepath.Base(trees) == "worktrees" && filepath.Base(repo) == ".git" {
		return filepath.Dir(repo)
	}
	return at
}

// projectOf is the checkout a session sits in, else its folder, since a project need not be a checkout.
func projectOf(node agterm.Session) string {
	cwd := node.Cwd
	if cwd == "" {
		cwd = "/"
	}
	if at := Checkout(cwd); at != "" {
		return at
	}
	return cwd
}

// WorkFolder is the folder with the files of a task: the worktree its conversation was in last, or its pane when that is
// not known, else the project.
func (s *Sessions) WorkFolder(node agterm.Session, task store.Task) string {
	cwd, err := s.p.Agents.Of(task.Agent).Folder(task.Conversation)
	if err != nil {
		log.Printf("[WARN] find the folder of task %d: %v", task.ID, err)
	}
	top := topOf(cmp.Or(cwd, node.Cwd, task.Project), task.Project)
	// a session can go to any folder by itself, and agterm runs git in what it opens
	if resolved(Checkout(top)) != resolved(task.Project) {
		return task.Project
	}
	return top
}

// resolved is a path without links, or as it is when it cannot be followed.
func resolved(path string) string {
	if at, err := filepath.EvalSymlinks(path); err == nil {
		return at
	}
	return path
}

// ProjectsOf is the project of each terminal of the window that stands under no other session, but for the hub and the
// sessions of the workspaces to leave out.
func ProjectsOf(tree agterm.Tree, hub string, leaveOut []string) map[string]string {
	res := map[string]string{}
	for _, node := range topLevel(tree, hub, leaveOut) {
		res[node.ID] = projectOf(node)
	}
	return res
}

func topLevel(tree agterm.Tree, hub string, leaveOut []string) []agterm.Session {
	return slices.DeleteFunc(tree.Sessions(), func(n agterm.Session) bool {
		return n.ID == hub || !n.TopLevel() || slices.Contains(leaveOut, n.Workspace)
	})
}

// Projects are the open projects, then the checkouts in the same folders and in those of the settings, which can be
// checkouts themselves. The home folder and those above it are left out: a look into all of it has macOS ask for permissions.
func (s *Sessions) Projects(open []string) []string {
	res, seen, folders := []string{}, map[string]bool{}, map[string]bool{}
	add := func(at string) {
		if !seen[at] {
			seen[at] = true
			res = append(res, at)
		}
	}
	for _, at := range open {
		if s.aboveHome(at) {
			continue
		}
		add(at)
		// beside a plain folder, such as one of the downloads, there are no projects to look for
		if Checkout(at) == at {
			folders[filepath.Dir(at)] = true
		}
	}
	for _, folder := range s.p.Settings().ProjectFolders {
		at := s.path(folder)
		folders[at] = true
		if !s.aboveHome(at) && isRepo(at) {
			add(at)
		}
	}
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		if s.aboveHome(folder) {
			continue
		}
		for _, at := range reposIn(folder) {
			add(at)
		}
	}
	return res
}

// reposIn are the checkouts one level below a folder, none when it cannot be read.
func reposIn(folder string) []string {
	var res []string
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		// a link can lead to a project of another folder
		if at := filepath.Join(folder, e.Name()); e.IsDir() && isRepo(at) {
			res = append(res, at)
		}
	}
	return res
}

func isRepo(folder string) bool { return isFile(filepath.Join(folder, ".git", "HEAD")) }

// ProjectFolder checks a folder the user picked for the settings and gives it as they name it.
func (s *Sessions) ProjectFolder(folder string) (string, error) {
	folder = filepath.Clean(folder)
	switch {
	case s.aboveHome(folder):
		return "", refused("Your home folder and those above it cannot be project folders, since macOS asks for a permission for much of what is in them. Pick a folder in it")
	case strings.Contains(folder, ","):
		return "", refused("The settings cannot keep a folder with a comma in its path")
	case !isRepo(folder) && len(reposIn(folder)) == 0:
		return "", refused("There is no git project in " + filepath.Base(folder) + ", nor in a folder right in it. Pick another folder")
	}
	if rel, err := filepath.Rel(s.p.Home, folder); err == nil && filepath.IsLocal(rel) {
		return filepath.Join("~", rel), nil
	}
	return folder, nil
}

// aboveHome is whether a folder is the home folder or one that holds it.
func (s *Sessions) aboveHome(folder string) bool {
	rel, err := filepath.Rel(folder, s.p.Home)
	return err != nil || filepath.IsLocal(rel)
}

// path is a path of the settings with the home folder for ~.
func (s *Sessions) path(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		p = filepath.Join(s.p.Home, p[1:])
	}
	return filepath.Clean(p)
}

// parent is the session a new one of the project goes under. When there is none, it opens a plain shell for it.
func (s *Sessions) parent(ctx context.Context, w site, o Opening) (agterm.Session, error) {
	turn := s.project(o.Window)
	if err := turn.enter(ctx); err != nil {
		return agterm.Session{}, err
	}
	defer turn.leave()
	tree, err := w.Tree(ctx, w.window)
	if err != nil {
		return agterm.Session{}, fmt.Errorf("read what is open in agterm: %w", err)
	}
	set := s.p.Settings()
	nodes := topLevel(tree, o.Hub, set.SkipWorkspaces)
	// a session the user opened comes before a shell this one did
	slices.SortStableFunc(nodes, func(a, b agterm.Session) int {
		return rank(a.Workspace == set.NewProjects) - rank(b.Workspace == set.NewProjects)
	})
	if node, ok := firstOf(nodes, func(n agterm.Session) bool { return projectOf(n) == o.Project }); ok {
		return node, nil
	}
	id, err := w.NewSession(ctx, agterm.NewSession{Window: w.window, Workspace: set.NewProjects, Cwd: o.Project,
		Name: filepath.Base(o.Project)})
	if err != nil {
		return agterm.Session{}, fmt.Errorf("open a session for the project: %w", err)
	}
	return agterm.Session{ID: id}, nil
}

func rank(last bool) int {
	if last {
		return 1
	}
	return 0
}

// topOf is the checkout, worktree or project a folder is in, where an agent finds the settings of the project, else the
// folder itself.
func topOf(folder, project string) string {
	folder = filepath.Clean(folder)
	for up := folder; ; up = filepath.Dir(up) {
		if up == project {
			return up
		}
		if _, err := os.Stat(filepath.Join(up, ".git")); err == nil {
			return up
		}
		if up == filepath.Dir(up) {
			return folder
		}
	}
}
