package forge

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	errNoLink   = shownError("That is no link of a PR, an issue or a discussion")
	errNoHost   = shownError("It is at no host of the lists. The setting gitlab-hosts names those that run GitLab")
	errMerge    = shownError("The list of GitLab has only issues")
	errNotOpen  = shownError("It is not open there, so no check looks at it")
	errNotYours = shownError("It is no open issue that is assigned to you, so no check looks at it")
)

// Trial is what a check would say of one item.
type Trial struct {
	Judge   string // "" when the item is clear without one
	Needs   bool   // it needs the user
	Waiting bool   // it waits for others
	Reason  string
	More    string // the next step
}

// Try reads one item by its link and has it judged as a check does. It keeps nothing of that.
func Try(ctx context.Context, opts Options, link string) (Trial, error) {
	at := itemLink.FindStringSubmatch(link)
	if len(at) == 0 || !strings.HasPrefix(link, at[0]) {
		return Trial{}, errNoLink
	}
	host, repo, kind := at[1], at[2], at[3]
	number, err := strconv.Atoi(at[4])
	forge := opts.Settings.Hosts.forge(host)
	switch {
	case err != nil || number == 0 || forge == GitHub && !isRepo(repo):
		return Trial{}, errNoLink
	case forge == "":
		return Trial{}, errNoHost
	case forge == GitLab && slices.Contains(merges, kind):
		return Trial{}, errMerge
	}
	// a check works with a list, and this one goes again with its folder
	folder, err := os.MkdirTemp("", "agterm-hub-trial-")
	if err != nil {
		return Trial{}, fmt.Errorf("make a folder for the trial: %w", err)
	}
	defer func() { _ = os.RemoveAll(folder) }()
	db, err := openItems(ctx, filepath.Join(folder, "items.db"))
	if err != nil {
		return Trial{}, err
	}
	defer func() { _ = db.Close() }()
	seats := bench{
		items:  db,
		client: opts.Client,
		text:   opts.Text,
		set:    opts.Settings,
		agents: make(chan struct{}, 1),
		jevs:   make(chan struct{}, 1),
	}
	var res Trial
	if forge == GitHub {
		res, err = (&gitHub{run: opts.Run, items: db, repos: []string{repo}, bench: seats}).try(ctx, repo, number)
	} else {
		res, err = (&lab{run: opts.Run, items: db, host: host, bench: seats}).try(ctx, repo, number)
	}
	res.Reason, res.More = plain(res.Reason), plain(res.More)
	return res, err
}

func (g *gitHub) try(ctx context.Context, repo string, number int) (Trial, error) {
	found, err := g.inventory(ctx)
	if err != nil {
		return Trial{}, err
	}
	one, ok := found[repo]
	if !ok {
		return Trial{}, errNothing
	}
	if err = g.appoint(); err != nil {
		return Trial{}, err
	}
	h := hub{run: g.run, repo: one.Name, viewer: g.login, issues: one.HasIssues, only: number}
	open, err := h.open(ctx)
	if err != nil {
		return Trial{}, told(one.Name, err, errRepo)
	}
	there := slices.IndexFunc(open, func(i item) bool { return i.Number == number })
	if there < 0 {
		return Trial{}, errNotOpen
	}
	places := classify(open, one.Name, g.login)
	at := slices.IndexFunc(places, func(p place) bool { return p.Number == number })
	if at < 0 && open[there].Kind == kindPR {
		return Trial{Reason: "It is a draft of yours"}, nil
	}
	if at < 0 {
		return Trial{Reason: "Nobody wrote there after you"}, nil
	}
	said, failures, err := g.weighed(ctx, h, one, places, open)
	if err != nil {
		return Trial{}, told(one.Name, err, errRepo)
	}
	if len(failures) > 0 {
		return Trial{}, shownError(shown(failures[0], errJudge))
	}
	own := said[places[at].key()]
	row, dropped := places[at].row(own)
	res := Trial{
		Needs:   row.Section == sectionNeeds,
		Waiting: row.Section == sectionWaiting,
		Reason:  row.Reason,
		More:    row.More,
	}
	if own != nil {
		res.Judge = g.judge(one).name
	}
	if dropped {
		res.Reason = own.Reason
	}
	return res, nil
}

func (l *lab) try(ctx context.Context, project string, number int) (Trial, error) {
	viewer, threads, err := l.threads(ctx)
	if err != nil {
		return Trial{}, err
	}
	at := slices.IndexFunc(threads, func(t glThread) bool { return t.issue.IID == number && strings.EqualFold(t.issue.project(), project) })
	if at < 0 {
		return Trial{}, errNotYours
	}
	if threads[at].failed {
		return Trial{}, errThread
	}
	text := threads[at].text(references(threads, l.host)[at], viewer)
	said := text.ruled()
	if l.judge.model != nil {
		res, err := l.judge.assess(ctx, l.key(threads[at].issue), text, validTicket)
		if err != nil {
			return Trial{}, err
		}
		if res.Failed != nil {
			return Trial{}, shownError(shown(res.Failed, errJudge))
		}
		said = ticket{}
		if err = unmarshal(res.JSON, &said); err != nil {
			return Trial{}, err
		}
	}
	return Trial{
		Judge:   l.judge.name,
		Needs:   said.section() == sectionNeeds,
		Waiting: said.Action == actWaiting,
		Reason:  cmp.Or(said.Next, "Nothing is open"),
		More:    said.Summary,
	}, nil
}

// plain is a text without what a terminal would follow, since the words can come from a stranger.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, text)
}
