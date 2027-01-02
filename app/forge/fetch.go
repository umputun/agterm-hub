package forge

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/umputun/agterm-hub/app/proc"
)

const (
	ghLimit      = 40 * time.Second
	ghAtOnce     = 16 // GitHub takes 100 requests at once, and up to 4 repos are read side by side
	listed       = "100"
	fieldsPR     = "number,title,author,createdAt,updatedAt,url,isDraft,body,reviewRequests"
	fieldsIssue  = "number,title,author,createdAt,updatedAt,url,body,assignees"
	fieldsThread = "title,reviews,comments,commits"
)

// kinds of an entry of a thread at GitHub
const (
	saidComment = "comment"
	saidReply   = "reply"
	saidReview  = "review"
	saidInline  = "inline"
	saidCommit  = "pr_commit"
)

// item is an open PR, issue or discussion with all that was said on it.
type item struct {
	Kind            string
	Number          int
	Title           string
	Author          string
	CreatedAt       string
	UpdatedAt       string
	URL             string
	Body            string
	Draft           bool
	ReviewRequested bool
	Assigned        bool
	Said            []said // by time
	Commits         []commit
	Truncated       bool
}

func (i item) key() string { return i.Kind + ":" + strconv.Itoa(i.Number) }

// said is a comment, a reply, a review or a remark on a line.
type said struct {
	Kind   string
	Author string
	At     string
	Body   string
	URL    string
	State  string // of a review
}

type commit struct {
	SHA      string `json:"-"`
	Author   string `json:"author"`
	At       string `json:"at"`
	Headline string `json:"headline"`
}

// ghWho is a person, a bot or a team as gh prints it.
type ghWho struct {
	Login string `json:"login"`
	Name  string `json:"name"`
}

type ghListed struct {
	Number         int     `json:"number"`
	Title          string  `json:"title"`
	Author         ghWho   `json:"author"`
	CreatedAt      string  `json:"createdAt"`
	UpdatedAt      string  `json:"updatedAt"`
	URL            string  `json:"url"`
	Body           string  `json:"body"`
	IsDraft        bool    `json:"isDraft"`
	ReviewRequests []ghWho `json:"reviewRequests"`
	Assignees      []ghWho `json:"assignees"`
}

type ghComment struct {
	Author    ghWho  `json:"author"`
	CreatedAt string `json:"createdAt"`
	URL       string `json:"url"`
	Body      string `json:"body"`
}

type ghThread struct {
	Title    string      `json:"title"`
	Comments []ghComment `json:"comments"`
	Reviews  []struct {
		Author      ghWho  `json:"author"`
		SubmittedAt string `json:"submittedAt"`
		Body        string `json:"body"`
		State       string `json:"state"`
	} `json:"reviews"`
	Commits []struct {
		OID      string  `json:"oid"`
		At       string  `json:"committedDate"`
		Headline string  `json:"messageHeadline"`
		Authors  []ghWho `json:"authors"`
	} `json:"commits"`
}

type ghDiscussion struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
	Author    ghWho  `json:"author"`
	Comments  struct {
		PageInfo ghBefore `json:"pageInfo"`
		Nodes    []struct {
			ghComment
			Replies struct {
				PageInfo ghBefore    `json:"pageInfo"`
				Nodes    []ghComment `json:"nodes"`
			} `json:"replies"`
		} `json:"nodes"`
	} `json:"comments"`
}

type ghBefore struct {
	More bool `json:"hasPreviousPage"`
}

const discussionsQuery = `query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { hasDiscussionsEnabled
  discussions(first: 50, states: [OPEN], orderBy: {field: UPDATED_AT, direction: DESC}) { nodes {
    number title url body createdAt updatedAt author { login }
    comments(last: 100) { pageInfo { hasPreviousPage } nodes { url body createdAt author { login }
      replies(last: 50) { pageInfo { hasPreviousPage } nodes { url body createdAt author { login } } } } } } } } }`

// hub reads one repo at GitHub.
type hub struct {
	run    Runner
	repo   string
	viewer string
	issues bool // gh fails for a repo that has none
	only   int  // the number of the one item to judge, 0 for all
}

