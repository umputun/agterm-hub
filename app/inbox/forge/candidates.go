package forge

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/umputun/agterm-hub/app/inbox/forge/internal/parallel"
	"github.com/umputun/agterm-hub/app/proc"
)

// states of an item another one refers to
const (
	statusLanded  = "landed"
	statusFailed  = "failed"
	statusOpen    = "open"
	statusUnknown = "unknown"
)

// candidate is an item a judge has to weigh, with all it goes by. A field here is part of what a kept verdict is kept for.
type candidate struct {
	Kind         string           `json:"kind"`
	Number       int              `json:"number"`
	Bucket       bucket           `json:"bucket"`
	Login        string           `json:"maintainer"`
	Title        string           `json:"title"`
	Author       string           `json:"author"`
	CreatedAt    string           `json:"createdAt"`
	Body         string           `json:"body"`
	Events       []judged         `json:"events"`
	Commits      []commit         `json:"commits,omitempty"`
	SpokeLast    bool             `json:"maintainerSpokeLast"`
	Truncated    bool             `json:"truncated"`
	References   map[string]state `json:"referenceStates"`
	Linked       []change         `json:"linkedChanges"`
	AllowedDrops []string         `json:"allowedDropBases"`
	OpenerRole   string           `json:"openerRole,omitempty"` // of an issue nobody answered
}

// judged is an entry of a thread for the judge.
type judged struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Author string `json:"author"`
	At     string `json:"at"`
	Body   string `json:"body"`
	State  string `json:"state,omitempty"`
}

// state is what became of an item that a text refers to.
type state struct {
	Kind   string `json:"kind"`
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Status string `json:"status"`
	Title  string `json:"title"`
}

// change is an open PR about an issue or a discussion, with what the user said there: his answer often is there.
type change struct {
	Number      int      `json:"number"`
	Title       string   `json:"title"`
	ReviewState string   `json:"reviewState"`
	Entries     []judged `json:"maintainerEntries"`
}

// candidates are the items a judge has to weigh, with what GitHub says of the ones they refer to.
func (h hub) candidates(ctx context.Context, places []place, open []item) ([]candidate, error) {
	all := byKey(open)
	var res []candidate
	awaiting := map[int]bool{}
	tokens := map[string]state{}
	for _, p := range places {
		if p.Kind == kindDiscussion {
			awaiting[p.Number] = true
		}
		if !p.candidate() || h.only != 0 && p.Number != h.only {
			continue
		}
		c := h.candidate(p, all)
		// an own PR allows no drop, so a state could never serve it and a bad link must not fail the read
		if p.Bucket != ownPRs {
			for _, token := range c.refersTo(h.repo) {
				tokens[token] = state{}
			}
		}
		res = append(res, c)
	}

	h.roles(ctx, res)
	names := sorted(tokens)
	states := make([]state, len(names))
	err := parallel.Do(ctx, len(names), ghAtOnce, func(ctx context.Context, n int) (err error) {
		states[n], err = h.reference(ctx, names[n], awaiting)
		return err
	})
	if err != nil {
		return nil, err
	}
	for n, name := range names {
		tokens[name] = states[n]
	}
	err = parallel.Do(ctx, len(res), ghAtOnce, func(ctx context.Context, n int) error { return h.enrich(ctx, &res[n], tokens) })
	return res, err
}

// roles tells for the issues nobody answered whether who opened them works on the repo, whose note can ask nothing of
// the user. GitHub says that only to somebody with rights there, so without an answer it stays unknown.
func (h hub) roles(ctx context.Context, all []candidate) {
	if !slices.ContainsFunc(all, func(c candidate) bool { return c.Bucket == unreviewed }) {
		return
	}
	var team []ghWho
	err := h.read(ctx, &team, "api", fmt.Sprintf("repos/%s/collaborators?affiliation=all&per_page=100", h.repo), "--paginate")
	if err != nil || len(team) == 0 {
		return
	}
	for i, c := range all {
		if c.Bucket != unreviewed {
			continue
		}
		all[i].OpenerRole = roleOutside
		if slices.ContainsFunc(team, func(who ghWho) bool { return strings.EqualFold(who.Login, c.Author) }) {
			all[i].OpenerRole = roleTeam
		}
	}
}

