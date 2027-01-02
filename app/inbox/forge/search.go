package forge

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	log "github.com/go-pkgz/lgr"
)

const (
	searchDepth = 5 // levels below a folder of the settings
	searchLimit = 10 * time.Second
)

// search finds the checkouts in the folders of the settings, so that an item can be worked on with no session open near
// its checkout.
func (m *Manager) search(ctx context.Context) {
	m.mu.Lock()
	folders, home := m.set.CheckoutFolders, m.set.Home
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, searchLimit)
	defer cancel()
	var res, tops []string
	strange := map[string]int{}
	for _, name := range folders {
		folder, err := filepath.EvalSymlinks(homed(name, home))
		if err != nil {
			log.Printf("[WARN] no checkouts are looked for: %v", err)
			continue
		}
		if holdsHome(folder, home) {
			log.Printf("[WARN] no checkouts are looked for in %s, since macOS asks for a permission for much of what is there", folder)
			continue
		}
		found := checkoutsIn(ctx, folder)
		slices.SortStableFunc(found, func(a, b string) int { return cmp.Compare(len(a), len(b)) })
		for _, checkout := range found {
			// a home folder can have the name of an owner too
			rel, _ := filepath.Rel(filepath.Dir(folder), checkout)
			strange[checkout] = strangeness(rel, m.Address(ctx, checkout))
		}
		res, tops = append(res, found...), append(tops, folder)
	}
	slices.SortStableFunc(res, func(a, b string) int { return cmp.Compare(strange[a], strange[b]) })
	// a search that was cut short would take items their checkout
	if ctx.Err() != nil {
		log.Printf("[WARN] the search for checkouts in %s was not finished: %v", strings.Join(folders, ", "), ctx.Err())
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.searched, m.tops = res, tops
}

// strangeness is how little the place of a checkout says of its address. Of several copies of a repo the one to work in is
// in a folder with the name of its owner, or has at least its own name, while old ones and those for a try have another.
func strangeness(checkout, address string) int {
	parts := strings.Split(strings.ToLower(address), "/")
	folders := strings.Split(strings.ToLower(checkout), string(filepath.Separator))
	res := 0
	if len(parts) < 3 || !slices.Contains(folders[:len(folders)-1], parts[1]) {
		res += 2
	}
	if folders[len(folders)-1] != parts[len(parts)-1] {
		res++
	}
	return res
}

// checkoutsIn are the checkouts below a folder, and the folder itself when it is one. It looks into no other, since a
// worktree in it has the same origin, and passes by hidden folders and what cannot be read.
func checkoutsIn(ctx context.Context, folder string) []string {
	var res []string
	_ = filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return fs.SkipAll
		case err != nil:
			return fs.SkipDir
		case !d.IsDir():
			return nil
		case path != folder && strings.HasPrefix(d.Name(), "."):
			return fs.SkipDir
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			res = append(res, path)
			if path != folder {
				return fs.SkipDir
			}
		}
		if rel, _ := filepath.Rel(folder, path); strings.Count(rel, string(filepath.Separator)) >= searchDepth-1 {
			return fs.SkipDir
		}
		return nil
	})
	return res
}

// holdsHome is whether a folder is the home folder or one above it.
func holdsHome(folder, home string) bool {
	if at, err := filepath.EvalSymlinks(home); err == nil {
		home = at
	}
	return inside(folder, home)
}

// inside is whether a path is a folder or below it.
func inside(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}
