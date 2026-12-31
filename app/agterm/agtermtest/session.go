package agtermtest

import (
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

type paneArgs struct {
	Window string `json:"window"`
	Pane   string `json:"pane"`
	PaneID string `json:"paneID"`
}

type newArgs struct {
	Window          string   `json:"window"`
	Workspace       string   `json:"workspace"`
	WorkspaceName   string   `json:"workspaceName"`
	CreateWorkspace bool     `json:"createWorkspace"`
	Cwd             string   `json:"cwd"`
	Name            string   `json:"name"`
	NoSelect        bool     `json:"noSelect"`
	Command         string   `json:"command"`
	Tint            string   `json:"tint"`
	TintOn          []string `json:"tintOn"`
}

// find is the session a command names by its id or the start of it, the selected one when it names none.
func (a *App) find(c *call, window string) (*Session, error) {
	if window != "" || c.target == "" || c.target == "active" {
		w, err := a.openWindow(c, window)
		if err != nil {
			return nil, err
		}
		window = w.ID
	}
	there := slices.DeleteFunc(slices.Clone(a.sessions), func(s *Session) bool { return window != "" && s.Window != window })
	found := lookup(there, func(s *Session) string { return s.ID }, c.target)
	if c.target == "" || c.target == "active" {
		found = slices.DeleteFunc(there, func(s *Session) bool { return !s.Selected })
	}
	if len(found) == 0 {
		return nil, refuse("no such session: %s", c.target)
	}
	if len(found) > 1 {
		names := []string{}
		for _, s := range found {
			names = append(names, s.ID[:min(8, len(s.ID))])
		}
		return nil, refuse("ambiguous session prefix '%s' \u2192 %s", c.target, strings.Join(names, ", "))
	}
	c.about.Window, c.about.Session = found[0].Window, found[0].ID
	return found[0], nil
}

// pane is the pane a command names, else the one at fallback. strict refuses an id that no pane has also when a place
// was named.
func (a *App) pane(c *call, s *Session, in paneArgs, fallback string, strict bool) (string, *Pane, error) {
	place := map[string]string{"": fallback, "primary": left, "top": left, "split": right, "bottom": right}[in.Pane]
	if place == "" {
		place = in.Pane
	}
	if in.PaneID != "" {
		found := s.byID(in.PaneID)
		if found == "" && (strict || in.Pane == "") {
			return "", nil, refuse("unknown pane id: %s", in.PaneID)
		}
		if found != "" {
			place = found
		}
	}
	p := s.at(place)
	if p == nil {
		switch place {
		case right:
			return "", nil, refuse("session has no split pane")
		case scratch:
			return "", nil, refuse("session has no scratch terminal")
		}
		return "", nil, refuse("invalid pane: %s", place)
	}
	if p.settles > 0 {
		return "", nil, refuse("session not realized")
	}
	c.about.Pane = p.ID
	return place, p, nil
}

func (a *App) sessionNew(c *call, in newArgs) (out, error) {
	if in.Tint != "" || in.TintOn != nil {
		return nil, refuse("invalid request: session.new takes no tint")
	}
	w, err := a.openWindow(c, in.Window)
	if err != nil {
		return nil, err
	}
	named := slices.ContainsFunc(w.Workspaces, func(ws Workspace) bool { return ws.Name == in.WorkspaceName })
	switch {
	case in.Workspace != "" && in.WorkspaceName != "":
		return nil, refuse("use either --workspace or --workspace-name, not both")
	case in.CreateWorkspace && in.WorkspaceName == "":
		return nil, refuse("--create-workspace requires --workspace-name")
	case in.WorkspaceName != "" && strings.TrimSpace(in.WorkspaceName) == "":
		return nil, refuse("workspace name must not be blank")
	case in.WorkspaceName != "" && !named && !in.CreateWorkspace:
		return nil, refuse("no workspace named %q (pass --create-workspace to add it)", in.WorkspaceName)
	}
	space := in.WorkspaceName
	if in.Workspace != "" && in.Workspace != "root" {
		found := lookup(w.Workspaces, func(ws Workspace) string { return ws.ID }, in.Workspace)
		if len(found) == 0 {
			return nil, refuse("no such workspace: %s", in.Workspace)
		}
		space = found[0].Name
	}
	if in.Workspace == "" && space == "" && len(w.Workspaces) > 0 {
		space = w.Workspaces[0].Name
	}
	s := a.start(c, Session{Window: w.ID, Workspace: space, Name: in.Name, Cwd: in.Cwd}, in)
	return out{"id": s.ID}, nil
}

func (a *App) companionNew(c *call, in newArgs) (out, error) {
	if in.Workspace != "" || in.WorkspaceName != "" || in.CreateWorkspace {
		return nil, refuse("invalid request: session.companion.new takes no workspace")
	}
	parent, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if parent.Parent != "" {
		// there is one level only
		parent = must(a.session(parent.Parent))
	}
	s := a.start(c, Session{Window: parent.Window, Workspace: parent.Workspace, Parent: parent.ID, Name: in.Name,
		Cwd: in.Cwd, Tint: in.Tint, TintOn: in.TintOn}, in)
	return out{"id": s.ID, "parent": parent.ID}, nil
}

func (a *App) start(c *call, s Session, in newArgs) *Session {
	s.Left.Foreground = strings.Fields(in.Command)
	res := a.add(s, a.Settle)
	c.about.Session, c.about.Pane = res.ID, res.Left.ID
	payload := out{}
	payload.put("parent", res.Parent)
	a.emit("session.created", res, payload)
	if !in.NoSelect {
		a.selectIn(res)
	}
	return res
}

func (a *App) selectIn(s *Session) {
	previous := ""
	for _, other := range a.sessions {
		if other.Window == s.Window && other.Selected && other != s {
			previous, other.Selected = other.ID, false
		}
	}
	s.Selected = true
	for _, woken := range []*Session{s, a.session(s.Parent)} {
		if woken != nil {
			woken.SnoozedUntil, woken.SnoozeWake, woken.SnoozeShowing = 0, "", false
		}
	}
	a.emit("session.selected", s, out{"previous": previous})
}

func (a *App) sessionSelect(c *call, in windowArgs) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	a.selectIn(s)
	return out{"id": s.ID}, nil
}

