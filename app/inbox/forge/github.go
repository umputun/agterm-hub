package forge

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge/internal/parallel"
	"github.com/umputun/agterm-hub/app/proc"
)

const (
	readAgain      = 24 * time.Hour // the change query does not see an item of another repo that one here links to
	repoReaders    = 4
	repoLimit      = 3 * time.Minute
	inventoryLimit = time.Minute
	inventoryRepos = 25
)

const (
	errNoRepos  = shownError("No repo at GitHub is known")
	errNothing  = shownError("GitHub said nothing about it")
	errNoChange = shownError("GitHub did not say what changed")
)

const inventoryFields = `nameWithOwner visibility viewerPermission hasIssuesEnabled
issues(states: OPEN, first: 100, orderBy: {field: CREATED_AT, direction: DESC}) { nodes { number updatedAt } }
pullRequests(states: OPEN, first: 100, orderBy: {field: CREATED_AT, direction: DESC}) { nodes { number updatedAt } }
discussions(states: [OPEN], first: 50, orderBy: {field: UPDATED_AT, direction: DESC}) { nodes { number updatedAt } }`

// gitHub reads the watched repos: their open PRs, issues and discussions.
type gitHub struct {
	run    Runner
	items  *items
	repos  []string // as owner/name
	folder func(repo string) string
	shelf  shelf
	own    bool // the user named the repos, so one he can only read is watched too
	bench  bench
	login  string // of the user, once the inventory was read
	public *judge // of public repos, which can be another one than that of private ones
	closed *judge
}

// stock is what is open in a repo and when each item changed.
type stock struct {
	Name       string  `json:"nameWithOwner"`
	Visibility string  `json:"visibility"`
	Permission string  `json:"viewerPermission"`
	HasIssues  bool    `json:"hasIssuesEnabled"`
	Issues     changed `json:"issues"`
	Pulls      changed `json:"pullRequests"`
	Discussed  changed `json:"discussions"`
}

type changed struct {
	Nodes []struct {
		Number    int    `json:"number"`
		UpdatedAt string `json:"updatedAt"`
	} `json:"nodes"`
}

// list is all of it by number, since the order of the answer can change with nothing new.
func (c changed) list() string {
	res := make([]string, 0, len(c.Nodes))
	for _, one := range c.Nodes {
		res = append(res, strconv.Itoa(one.Number)+"@"+one.UpdatedAt)
	}
	slices.Sort(res)
	return strings.Join(res, " ")
}

// check reads what changed in the repos.
func (g *gitHub) check(ctx context.Context) error {
	if len(g.repos) == 0 {
		return errNoRepos
	}
	found, err := g.inventory(ctx)
	if err != nil {
		return g.limited(ctx, err)
	}
	if err = g.appoint(); err != nil {
		return err
	}
	last, err := g.items.reports(ctx, GitHub)
	if err != nil {
		return err
	}
	var due []report
	stocks := map[string]stock{}
	watched := []string{}
	for _, asked := range g.repos {
		one, ok := found[asked]
		if !ok {
			name := g.called(last, found, asked)
			watched = append(watched, name)
			nothing := report{Forge: GitHub, Repo: name, Cwd: g.folder(asked)}
			if err = g.items.fail(ctx, nothing, errNothing.Error()); err != nil {
				return err
			}
			continue
		}
		// each item there would count as waiting for the user, though it is not his to answer
		if _, twice := stocks[one.Name]; twice || !g.own && (one.Permission == "READ" || one.Permission == "TRIAGE") {
			continue
		}
		stocks[one.Name], watched = one, append(watched, one.Name)
		read := report{Forge: GitHub, Repo: one.Name, Cwd: g.folder(asked), Inventory: g.version(one), ReadAt: now()}
		if before, ok := last[one.Name]; !ok || before.due(read) {
			due = append(due, read)
		}
	}
	if err = g.items.forget(ctx, GitHub, watched); err != nil {
		return err
	}
	err = parallel.Do(ctx, len(due), repoReaders, func(ctx context.Context, n int) error {
		return g.read(ctx, due[n], stocks[due[n].Repo])
	})
	if err != nil {
		return g.limited(ctx, err)
	}
	return g.hidden(ctx, watched)
}