func (h hub) candidate(p place, all map[string]item) candidate {
	entries := h.entries(p, all)
	c := candidate{
		Kind:         p.Kind,
		Number:       p.Number,
		Bucket:       p.Bucket,
		Login:        h.viewer,
		Title:        p.Title,
		Author:       p.Author,
		CreatedAt:    p.CreatedAt,
		Body:         p.Body,
		Events:       make([]judged, 0, len(entries)),
		Commits:      p.Commits,
		Truncated:    p.Truncated,
		References:   map[string]state{},
		Linked:       []change{},
		AllowedDrops: []string{},
	}
	for n, one := range entries {
		c.Events = append(c.Events, one.judged("e"+strconv.Itoa(n+1)))
	}
	c.SpokeLast = len(entries) > 0 && entries[len(entries)-1].Author == h.viewer
	return c
}

// entries is all that was said on an item, for a PR of the user also on what it answers.
func (h hub) entries(p place, all map[string]item) []said {
	res := slices.Clone(p.Said)
	if p.Bucket == ownPRs {
		res = append(res, h.elsewhere(p.item, all)...)
		byTime(res)
	}
	return res
}

// elsewhere is what was said since a PR opened on the items it answers, where the handoff to a tester usually is. An
// earlier comment is about the bug and not about the PR.
func (h hub) elsewhere(pr item, all map[string]item) []said {
	var res []said
	for _, key := range covers(pr.Body, h.repo, all) {
		for _, one := range all[key].Said {
			if one.At >= pr.CreatedAt {
				one.Kind = "comment on " + strings.Replace(key, ":", " #", 1)
				res = append(res, one)
			}
		}
	}
	return res
}

func (s said) judged(id string) judged {
	return judged{ID: id, Kind: s.Kind, Author: s.Author, At: s.At, Body: s.Body, State: s.State}
}

var (
	// bareNumber is #12 anywhere.
	bareNumber = regexp.MustCompile(`#(\d+)\b`)
	// linkedItem is the address of a PR or an issue at GitHub, with its repo and its number.
	linkedItem = regexp.MustCompile(`github\.com/([^/\s]+/[^/\s]+)/(?:pull|issues)/(\d+)\b`)
	// linkedDiscuss is the address of a discussion at GitHub, with its number.
	linkedDiscuss = regexp.MustCompile(`github\.com/[^/\s]+/[^/\s]+/discussions/(\d+)\b`)
	// notBeforeABare is the end of what stands before a #12 that belongs to something else, as in owner/app#12 or in a link.
	notBeforeABare = regexp.MustCompile(`[\w/]$`)
)

// latest is the newest entry of somebody else, or the opening when nobody else wrote.
func (c candidate) latest() (id, text string) {
	id, text = openingID, c.Body
	for _, one := range c.Events {
		if one.Author != c.Login {
			id, text = one.ID, one.Body
		}
	}
	return id, text
}

// refersTo are the items that the latest entry names: "#5" for one of this repo, "owner/other#5" for one elsewhere.
func (c candidate) refersTo(repo string) []string {
	_, text := c.latest()
	linked, res := map[string]bool{}, map[string]bool{}
	for _, at := range linkedItem.FindAllStringSubmatch(text, -1) {
		if !isRepo(at[1]) {
			continue
		}
		linked[at[2]] = true
		if strings.EqualFold(at[1], repo) {
			at[1] = ""
		}
		res[at[1]+"#"+at[2]] = true
	}
	for _, at := range linkedDiscuss.FindAllStringSubmatch(text, -1) {
		linked[at[1]] = true
	}
	for _, at := range bareNumber.FindAllStringSubmatchIndex(text, -1) {
		if number := text[at[2]:at[3]]; !linked[number] && !notBeforeABare.MatchString(text[:at[0]]) {
			res["#"+number] = true
		}
	}
	return sorted(res)
}

