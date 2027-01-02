package rows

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

// numbered is a title that names items by their numbers and nothing else: "PR #12" or "PR #12, Issue #7".
var numbered = regexp.MustCompile(`^(?:PR|Issue|Discussion) #\d+(?:, (?:PR|Issue|Discussion) #\d+)*$`)

// Hosts are the forges whose links name an item, as the settings have them.
func (m *Maker) Hosts() forge.Hosts {
	set := m.p.Settings()
	return forge.Hosts{GitLab: set.GitlabHosts, Gitea: set.GiteaHosts}
}

// Named are the items the title of a task names, those with a colon behind them only with all.
func (m *Maker) Named(t store.Task, typed string, all bool) []forge.Named {
	return m.Hosts().Named(forge.Titled{Title: t.Title, Words: typed, Project: t.Project, Home: m.p.Home}, all)
}

// headingOf is the title the page shows: that of the task, with those of the items it names by a number. A stranger can
// have written these, so they are never in the title itself, which the supervisor and other sessions read.
func (m *Maker) headingOf(t store.Task, lines []store.Entry, typed string, older bool) string {
	if len(lines) > 0 && lines[0].Author == store.AuthorServer && numbered.MatchString(t.Title) {
		// the title bar of the session it was added with: a flow names what its session covers there
		head, name, _ := strings.Cut(lines[0].Text, ": ")
		named := strings.ReplaceAll(strings.TrimPrefix(head, "backlog "), " + ", ", ")
		if name != "" && strings.HasPrefix(named+", ", strings.ToLower(t.Title)+", ") {
			return t.Title + ": " + name
		}
	}
	var names []string
	for _, item := range m.Named(t, typed, false) {
		if name := m.p.Forges.Title(item, older); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return t.Title
	}
	return t.Title + ": " + strings.Join(names, " + ")
}

// LinkOf is the item a task is named by, else the newest PR of its repo that its sessions wrote to, else one of another
// repo, "" for a task with neither.
func (m *Maker) LinkOf(ctx context.Context, t store.Task, typed string) string {
	hosts := m.Hosts()
	for _, item := range m.Named(t, typed, true) {
		if link := hosts.Link(m.AddressOf(ctx, item), item.Kind, item.Number); link != "" {
			return link
		}
	}
	prs := strings.Fields(t.PRs)
	if len(prs) == 0 {
		return ""
	}
	home := "https://" + m.p.Forges.Address(ctx, t.Project) + "/"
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

// AddressOf is the repo of an item that a title names.
func (m *Maker) AddressOf(ctx context.Context, item forge.Named) string {
	if item.Repo != "" {
		return item.Repo
	}
	return m.p.Forges.Address(ctx, item.Project)
}

// RefsOf are the items a task is about and the PRs its sessions wrote to. typed is all the user wrote in it, where a later
// link must not free the item of an earlier one.
func (m *Maker) RefsOf(ctx context.Context, t store.Task, typed string) []string {
	hosts := m.Hosts()
	res := hosts.Refs(t.PRs)
	for _, item := range m.Named(t, typed, true) {
		repos := hosts.LinksTo(typed, item.Kind, item.Number)
		if len(repos) == 0 {
			repos = []string{m.p.Forges.Address(ctx, item.Project)}
		}
		for _, repo := range repos {
			res = append(res, hosts.Ref(repo, item.Kind, item.Number))
		}
	}
	return res
}

// WorksFor are the items of RefsOf that a task works on, and the one it was started from, by its id. One that only its title names can be what a question is about, so
// that counts for a flow alone, which names its task by its item and adds it with no words of the user.
func (m *Maker) WorksFor(ctx context.Context, t store.Task, typed string) []string {
	refs := m.RefsOf(ctx, t, typed)
	if t.Origin == "" || t.Origin == SourceSession {
		linked := m.Hosts().Refs(t.PRs + " " + typed)
		refs = slices.DeleteFunc(refs, func(ref string) bool { return !slices.Contains(linked, ref) })
	}
	if t.Item != "" {
		refs = append(refs, t.Item)
	}
	return refs
}

// Holders finds the task of each item. One that finished holds its item until the lists were read again after that, and
// one that the user stopped or that moved frees it at once.
func (m *Maker) Holders(ctx context.Context, tasks []store.Task, lines map[int64][]store.Entry, present float64) map[string]Holder {
	for ref, h := range m.forgotten {
		if h.Until < present-holdSeconds {
			delete(m.forgotten, ref)
		}
	}
	res := map[string]Holder{}
	keep := func(ref string, h Holder) {
		// the newest one wins
		if old, ok := res[ref]; !ok || old.Until < h.Until || old.Until == h.Until && old.Task < h.Task {
			res[ref] = h
		}
	}
	for ref, h := range m.forgotten {
		keep(ref, h)
	}
	for _, t := range tasks {
		if t.Stage == store.StageHalted || t.Stage == store.StageMoved {
			continue
		}
		h := Holder{Task: t.ID, Until: math.Inf(1)}
		if t.Result > 0 {
			h.Until = t.Reported
		}
		for _, ref := range m.WorksFor(ctx, t, store.Typed(lines[t.ID])) {
			keep(ref, h)
		}
	}
	return res
}

// holdSeconds is how long an item keeps the task of a flow that is deleted, more than any pause between two checks.
const holdSeconds = 86400

// KeepHeld keeps which of the held items a task had that finished and is deleted now, until the lists of the forges were read
// again.
func (m *Maker) KeepHeld(task int64, held map[string]Holder) {
	for ref, h := range held {
		if h.Task == task {
			m.forgotten[ref] = h
		}
	}
}
