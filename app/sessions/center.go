package sessions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	hubName = "agterm-hub" // of the session with the page, and the title of what is told there
	// how agterm lists an overlay over all panes that is out of sight
	wholeHidden = "session"
)

var errClosed = errors.New("the session of the hub is closed")

// Center is the hub's own session in one window: the supervisor in its pane and the page over it.
type Center struct {
	sessions *Sessions
	w        site
	hub      store.Hub
	url      string

	showing   atomic.Bool // Show is at work
	replacing atomic.Bool // the supervisor is being started again without Show
	placing   gate        // for the one who puts the page there, so that the key and a launch at once open one
	viewing   gate        // for the one who opens or closes a view over the page

	mu       sync.Mutex // guards what follows, never held during a call
	stale    string     // address of the page of the server before this one, "" once that is closed
	viewed   string     // id of the last view that was opened over the page
	oldRules string     // why the supervisor still has the rules of its start, "" when it has the current ones
	lent     bool       // the page is on another device, where it does not open again once it ended there
	owed     bool       // the page comes as soon as nothing lies in its place, on whatever device leads the pane
}

// Center is the hub of a window. Stale is the address of the page an earlier server left there, "" for none.
func (s *Sessions) Center(h store.Hub, url, stale string) *Center {
	return &Center{
		w:        s.at(Place{Window: h.Window, Socket: h.Socket}),
		sessions: s,
		hub:      h,
		url:      url,
		stale:    stale,
		placing:  newGate(),
		viewing:  newGate(),
	}
}

// Showing tells whether Show is at work, which can take minutes when the agent asks whether to trust its folder.
func (c *Center) Showing() bool { return c.showing.Load() || c.replacing.Load() }

// OldRules is why the supervisor goes on with the rules it was started with although there are newer ones, "" otherwise.
func (c *Center) OldRules() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.oldRules
}

// Show puts the page over the session of the hub. Before that it starts the agent there when the pane is at a shell,
// or when that agent was started with another setup. It tells the user why it could not.
func (c *Center) Show(ctx context.Context) {
	if !c.showing.CompareAndSwap(false, true) {
		return
	}
	defer c.showing.Store(false)
	if err := c.place(ctx); err != nil {
		log.Printf("[WARN] show the page in window %s: %v", c.w.window, err)
		c.tell(ctx, err.Error())
	}
}

func (c *Center) tell(ctx context.Context, text string) {
	err := c.w.Notify(ctx, agterm.Notice{Window: c.w.window, Session: c.hub.Session, Title: hubName, Body: text})
	if err != nil {
		log.Printf("[WARN] tell the user: %v", err)
	}
}

func (c *Center) place(ctx context.Context) error {
	if err := c.placing.enter(ctx); err != nil {
		return err
	}
	defer c.placing.leave()
	// a new pane first reports neither a program nor a shell
	node, started, err := c.w.until(ctx, c.hub.Session, func(n agterm.Session) bool {
		return len(n.Program(agterm.Left)) > 0 || n.Shell(agterm.Left) != ""
	})
	if err != nil {
		return err
	}
	if !started {
		return fmt.Errorf("the terminal of the hub did not start within %.0f seconds. Open the hub again", paneWait.Seconds())
	}
	if _, err = c.closeStale(ctx, node); err != nil {
		return err
	}
	// without a setup the page alone opens, which says what is missing
	if (node.Shell(agterm.Left) != "" || c.outdated(node)) && c.sessions.p.Ready(ctx) {
		err = c.replace(ctx, node)
		if err != nil {
			return err
		}
	}
	// a restart took the page of the pane with it
	tree, err := c.w.Tree(ctx, c.w.window)
	if err != nil {
		return fmt.Errorf("read what is open in agterm: %w", err)
	}
	node, ok := tree.Session(c.hub.Session)
	if !ok {
		return errClosed
	}
	if err := c.clear(ctx, node); err != nil {
		return err
	}
	return c.uncover(ctx, tree, node)
}

