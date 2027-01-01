package sessions

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/umputun/agterm-hub/app/agterm"
)

// revmuxPage is the address of a page of revmux, which is known without the id it was opened with.
var revmuxPage = regexp.MustCompile(`^http://127\.0\.0\.1:\d{1,5}/[A-Z2-7]{26}/$`)

// revmuxSize is the most of the hub a page of revmux takes, in percent.
const revmuxSize = 85

// OpenView opens a web page, a file, a folder or a session over the page of the hub, in place of the last one. Its size is
// a setting, with a limit for a page of revmux, and its place always the same, whatever the caller says.
func (c *Center) OpenView(ctx context.Context, o agterm.Overlay) error {
	if err := c.viewing.enter(ctx); err != nil {
		return err
	}
	defer c.viewing.leave()
	node, ok, err := c.w.find(ctx, c.hub.Session)
	if err != nil {
		return err
	}
	if !ok {
		return errClosed
	}
	err = c.closeView(ctx, node)
	if err != nil {
		return err
	}
	o.Window, o.Session, o.Pane = c.w.window, c.hub.Session, agterm.Whole
	o.SizePercent = c.sessions.p.Settings().PanelSize
	if revmuxPage.MatchString(o.URL) {
		o.SizePercent = min(o.SizePercent, revmuxSize)
	}
	id, err := c.w.OpenOverlay(ctx, o)
	if err != nil {
		return fmt.Errorf("open it over the page: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.viewed = id
	return nil
}

// CloseView closes what OpenView left over the page, which can be out of sight. A file the user opened there himself
// stays. A page of revmux is known by its address too, as one of an earlier server. A session in a panel is closed whoever
// opened it: agterm gives no id to know it by.
func (c *Center) CloseView(ctx context.Context, node agterm.Session) error {
	if err := c.viewing.enter(ctx); err != nil {
		return err
	}
	defer c.viewing.leave()
	return c.closeView(ctx, node)
}

func (c *Center) closeView(ctx context.Context, node agterm.Session) error {
	c.mu.Lock()
	viewed := c.viewed
	c.mu.Unlock()
	ours := func(p agterm.Page) bool {
		return p.Pane == agterm.Whole && (viewed != "" && p.ID == viewed || revmuxPage.MatchString(p.URL))
	}
	if node.InPanel() == "" && !slices.ContainsFunc(node.Pages, ours) {
		return nil
	}
	if err := c.w.CloseOverlay(ctx, c.w.window, node.ID, agterm.Whole); err != nil {
		return fmt.Errorf("close the last view: %w", err)
	}
	return nil
}
