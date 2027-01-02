package forge

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/proc"
)

const gitLimit = 20 * time.Second

// originParts takes the address of a remote apart into its host, which is the first or the second group, and the path:
// https://user@example.com:8443/owner/app.git, git@example.com:owner/app or example.com/owner/app.
var originParts = regexp.MustCompile(`^(?:\w+://(?:[^@/]+@)?([^/:]+)(?::\d+)?/|(?:[^@/]+@)?([^/:]+)[:/])(.+?)(?:\.git)?/?$`)

// Address is an origin without its protocol, user, port and ending, as github.com/owner/app.
func Address(origin string) string {
	return originParts.ReplaceAllString(origin, "$1$2/$3")
}

// Origin is the Address of the checkout that holds a folder, for one look without a Manager.
func Origin(ctx context.Context, run Runner, folder string) string {
	checkout := Checkout(folder)
	if checkout == "" {
		return ""
	}
	return Address(origin(ctx, run, checkout))
}

// Checkout is the main checkout that holds a folder, also from one of its worktrees, and "" outside of git and for "".
func Checkout(folder string) string {
	if folder == "" {
		return ""
	}
	for at := filepath.Clean(folder); ; at = filepath.Dir(at) {
		git := filepath.Join(at, ".git")
		if info, err := os.Stat(git); err == nil {
			if info.IsDir() {
				return at
			}
			return linked(at, git)
		}
		if at == filepath.Dir(at) {
			return ""
		}
	}
}

// linked is the checkout behind a .git that is a file: the main one for a worktree, while a submodule is one of its own.
func linked(at, git string) string {
	data, err := os.ReadFile(git) //nolint:gosec // a checkout of the user
	if err != nil {
		return at
	}
	link := strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir:"))
	if !filepath.IsAbs(link) {
		link = filepath.Join(at, link)
	}
	trees := filepath.Dir(filepath.Clean(link))
	if filepath.Base(trees) == "worktrees" && filepath.Base(filepath.Dir(trees)) == ".git" {
		return filepath.Dir(filepath.Dir(trees))
	}
	return at
}

// origin is the address of a checkout's origin as git has it, "" when it has none or cannot be read.
func origin(ctx context.Context, run Runner, checkout string) string {
	data, err := os.ReadFile(filepath.Join(checkout, ".git", "config")) //nolint:gosec // a checkout of the user
	if err != nil {
		// .git is a file in a worktree and in a submodule
		out, runErr := run.Run(ctx, proc.Command{
			Args:  []string{"git", "-C", checkout, "config", "--get", "remote.origin.url"},
			Limit: gitLimit,
		})
		if runErr != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	lines := strings.Split(string(data), "\n")
	start := slices.IndexFunc(lines, func(line string) bool { return strings.TrimSpace(line) == `[remote "origin"]` })
	if start < 0 {
		return ""
	}
	for _, line := range lines[start+1:] {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			return ""
		}
		if name, value, ok := strings.Cut(line, "="); ok && strings.TrimSpace(name) == "url" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
