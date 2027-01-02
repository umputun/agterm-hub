package forge

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge/internal/parallel"
	"github.com/umputun/agterm-hub/app/proc"
)

const (
	glabLimit   = time.Minute
	glabReaders = 8
	pageSize    = 100
	systemBytes = 200 // of a line GitLab itself wrote
)

// glIssue is an issue as the API of GitLab has it.
type glIssue struct {
	ID          int64    `json:"id"`
	IID         int      `json:"iid"`
	ProjectID   int      `json:"project_id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Labels      []string `json:"labels"`
	Author      glUser   `json:"author"`
	Assignees   []glUser `json:"assignees"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	ClosedAt    string   `json:"closed_at"`
	References  struct {
		Full string `json:"full"`
	} `json:"references"`
}

type glUser struct {
	Username string `json:"username"`
}

func (i glIssue) project() string {
	project, _, _ := strings.Cut(i.References.Full, "#")
	return project
}

func (i glIssue) url(host string) string {
	return fmt.Sprintf("https://%s/%s/-/issues/%d", host, i.project(), i.IID)
}

// glThread is an issue with what was said on it.
type glThread struct {
	issue  glIssue
	events []inbox.Event
	until  string // the update time the issue had when the events were read, "" for never
	failed bool   // they are those of an earlier read, and what came since is missing
}

func (t glThread) comments() []inbox.Event {
	return slices.DeleteFunc(slices.Clone(t.events), func(e inbox.Event) bool { return e.Kind != saidComment })
}

func (t glThread) texts() []inbox.Post {
	comments := t.comments()
	res := append(make([]inbox.Post, 0, 1+len(comments)), inbox.Post{
		Author: t.issue.Author.Username,
		At:     t.issue.CreatedAt,
		Body:   t.issue.Description,
	})
	for _, one := range comments {
		res = append(res, inbox.Post{Author: one.Author, At: one.At, Body: one.Body})
	}
	return res
}

// lab reads one GitLab: the open issues assigned to the user, wherever they are.
type lab struct {
	run   Runner
	items *items
	host  string
	bench bench
	judge *judge // once the login is known
	// pictures of the issues, kept since the host shows them only to a login
	uploads uploads
	folder  func(project string) string // where work on an issue of a project starts
}

// check reads what changed on the issues and keeps them.
func (l *lab) check(ctx context.Context) error {
	began := now()
	viewer, threads, err := l.threads(ctx)
	if err != nil {
		return err
	}
	refs := references(threads, l.host)
	found := make([]entry, len(threads))
	err = parallel.Do(ctx, len(threads), glabReaders, func(ctx context.Context, n int) (err error) {
		found[n], err = l.item(ctx, threads[n], refs[n], viewer)
		return err
	})
	if err != nil {
		return err
	}
	var unread []entry
	for n, one := range found {
		if threads[n].failed {
			unread = append(unread, one)
		}
	}
	return l.items.replace(ctx, report{Forge: GitLab, Repo: l.host, ReadAt: began}, found, unread)
}

// threads are the issues with what was said on them, and the login of the user, for which it makes the judge.
func (l *lab) threads(ctx context.Context) (viewer string, res []glThread, err error) {
	if viewer, err = l.viewer(ctx); err != nil {
		return "", nil, err
	}
	if l.judge, err = l.bench.judge(l.bench.set.closed(l.bench.set.JudgeGitLab), GitLab, viewer); err != nil {
		return "", nil, err
	}
	issues, err := pages[glIssue](ctx, l, "issues?scope=assigned_to_me&state=opened")
	if err != nil {
		return "", nil, err
	}
	res = make([]glThread, len(issues))
	err = parallel.Do(ctx, len(issues), glabReaders, func(ctx context.Context, n int) (err error) {
		res[n], err = l.thread(ctx, issues[n])
		return err
	})
	return viewer, res, err
}

func (l *lab) viewer(ctx context.Context) (string, error) {
	var user glUser
	data, err := l.api(ctx, "user")
	if err != nil {
		return "", err
	}
	if json.Unmarshal(data, &user) != nil || user.Username == "" {
		return "", errGitLab
	}
	return user.Username, nil
}

// api calls the API of the host; without --hostname glab would take that of the current folder.
func (l *lab) api(ctx context.Context, path string) ([]byte, error) {
	out, err := l.run.Run(ctx, proc.Command{
		Args:  []string{"glab", "api", "--hostname", l.host, path},
		Limit: glabLimit,
	})
	if err != nil {
		return nil, told(l.host+": "+path, err, errGitLab)
	}
	return out, nil
}