// limited adds to a refusal for the limit of queries until when it stands, and leaves another failure as it is. The
// headers of a refused query say it. gh api rate_limit can give the time and the count of another limit.
func (g *gitHub) limited(ctx context.Context, err error) error {
	if !errors.Is(err, errLimit) {
		return err
	}
	out, asked := g.run.Run(ctx, proc.Command{
		Args:  []string{"gh", "api", "graphql", "-i", "-f", "query={ viewer { login } }"},
		Limit: ghLimit,
	})
	if exit, ok := errors.AsType[*proc.ExitError](asked); ok {
		out = exit.Output
	}
	headers := map[string]string{}
	for line := range strings.Lines(string(out)) {
		name, value, _ := strings.Cut(line, ":")
		headers[strings.ToLower(name)] = strings.TrimSpace(value)
	}
	until, wrong := strconv.ParseInt(headers["x-ratelimit-reset"], 10, 64)
	if wrong != nil || headers["x-ratelimit-remaining"] != "0" {
		return err
	}
	return shownError(fmt.Sprintf("GitHub takes no more queries until %s, the limit for an hour is used up", time.Unix(until, 0).Format("15:04")))
}

// hidden takes over what other tools hid or showed again. A file that cannot be read leaves its repo as it is.
func (g *gitHub) hidden(ctx context.Context, repos []string) error {
	if g.shelf.folder == "" {
		return nil
	}
	g.shelf.mu.Lock()
	defer g.shelf.mu.Unlock()
	found := map[string]map[string]string{}
	for _, repo := range repos {
		own, err := g.shelf.of(repo)
		if err != nil {
			log.Printf("[WARN] %v", err)
			continue
		}
		found[repo] = own
	}
	return g.items.takeHidden(ctx, found)
}

// appoint makes the judges, once the login is known.
func (g *gitHub) appoint() (err error) {
	set := g.bench.set
	if g.public, err = g.bench.judge(set.public(), GitHub, g.login); err != nil {
		return err
	}
	g.closed, err = g.bench.judge(set.closed(set.JudgePrivate), GitHub, g.login)
	return err
}

// called is the name the items of a repo without an answer are kept under, which is that of GitHub: it can be in another
// spelling than the one asked for, or a new one, which only the checkout still leads to.
func (g *gitHub) called(last map[string]report, found map[string]stock, asked string) string {
	names, cwd := sorted(last), g.folder(asked)
	if i := slices.IndexFunc(names, func(name string) bool { return strings.EqualFold(name, asked) }); i >= 0 {
		return names[i]
	}
	if cwd == "" {
		return asked
	}
	for _, name := range names {
		// one that GitHub did answer for is another repo, which this checkout belonged to before
		answered := slices.ContainsFunc(sorted(found), func(one string) bool { return found[one].Name == name })
		if last[name].Cwd == cwd && !answered {
			return name
		}
	}
	return asked
}

func (r report) due(read report) bool {
	return r.Error != "" || r.Cwd != read.Cwd || r.Inventory != read.Inventory || read.ReadAt-r.ReadAt > readAgain.Seconds()
}

// version is what a repo is read again for: anything open there that changed, and another judge.
func (g *gitHub) version(one stock) string {
	by := judgeRules
	if model := g.judge(one).model; model != nil {
		by = model.goesBy()
	}
	return checksum(strings.Join([]string{one.Visibility, one.Issues.list(), one.Pulls.list(), one.Discussed.list(), by}, "\n"))
}

// judge is that of a repo. One that GitHub does not call public counts as private.
func (g *gitHub) judge(one stock) *judge {
	if one.Visibility == "PUBLIC" {
		return g.public
	}
	return g.closed
}

// inventory is what is open in each repo GitHub answered for, by the name it was asked for. It finds the login too.
func (g *gitHub) inventory(ctx context.Context) (map[string]stock, error) {
	parts := slices.Collect(slices.Chunk(g.repos, inventoryRepos))
	res := map[string]stock{}
	var failed error
	for _, part := range parts {
		found, err := g.stocks(ctx, part)
		if errors.Is(err, errLimit) {
			return nil, err
		}
		if err != nil {
			failed = err
			continue
		}
		maps.Copy(res, found)
	}
	if len(res) == 0 && failed != nil {
		return nil, failed
	}
	return res, nil
}

func (g *gitHub) stocks(ctx context.Context, repos []string) (map[string]stock, error) {
	var query strings.Builder
	query.WriteString("query { viewer { login } ")
	for i, repo := range repos {
		query.WriteString(repoAlias(i, repo, inventoryFields))
	}
	var found map[string]json.RawMessage
	err := graphQL(ctx, g.run, inventoryLimit, query.String()+"}", nil, &found)
	if len(found) == 0 {
		return nil, told("the change query", cmp.Or(err, errors.New("no answer")), errNoChange)
	}
	if err != nil {
		// a repo that is gone fails the query with the others in its answer
		log.Printf("[WARN] the change query: %s", proc.Tail(err))
	}
	var viewer ghWho
	if json.Unmarshal(found["viewer"], &viewer) != nil || viewer.Login == "" {
		return nil, errNoChange
	}
	g.login = viewer.Login
	res := map[string]stock{}
	for i, repo := range repos {
		var one stock
		if json.Unmarshal(found["r"+strconv.Itoa(i)], &one) == nil && one.Name != "" {
			res[repo] = one
		}
	}
	return res, nil
}