// enrich adds the states of what a candidate refers to and the open PRs about it.
func (h hub) enrich(ctx context.Context, c *candidate, states map[string]state) error {
	if c.Bucket == ownPRs {
		return nil
	}
	c.AllowedDrops = slices.Clone(ordinaryDrops)
	var about []int
	for _, token := range c.refersTo(h.repo) {
		own := states[token]
		c.References[token] = own
		if own.Status == statusLanded && !slices.Contains(c.AllowedDrops, dropHandoff) {
			c.AllowedDrops = append(c.AllowedDrops, dropHandoff)
		}
		if own.Kind == kindPR && own.Status == statusOpen && own.Repo == h.repo {
			about = append(about, own.Number)
		}
	}
	if c.Bucket == unreviewed {
		named, err := h.crossReferenced(ctx, c.Number)
		if err != nil {
			return err
		}
		about = named
	}
	if c.Bucket != unreviewed && c.Bucket != newDiscussions {
		return nil
	}
	slices.Sort(about)
	for _, number := range slices.Compact(about) {
		one, err := h.change(ctx, number)
		if err != nil {
			return err
		}
		c.Linked = append(c.Linked, one)
	}
	return nil
}

// crossReferenced are the open PRs of this repo that name an issue. One of another repo can have the number of one here.
func (h hub) crossReferenced(ctx context.Context, issue int) ([]int, error) {
	var events []struct {
		Event  string `json:"event"`
		Source struct {
			Issue struct {
				Number     int       `json:"number"`
				State      string    `json:"state"`
				Pull       *struct{} `json:"pull_request"`
				Repository struct {
					Name string `json:"full_name"`
				} `json:"repository"`
			} `json:"issue"`
		} `json:"source"`
	}
	if err := h.read(ctx, &events, "api", fmt.Sprintf("repos/%s/issues/%d/timeline", h.repo, issue), "--paginate"); err != nil {
		return nil, err
	}
	var res []int
	for _, one := range events {
		if from := one.Source.Issue; one.Event == "cross-referenced" && from.Pull != nil && from.State == "open" && from.Repository.Name == h.repo {
			res = append(res, from.Number)
		}
	}
	return res, nil
}

func (h hub) change(ctx context.Context, number int) (change, error) {
	title, all, _, err := h.pull(ctx, number)
	if err != nil {
		return change{}, err
	}
	res := change{Number: number, Title: title, Entries: []judged{}}
	for _, one := range all {
		if one.Author != h.viewer {
			continue
		}
		res.Entries = append(res.Entries, one.judged(""))
		if one.Kind == saidReview {
			res.ReviewState = one.State
		}
	}
	return res, nil
}

// reference is what became of an item. A discussion has landed unless it waits for the user here.
func (h hub) reference(ctx context.Context, token string, awaiting map[int]bool) (state, error) {
	repo, digits, _ := strings.Cut(token, "#")
	if repo == "" {
		repo = h.repo
	}
	number, err := strconv.ParseInt(digits, 10, 32)
	if err != nil {
		return state{ //nolint:nilerr // GitHub fails for a longer number, which names nothing
			Kind:   statusUnknown,
			Repo:   repo,
			Status: statusUnknown,
		}, nil
	}
	res := state{Kind: kindIssue, Repo: repo, Number: int(number), Status: statusOpen}
	var found struct {
		Title  string    `json:"title"`
		State  string    `json:"state"`
		Reason string    `json:"state_reason"`
		Pull   *struct{} `json:"pull_request"`
	}
	err = h.read(ctx, &found, "api", fmt.Sprintf("repos/%s/issues/%d", repo, number))
	if isGone(err) {
		return h.discussion(ctx, res, awaiting)
	}
	if err != nil {
		return state{}, err
	}
	res.Title = found.Title
	switch {
	case found.Pull != nil:
		return h.merged(ctx, res)
	case found.State == "closed" && found.Reason == "completed":
		res.Status = statusLanded
	case found.Reason == "not_planned":
		res.Status = statusFailed
	}
	return res, nil
}