// pages reads every page of a list.
func pages[T any](ctx context.Context, l *lab, path string) ([]T, error) {
	sign := "?"
	if strings.Contains(path, "?") {
		sign = "&"
	}
	res := []T{}
	for page := 1; ; page++ {
		data, err := l.api(ctx, fmt.Sprintf("%s%sper_page=%d&page=%d", path, sign, pageSize, page))
		if err != nil {
			return nil, err
		}
		var chunk []T
		if err = json.Unmarshal(data, &chunk); err != nil {
			log.Printf("[WARN] %s: %s: no list", l.host, path)
			return nil, errGitLab
		}
		res = append(res, chunk...)
		if len(chunk) < pageSize {
			return res, nil
		}
	}
}

func (l *lab) key(issue glIssue) string {
	return entry{Host: l.host, Repo: issue.project(), Kind: kindIssue, Number: issue.IID}.key()
}

// thread is what was said on an issue, read again when the issue changed.
func (l *lab) thread(ctx context.Context, issue glIssue) (glThread, error) {
	kept, until, err := l.items.thread(ctx, l.key(issue))
	if err != nil {
		return glThread{}, err
	}
	if until == issue.UpdatedAt {
		return glThread{issue: issue, events: kept, until: until}, nil
	}
	events, err := l.events(ctx, issue)
	if ctx.Err() != nil {
		return glThread{}, fmt.Errorf("read a thread: %w", ctx.Err())
	}
	if err != nil {
		return glThread{
			issue:  issue,
			events: kept,
			until:  until,
			failed: true,
		}, nil //nolint:nilerr // the item says that it could not be read
	}
	return glThread{
		issue:  issue,
		events: events,
		until:  issue.UpdatedAt,
	}, l.items.keepThread(ctx, l.key(issue), issue.UpdatedAt, events)
}

// events are the notes and the changes of labels as one list by time.
func (l *lab) events(ctx context.Context, issue glIssue) ([]inbox.Event, error) {
	type note struct {
		Body      string `json:"body"`
		Author    glUser `json:"author"`
		CreatedAt string `json:"created_at"`
		System    bool   `json:"system"`
	}
	type labeled struct {
		User      glUser `json:"user"`
		CreatedAt string `json:"created_at"`
		Action    string `json:"action"`
		Label     *struct {
			Name string `json:"name"`
		} `json:"label"`
	}
	path := fmt.Sprintf("projects/%d/issues/%d", issue.ProjectID, issue.IID)
	notes, err := pages[note](ctx, l, path+"/notes?sort=asc")
	if err != nil {
		return nil, err
	}
	labels, err := pages[labeled](ctx, l, path+"/resource_label_events")
	if err != nil {
		return nil, err
	}
	res := make([]inbox.Event, 0, len(notes)+len(labels))
	for _, one := range notes {
		own := inbox.Event{Kind: saidComment, Author: one.Author.Username, At: one.CreatedAt, Body: one.Body}
		if one.System {
			text := []rune(one.Body)
			own.Kind, own.Body = "system", string(text[:min(systemBytes, len(text))])
		}
		res = append(res, own)
	}
	for _, one := range labels {
		// a label that was deleted has no name any more
		if one.Label != nil {
			res = append(res, inbox.Event{
				Kind:   "label",
				Author: one.User.Username,
				At:     one.CreatedAt,
				Body:   one.Action + " label " + one.Label.Name,
			})
		}
	}
	slices.SortStableFunc(res, func(a, b inbox.Event) int { return byStamp(a.At, b.At) })
	return res, nil
}

// byStamp orders times as GitLab writes them. Their offset moves with daylight saving, so as texts they would be in
// another order.
func byStamp(a, b string) int { return cmp.Compare(seconds(a), seconds(b)) }