// open are the open items of the repo with all that was said on them.
func (h hub) open(ctx context.Context) ([]item, error) {
	var discussions, prs, issues []item
	err := parallel(ctx, 3, 3, func(ctx context.Context, n int) (err error) {
		switch n {
		case 0:
			discussions, err = h.discussions(ctx)
		case 1:
			prs, err = h.listed(ctx, kindPR, fieldsPR)
		case 2:
			if h.issues {
				issues, err = h.listed(ctx, kindIssue, fieldsIssue)
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	res := slices.Concat(prs, issues)
	due := h.wanted(res)
	err = parallel(ctx, len(due), ghAtOnce, func(ctx context.Context, n int) error { return h.fill(ctx, due[n]) })
	if err != nil {
		return nil, err
	}
	return append(res, discussions...), nil
}

// wanted are the items whose threads are read. For one alone these are its own and those of the issues it answers.
func (h hub) wanted(all []item) []*item {
	var about []string
	if at := slices.IndexFunc(all, func(one item) bool { return one.Number == h.only }); at >= 0 {
		about = append(covers(all[at].Body, h.repo, byKey(all)), all[at].key())
	}
	var res []*item
	for i, one := range all {
		if h.only == 0 || slices.Contains(about, one.key()) {
			res = append(res, &all[i])
		}
	}
	return res
}

func (h hub) listed(ctx context.Context, kind, fields string) ([]item, error) {
	var found []ghListed
	if err := h.read(ctx, &found, kind, "list", "--repo", h.repo, "--state", "open", "--limit", listed, "--json", fields); err != nil {
		return nil, err
	}
	named := func(who ghWho) bool { return who.Login == h.viewer }
	res := make([]item, 0, len(found))
	for _, one := range found {
		res = append(res, item{Kind: kind, Number: one.Number, Title: one.Title, Author: one.Author.Login, CreatedAt: one.CreatedAt, UpdatedAt: one.UpdatedAt,
			URL: one.URL, Body: one.Body, Draft: one.IsDraft, ReviewRequested: slices.ContainsFunc(one.ReviewRequests, named), Assigned: slices.ContainsFunc(one.Assignees, named)})
	}
	return res, nil
}

// fill reads what was said on a PR or an issue.
func (h hub) fill(ctx context.Context, one *item) error {
	if one.Kind == kindIssue {
		var found ghThread
		if err := h.read(ctx, &found, "issue", "view", strconv.Itoa(one.Number), "--repo", h.repo, "--json", "comments"); err != nil {
			return err
		}
		one.Said = found.said()
		return nil
	}
	_, all, commits, err := h.pull(ctx, one.Number)
	one.Said, one.Commits = all, commits
	return err
}

// pull is the title of a PR, all that was said on it, and its commits.
func (h hub) pull(ctx context.Context, number int) (title string, all []said, commits []commit, err error) {
	var found ghThread
	if err := h.read(ctx, &found, "pr", "view", strconv.Itoa(number), "--repo", h.repo, "--json", fieldsThread); err != nil {
		return "", nil, nil, err
	}
	var inline []struct {
		User      ghWho  `json:"user"`
		CreatedAt string `json:"created_at"`
		URL       string `json:"html_url"`
		Body      string `json:"body"`
	}
	if err := h.read(ctx, &inline, "api", fmt.Sprintf("repos/%s/pulls/%d/comments", h.repo, number), "--paginate"); err != nil {
		return "", nil, nil, err
	}
	all = found.said()
	for _, one := range inline {
		all = append(all, said{Kind: saidInline, Author: one.User.Login, At: one.CreatedAt, Body: one.Body, URL: one.URL})
	}
	byTime(all)
	for _, one := range found.Commits {
		own := commit{SHA: one.OID, At: one.At, Headline: one.Headline}
		if len(one.Authors) > 0 {
			own.Author = cmp.Or(one.Authors[0].Login, one.Authors[0].Name)
		}
		commits = append(commits, own)
	}
	return found.Title, all, commits, nil
}

func (t ghThread) said() []said {
	res := make([]said, 0, len(t.Comments)+len(t.Reviews))
	for _, one := range t.Comments {
		res = append(res, one.said(saidComment))
	}
	for _, one := range t.Reviews {
		res = append(res, said{Kind: saidReview, Author: one.Author.Login, At: one.SubmittedAt, Body: one.Body, State: one.State})
	}
	byTime(res)
	return res
}

func (c ghComment) said(kind string) said {
	return said{Kind: kind, Author: c.Author.Login, At: c.CreatedAt, Body: c.Body, URL: c.URL}
}

// byTime orders what was said; GitHub writes all times in one form.
func byTime(all []said) {
	slices.SortStableFunc(all, func(a, b said) int { return strings.Compare(a.At, b.At) })
}

func (h hub) discussions(ctx context.Context) ([]item, error) {
	owner, name, _ := strings.Cut(h.repo, "/")
	var found struct {
		Data struct {
			Repository struct {
				Enabled     bool `json:"hasDiscussionsEnabled"`
				Discussions struct {
					Nodes []ghDiscussion `json:"nodes"`
				} `json:"discussions"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := h.read(ctx, &found, "api", "graphql", "-f", "owner="+owner, "-f", "name="+name, "-f", "query="+discussionsQuery); err != nil {
		return nil, err
	}
	if !found.Data.Repository.Enabled {
		return nil, nil
	}
	var res []item
	for _, one := range found.Data.Repository.Discussions.Nodes {
		own := item{Kind: kindDiscussion, Number: one.Number, Title: one.Title, Author: one.Author.Login, CreatedAt: one.CreatedAt, UpdatedAt: one.UpdatedAt,
			URL: one.URL, Body: one.Body, Truncated: one.Comments.PageInfo.More}
		for _, comment := range one.Comments.Nodes {
			own.Said = append(own.Said, comment.said(saidComment))
			for _, reply := range comment.Replies.Nodes {
				own.Said = append(own.Said, reply.said(saidReply))
			}
			own.Truncated = own.Truncated || comment.Replies.PageInfo.More
		}
		byTime(own.Said)
		res = append(res, own)
	}
	return res, nil
}

// read runs gh and puts what it printed into to. A list that came in pages is one list after another.
func (h hub) read(ctx context.Context, to any, args ...string) error {
	out, err := h.run.Run(ctx, proc.Command{Args: append([]string{"gh"}, args...), Limit: ghLimit})
	if err != nil {
		return fmt.Errorf("gh %s: %w", strings.Join(args[:min(2, len(args))], " "), err)
	}
	pages := json.NewDecoder(bytes.NewReader(out))
	var all []json.RawMessage
	for {
		var page json.RawMessage
		if err = pages.Decode(&page); errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("gh %s: %w", args[0], err)
		}
		if page[0] != '[' {
			return unmarshal(page, to)
		}
		var part []json.RawMessage
		if err = json.Unmarshal(page, &part); err != nil {
			return fmt.Errorf("gh %s: %w", args[0], err)
		}
		all = append(all, part...)
	}
	list, err := json.Marshal(append([]json.RawMessage{}, all...))
	if err != nil {
		return fmt.Errorf("gh %s: %w", args[0], err)
	}
	return unmarshal(list, to)
}

func unmarshal(data []byte, to any) error {
	if err := json.Unmarshal(data, to); err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	return nil
}

// parallel runs fn for 0 to n-1, a few at once. The first error ends the others and is returned.
func parallel(ctx context.Context, n, atOnce int, fn func(ctx context.Context, n int) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(n, atOnce) {
		wg.Go(func() {
			for i := range next {
				if err := safely(func() error { return fn(ctx, i) }); err != nil {
					cancel(err)
				}
			}
		})
	}
	for i := range n {
		select {
		case next <- i:
		case <-ctx.Done():
		}
	}
	close(next)
	wg.Wait()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return nil
}

// safely turns a panic of fn into an error: the server and all tasks on its page run on.
func safely(fn func() error) (err error) {
	defer func() {
		if what := recover(); what != nil {
			err = fmt.Errorf("it broke: %v\n%s", what, debug.Stack())
		}
	}()
	return fn()
}
