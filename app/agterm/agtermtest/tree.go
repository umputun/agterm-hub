package agtermtest

import (
	"slices"
	"strings"
)

type noArgs struct{}

type windowArgs struct {
	Window string `json:"window"`
}

func (a *App) version(_ *call, _ noArgs) (out, error) {
	return out{"app": appInfo()}, nil
}

func (a *App) restoreMode(_ *call, _ noArgs) (out, error) {
	return out{"restore": out{
		"active":            "live",
		"configured":        "live",
		"requestedAtLaunch": "live",
		"restartRequired":   false,
	}}, nil
}

func appInfo() out { return out{"version": "0.50.0", "commit": "abababa"} }

func (a *App) windowList(_ *call, _ noArgs) (out, error) {
	res := make([]out, 0, len(a.windows))
	for i := range a.windows {
		w := &a.windows[i]
		res = append(res, out{"id": w.ID, "name": w.Name, "open": !w.Closed, "active": w == a.front()})
	}
	return out{"windows": res}, nil
}

// front is the first open window, nil when all are closed.
func (a *App) front() *Window {
	i := slices.IndexFunc(a.windows, func(w Window) bool { return !w.Closed })
	if i < 0 {
		return nil
	}
	return &a.windows[i]
}

// openWindow finds an open window by its id or the start of it, the front one when none is named.
func (a *App) openWindow(c *call, id string) (*Window, error) {
	if id == "" || id == "active" {
		found := a.front()
		if found == nil {
			return nil, refuse("no open window")
		}
		c.about.Window = found.ID
		return found, nil
	}
	all := lookup(a.windows, func(w Window) string { return w.ID }, id)
	if len(all) == 0 {
		return nil, refuse("no such window: %s", id)
	}
	found := a.window(all[0].ID)
	if found.Closed {
		return nil, refuse("window not open \u2014 window.select it first")
	}
	c.about.Window = found.ID
	return found, nil
}

// lookup finds what has this id, or else all whose id starts so.
func lookup[T any](items []T, idOf func(T) string, start string) []T {
	var res []T
	for _, item := range items {
		if strings.EqualFold(idOf(item), start) {
			return []T{item}
		}
		if start != "" && strings.HasPrefix(strings.ToUpper(idOf(item)), strings.ToUpper(start)) {
			res = append(res, item)
		}
	}
	return res
}

func (a *App) windowSelect(c *call, _ noArgs) (out, error) {
	found := lookup(a.windows, func(w Window) string { return w.ID }, c.target)
	if len(found) == 0 {
		return nil, refuse("no such window: %s", c.target)
	}
	w := found[0]
	w.Closed = false
	a.windows = append([]Window{w}, slices.DeleteFunc(a.windows, func(other Window) bool { return other.ID == w.ID })...)
	c.about.Window = w.ID
	return out{"id": w.ID}, nil
}

func (a *App) tree(c *call, in windowArgs) (out, error) {
	w, err := a.openWindow(c, in.Window)
	if err != nil {
		return nil, err
	}
	spaces := []out{}
	for _, ws := range w.Workspaces {
		spaces = append(spaces, out{"id": ws.ID, "name": ws.Name, "active": false, "sessions": a.nodes(w.ID, ws.Name)})
	}
	if outside := a.nodes(w.ID, ""); len(outside) > 0 {
		spaces = append(spaces, out{"id": "root", "name": "", "root": true, "active": false, "sessions": outside})
	}
	res := out{"app": appInfo(), "workspaces": spaces}
	res.put("askPending", w.Asks)
	res.put("pickPending", w.Picks)
	res.put("dashboardMembers", w.Dashboard)
	res.put("zoomedSurface", w.Zoomed)
	return out{"tree": res}, nil
}

// nodes are the sessions of a workspace as the tree has them, which is also a moment that passed for what starts.
func (a *App) nodes(window, workspace string) []out {
	res := []out{}
	for _, s := range a.sessions {
		if s.Window != window || s.Workspace != workspace {
			continue
		}
		res = append(res, a.node(s))
		for _, p := range s.panes() {
			p.Settles = max(0, p.Settles-1)
		}
		for i := range s.Overlays {
			if s.Overlays[i].State == "loading" {
				s.Overlays[i].State = "loaded"
			}
		}
	}
	return res
}

