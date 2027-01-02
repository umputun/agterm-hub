package board

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	openTime   = 3 * time.Second // how long the page gets to open a task it was asked for
	answerTime = 2 * time.Second // the same for a page of revmux
)

const (
	errCovered       = store.RefusedError("Something else is open over the page")
	errNotInFront    = store.RefusedError("The page is not in front")
	errNotReady      = store.RefusedError("The page is still starting")
	errSessionClosed = store.RefusedError("Its session was closed")
	errPageThere     = store.RefusedError("A page is open in its session, and agterm does not show that over the hub")
	errPanelThere    = store.RefusedError("A panel is open in its session, and agterm shows that only on the Mac it runs on")
	errNoRevmux      = store.RefusedError("This revmux page is closed. It stops some minutes after its review ends")
)

var (
	// the exact shape that revmux prints: the address is a session's words
	revmuxPage = regexp.MustCompile(`^http://127\.0\.0\.1:\d{1,5}/[A-Z2-7]{26}/$`)
	webPage    = regexp.MustCompile(`(?i)^https?://\S+$`)
)

// wish is a task that a request from outside wants open on the page.
type wish struct {
	id, task int64
	done     chan struct{} // has room for the one answer of the page
}

// OpenSession shows the task's session in a panel over the page, with the keyboard in the pane that asks. One that agterm
// cannot show there comes in front as with Jump, unless the user has the page on another Mac and would not see that.
func (w *Window) OpenSession(ctx context.Context, task int64) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	s, l, err := w.sessionOf(ctx, task)
	if err != nil {
		return err
	}
	own := l.sessions[w.Hub.Session]
	away := own != nil && own.LedElsewhere(left)
	if _, open := w.panelOf(s); open {
		// agterm leaves what lies over a session out of a panel that shows it
		if away {
			if _, page := w.pageOf(s); page {
				return errPageThere
			}
			return errPanelThere
		}
		return w.jump(ctx, task, s)
	}
	// the panel opens with the focus of the session, and without the pane that a hidden split leaves out
	if err = w.focus(ctx, s, cmp.Or(w.dialogOf(task), left)); err != nil {
		return err
	}
	err = w.Center.OpenView(ctx, agterm.Overlay{Shown: s.ID, TitleBar: true})
	if refused, ok := errors.AsType[*agterm.RefusedError](err); ok {
		if away {
			return store.RefusedError("agterm cannot show it on this Mac: " + refused.Text)
		}
		log.Printf("[INFO] task %d opens in agterm, not over the page: %s", task, refused.Text)
		return w.jump(ctx, task, s)
	}
	if err != nil {
		return fmt.Errorf("show the session over the page: %w", err)
	}
	// agterm does this by itself only for a session it selects
	w.wakeTask(ctx, task, l)
	return nil
}

// OpenFiles shows the files a task works on over the page, in agterm's view for a folder, which only reads them.
func (w *Window) OpenFiles(ctx context.Context, task int64) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	t, l, err := w.taskNow(ctx, task)
	if err != nil {
		return err
	}
	s := l.sessions[t.Session]
	if s == nil {
		return errSessionClosed
	}
	path := w.Hooks.Log(t.Pane)
	// its pane can be on another conversation by now, in another worktree
	if stem(path) != t.Conversation {
		path, _ = w.FindLog(t.Conversation)
	}
	return w.openHere(ctx, "files", agterm.Overlay{Folder: w.Sessions.WorkFolder(*s, path, t)})
}

// Jump leaves the page for the task's session, with the review the user is to answer in front, else with the keyboard in
// the pane that asks or has a panel open.
func (w *Window) Jump(ctx context.Context, task int64) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	s, _, err := w.sessionOf(ctx, task)
	if err != nil {
		return err
	}
	return w.jump(ctx, task, s)
}