// repoAlias is the part of a query that asks for fields of one of several repos.
func repoAlias(n int, repo, fields string) string {
	owner, name, _ := strings.Cut(repo, "/")
	return fmt.Sprintf("r%d: repository(owner: %q, name: %q) { %s } ", n, owner, name, fields)
}

// graphQL asks GitHub and puts the data of the answer into to, also when it comes with an error.
func graphQL(ctx context.Context, run Runner, limit time.Duration, query string, values map[string]string, to any) error {
	args := append(make([]string, 0, 5+2*len(values)), "gh", "api", "graphql", "-f", "query="+query)
	for _, name := range sorted(values) {
		args = append(args, "-f", name+"="+values[name])
	}
	out, err := run.Run(ctx, proc.Command{Args: args, Limit: limit})
	if exit, ok := errors.AsType[*proc.ExitError](err); ok {
		out = exit.Output
	}
	var answer struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Type string `json:"type"`
		} `json:"errors"`
	}
	if parseErr := json.Unmarshal(out, &answer); parseErr != nil || len(answer.Data) == 0 || bytes.Equal(answer.Data, []byte("null")) {
		if err != nil {
			return fmt.Errorf("ask GitHub: %w", err)
		}
		return errors.New("GitHub gave no answer")
	}
	if err := unmarshal(answer.Data, to); err != nil {
		return err
	}
	for _, one := range answer.Errors {
		if one.Type != "NOT_FOUND" {
			return fmt.Errorf("GitHub answered with an error of the type %q", one.Type)
		}
	}
	return nil
}

// read has one repo judged and keeps its items. A failure is kept with the repo and stops no other, but for a used up
// limit, which all others would fail for too.
func (g *gitHub) read(ctx context.Context, read report, one stock) error {
	limited, cancel := context.WithTimeout(ctx, repoLimit)
	defer cancel()
	found, failure, err := g.found(limited, one, read.Cwd)
	if ctx.Err() != nil {
		return fmt.Errorf("read a repo: %w", ctx.Err())
	}
	if err != nil {
		err = told(read.Repo, err, errRepo)
		if errors.Is(err, errLimit) {
			return err
		}
		return g.items.fail(ctx, read, shown(err, errRepo))
	}
	read.Error = failure
	return g.items.keep(ctx, read, found)
}

// found are the items of a repo as the page shows them, and why some of them were not judged.
func (g *gitHub) found(ctx context.Context, one stock, cwd string) (res []entry, failure string, err error) {
	h := hub{run: g.run, repo: one.Name, viewer: g.login, issues: one.HasIssues}
	open, err := h.open(ctx)
	if err != nil {
		return nil, "", err
	}
	places := classify(open, one.Name, g.login)
	said, failures, err := g.weighed(ctx, h, one, places, open)
	if err != nil {
		return nil, "", err
	}
	all := byKey(open)
	for _, p := range places {
		own, dropped := p.row(said[p.key()])
		if dropped {
			continue
		}
		spoken := h.spoken(p, all)
		own.Forge, own.Host, own.Repo, own.Cwd, own.At = GitHub, githubHost, one.Name, cwd, seconds(spoken)
		had, err := g.items.changed(ctx, own)
		if err != nil {
			return nil, "", err
		}
		// GitHub leaves the time of a PR as it is when somebody writes on the item it answers. The version it had counts
		// too, or it would be new again once that item is closed
		own.Changed = slices.MaxFunc([]string{own.Changed, spoken, had}, byStamp)
		if own.Thread, err = h.thread(p, all); err != nil {
			return nil, "", err
		}
		res = append(res, own)
	}
	if len(failures) > 0 {
		failure = fmt.Sprintf("%d not judged", len(failures))
		if own, ok := errors.AsType[shownError](failures[0]); ok && own != errJudge {
			failure += ". " + own.Error()
		}
	}
	return res, failure, nil
}