func (a *App) node(s *Session) out {
	res := out{
		"id":          s.ID,
		"name":        s.Name,
		"cwd":         s.Cwd,
		"active":      s.Selected,
		"split":       s.Right != nil && !s.SplitHidden,
		"overlay":     s.overlay("") >= 0 && !s.panelElsewhere(),
		"scratch":     s.ScratchShown,
		"flagged":     s.Flagged,
		"realized":    s.Left.Settles == 0,
		"activePanes": append([]string{}, s.ActivePanes...),
	}
	res.put("parent", s.Parent)
	res.put("context", s.Context)
	res.put("content", s.Content)
	res.put("remoteHost", s.RemoteHost)
	res.put("tint", s.Tint)
	res.put("tintOn", s.TintOn)
	res.put("hasSplit", s.Right != nil)
	res.put("splitFocused", s.SplitFocused)
	res.put("snoozedUntil", s.SnoozedUntil)
	res.put("snoozeWake", s.SnoozeWake)
	res.put("snoozeShowing", s.SnoozeShowing)
	if s.Asks != "" {
		res["ask"] = out{"id": s.Asks, "pane": left}
	}
	if s.HUD != "" {
		res["hud"] = out{"message": s.HUD}
	}
	if s.Mirrors > 0 {
		res["presenters"] = out{"mirrors": s.Mirrors, "viewers": s.Mirrors}
	}
	a.putStatus(res, s)
	a.putPanes(res, s)
	putOverlays(res, s)
	return res
}

func (a *App) putStatus(res out, s *Session) {
	status, pane, blink := s.Status, s.StatusPane, s.StatusBlink
	if reviews := a.reviewNodes(s); len(reviews) > 0 {
		res["reviews"] = reviews
		res["reportedStatus"] = status
		if status == "" {
			res["reportedStatus"] = idle
		}
		res.put("reportedStatusPane", pane)
		status, pane, blink = blocked, left, true
	}
	res.put("status", status)
	res.put("statusPane", pane)
	res.put("statusBlink", blink)
	res.put("statusChangedAt", s.StatusChangedAt)
}

func (a *App) putPanes(res out, s *Session) {
	if s.Content != "" {
		return
	}
	surfaces := []out{}
	for _, place := range []string{left, right, scratch} {
		p := s.at(place)
		if p == nil {
			continue
		}
		node := out{
			"id":          "surface:" + s.ID + ":" + place,
			"kind":        place,
			"active":      place == s.focused(),
			"visible":     true,
			"backedByZmx": true,
		}
		if p.Settles == 0 {
			node["paneID"], node["lead"] = p.ID, p.Lead
			node.put("device", p.Device)
			node.put("pendingMessages", len(p.Mail))
			if name, ok := map[string]string{left: "foreground", right: "splitForeground"}[place]; ok {
				res.put(name, p.Foreground)
				res.put(name+"Shell", p.Shell)
			}
		}
		surfaces = append(surfaces, node)
	}
	res["surfaces"] = surfaces
}

// panelElsewhere tells whether another Mac shows the panel over the session, which agterm lists apart.
func (s *Session) panelElsewhere() bool {
	return slices.ContainsFunc(s.Overlays, func(o Overlay) bool { return o.Kind == kindSession && o.Remote })
}

// focused is the place that has the keyboard of the session.
func (s *Session) focused() string {
	if s.ScratchShown {
		return scratch
	}
	if s.SplitFocused {
		return right
	}
	return left
}

func putOverlays(res out, s *Session) {
	panes, hidden, pages := []string{}, []string{}, []out{}
	for _, o := range s.Overlays {
		place := whole
		if o.Pane != "" {
			place = o.Pane
			panes = append(panes, o.Pane)
		}
		if o.Hidden {
			hidden = append(hidden, place)
		}
		if o.Kind == kindSession && o.Remote {
			res["remoteOverlays"] = []out{{"session": o.Source, "sizePercent": o.SizePercent}}
		}
		if o.Kind == kindSession && !o.Remote {
			res["overlaySession"] = out{"session": o.Source, "focused": left}
		}
		if o.Kind == "" || o.Kind == kindSession {
			continue
		}
		var source any = o.Source
		if o.Kind == "text" {
			source = out{"file": o.Source}
		}
		page := out{
			"id":          o.ID,
			o.Kind:        source,
			"state":       o.State,
			"javascript":  o.JavaScript,
			"chromeless":  o.Chromeless,
			"persistent":  o.Persistent,
			"browse":      o.Browse,
			"acceptFiles": false,
			"fileDrops":   0,
		}
		page.put("pane", o.Pane)
		page.put("error", o.Error)
		page.put("remote", o.Remote)
		page.put("hidden", o.Hidden)
		pages = append(pages, page)
	}
	res.put("paneOverlays", panes)
	res.put("hiddenOverlays", hidden)
	res.put("htmlOverlays", pages)
}