func (a *App) sessionMove(c *call, in struct {
	Window string `json:"window"`
	To     string `json:"to"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if s.Parent != "" {
		return nil, refuse("a companion moves only among its siblings; use --parent to move it under another session, " +
			"or --top-level to make it a top-level session")
	}
	// the places in the whole list that belong to its neighbors, itself included
	var places []int
	own := 0
	for i, other := range a.sessions {
		if other.Window == s.Window && other.Workspace == s.Workspace && other.Parent == "" {
			if other == s {
				own = len(places)
			}
			places = append(places, i)
		}
	}
	to, ok := map[string]int{"up": max(0, own-1), "down": min(own+1, len(places)-1), "top": 0, "bottom": len(places) - 1}[in.To]
	if !ok {
		return nil, refuse("invalid direction: %s", in.To)
	}
	a.sessions = slices.Insert(slices.Delete(a.sessions, places[own], places[own]+1), places[to], s)
	a.emit("tree.changed", nil, nil)
	return out{"id": s.ID}, nil
}

func (a *App) sessionRename(c *call, in struct {
	Window string `json:"window"`
	Name   string `json:"name"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	s.Name = in.Name
	a.emit("tree.changed", nil, nil)
	return out{"id": s.ID}, nil
}

func (a *App) sessionClose(c *call, in struct {
	Window   string `json:"window"`
	Undoable bool   `json:"undoable"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	res := a.closed(s)
	if in.Undoable {
		res["undoable"], res["undoID"] = true, newID()
	}
	return res, nil
}

func (a *App) sessionCloseChecked(c *call, in struct {
	Window           string    `json:"window"`
	ExpectCompanions *[]string `json:"expectCompanions"`
}) (out, error) {
	const cmd = "session.close.checked"
	if uuid.Validate(c.target) != nil {
		return nil, refuse(cmd + " requires one full target UUID")
	}
	if in.ExpectCompanions == nil {
		return nil, refuse(cmd + " requires expectCompanions (use [] for none)")
	}
	if uuid.Validate(in.Window) != nil {
		return nil, refuse(cmd + " requires a full UUID for --window")
	}
	expected := []string{}
	for _, id := range *in.ExpectCompanions {
		if uuid.Validate(id) != nil {
			return nil, refuse(cmd + " requires full UUIDs in expectCompanions")
		}
		expected = append(expected, strings.ToUpper(id))
	}
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	there := []string{}
	for _, other := range a.companions(s) {
		there = append(there, strings.ToUpper(other.ID))
	}
	slices.Sort(expected)
	slices.Sort(there)
	if !slices.Equal(expected, there) {
		return nil, refuse("session companions changed; read tree before retrying")
	}
	return a.closed(s), nil
}

func (a *App) companions(s *Session) []*Session {
	var res []*Session
	for _, other := range a.sessions {
		if other.Parent == s.ID {
			res = append(res, other)
		}
	}
	return res
}

func (a *App) closed(s *Session) out {
	ids := a.closeSession(s)
	res := out{"id": s.ID, "closed": ids, "recentID": newID()}
	if len(ids) > 1 {
		res["affected"] = len(ids)
	}
	return res
}

// closeSession takes a session and its companions away, and is the ids of all of them.
func (a *App) closeSession(s *Session) []string {
	gone := append([]*Session{s}, a.companions(s)...)
	ids := make([]string, 0, len(gone))
	selected := false
	for _, one := range gone {
		for _, r := range a.openReviews(one) {
			_ = a.end(r, false, "control", nil)
		}
		if id := a.visitor(one); id != nil {
			a.home(id)
		}
		ids, selected = append(ids, one.ID), selected || one.Selected
		a.emit("session.closed", one, nil)
	}
	a.sessions = slices.DeleteFunc(a.sessions, func(one *Session) bool { return slices.Contains(gone, one) })
	next := a.session(s.Parent)
	for _, other := range a.sessions {
		if next == nil && other.Window == s.Window {
			next = other
		}
	}
	if selected && next != nil {
		a.selectIn(next)
	}
	return ids
}

func (a *App) sessionFocus(c *call, in paneArgs) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(s.Overlays, func(o Overlay) bool { return o.Kind == kindSession && !o.Hidden }) {
		return nil, refuse("the session in the overlay has only one pane")
	}
	if s.Right == nil {
		return nil, refuse("session has no split")
	}
	switch in.Pane {
	case left, right:
		s.SplitFocused = in.Pane == right
	case "", "other":
		s.SplitFocused = !s.SplitFocused
	default:
		return nil, refuse("invalid pane: %s", in.Pane)
	}
	s.SplitHidden = false
	place := left
	if s.SplitFocused {
		place = right
	}
	a.emit("pane.focused", s, out{"pane": place, "paneID": s.at(place).ID})
	return out{"id": s.ID}, nil
}

type modeArgs struct {
	Window string `json:"window"`
	Mode   string `json:"mode"`
}

func (a *App) sessionScratch(c *call, in modeArgs) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	on, err := in.on()
	if err != nil {
		return nil, err
	}
	if on && s.Scratch == nil {
		s.Scratch = &Pane{}
		a.fill(s.Scratch, 0)
	}
	s.ScratchShown = on
	a.emit("pane.scratch", s, out{"status": in.Mode})
	return out{"id": s.ID}, nil
}

func (a *App) sessionSplit(c *call, in modeArgs) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	on, err := in.on()
	if err != nil {
		return nil, err
	}
	if on && s.Right == nil {
		s.Right = &Pane{}
		a.fill(s.Right, a.Settle)
	}
	s.SplitHidden, s.SplitFocused = !on, on
	a.emit("pane.split", s, out{"status": in.Mode})
	return out{"id": s.ID}, nil
}

func (m modeArgs) on() (bool, error) {
	if m.Mode != "on" && m.Mode != "off" {
		return false, refuse("invalid mode: %s", m.Mode)
	}
	return m.Mode == "on", nil
}

func (a *App) sessionStatus(c *call, in struct {
	paneArgs

	Status    string `json:"status"`
	Blink     bool   `json:"blink"`
	AutoReset bool   `json:"autoReset"`
	IfIdle    bool   `json:"ifIdle"`
	Sound     string `json:"sound"`
	Color     string `json:"color"`
	Shape     string `json:"shape"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if !slices.Contains([]string{idle, active, "completed", blocked}, in.Status) {
		return nil, refuse("invalid status")
	}
	if in.PaneID != "" && in.Pane == "" && s.byID(in.PaneID) == "" {
		in.PaneID = ""
	}
	place, _, err := a.pane(c, s, in.paneArgs, left, false)
	if err != nil {
		return nil, err
	}
	if !in.IfIdle || s.Status == "" {
		a.report(s, place, in.Status, in.Blink)
	}
	return out{"id": s.ID}, nil
}

// report sets the status of one pane, of which the session shows one.
func (a *App) report(s *Session, place, status string, blink bool) {
	works := slices.DeleteFunc(slices.Clone(s.ActivePanes), func(p string) bool { return p == place })
	if status == active {
		works = append(works, place)
	}
	s.ActivePanes = works
	shown := s.StatusPane
	if shown == "" {
		shown = left
	}
	// the question of another pane stays in front of all but another question
	if s.Status == blocked && shown != place && status != blocked {
		return
	}
	if status == "completed" || status == idle {
		if len(works) > 0 {
			place, status, blink = works[0], active, false
		}
	}
	a.showStatus(s, place, status, blink)
}

func (a *App) showStatus(s *Session, place, status string, blink bool) {
	previous := s.Status
	if status == idle {
		status, place = "", ""
	}
	s.Status, s.StatusPane, s.StatusBlink, s.StatusChangedAt = status, place, blink, now()
	if previous == status || len(a.openReviews(s)) > 0 {
		return
	}
	payload := out{"status": orIdle(status), "previous": orIdle(previous), "blink": blink}
	payload.put("pane", place)
	a.emit("status", s, payload)
}

func orIdle(status string) string {
	if status == "" {
		return idle
	}
	return status
}

func (a *App) sessionSnooze(c *call, in struct {
	Window string  `json:"window"`
	Until  float64 `json:"until"`
	Wake   string  `json:"wake"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	switch {
	case in.Until == 0 && in.Wake == "":
		return nil, refuse("session.snooze requires --until or --wake")
	case in.Until != 0 && in.Until <= now():
		return nil, refuse("--until must be a time in the future")
	case in.Wake != "" && !slices.Contains([]string{"never", "while-blocked", "on-blocked"}, in.Wake):
		return nil, refuse("invalid wake mode: %s (never, while-blocked or on-blocked)", in.Wake)
	}
	if in.Until != 0 {
		s.SnoozedUntil = in.Until
	}
	s.SnoozeWake = in.Wake
	a.emit("tree.changed", nil, nil)
	return out{"id": s.ID}, nil
}

func (a *App) sessionUnsnooze(c *call, in windowArgs) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	for _, woken := range []*Session{s, a.session(s.Parent)} {
		if woken != nil {
			woken.SnoozedUntil, woken.SnoozeWake, woken.SnoozeShowing = 0, "", false
		}
	}
	a.emit("tree.changed", nil, nil)
	return out{"id": s.ID}, nil
}

func (a *App) sessionFlag(c *call, in struct {
	Window string `json:"window"`
	Mode   string `json:"mode"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"on", "off"}, in.Mode) {
		return nil, refuse("invalid flag mode: %s", in.Mode)
	}
	s.Flagged = in.Mode == "on"
	return out{"id": s.ID}, nil
}

func (a *App) hudOpen(c *call, in struct {
	Window  string `json:"window"`
	Message string `json:"message"`
	Detail  string `json:"detail"`
	Spinner string `json:"spinner"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Message) == "" {
		return nil, refuse("session.hud.open requires a message")
	}
	s.HUD = in.Message
	return out{"id": s.ID}, nil
}

func (a *App) hudClose(c *call, in windowArgs) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	s.HUD = ""
	return out{"id": s.ID}, nil
}

func (a *App) notify(c *call, in struct {
	Window string `json:"window"`
	Title  string `json:"title"`
	Body   string `json:"body"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if in.Body == "" {
		return nil, refuse("notify requires a body")
	}
	a.emit("notify", s, out{"title": in.Title, "body": in.Body})
	return out{"id": s.ID}, nil
}

func (a *App) keymapRun(c *call, in struct {
	Window string `json:"window"`
	Name   string `json:"name"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if in.Name == "" {
		return nil, refuse("keymap.run requires a name")
	}
	return out{"id": s.ID}, nil
}

func (a *App) sessionText(c *call, in struct {
	paneArgs

	All   bool `json:"all"`
	Lines *int `json:"lines"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	switch {
	case in.All && in.Lines != nil:
		return nil, refuse("use either --all or --lines, not both")
	case in.Lines != nil && *in.Lines < 1:
		return nil, refuse("--lines must be greater than 0")
	}
	place, p, err := a.pane(c, s, in.paneArgs, s.focused(), false)
	if err != nil {
		return nil, err
	}
	text := p.Screen
	if p.Live != nil {
		text = p.Live(text)
	}
	if in.All || in.Lines != nil {
		text = p.Scrollback + text
	}
	if in.Lines != nil {
		lines := strings.Split(strings.TrimRight(text, " \n"), "\n")
		text = strings.Join(lines[max(0, len(lines)-*in.Lines):], "\n")
	}
	return out{"pane": place, "text": text}, nil
}

func (a *App) surfaceCursor(c *call, in struct {
	Window string `json:"window"`
	PaneID string `json:"paneID"`
}) (out, error) {
	const cmd = "surface.cursor"
	args := paneArgs{Window: in.Window, PaneID: in.PaneID}
	parts := strings.Split(c.target, ":")
	switch {
	case parts[0] == "surface" && in.PaneID != "":
		return nil, refuse(cmd + ": --pane-id takes a session target")
	case parts[0] == "surface" && len(parts) == 3 && slices.Contains([]string{left, right, scratch}, parts[2]):
		c.target, args.Pane = parts[1], parts[2]
	case in.PaneID == "":
		return nil, refuse("invalid surface: %s", c.target)
	}
	surface := fmt.Sprintf("surface:%s:%s", c.target, args.Pane)
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if args.Pane != "" && s.at(args.Pane) == nil {
		return nil, refuse("surface not available: %s", surface)
	}
	place, p, err := a.pane(c, s, args, "", true)
	if err != nil {
		return nil, err
	}
	return out{"id": "surface:" + s.ID + ":" + place, "cursor": out{"column": p.Cursor}}, nil
}

type typeArgs struct {
	paneArgs

	Text   string `json:"text"`
	Select bool   `json:"select"`
}

func (a *App) sessionType(c *call, in typeArgs) (out, error) {
	return a.input(c, in)
}

func (a *App) sessionPaste(c *call, in typeArgs) (out, error) {
	return a.input(c, in)
}

func (a *App) input(c *call, in typeArgs) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	if strings.ContainsRune(in.Text, 0) {
		return nil, refuse("text must not contain a NUL byte")
	}
	place, _, err := a.pane(c, s, in.paneArgs, left, false)
	if err != nil {
		return nil, err
	}
	// a key ends the question the pane shows
	if in.Text != "" && s.Status == blocked && (s.StatusPane == place || s.StatusPane == "" && place == left) {
		status, at := idle, ""
		if len(s.ActivePanes) > 0 {
			status, at = active, s.ActivePanes[0]
		}
		a.showStatus(s, at, status, false)
	}
	return out{"id": s.ID, "pane": place}, nil
}

func (a *App) sessionRestart(c *call, in struct {
	paneArgs

	Command *string `json:"command"`
}) (out, error) {
	s, err := a.find(c, in.Window)
	if err != nil {
		return nil, err
	}
	switch {
	case in.Pane == "" && in.PaneID == "":
		return nil, refuse("session.restart requires --pane or --pane-id")
	case in.Command != nil && strings.TrimSpace(*in.Command) == "":
		return nil, refuse("session.restart: the command must not be blank")
	case s.RemoteHost != "":
		return nil, refuse("session.restart needs a local pane; this session runs on %s", s.RemoteHost)
	}
	place, p, err := a.pane(c, s, in.paneArgs, "", true)
	if err != nil {
		return nil, err
	}
	switch {
	case place == scratch:
		return nil, refuse("session.restart does not address the scratch pane")
	case p.Lead != "leader":
		return nil, refuse("the pane's attachment to its shell could not be confirmed; nothing was changed")
	}
	old := p.PID
	a.pid++
	p.PID, p.Screen, p.Scrollback, p.Cursor, p.Mail = a.pid, "", "", 0, nil
	if in.Command != nil {
		p.Foreground, p.Shell = strings.Fields(*in.Command), ""
	}
	a.closeSlot(s, place)
	if s.Status != "" && s.StatusPane == place || slices.Contains(s.ActivePanes, place) {
		a.report(s, place, idle, false)
	}
	a.emit("tree.changed", nil, nil)
	return out{"id": s.ID, "pane": place, "text": fmt.Sprintf("restarted %s pane: shell %d -> %d", place, old, p.PID),
		"restart": out{"paneID": p.ID, "oldPid": old, "newPid": p.PID}}, nil
}