// weighed is what the judge of a repo says of the items it has to weigh, by their key, and why it said nothing of some.
func (g *gitHub) weighed(ctx context.Context, h hub, one stock, places []place, open []item) (map[string]*verdict, []error, error) {
	judge := g.judge(one)
	candidates, err := h.candidates(ctx, places, open)
	if err != nil {
		return nil, nil, err
	}
	verdicts := make([]*verdict, len(candidates))
	failures := make([]error, len(candidates))
	reasons := map[string]string{}
	for _, p := range places {
		reasons[p.key()] = p.Reason
	}
	err = parallel.Do(ctx, len(candidates), jevAtOnce, func(ctx context.Context, n int) (err error) {
		c := candidates[n]
		if judge.model == nil {
			own := ruled(c, reasons[c.key()])
			verdicts[n] = &own
			return nil
		}
		verdicts[n], failures[n], err = weigh(ctx, judge, one.Name, c)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	said := map[string]*verdict{}
	for n, c := range candidates {
		said[c.key()] = verdicts[n]
	}
	return said, slices.DeleteFunc(failures, func(err error) bool { return err == nil }), nil
}

func (c candidate) key() string { return c.Kind + ":" + strconv.Itoa(c.Number) }

// weigh is what a judge says of a candidate, nil for nothing that can be used, and why it could not be asked.
func weigh(ctx context.Context, j *judge, repo string, c candidate) (said *verdict, failure, err error) {
	valid := func(answer json.RawMessage) error {
		_, wrong := verdictOn(c, answer)
		return wrong
	}
	res, err := j.assess(ctx, entry{Host: githubHost, Repo: repo, Kind: c.Kind, Number: c.Number}.key(), c, valid)
	if err != nil {
		return nil, nil, err
	}
	// an earlier answer does not know what was written since, which can ask something
	if res.JSON == nil || res.Failed != nil && !res.Same {
		return nil, res.Failed, nil
	}
	own, err := verdictOn(c, res.JSON)
	if err != nil {
		return nil, nil, err
	}
	own = own.orClose(c)
	return &own, res.Failed, nil
}

// row is a place as the page shows it, by its verdict if it has one.
func (p place) row(said *verdict) (res entry, dropped bool) {
	res = entry{
		Kind:    p.Kind,
		Number:  p.Number,
		Title:   p.Title,
		URL:     p.URL,
		Author:  p.Author,
		Section: sectionNeeds,
		Reason:  capital(p.Reason),
		Changed: p.UpdatedAt,
	}
	if p.waits() {
		res.Section = sectionWaiting
	}
	if said == nil {
		return res, false
	}
	if said.Verdict == "drop" {
		return entry{}, true
	}
	res.Reason, res.More = capital(strings.TrimSpace(said.Reason)), said.next()
	if said.Verdict == "keep" && said.OwedBy == byContributor {
		res.Section = sectionWaiting
	}
	return res, false
}

// spoken is when somebody last wrote in the thread of an item. Commits and bots do not count.
func (h hub) spoken(p place, all map[string]item) string {
	res := p.CreatedAt
	for _, one := range h.entries(p, all) {
		if one.At != "" && !isBot(one.Author) {
			res = max(res, one.At)
		}
	}
	return res
}

// thread is the whole conversation on an item for the page, with the pushes.
func (h hub) thread(p place, all map[string]item) (string, error) {
	res := inbox.Thread{
		Opening:   inbox.Post{Author: p.Author, At: p.CreatedAt, Body: p.Body, IsViewer: p.Author == h.viewer},
		Events:    []inbox.Event{},
		Truncated: p.Truncated,
	}
	for _, one := range h.entries(p, all) {
		res.Events = append(res.Events, inbox.Event{
			Kind:     one.Kind,
			Author:   one.Author,
			At:       one.At,
			Body:     one.Body,
			URL:      one.URL,
			IsViewer: one.Author == h.viewer,
		})
	}
	for _, one := range p.Commits {
		res.Events = append(res.Events, inbox.Event{
			Kind:     saidCommit,
			Author:   one.Author,
			At:       one.At,
			Body:     one.SHA[:min(8, len(one.SHA))] + " " + one.Headline,
			IsViewer: one.Author == h.viewer,
		})
	}
	slices.SortStableFunc(res.Events, func(a, b inbox.Event) int { return strings.Compare(a.At, b.At) })
	data, err := json.Marshal(res)
	if err != nil {
		return "", fmt.Errorf("keep a thread: %w", err)
	}
	return string(data), nil
}

const monthLimit = time.Minute

// monthAPI is GitHub for the counts of a month.
type monthAPI struct {
	run Runner
}

// Ask puts the data of the answer to a query into to.
func (a monthAPI) Ask(ctx context.Context, query string, values map[string]string, to any) error {
	if err := graphQL(ctx, a.run, monthLimit, query, values, to); err != nil {
		return told("the month", err, errGitHub)
	}
	return nil
}