// sessionOf is the open session of a task, and the look it was found in.
func (w *Window) sessionOf(ctx context.Context, task int64) (*agterm.Session, *look, error) {
	t, l, err := w.taskNow(ctx, task)
	if err != nil {
		return nil, nil, err
	}
	s := l.sessions[t.Session]
	if s == nil {
		return nil, nil, errSessionClosed
	}
	return s, l, nil
}

// panelOf is the place of the page that waits for the user over a session, else of a program in sight there.
func (w *Window) panelOf(s *agterm.Session) (place string, ok bool) {
	if place, ok = w.pageOf(s); ok {
		return place, true
	}
	return s.OpenProgram()
}

// pageOf is the place of the page that the row of a session says waits for the user.
func (w *Window) pageOf(s *agterm.Session) (place string, ok bool) {
	if !slices.ContainsFunc(w.rows, func(r *Row) bool { return r.Session == s.ID && r.page }) {
		return "", false
	}
	return s.PageOver(w.owner(s))
}

// dialogOf is the pane of a task that asks something, "" for none.
func (w *Window) dialogOf(task int64) string {
	for _, r := range w.rows {
		if r.ID == task {
			return r.Dialog
		}
	}
	return ""
}

func (w *Window) jump(ctx context.Context, task int64, s *agterm.Session) error {
	if err := w.selectSession(ctx, s.ID); err != nil {
		return err
	}
	open, dialog := w.firstReview(ctx, s), w.dialogOf(task)
	at := cmp.Or(dialog, left)
	place, panel := w.panelOf(s)
	if open != nil {
		if dialog == "" {
			at = open.Pane
		}
		w.showHome(ctx, s, open.ID, (dialog != "" || panel) && open.Aside())
	}
	if panel && dialog == "" && (open == nil || open.Aside()) {
		at = place
	}
	return w.focus(ctx, s, at)
}

// focus puts the keyboard of a session into one of its two panes, which brings one that the split hides into view.
func (w *Window) focus(ctx context.Context, s *agterm.Session, at string) error {
	// under a panel agterm takes the focus for one of the panel
	if at == "" || !s.HasSplit || s.UnderPanel() {
		return nil
	}
	if err := w.Agterm.FocusPane(ctx, w.id, s.ID, at); err != nil {
		return fmt.Errorf("go to the pane: %w", err)
	}
	return nil
}

func (w *Window) selectSession(ctx context.Context, session string) error {
	if err := w.Agterm.SelectWindow(ctx, w.id); err != nil {
		return fmt.Errorf("show the window: %w", err)
	}
	if err := w.Agterm.SelectSession(ctx, w.id, session); err != nil {
		return fmt.Errorf("show the session: %w", err)
	}
	return nil
}

// showHome shows a review over its own session, or with under hides one that lies over a dialog or a panel there. The
// session is in front already, so what fails is only logged: the review can have ended meanwhile.
func (w *Window) showHome(ctx context.Context, s *agterm.Session, id string, under bool) {
	at := slices.IndexFunc(s.Reviews, func(r agterm.OpenReview) bool { return r.ID == id })
	if at < 0 {
		return
	}
	var err error
	switch own := s.Reviews[at]; {
	case !under:
		_, err = w.Agterm.MoveReview(ctx, id, s.ID)
		if err == nil && own.ShownOver != "" {
			// one that was over the hub comes back a moment after the first call, and as hidden as it was
			_, err = w.Agterm.MoveReview(ctx, id, s.ID)
		}
	case !own.Hidden && !own.Waiting:
		err = w.Agterm.HideOverlay(ctx, w.id, s.ID, own.Pane)
		if place, open := w.panelOf(s); err == nil && open && own.Pane == agterm.Whole {
			// agterm hides what lies over the panes along with what lies over the session
			err = w.Agterm.ShowOverlay(ctx, w.id, s.ID, place)
		}
	}
	if err != nil {
		log.Printf("[DEBUG] review %s is not shown at its session: %v", id, err)
	}
}

