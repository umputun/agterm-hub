package activity

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge/internal/parallel"
)

const (
	searchDays    = 3  // for one search, which finds 1,000 items at most
	daysAtOnce    = 20 // counted by one query
	searchers     = 4
	monthRepos    = 25
	mostReleases  = 6
	releasedDays  = 365 // a repo without a release for longer is not one that gets releases
	monthRepoAsks = `isArchived latestRelease { tagName publishedAt } defaultBranchRef { name target { ... on Commit {
  statusCheckRollup { contexts { checkRunCountsByState { state count } } } } } }`
	monthSearch = `query($q: String!, $after: String) { viewer { login } search(query: $q, type: ISSUE, first: 100, after: $after) {
  issueCount pageInfo { hasNextPage endCursor }
  nodes { __typename ... on PullRequest { mergedAt author { login __typename } } ... on Issue { author { login __typename } } } } }`
)

// errNoRepos is a month of no repo at all.
var errNoRepos = errors.New("no repo at GitHub is known")

// failedRuns are the check runs that say a build failed. The state of a commit does not: a coverage service calls one
// failed whose builds all passed.
var failedRuns = []string{"FAILURE", "TIMED_OUT", "STARTUP_FAILURE"}

// GitHub counts what happened in the watched repos there. It keeps no word of a stranger.
type GitHub struct {
	API     Asker
	Folders map[string]string // the checkout of each repo by its name
}

// Month counts the last 30 days, and of the year before them only the days the last year does not know.
func (m GitHub) Month(ctx context.Context, at time.Time, last *inbox.Year) (*inbox.Month, error) {
	if len(m.Folders) == 0 {
		// a search that names no repo is one of all of GitHub
		return nil, errNoRepos
	}
	days, repos := lastDays(at), sorted(m.Folders)
	known := knownDays(at, last, repos)
	res := &inbox.Month{Days: days[:monthDays], Merged: make([][]int, monthDays), GitHubMonth: &inbox.GitHubMonth{}}
	for i := range res.Merged {
		res.Merged[i] = make([]int, 3)
	}

	year := YearDays(at)
	before := year[len(known) : len(year)-monthDays] // the last one is only the end
	counts := make([]int, len(before)-1)
	merged, opened := make([]found, monthDays/searchDays), make([]found, monthDays/searchDays)
	var closed found
	var tasks []func(ctx context.Context) error
	for n := range merged {
		start, end := days[n*searchDays], days[(n+1)*searchDays]
		tasks = append(tasks,
			func(ctx context.Context) (err error) {
				merged[n], err = m.search(ctx, "is:pr merged", start, end, false)
				return err
			},
			func(ctx context.Context) (err error) {
				opened[n], err = m.search(ctx, "created", start, end, false)
				return err
			})
	}
	tasks = append(tasks, func(ctx context.Context) (err error) {
		closed, err = m.search(ctx, "is:issue closed", days[0], days[monthDays], true)
		return err
	})
	for from := 0; from < len(counts); from += daysAtOnce {
		part := counts[from:min(from+daysAtOnce, len(counts))]
		tasks = append(tasks, func(ctx context.Context) error { return m.mergedOn(ctx, before[from:], part) })
	}
	tasks = append(tasks, func(ctx context.Context) (err error) { *res.GitHubMonth, err = m.Repos(ctx, at); return err })
	if err := parallel.Do(ctx, len(tasks), searchers, func(ctx context.Context, n int) error { return tasks[n](ctx) }); err != nil {
		return nil, err
	}

	for _, part := range merged {
		for _, one := range part.nodes {
			if day := dayIn(days, seconds(one.MergedAt)); day >= 0 {
				res.Merged[day][one.whose(part.viewer)]++
			}
		}
	}
	people := map[string]bool{}
	for _, part := range opened {
		for _, one := range part.nodes {
			if one.Author != nil && one.whose(part.viewer) == 1 {
				people[one.Author.Login] = true
			}
			if one.Type == "Issue" {
				res.Opened++
			}
		}
	}
	res.Closed, res.People = closed.count, len(people)
	done := slices.Concat(known, counts)
	for _, day := range res.Merged {
		done = append(done, day[0]+day[1]+day[2])
	}
	res.Year = yearOf(at, done, repos)
	return res, nil
}

