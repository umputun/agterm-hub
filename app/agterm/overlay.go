package agterm

import (
	"context"
	"errors"
	"strings"
)

// Overlay is a page, a file or another session to open over a session. One of URL, Markdown, PDF, Image, Text, Folder and
// Shown says what it shows, a file or folder by its full path and a session by its id.
type Overlay struct {
	Window  string
	Session string
	Pane    string // Left or Right, Whole over the session

	URL      string
	Markdown string
	PDF      string
	Image    string
	Text     string
	Folder   string // its files as a tree, only to look at. agterm 0.51.0 is the first to show one
	Shown    string // its terminals, both of a split. They go on when the overlay closes

	SizePercent int  // only over the whole session, 0 fills it
	Follow      bool // shows what is added to a text file
	Chromeless  bool // no strip of agterm around it, only for a page of this Mac
	JavaScript  bool
	CtrlTab     bool // the page gets ⌃⇥ first, and agterm what it leaves. One up to 0.51.0 passes over it and keeps the keys
	Navigation  bool // a strip with back, reload and close
	Browse      bool // links lead to other sites
	Persistent  bool // keeps its logins
	TitleBar    bool // a strip with the name and close, only for a session
}

// OpenOverlay opens a page, a file, a folder or a session, and gives the id of the page, "" for a session. That it opened
// says nothing about whether it loads, which only the tree tells.
func (c *Client) OpenOverlay(ctx context.Context, o Overlay) (string, error) {
	const cmd = "session.overlay.open"
	raw, err := c.on(ctx, cmd, o.Window, o.Session, args{
		Pane:         o.Pane,
		URL:          o.URL,
		MarkdownFile: o.Markdown,
		PDF:          o.PDF,
		Image:        o.Image,
		TextFile:     o.Text,
		Folder:       o.Folder,
		SizePercent:  o.SizePercent,
		FollowFile:   o.Follow,
		Chromeless:   o.Chromeless,
		JavaScript:   o.JavaScript,
		CtrlTab:      o.CtrlTab,
		Navigation:   o.Navigation,
		Browse:       o.Browse,
		Persistent:   o.Persistent,
		Session:      o.Shown,
		TitleBar:     o.TitleBar,
	})
	res, err := decode[struct {
		PageID string `json:"pageID"`
	}](cmd, raw, err)
	// one from before folders passes over that field and then finds nothing to open
	if r, ok := errors.AsType[*RefusedError](err); ok && o.Folder != "" && strings.HasPrefix(r.Text, cmd+" requires a command") {
		return "", &RefusedError{Cmd: cmd, Text: "that needs agterm 0.51.0 or later"}
	}
	return res.PageID, err
}

// CloseOverlay closes whatever is open at a place, so look there first: it cancels a review of the session itself, and
// one of another session goes home.
func (c *Client) CloseOverlay(ctx context.Context, window, session, pane string) error {
	_, err := c.on(ctx, "session.overlay.close", window, session, args{Pane: pane})
	return err
}

// HideOverlay takes what is open at a place out of sight, where it goes on. Whole means all of the session.
func (c *Client) HideOverlay(ctx context.Context, window, session, pane string) error {
	_, err := c.on(ctx, "session.overlay.hide", window, session, args{Pane: pane})
	return err
}

// ShowOverlay brings what is hidden at a place back. Whole means all of the session.
func (c *Client) ShowOverlay(ctx context.Context, window, session, pane string) error {
	_, err := c.on(ctx, "session.overlay.show", window, session, args{Pane: pane})
	return err
}
