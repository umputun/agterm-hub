package agtermtest

import (
	"net/url"
	"path/filepath"
	"slices"
	"strings"
)

func (a *App) overlayOpen(c *call, in struct {
	Window       string `json:"window"`
	Pane         string `json:"pane"`
	URL          string `json:"url"`
	MarkdownFile string `json:"markdownFile"`
	PDF          string `json:"pdf"`
	Image        string `json:"image"`
	TextFile     string `json:"textFile"`
	Folder       string `json:"folder"`
	FollowFile   bool   `json:"followFile"`
	Chromeless   bool   `json:"chromeless"`
	JavaScript   bool   `json:"javascript"`
	CtrlTab      bool   `json:"ctrlTab"`
	Navigation   bool   `json:"navigation"`
	Browse       bool   `json:"browse"`
	Persistent   bool   `json:"persistent"`
	SizePercent  int    `json:"sizePercent"`
	Session      string `json:"session"`
	TitleBar     bool   `json:"titleBar"`
}) (out, error) {
	const cmd = "session.overlay.open"
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if in.Session != "" {
		return a.panelOpen(s, in.Session, Overlay{Pane: in.Pane, SizePercent: in.SizePercent, TitleBar: in.TitleBar})
	}
	o := Overlay{ID: newID(), Pane: in.Pane, State: "loading", SizePercent: in.SizePercent, Follow: in.FollowFile,
		Chromeless: in.Chromeless, JavaScript: in.JavaScript, CtrlTab: in.CtrlTab, Navigation: in.Navigation, Browse: in.Browse,
		Persistent: in.Persistent}
	sources := map[string]string{"url": in.URL, "markdown": in.MarkdownFile, "pdf": in.PDF, "image": in.Image, "text": in.TextFile,
		"folder": in.Folder}
	for kind, source := range sources {
		if source == "" {
			continue
		}
		if o.Kind != "" {
			return nil, refuse(cmd + " takes one of a command, --html, --url, --markdown, --image, --pdf or --text")
		}
		o.Kind, o.Source = kind, source
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	if in.Pane == right && s.Right == nil {
		return nil, refuse("pane not visible")
	}
	if err := a.slotFree(s, in.Pane); err != nil {
		return nil, err
	}
	s.Overlays = append(s.Overlays, o)
	a.emit("tree.changed", nil, nil)
	return out{"id": s.ID, "pageID": o.ID}, nil
}

// panelOpen shows the terminals of another session over s.
func (a *App) panelOpen(s *Session, shown string, o Overlay) (out, error) {
	const cmd = "session.overlay.open: "
	other := a.session(shown)
	switch {
	case o.Pane != "":
		return nil, refuse(cmd + "--session takes only a size, --title-bar and --follow")
	case other == nil:
		return nil, refuse("no such session: %s", shown)
	case other == s:
		return nil, refuse(cmd + "a session cannot be shown over itself")
	case other.Content != "":
		return nil, refuse(cmd + "that session has no running Live panes to show")
	}
	if err := a.slotFree(s, ""); err != nil {
		return nil, err
	}
	o.Kind, o.Source = kindSession, other.ID
	s.Overlays = append(s.Overlays, o)
	a.emit("tree.changed", nil, nil)
	return out{"id": s.ID}, nil
}

// check refuses what does not go together.
func (o Overlay) check() error {
	if o.Kind == "" {
		return refuse("session.overlay.open takes one of a command, --html, --url, --markdown, --image, --pdf or --text")
	}
	if o.Pane != "" && o.Pane != left && o.Pane != right {
		return refuse("--pane must be left or right")
	}
	if o.Pane != "" && o.SizePercent != 0 {
		return refuse("--pane is mutually exclusive with --size-percent")
	}
	if o.Kind != "url" {
		if !filepath.IsAbs(o.Source) {
			return refuse("session.overlay.open: the path must be absolute")
		}
		if o.Kind == "text" && slices.Contains([]string{".html", ".htm"}, strings.ToLower(filepath.Ext(o.Source))) {
			return refuse("--text must be a source, config, text or log file")
		}
		return nil
	}
	if !o.Chromeless {
		return nil
	}
	at, err := url.Parse(o.Source)
	if err != nil || !slices.Contains([]string{"127.0.0.1", "::1", "localhost"}, at.Hostname()) {
		return refuse("--chromeless with --url requires a loopback host: 127.0.0.1, ::1 or localhost")
	}
	if o.Navigation || o.Browse {
		return refuse("--chromeless does not go with --navigation or --browse")
	}
	return nil
}

func (a *App) slotFree(s *Session, pane string) error {
	i := s.overlay(pane)
	if i < 0 {
		return nil
	}
	if s.Overlays[i].Hidden {
		return refuse("overlay hidden")
	}
	if pane != "" {
		return refuse("pane overlay already open")
	}
	return refuse("overlay already open")
}

func (a *App) overlayClose(c *call, in paneArgs) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if !a.closeSlot(s, in.Pane) {
		return nil, refuse("no overlay")
	}
	return out{"id": s.ID}, nil
}

// closeSlot closes what is open at a place. That ends a review of the session itself, and a guest goes home.
func (a *App) closeSlot(s *Session, pane string) bool {
	i := s.overlay(pane)
	if i < 0 {
		return false
	}
	o := s.Overlays[i]
	if r := a.review(o.Source); o.Kind == "review" && r != nil {
		if r.ShownOver == "" {
			_ = a.end(r, false, "control", nil)
		} else {
			a.home(r)
		}
		return true
	}
	s.Overlays = slices.Delete(s.Overlays, i, i+1)
	a.showWaiting(s)
	a.emit("tree.changed", nil, nil)
	return true
}

func (a *App) overlayHide(c *call, in paneArgs) (out, error) { return a.hide(c, in, true) }

func (a *App) overlayShow(c *call, in paneArgs) (out, error) { return a.hide(c, in, false) }

func (a *App) hide(c *call, in paneArgs, hidden bool) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	found := false
	for i := range s.Overlays {
		if in.Pane == "" || s.Overlays[i].Pane == in.Pane {
			s.Overlays[i].Hidden, found = hidden, true
		}
	}
	if !found {
		return nil, refuse("no overlay")
	}
	a.emit("tree.changed", nil, nil)
	return out{"id": s.ID}, nil
}
