package hub

import (
	"context"
	"slices"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/inbox/forge"
)

// NoLists are the forges a window has no tab for, though a project in it or the settings call for one.
func NoLists(ctx context.Context, p Params, app *agterm.Client, window string) []forge.Gap {
	set := p.Config.Settings()
	var folders []string
	// without agterm, or outside of it, there are still the repos of the settings
	tree, _ := app.Tree(ctx, window)
	for _, s := range tree.Sessions() {
		if s.TopLevel() && !slices.Contains(set.SkipWorkspaces, s.Workspace) {
			folders = append(folders, s.Cwd)
		}
	}
	return forge.Missing(ctx, p.Run, p.forgeSettings(), folders)
}