func (h hub) merged(ctx context.Context, pr state) (state, error) {
	var found struct {
		State  string `json:"state"`
		Merged string `json:"merged_at"`
	}
	if err := h.read(ctx, &found, "api", fmt.Sprintf("repos/%s/pulls/%d", pr.Repo, pr.Number)); err != nil {
		return state{}, err
	}
	pr.Kind = kindPR
	switch {
	case found.Merged != "":
		pr.Status = statusLanded
	case found.State == "closed":
		pr.Status = statusFailed
	}
	return pr, nil
}

func (h hub) discussion(ctx context.Context, one state, awaiting map[int]bool) (state, error) {
	owner, name, _ := strings.Cut(one.Repo, "/")
	const query = `query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { discussion(number: $number) { title } } }`
	var found struct {
		Data struct {
			Repository struct {
				Discussion *struct {
					Title string `json:"title"`
				} `json:"discussion"`
			} `json:"repository"`
		} `json:"data"`
	}
	err := h.read(ctx, &found, "api", "graphql", "-f", "owner="+owner, "-f", "name="+name, "-F", "number="+strconv.Itoa(one.Number), "-f", "query="+query)
	if err != nil && !isGone(err) {
		return state{}, err
	}
	about := found.Data.Repository.Discussion
	if about == nil {
		one.Kind, one.Status = statusUnknown, statusUnknown
		return one, nil
	}
	one.Kind, one.Title, one.Status = kindDiscussion, about.Title, statusLanded
	if one.Repo == h.repo && awaiting[one.Number] {
		one.Status = statusOpen
	}
	return one, nil
}

// isGone is whether GitHub said that something is not there, or not for this user, in place of failing.
func isGone(err error) bool {
	exit, ok := errors.AsType[*proc.ExitError](err)
	if !ok {
		return false
	}
	return slices.ContainsFunc([]string{"HTTP 404", "HTTP 410", "HTTP 451", "Could not resolve to a"}, func(sign string) bool {
		return strings.Contains(exit.Errors, sign)
	})
}

const (
	roleTeam    = "collaborator"
	roleOutside = "outside"
	roleUnknown = "unknown"
)

// role is whether who opened an issue works on the repo. Only for an issue nobody answered does it matter.
func (c candidate) role() string {
	if c.OpenerRole == "" {
		return roleUnknown
	}
	return c.OpenerRole
}

// humans are the entries people wrote.
func (c candidate) humans() []judged {
	return slices.DeleteFunc(slices.Clone(c.Events), func(one judged) bool { return isBot(one.Author) })
}

// mine is which of these the user wrote last, -1 for none.
func (c candidate) mine(all []judged) int {
	for i, one := range slices.Backward(all) {
		if one.Author == c.Login {
			return i
		}
	}
	return -1
}

// othersLast is whether somebody else had the last word. The opening counts as one, but for a note of the team.
func (c candidate) othersLast() bool {
	if humans := c.humans(); len(humans) > 0 {
		return humans[len(humans)-1].Author != c.Login
	}
	return c.Author != c.Login && c.role() != roleTeam
}

func (c candidate) ownOpening() bool {
	return c.Bucket == ownIssues || c.Bucket == ownPRs || c.Kind == kindDiscussion && c.Author == c.Login
}

// updateDue is whether an open PR about it waits for its author after the user asked for changes there.
func (c candidate) updateDue() bool {
	return (c.Bucket == unreviewed || c.Bucket == newDiscussions) &&
		slices.ContainsFunc(c.Linked, func(one change) bool { return one.ReviewState == "CHANGES_REQUESTED" })
}

// linkedAfter are the entries of the user on the linked PRs since a time.
func (c candidate) linkedAfter(at string) []judged {
	res := make([]judged, 0, len(c.Linked))
	for _, one := range c.Linked {
		res = append(res, slices.DeleteFunc(one.numbered(), func(own judged) bool { return own.At <= at })...)
	}
	return res
}
