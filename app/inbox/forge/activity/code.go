package activity

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/proc"
)

const (
	codeAgain = 5 * time.Minute
	gitLimit  = 20 * time.Second
)

var mainBranches = []string{"refs/remotes/origin/master", "refs/remotes/origin/main", "refs/heads/master", "refs/heads/main"}

// notCode is what nobody wrote by hand and would hide the rest.
var notCode = []string{
	"vendor/**", "node_modules/**", "go.sum", "*.lock", "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "Package.resolved",
}

// Day is what the code changes are asked for: a day from its start to its end, the projects, and when the newest result
// of it came, since a later one has them counted again at once.
type Day struct {
	Start, End float64
	Projects   []string
	Newest     float64
}

func (d Day) equal(o Day) bool {
	return d.Start == o.Start && d.End == o.End && d.Newest == o.Newest && slices.Equal(d.Projects, o.Projects)
}

// Code is how much changed on the main branch of a project on one day, whoever changed it.
type Code struct {
	Project string `json:"project"`
	Commits int    `json:"commits"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// Changes counts what changed in the code on the day a window shows, as the checkouts have it: nothing is fetched.
type Changes struct {
	Run      Runner
	Checkout func(folder string) string // the one that holds a folder, "" for none
	Now      func() time.Time

	mu      sync.Mutex
	rows    []Code
	counted Day // the one the rows are of
	wanted  *Day
	asked   Day
	again   time.Time
	reading bool
}

// Of are the rows of a day, none until it was counted, and whether a count of exactly this is still to come.
func (c *Changes) Of(day Day) (rows []Code, due bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wanted = &day
	rows = []Code{}
	if c.counted.Start == day.Start && c.counted.End == day.End {
		rows = append(rows, c.rows...)
	}
	return rows, c.reading || !c.asked.equal(day)
}

// Due is the day to count now, if there is one. The count has to end with Keep.
func (c *Changes) Due() (Day, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	wanted := c.wanted
	if c.reading || wanted == nil {
		return Day{}, false
	}
	c.wanted = nil
	if c.asked.equal(*wanted) && c.Now().Before(c.again) {
		return Day{}, false
	}
	c.asked, c.again, c.reading = *wanted, c.Now().Add(codeAgain), true
	return *wanted, true
}

// Keep takes the rows of the day that Due gave.
func (c *Changes) Keep(day Day, rows []Code) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows, c.counted, c.reading = rows, day, false
}

// Read counts the changes of a day. A project that cannot be read is left out.
func (c *Changes) Read(ctx context.Context, day Day) []Code {
	var rows []Code
	seen := map[string]bool{}
	for _, project := range day.Projects {
		// two projects can be folders of one checkout
		folder := c.Checkout(project)
		if folder == "" || seen[folder] {
			continue
		}
		row, err := c.count(ctx, folder, day)
		if err != nil {
			log.Printf("[WARN] no changes of %s: %s", project, proc.Tail(err))
			continue
		}
		seen[folder] = true
		row.Project = project
		rows = append(rows, row)
	}
	return rows
}

// count is the commits on a checkout's main branch, a merge as one, and the lines they added and removed.
func (c *Changes) count(ctx context.Context, folder string, day Day) (Code, error) {
	// of the remote and the local one, since either can be behind
	found, err := c.git(ctx, folder, append([]string{"for-each-ref", "--format=%(refname)"}, mainBranches...)...)
	if err != nil {
		return Code{}, err
	}
	branches := strings.Fields(found)
	if len(branches) == 0 {
		return Code{}, nil
	}
	// both ends count for git
	args := []string{"log", "--first-parent", "--diff-merges=first-parent", "-M", "--numstat", "--no-ext-diff", "--no-textconv", "--format=tformat:commit",
		"--since=" + strconv.Itoa(int(day.Start)), "--until=" + strconv.Itoa(int(day.End)-1)}
	args = append(append(args, branches...), "--", ".")
	for _, path := range notCode {
		args = append(args, ":(exclude,glob)**/"+path)
	}
	out, err := c.git(ctx, folder, args...)
	if err != nil {
		return Code{}, err
	}
	var res Code
	for line := range strings.Lines(out) {
		parts := strings.Split(strings.TrimRight(line, "\n"), "\t")
		if len(parts) == 1 && parts[0] == "commit" {
			res.Commits++
		}
		if len(parts) < 3 {
			continue
		}
		// a binary file has no numbers
		added, addErr := strconv.Atoi(parts[0])
		removed, remErr := strconv.Atoi(parts[1])
		if addErr == nil && remErr == nil {
			res.Added += added
			res.Removed += removed
		}
	}
	return res, nil
}

func (c *Changes) git(ctx context.Context, folder string, args ...string) (string, error) {
	out, err := c.Run.Run(ctx, proc.Command{Args: append([]string{"git", "-C", folder}, args...), Limit: gitLimit})
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}