// item is an issue as the page shows it. One that could not be read or judged needs the user, with the reason.
func (l *lab) item(ctx context.Context, t glThread, refs []inbox.Reference, viewer string) (entry, error) {
	issue := t.issue
	for i := range refs {
		refs[i].IsViewer = refs[i].Author == viewer
	}
	events := slices.Clone(t.events)
	for i := range events {
		events[i].IsViewer = events[i].Author == viewer
	}
	res := entry{
		Forge:   GitLab,
		Host:    l.host,
		Repo:    issue.project(),
		Kind:    kindIssue,
		Number:  issue.IID,
		Cwd:     l.folder(issue.project()),
		Title:   issue.Title,
		URL:     issue.url(l.host),
		Author:  issue.Author.Username,
		Section: sectionNeeds,
		Reason:  errThread.Error(),
	}
	if !t.failed {
		said, reason, err := l.judged(ctx, t, refs, viewer)
		if err != nil {
			return entry{}, err
		}
		res.Section, res.Reason, res.More, res.Action, res.Owes = said.section(), reason, said.Summary, said.Action, said.Owes
	}

	res.At = seconds(issue.CreatedAt)
	texts := []string{issue.Description}
	for _, one := range t.comments() {
		res.At = max(res.At, seconds(one.At))
		texts = append(texts, one.Body)
	}
	for _, one := range refs {
		res.At = max(res.At, seconds(one.At))
	}
	var err error
	if res.Changed, err = l.version(ctx, res, t, refs); err != nil {
		return entry{}, err
	}
	own := issue.Author.Username
	thread, threadErr := json.Marshal(inbox.Thread{
		Opening:    inbox.Post{Author: own, At: issue.CreatedAt, Body: issue.Description, IsViewer: own == viewer},
		Events:     events,
		References: refs,
	})
	copies, copiesErr := json.Marshal(l.uploads.fetch(ctx, texts, l.host, issue.ProjectID, l.api))
	if err = cmp.Or(threadErr, copiesErr); err != nil {
		return entry{}, fmt.Errorf("keep an issue: %w", err)
	}
	res.Thread, res.Uploads = string(thread), string(copies)
	return res, nil
}

// version is when an issue changed last. GitLab leaves the time of one as it is when another issue names it, so that
// counts here. It waits for the thread of the issue itself, or a comment that is still missing there would come in as
// read. The version the item had counts too, or it would be new again once that other issue is closed.
func (l *lab) version(ctx context.Context, item entry, t glThread, refs []inbox.Reference) (string, error) {
	if t.until == "" {
		return "", nil
	}
	had, err := l.items.changed(ctx, item)
	if err != nil {
		return "", err
	}
	stamps := []string{t.until, had}
	if !t.failed {
		for _, one := range refs {
			stamps = append(stamps, one.At)
		}
	}
	return slices.MaxFunc(stamps, byStamp), nil
}

// text is an issue as its judge gets it.
func (t glThread) text(refs []inbox.Reference, viewer string) ticketText {
	issue := t.issue
	text := ticketText{
		Login:       viewer,
		Ref:         issue.References.Full,
		Title:       issue.Title,
		Author:      issue.Author.Username,
		Labels:      append([]string{}, issue.Labels...),
		Created:     issue.CreatedAt,
		Assignees:   []string{},
		Description: issue.Description,
		Events:      []ticketEntry{},
		References:  []ticketEntry{},
	}
	for _, one := range issue.Assignees {
		text.Assignees = append(text.Assignees, one.Username)
	}
	for _, one := range t.events {
		text.Events = append(text.Events, ticketEntry{At: one.At, Author: one.Author, Kind: one.Kind, Body: one.Body})
	}
	for _, one := range refs {
		text.References = append(text.References, ticketEntry{
			Source: one.Source,
			At:     one.At,
			Author: one.Author,
			Body:   one.Body,
		})
	}
	return text
}

// judged is what the judge says of an issue, and the line for its row.
func (l *lab) judged(ctx context.Context, t glThread, refs []inbox.Reference, viewer string) (said ticket, reason string, err error) {
	text := t.text(refs, viewer)
	if l.judge.model == nil {
		said = text.ruled()
		return said, said.Next, nil
	}
	res, err := l.judge.assess(ctx, l.key(t.issue), text, validTicket)
	if err != nil {
		return ticket{}, "", err
	}
	if res.JSON != nil {
		if err := unmarshal(res.JSON, &said); err != nil {
			return ticket{}, "", err
		}
	}
	reason = cmp.Or(said.Next, "Nothing is open")
	if res.Failed == nil {
		return said, reason, nil
	}
	// an earlier answer does not know what was written since, so the issue needs the user
	if !res.Same {
		said.Action = actUnknown
	}
	failure := shown(res.Failed, errJudge)
	if res.JSON == nil {
		return ticket{Action: actUnknown}, failure, nil
	}
	return said, failure + ". Before: " + reason, nil
}

// Name is the host.
func (l *lab) Name() string { return l.host }

// Rows is a whole list of the host as it came.
func (l *lab) Rows(ctx context.Context, path string) ([]json.RawMessage, error) {
	return pages[json.RawMessage](ctx, l, path)
}