// BringUp has the page open a task, and returns once its box can take a text. Without front nothing is selected, and it is
// refused while the user is not at the page.
func (w *Window) BringUp(ctx context.Context, task int64, front bool) error {
	ctx, cancel := context.WithTimeoutCause(ctx, openTime, store.RefusedError(fmt.Sprintf("The box of task %d cannot take a text now", task)))
	defer cancel()
	last := w.last.Load()
	if !last.ready {
		return errNotReady
	}
	if !last.lists(task) {
		return MissingError(fmt.Sprintf("There is no task %d in this window", task))
	}
	l, err := w.read(ctx)
	if err != nil {
		return err
	}
	own := l.sessions[w.Hub.Session]
	switch {
	case own == nil:
		return errNoHub
	case l.tree.PageCovered(*own):
		return errCovered
	case front:
		if err := w.showPage(ctx, *own); err != nil {
			return err
		}
	case !l.tree.PageInFront(*own):
		return errNotInFront
	}
	// the page does it only for a task that was not open, and up to a second from here
	w.pilot.clocks.Again(task, w.now())
	asked := &wish{id: w.wishes.Add(1), task: task, done: make(chan struct{}, 1)}
	w.wish.Store(asked)
	defer w.wish.CompareAndSwap(asked, nil)
	select {
	case <-asked.done:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	if front, err := w.inFront(ctx); err != nil || !front {
		return errors.Join(err, errNotInFront)
	}
	return nil
}

// lists tells whether the page has a task on one of its lists.
func (s *snapshot) lists(task int64) bool {
	return slices.ContainsFunc(s.rows, func(r *Row) bool { return r.ID == task && !r.Quiet }) ||
		slices.ContainsFunc(s.done, func(r *Row) bool { return r.ID == task }) ||
		slices.ContainsFunc(s.older, func(t store.Task) bool { return t.ID == task })
}

func (w *Window) showPage(ctx context.Context, own agterm.Session) error {
	if err := w.selectSession(ctx, own.ID); err != nil {
		return err
	}
	if own.HasSplit {
		if err := w.Agterm.FocusPane(ctx, w.id, own.ID, left); err != nil {
			return fmt.Errorf("go to the pane of the page: %w", err)
		}
	}
	if slices.Contains(own.HiddenOverlays, left) {
		if err := w.Agterm.ShowOverlay(ctx, w.id, own.ID, left); err != nil {
			return fmt.Errorf("show the page: %w", err)
		}
	}
	return nil
}

// inFront tells whether the user can type into the page now.
func (w *Window) inFront(ctx context.Context) (bool, error) {
	l, err := w.read(ctx)
	if err != nil {
		return false, err
	}
	own := l.sessions[w.Hub.Session]
	return own != nil && l.tree.PageInFront(*own), nil
}

// BroughtUp takes the page's word that the box of the task it was asked for can take a text.
func (w *Window) BroughtUp(_ context.Context, id int64) error {
	if asked := w.wish.Load(); asked != nil && asked.id == id {
		select {
		case asked.done <- struct{}{}:
		default:
		}
	}
	return nil
}

// OpenProject shows the first session of a project, and opens none.
func (w *Window) OpenProject(ctx context.Context, project string) error {
	w.busy.Lock()
	defer w.busy.Unlock()
	l, err := w.read(ctx)
	if err != nil {
		return err
	}
	for _, s := range w.topLevel(l) {
		if !slices.Contains(w.Settings().SkipWorkspaces, s.Workspace) && projectOf(s.Cwd) == project {
			return w.selectSession(ctx, s.ID)
		}
	}
	return store.RefusedError("No session of this project is open")
}

// projectOf is the checkout of a folder, or the folder itself: a project need not be a checkout.
func projectOf(folder string) string {
	folder = cmp.Or(folder, "/")
	return cmp.Or(sessions.Checkout(folder), folder)
}

// Reveal shows a file in Finder, which opens and runs nothing of it. A bare name is a picture of this page.
func (w *Window) Reveal(ctx context.Context, path string) error {
	at := path
	if !filepath.IsAbs(path) {
		at = w.Images.Path(path)
	}
	if !isFile(at) {
		return store.RefusedError("There is no file " + path)
	}
	if err := w.Finder(ctx, at); err != nil {
		log.Printf("[WARN] reveal a file: %v", err)
		return store.RefusedError("Finder cannot show it")
	}
	return nil
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// OpenFile opens a file over the page in agterm's view for its kind. The path is a session's words, so only views that run
// nothing of the file are used.
func (w *Window) OpenFile(ctx context.Context, path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: not the full path of a file", ErrValue)
	}
	// looked at first, since the last view closes before agterm reads this one
	if !isFile(path) {
		return store.RefusedError("There is no file " + path)
	}
	var o agterm.Overlay
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		o.Markdown, o.Navigation = path, true
	case ".pdf":
		o.PDF = path
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		o.Image = path
	case ".log", ".out":
		o.Text, o.Follow = path, true
	default:
		o.Text = path
	}
	return w.openHere(ctx, "file", o)
}

