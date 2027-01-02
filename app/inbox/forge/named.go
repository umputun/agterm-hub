package forge

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const githubHost = "github.com"

// kinds of an item
const (
	kindPR         = "pr"
	kindIssue      = "issue"
	kindDiscussion = "discussion"
)

// merges are the names a pull or merge request goes by in a title and in a link.
var merges = []string{kindPR, "mr", "pull request", "merge request", "merge_requests"}

var (
	// itemWords is an item named by kind and number, such as "PR #12" or "app issue 12", with the word before it, which can be
	// the name of its repo.
	itemWords = regexp.MustCompile(`(?i)(?:([\p{L}\p{N}_.-]+) )?\b(PR|MR|pull request|merge request|issue|discussion|ticket) #?(\d+)`)
	// linkWord is a whole word with a link to an item in it, with any brackets and dots around.
	linkWord = regexp.MustCompile(`\S*` + itemLink.String() + `\S*`)
	// itemLink is the address of an item: its host, the path of its repo, its kind and its number. GitLab has /-/ before
	// the kind.
	itemLink = regexp.MustCompile(`https://([\w.-]+)/([\w./-]+?)/(?:-/)?(pulls?|merge_requests|issues|work_items|discussions)/(\d+)\b`)
)

// Named is a PR, issue or discussion a title names.
type Named struct {
	Project string // the checkout it is about
	Repo    string // the address of the repo when a link named it, else empty for that of the project
	Kind    string // the word of the title, in lowercase
	Number  string
}

// Titled is a task whose title can name items.
type Titled struct {
	Title, Words string // Words is what the user typed in it
	Project      string
	Home         string // the home folder of the user
}

// Hosts are the hosts beside github.com that a forge is known at.
type Hosts struct {
	GitLab []string
	Gitea  []string
}

// Ref names an item alike wherever it is from; address is that of its repo.
func (h Hosts) Ref(address, kind, number string) string {
	host, _, _ := strings.Cut(address, "/")
	sign := "#"
	if h.apart(host, kind) {
		sign = "!"
	}
	return strings.ToLower(address + sign + number)
}

// Refs are the items a text links to, each as Ref names it.
func (h Hosts) Refs(words string) []string {
	links := itemLink.FindAllStringSubmatch(words, -1)
	res := make([]string, 0, len(links))
	for _, link := range links {
		res = append(res, h.Ref(link[1]+"/"+link[2], link[3], link[4]))
	}
	return res
}

// WithoutLinks is a text without the links to items in it.
func WithoutLinks(text string) string { return linkWord.ReplaceAllString(text, " ") }

// Link is where an item of a repo is read, "" for a repo without an address.
func (h Hosts) Link(address, kind, number string) string {
	host, repo, _ := strings.Cut(address, "/")
	if repo == "" {
		return ""
	}
	merge := slices.Contains(merges, kind)
	part := "-/issues"
	switch {
	case host == githubHost && merge:
		part = "pull"
	case host == githubHost && kind == kindDiscussion:
		part = "discussions"
	case host == githubHost:
		part = "issues"
	case slices.Contains(h.Gitea, host) && merge:
		part = "pulls"
	case slices.Contains(h.Gitea, host):
		part = "issues"
	case merge:
		part = "-/merge_requests"
	}
	return fmt.Sprintf("https://%s/%s/%s", address, part, number)
}

// LinksTo are the repos of the links to an item of that kind and number in a text.
func (h Hosts) LinksTo(words, kind, number string) []string {
	links := itemLink.FindAllStringSubmatch(words, -1)
	res := make([]string, 0, len(links))
	for _, link := range links {
		if link[4] == number && h.apart(link[1], link[3]) == h.apart(link[1], kind) {
			res = append(res, link[1]+"/"+link[2])
		}
	}
	return res
}

// Named are the items the title of a task names. The last link with the number in its words can name another repo. Those
// followed by a colon say already what they are about and come with all alone.
func (h Hosts) Named(t Titled, all bool) []Named {
	res := []Named{}
	for _, at := range itemWords.FindAllStringSubmatchIndex(t.Title, -1) {
		if !all && strings.Contains(t.Title[at[1]:], ":") {
			continue
		}
		one := Named{Project: t.Project, Kind: strings.ToLower(t.Title[at[4]:at[5]]), Number: t.Title[at[6]:at[7]]}
		if at[2] >= 0 {
			one.Project = t.beside(t.Title[at[2]:at[3]])
		}
		if links := h.LinksTo(t.Words, one.Kind, one.Number); len(links) > 0 {
			one.Repo = links[len(links)-1]
		}
		res = append(res, one)
	}
	return res
}

// beside is the checkout of that name in the folder of the project, else the project.
func (t Titled) beside(name string) string {
	folder := filepath.Dir(t.Project)
	// a look into a folder of the home folder, such as ~/Desktop, can raise a prompt of macOS
	if t.Home == "" || folder == filepath.Clean(t.Home) {
		return t.Project
	}
	if _, err := os.Stat(filepath.Join(folder, name, ".git")); err != nil {
		return t.Project
	}
	return filepath.Join(folder, name)
}

// apart is whether a forge counts this kind of item by itself, as GitLab does merge requests, so that an issue can have
// the same number.
func (h Hosts) apart(host, kind string) bool {
	return host != githubHost && !slices.Contains(h.Gitea, host) && slices.Contains(merges, kind)
}

// forge is the one whose list has the items of a host, "" for a host with none.
func (h Hosts) forge(host string) string {
	if host == githubHost {
		return GitHub
	}
	if slices.Contains(h.GitLab, host) {
		return GitLab
	}
	return ""
}

// Merges tells whether it is a pull or merge request.
func (n Named) Merges() bool { return slices.Contains(merges, n.Kind) }
