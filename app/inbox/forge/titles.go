package forge

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/proc"
)

const (
	titleLimit = 20 * time.Second
	// the first wait before an item is asked for again, doubled with each failure up to the longest
	titleAgain    = time.Minute
	titleAgainMax = time.Hour
	titleBytes    = 4 << 20
)

// titles are those of the items that tasks are named by, each read once from its forge. They are kept by item and not
// by task, so a task that is renamed or goes on never shows an old one.
type titles struct {
	run     Runner
	client  Doer
	hosts   func() Hosts
	address func(ctx context.Context, folder string) string
	now     func() time.Time

	mu     sync.Mutex
	known  map[Named]string
	wanted []Named // in the order they were asked for, so those of the current tasks are read first
	later  []Named // those of older tasks, read one at a time and only when no other is due
	wait   map[Named]time.Duration
	again  map[Named]time.Time
}

// of is the title of an item, "" until it was read.
func (t *titles) of(item Named, older bool) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	name, ok := t.known[item]
	list := &t.wanted
	if older {
		list = &t.later
	}
	if !ok && !slices.Contains(*list, item) {
		*list = append(*list, item)
	}
	return name
}

// due are the items to read now, out of those asked for since the last call.
func (t *titles) due() []Named {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	wait := func(item Named) bool {
		_, known := t.known[item]
		return known || now.Before(t.again[item])
	}
	wanted, later := slices.DeleteFunc(t.wanted, wait), slices.DeleteFunc(t.later, wait)
	t.wanted, t.later = nil, nil
	if len(wanted) == 0 {
		return later[:min(1, len(later))]
	}
	return wanted
}

func (t *titles) read(ctx context.Context, items []Named) {
	for _, item := range items {
		first := t.put(item)
		title, err := t.ask(ctx, item)
		if err != nil {
			// the row keeps its number. what the forge said stays out of the log, since a stranger can have written it
			if first {
				log.Printf("[WARN] no title for %s %s of %s: %v", item.Kind, item.Number, cmp.Or(item.Repo, item.Project), err)
			}
			continue
		}
		t.mu.Lock()
		t.known[item] = strings.Join(strings.Fields(title), " ")
		t.mu.Unlock()
	}
}

// put sets when an item is asked for again if this time fails, and tells if this is the first one.
func (t *titles) put(item Named) (first bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	last, ok := t.wait[item]
	t.wait[item] = min(max(2*last, titleAgain), titleAgainMax)
	t.again[item] = t.now().Add(t.wait[item])
	return !ok
}

func (t *titles) ask(ctx context.Context, item Named) (string, error) {
	address := item.Repo
	if address == "" {
		address = t.address(ctx, item.Project)
	}
	host, repo, _ := strings.Cut(address, "/")
	if repo == "" {
		return "", errors.New("its repo is not known")
	}
	hosts := t.hosts()
	merge := slices.Contains(merges, item.Kind)
	switch {
	case (host == githubHost || slices.Contains(hosts.Gitea, host)) && !isRepo(repo):
		return "", errors.New("its repo cannot be one there")
	case host == githubHost:
		part := "issues"
		if item.Kind == kindDiscussion {
			part = "discussions"
		}
		return t.program(ctx, "gh", "api", fmt.Sprintf("repos/%s/%s/%s", repo, part, item.Number))
	case slices.Contains(hosts.Gitea, host):
		return t.gitea(ctx, host, fmt.Sprintf("repos/%s/issues/%s", repo, item.Number))
	case slices.Contains(hosts.GitLab, host):
		part := "issues"
		if merge {
			part = "merge_requests"
		}
		return t.program(ctx, "glab", "api", "--hostname", host, fmt.Sprintf("projects/%s/%s/%s", url.PathEscape(repo), part, item.Number))
	}
	// a link can name any site, and a request with the user's login must not go there
	return "", errors.New("no forge is known at its host")
}

func (t *titles) program(ctx context.Context, args ...string) (string, error) {
	out, err := t.run.Run(ctx, proc.Command{Args: args, Limit: titleLimit})
	if err != nil {
		return "", fmt.Errorf("ask %s: %w", args[0], err)
	}
	return titleIn(out)
}

// gitea reads an item with the login that tea has for its host, else without one, as everybody can see it.
func (t *titles) gitea(ctx context.Context, host, path string) (string, error) {
	if login := t.tea(ctx, host); login != "" {
		return t.program(ctx, "tea", "api", "--login="+login, path)
	}
	ctx, cancel := context.WithTimeout(ctx, titleLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/api/v1/"+path, http.NoBody)
	if err != nil {
		return "", errors.New("its address is no address")
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("ask its host: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("its host answered %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, titleBytes))
	if err != nil {
		return "", fmt.Errorf("read the answer of its host: %w", err)
	}
	return titleIn(data)
}

// tea is the name of its login for a host, "" for none and without the program. tea sends a request to the host of the
// login it is given, so one of another host must not be taken.
func (t *titles) tea(ctx context.Context, host string) string {
	out, err := t.run.Run(ctx, proc.Command{
		Args:  []string{"tea", "logins", "list", "--output", "json"},
		Limit: titleLimit,
	})
	if err != nil {
		return ""
	}
	var logins []struct{ Name, URL string }
	if err = json.Unmarshal(out, &logins); err != nil {
		return ""
	}
	for _, one := range logins {
		if at, err := url.Parse(one.URL); err == nil && strings.EqualFold(at.Hostname(), host) {
			return one.Name
		}
	}
	return ""
}

func titleIn(data []byte) (string, error) {
	var found struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(data, &found); err != nil || found.Title == "" {
		return "", errors.New("the answer has no title")
	}
	return found.Title, nil
}