// closeStale closes the page of the server before this one, and tells whether it was there.
func (c *Center) closeStale(ctx context.Context, node agterm.Session) (closed bool, err error) {
	c.mu.Lock()
	stale := c.stale
	c.mu.Unlock()
	if stale == "" {
		return false, nil
	}
	for _, p := range node.Pages {
		if p.URL != stale {
			continue
		}
		if err := c.w.CloseOverlay(ctx, c.w.window, node.ID, p.Pane); err != nil {
			return closed, fmt.Errorf("close the old page: %w", err)
		}
		closed = true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stale = ""
	return closed, nil
}

// clear takes away what keeps the left pane out of sight or without the keyboard.
func (c *Center) clear(ctx context.Context, node agterm.Session) error {
	if node.ScratchShown {
		if err := c.w.HideScratch(ctx, c.w.window, node.ID); err != nil {
			return fmt.Errorf("hide the scratch pane: %w", err)
		}
	}
	// with a panel over the session agterm takes the focus for one of the panel
	if node.HasSplit && !node.UnderPanel() {
		if err := c.w.FocusPane(ctx, c.w.window, node.ID, agterm.Left); err != nil {
			return fmt.Errorf("go to the left pane: %w", err)
		}
	}
	return nil
}

// uncover opens the page, or brings back what is out of sight.
func (c *Center) uncover(ctx context.Context, tree agterm.Tree, node agterm.Session) error {
	switch {
	case slices.ContainsFunc(node.Pages, c.own):
		if slices.Contains(node.HiddenOverlays, agterm.Left) {
			return c.unhide(ctx, agterm.Left)
		}
	case tree.ReviewOver(node.ID) != "":
		// it goes home by itself, and the page has to come then
		c.owe()
		if slices.Contains(node.HiddenOverlays, wholeHidden) {
			return c.unhide(ctx, agterm.Whole)
		}
	default:
		if err := c.CloseView(ctx, node); err != nil {
			return err
		}
		return c.openPage(ctx)
	}
	return nil
}

func (c *Center) unhide(ctx context.Context, pane string) error {
	if err := c.w.ShowOverlay(ctx, c.w.window, c.hub.Session, pane); err != nil {
		return fmt.Errorf("show the page again: %w", err)
	}
	return nil
}

func (c *Center) openPage(ctx context.Context) error {
	_, err := c.w.OpenOverlay(ctx, agterm.Overlay{
		Window:     c.w.window,
		Session:    c.hub.Session,
		Pane:       agterm.Left,
		URL:        c.url,
		Chromeless: true,
		JavaScript: true,
		CtrlTab:    true,
	})
	if err != nil {
		return fmt.Errorf("open the page: %w", err)
	}
	c.opened(false)
	return nil
}

func (c *Center) own(p agterm.Page) bool { return p.URL == c.url }

// opened notes that the page is there, on this Mac or on another device.
func (c *Center) opened(lent bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lent, c.owed = lent, false
}

func (c *Center) owe() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.owed = true
}

// awaited tells whether the page has to come back by itself, and whether only to this Mac.
func (c *Center) awaited() (awaited, here bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lent || c.owed, c.lent && !c.owed
}

// Restore opens the page after a launch of agterm or a start of the server, unless something is open there, and starts a
// supervisor anew that has the rules of an earlier version. It leaves the rest of the session as it is.
func (c *Center) Restore(ctx context.Context) {
	c.missed(c.restore(ctx))
}

func (c *Center) missed(err error) {
	if err != nil {
		log.Printf("[WARN] the page of window %s did not come back: %v", c.w.window, err)
	}
}

func (c *Center) restore(ctx context.Context) error {
	if err := c.placing.enter(ctx); err != nil {
		return err
	}
	defer c.placing.leave()
	node, ok, err := c.w.find(ctx, c.hub.Session)
	if err != nil {
		return err
	}
	closed := false
	if ok {
		if closed, err = c.closeStale(ctx, node); err != nil {
			return err
		}
		if err = c.renew(ctx); err != nil {
			return err
		}
	}
	opened, err := c.reopen(ctx)
	if closed && !opened {
		// something lies over the place of the page, such as a review, or agterm did not open it. It comes with a later round
		c.owe()
	}
	return err
}

// renew starts an outdated supervisor again while nothing lies over it, since a restart closes that too. With an error the
// page must not cover what stands in the pane now.
func (c *Center) renew(ctx context.Context) error {
	node, ok, err := c.w.find(ctx, c.hub.Session)
	if err != nil || !ok || !c.vacant(node) || !c.outdated(node) || !c.sessions.p.Ready(ctx) {
		return err
	}
	c.replacing.Store(true)
	defer c.replacing.Store(false)
	return c.replace(ctx, node)
}

// reopen opens the page where nothing is open. It is for the one who has its turn at placing it.
func (c *Center) reopen(ctx context.Context) (opened bool, err error) {
	node, ok, err := c.w.find(ctx, c.hub.Session)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, errClosed
	}
	if !c.vacant(node) {
		return false, nil
	}
	err = c.openPage(ctx)
	return err == nil, err
}

// vacant tells whether nothing is open over the session or its left pane, and no device that had the page leads that
// pane, where it would open again.
func (c *Center) vacant(node agterm.Session) bool {
	_, here := c.awaited()
	return node.Vacant(agterm.Left) && (!here || !node.LedElsewhere(agterm.Left))
}

// BringBack opens the page here again once it ended on another device that showed it, or once a review that lay in its
// place went home. One that the user closed on this Mac stays closed. The node is that of the hub in this round, which
// must not wait: while somebody else places the page, that can take until the user answers a question of the agent, this
// does nothing, and the next round tries again.
func (c *Center) BringBack(ctx context.Context, node agterm.Session) {
	if i := slices.IndexFunc(node.Pages, c.own); i >= 0 {
		c.opened(node.Pages[i].Remote)
		return
	}
	if awaited, _ := c.awaited(); !awaited || c.Showing() || !c.vacant(node) || !c.placing.try() {
		return
	}
	defer c.placing.leave()
	_, err := c.reopen(ctx)
	c.missed(err)
}