// found is what a search found, and who asked.
type found struct {
	viewer string
	count  int
	nodes  []searched
}

type searched struct {
	Type     string `json:"__typename"`
	MergedAt string `json:"mergedAt"`
	Author   *struct {
		Login string `json:"login"`
		Type  string `json:"__typename"`
	} `json:"author"` // nil once the account is gone
}

// whose is 0 for the user's own, 1 for that of somebody else and 2 for that of a bot.
func (s searched) whose(viewer string) int {
	switch {
	case s.Author == nil:
		return 1
	case s.Author.Login == viewer:
		return 0
	case s.Author.Type == "Bot":
		return 2
	}
	return 1
}

func (m GitHub) scope() string {
	res := make([]string, 0, len(m.Folders))
	for _, repo := range sorted(m.Folders) {
		res = append(res, "repo:"+repo)
	}
	return strings.Join(res, " ")
}

// search is what there is from start to before end; with count only the number and the first of them.
func (m GitHub) search(ctx context.Context, what string, start, end float64, count bool) (found, error) {
	values := map[string]string{"q": fmt.Sprintf("%s %s:%s..%s", m.scope(), what, utc(start), utc(end-1))}
	res := found{}
	for {
		var page struct {
			Viewer struct {
				Login string `json:"login"`
			} `json:"viewer"`
			Search *struct {
				Count int `json:"issueCount"`
				Page  struct {
					More bool   `json:"hasNextPage"`
					End  string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []*searched `json:"nodes"`
			} `json:"search"`
		}
		if err := m.ask(ctx, monthSearch, values, &page); err != nil {
			return found{}, err
		}
		if page.Search == nil {
			return found{}, errors.New("a search has no answer")
		}
		res.viewer, res.count = page.Viewer.Login, page.Search.Count
		for _, one := range page.Search.Nodes {
			// one that was deleted can still be in the index
			if one != nil {
				res.nodes = append(res.nodes, *one)
			}
		}
		if count || !page.Search.Page.More {
			return res, nil
		}
		values["after"] = page.Search.Page.End
	}
}

// mergedOn puts into to how many PRs were merged on each day; days are their starts and the end of the last one.
func (m GitHub) mergedOn(ctx context.Context, days []float64, to []int) error {
	var query strings.Builder
	query.WriteString("query { ")
	for n := range to {
		fmt.Fprintf(&query, "d%d: search(type: ISSUE, query: %q) { issueCount } ", n, fmt.Sprintf("%s is:pr merged:%s..%s", m.scope(), utc(days[n]), utc(days[n+1]-1)))
	}
	var counted map[string]*struct {
		Count int `json:"issueCount"`
	}
	if err := m.ask(ctx, query.String()+"}", nil, &counted); err != nil {
		return err
	}
	for n := range to {
		one := counted["d"+strconv.Itoa(n)]
		if one == nil {
			return errors.New("a day has no answer")
		}
		to[n] = one.Count
	}
	return nil
}

type monthRepo struct {
	Archived bool `json:"isArchived"`
	Release  *struct {
		Tag string `json:"tagName"`
		At  string `json:"publishedAt"`
	} `json:"latestRelease"`
	Branch *struct {
		Name   string `json:"name"`
		Target struct {
			Checks *struct {
				Contexts struct {
					Runs []struct {
						State string `json:"state"`
						Count int    `json:"count"`
					} `json:"checkRunCountsByState"`
				} `json:"contexts"`
			} `json:"statusCheckRollup"`
		} `json:"target"`
	} `json:"defaultBranchRef"`
}

func (r monthRepo) broken() bool {
	if r.Branch.Target.Checks == nil {
		return false
	}
	for _, one := range r.Branch.Target.Checks.Contexts.Runs {
		if one.Count > 0 && slices.Contains(failedRuns, one.State) {
			return true
		}
	}
	return false
}

// Repos are those with commits that are in no release yet, the most first, and those with a failed build on their main branch.
func (m GitHub) Repos(ctx context.Context, at time.Time) (inbox.GitHubMonth, error) {
	res := inbox.GitHubMonth{Releases: []inbox.Release{}, Failed: []inbox.Failed{}}
	if len(m.Folders) == 0 {
		return res, errNoRepos
	}
	asks := map[string]string{}
	for repo := range m.Folders {
		asks[repo] = monthRepoAsks
	}
	all, err := each[monthRepo](ctx, m, asks)
	if err != nil {
		return res, err
	}
	asks = map[string]string{}
	for _, repo := range sorted(all) {
		own := all[repo]
		if own.Archived || own.Branch == nil {
			continue
		}
		if own.broken() {
			res.Failed = append(res.Failed, inbox.Failed{
				Repo: repo,
				Cwd:  m.Folders[repo],
				URL:  fmt.Sprintf("https://github.com/%s/actions?%s", repo, url.Values{"query": {"branch:" + own.Branch.Name}}.Encode()),
			})
		}
		if own.Release != nil && float64(at.Unix())-seconds(own.Release.At) < releasedDays*24*3600 {
			asks[repo] = fmt.Sprintf("ref(qualifiedName: %q) { compare(headRef: %q) { aheadBy } }", "refs/tags/"+own.Release.Tag, own.Branch.Name)
		}
	}
	type ahead struct {
		Ref *struct {
			Compare *struct {
				By int `json:"aheadBy"`
			} `json:"compare"`
		} `json:"ref"`
	}
	waiting, err := each[ahead](ctx, m, asks)
	if err != nil {
		return res, err
	}
	for _, repo := range sorted(waiting) {
		own, ref := all[repo], waiting[repo].Ref
		if ref == nil || ref.Compare == nil || ref.Compare.By == 0 {
			continue
		}
		res.Releases = append(res.Releases, inbox.Release{
			Repo:    repo,
			Cwd:     m.Folders[repo],
			Commits: ref.Compare.By,
			Tag:     own.Release.Tag,
			At:      seconds(own.Release.At),
			URL:     fmt.Sprintf("https://github.com/%s/compare/%s...%s", repo, url.PathEscape(own.Release.Tag), url.PathEscape(own.Branch.Name)),
		})
	}
	slices.SortStableFunc(res.Releases, func(a, b inbox.Release) int { return b.Commits - a.Commits })
	res.Releases = res.Releases[:min(mostReleases, len(res.Releases))]
	return res, nil
}

// each asks for fields of each repo, and leaves out one that is gone.
func each[T any](ctx context.Context, m GitHub, asks map[string]string) (map[string]T, error) {
	res := map[string]T{}
	parts := slices.Collect(slices.Chunk(sorted(asks), monthRepos))
	answers := make([]map[string]*T, len(parts))
	err := parallel.Do(ctx, len(parts), searchers, func(ctx context.Context, n int) error {
		var query strings.Builder
		query.WriteString("query { ")
		for i, repo := range parts[n] {
			owner, name, _ := strings.Cut(repo, "/")
			fmt.Fprintf(&query, "r%d: repository(owner: %q, name: %q) { %s } ", i, owner, name, asks[repo])
		}
		return m.ask(ctx, query.String()+"}", nil, &answers[n])
	})
	if err != nil {
		return nil, err
	}
	for n, part := range parts {
		for i, repo := range part {
			if own := answers[n]["r"+strconv.Itoa(i)]; own != nil {
				res[repo] = *own
			}
		}
	}
	return res, nil
}

func (m GitHub) ask(ctx context.Context, query string, values map[string]string, to any) error {
	if err := m.API.Ask(ctx, query, values, to); err != nil {
		return fmt.Errorf("ask for the month: %w", err)
	}
	return nil
}

func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
