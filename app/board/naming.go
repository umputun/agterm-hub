package board

import (
	"context"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/store"
)

// numbered is a title that names items by their numbers and nothing else.
var numbered = regexp.MustCompile(`^(?:PR|Issue|Discussion) #\d+(?:, (?:PR|Issue|Discussion) #\d+)*$`)

func (w *Window) hosts() forge.Hosts {
	set := w.Settings()
	return forge.Hosts{GitLab: set.GitlabHosts, Gitea: set.GiteaHosts}
}

// headingOf is the title the page shows: that of the task, with those of the items it names by a number. A stranger can
// have written these, so they are never in the title itself, which the supervisor and other sessions read.
func (w *Window) headingOf(t store.Task, lines []store.Entry, typed string, older bool) string {
	if len(lines) > 0 && lines[0].Author == store.AuthorServer && numbered.MatchString(t.Title) {
		// the title bar of the session it was added with: a flow names what its session covers there
		head, name, _ := strings.Cut(lines[0].Text, ": ")
		named := strings.ReplaceAll(strings.TrimPrefix(head, "backlog "), " + ", ", ")
		if name != "" && strings.HasPrefix(named+", ", strings.ToLower(t.Title)+", ") {
			return t.Title + ": " + name
		}
	}
	var names []string
	for _, item := range w.hosts().Named(t.Title, typed, t.Project, false) {
		if name := w.Forges.Title(item, older); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return t.Title
	}
	return t.Title + ": " + strings.Join(names, " + ")
}

// linkOf is the item a task is named by, else the newest PR of its repo that its sessions wrote to, else one of another
// repo, "" for a task with neither.
func (w *Window) linkOf(ctx context.Context, t store.Task, typed string) string {
	hosts := w.hosts()
	for _, item := range hosts.Named(t.Title, typed, t.Project, true) {
		if link := hosts.Link(w.addressOf(ctx, item), item.Kind, item.Number); link != "" {
			return link
		}
	}
	prs := strings.Fields(t.PRs)
	if len(prs) == 0 {
		return ""
	}
	home := "https://" + w.Forges.Address(ctx, t.Project) + "/"
	rank := func(link string) (own bool, number int) {
		number, _ = strconv.Atoi(link[strings.LastIndex(link, "/")+1:])
		return strings.HasPrefix(link, home), number
	}
	return slices.MaxFunc(prs, func(a, b string) int {
		ownA, a1 := rank(a)
		ownB, b1 := rank(b)
		switch {
		case ownA == ownB:
			return a1 - b1
		case ownA:
			return 1
		}
		return -1
	})
}

// addressOf is the repo of an item that a title names.
func (w *Window) addressOf(ctx context.Context, item forge.Named) string {
	if item.Repo != "" {
		return item.Repo
	}
	return w.Forges.Address(ctx, item.Project)
}

// refsOf are the items a task is about and the PRs its sessions wrote to. typed is all the user wrote in it, where a later
// link must not free the item of an earlier one.
func (w *Window) refsOf(ctx context.Context, t store.Task, typed string) []string {
	hosts := w.hosts()
	res := hosts.Refs(t.PRs)
	for _, item := range hosts.Named(t.Title, typed, t.Project, true) {
		repos := hosts.LinksTo(typed, item.Kind, item.Number)
		if len(repos) == 0 {
			repos = []string{w.Forges.Address(ctx, item.Project)}
		}
		for _, repo := range repos {
			res = append(res, hosts.Ref(repo, item.Kind, item.Number))
		}
	}
	return res
}

// worksFor are the items of refsOf that a task works on. One that only its title names can be what a question is about, so
// that counts for a flow alone, which names its task by its item and adds it with no words of the user.
func (w *Window) worksFor(ctx context.Context, t store.Task, typed string) []string {
	refs := w.refsOf(ctx, t, typed)
	if t.Origin != "" && t.Origin != sourceHere {
		return refs
	}
	linked := w.hosts().Refs(t.PRs + " " + typed)
	return slices.DeleteFunc(refs, func(ref string) bool { return !slices.Contains(linked, ref) })
}

// holders finds the task of each item. One that finished holds its item until the lists were read again after that, and
// one that the user stopped or that moved frees it at once.
func (w *Window) holders(ctx context.Context, tasks []store.Task, lines map[int64][]store.Entry, present float64) map[string]holder {
	for ref, h := range w.forgotten {
		if h.until < present-holdSeconds {
			delete(w.forgotten, ref)
		}
	}
	res := map[string]holder{}
	keep := func(ref string, h holder) {
		// the newest one wins
		if old, ok := res[ref]; !ok || old.until < h.until || old.until == h.until && old.task < h.task {
			res[ref] = h
		}
	}
	for ref, h := range w.forgotten {
		keep(ref, h)
	}
	for _, t := range tasks {
		if t.Stage == store.StageHalted || t.Stage == store.StageMoved {
			continue
		}
		h := holder{task: t.ID, until: math.Inf(1)}
		if t.Result > 0 {
			h.until = t.Reported
		}
		for _, ref := range w.worksFor(ctx, t, typedIn(lines[t.ID])) {
			keep(ref, h)
		}
	}
	return res
}

// worksOn is the task that works on an item, 0 for none. checked is when its list was read last.
func (s *snapshot) worksOn(ref string, checked float64) int64 {
	if h, ok := s.working[ref]; ok && h.until > checked {
		return h.task
	}
	return 0
}

// holdSeconds is how long an item keeps the task of a flow that is deleted, more than any pause between two checks.
const holdSeconds = 86400