// openHere opens a file or the files of a folder over the page.
func (w *Window) openHere(ctx context.Context, what string, o agterm.Overlay) error {
	err := w.Center.OpenView(ctx, o)
	if err == nil {
		return nil
	}
	log.Printf("[WARN] open the %s over the page: %v", what, err)
	// agterm's words say why it cannot be shown
	why := err.Error()
	if refused, ok := errors.AsType[*agterm.RefusedError](err); ok {
		why = refused.Text
	}
	return store.RefusedError("The " + what + " cannot open here: " + why)
}

// OpenWeb opens a web address over the page as agterm opens a link clicked in a terminal, with its saved logins.
func (w *Window) OpenWeb(ctx context.Context, url string) error {
	if !webPage.MatchString(url) {
		return fmt.Errorf("%w: not a web address", ErrValue)
	}
	err := w.Center.OpenView(ctx, agterm.Overlay{URL: url, Browse: true, JavaScript: true, Navigation: true, Persistent: true})
	if err != nil {
		log.Printf("[WARN] open a web page: %v", err)
		return store.RefusedError("The link cannot open here, something else may be open over this page")
	}
	return nil
}

// OpenRevmux opens the page of a review by revmux over the page of the hub.
func (w *Window) OpenRevmux(ctx context.Context, url string) error {
	if !revmuxPage.MatchString(url) {
		return fmt.Errorf("%w: not a revmux page", ErrValue)
	}
	// agterm reports a page that cannot load as opened
	if !answers(ctx, url) {
		return errNoRevmux
	}
	if err := w.Center.OpenView(ctx, agterm.Overlay{URL: url, JavaScript: true, Navigation: true}); err != nil {
		log.Printf("[WARN] open a revmux page: %v", err)
		return store.RefusedError("The revmux page cannot open here, something else may be open over this page")
	}
	return nil
}

// answers tells whether a page of this Mac is still served. A redirect is not followed, since the address could lead away.
func answers(ctx context.Context, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return false
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode == http.StatusOK
}

// SavePlace keeps where the user is on the page.
func (w *Window) SavePlace(ctx context.Context, place store.Place) error {
	place.Window = w.id
	if err := w.Store.SavePlace(ctx, place); err != nil {
		return fmt.Errorf("keep the place: %w", err)
	}
	return nil
}

// Place is where the user was on the page.
func (w *Window) Place(ctx context.Context) (store.Place, error) {
	res, err := w.Store.Place(ctx, w.id)
	if err != nil {
		return res, fmt.Errorf("read the place: %w", err)
	}
	return res, nil
}

// Show puts the page back in agterm, with the supervisor under it.
func (w *Window) Show(ctx context.Context) { w.job(func() { w.Center.Show(ctx) }) }

// Restore puts the page back after a launch of agterm.
func (w *Window) Restore(ctx context.Context) { w.job(func() { w.Center.Restore(ctx) }) }
