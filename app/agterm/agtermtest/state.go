package agtermtest

import (
	"maps"
	"slices"
	"strings"
)

// places of a pane and of an overlay
const (
	left        = "left"
	right       = "right"
	scratch     = "scratch"
	kindSession = "session"
	whole       = "session" // the place over all panes, as agterm names it in the list of hidden ones
)

const (
	idle    = "idle"
	active  = "active"
	blocked = "blocked"
)

// Window is a window with its workspaces. What is not named gets a value when it is added.
type Window struct {
	ID         string
	Name       string
	Closed     bool
	Workspaces []Workspace
	// what covers the window: the id of a question or a picker, the panes of the grid, the pane that fills it
	Asks      string
	Picks     string
	Dashboard []string
	Zoomed    string
}

// Workspace is a named group of sessions.
type Workspace struct {
	ID   string
	Name string
}

// Session is a row of the sidebar. What is not named gets a value when it is added.
type Session struct {
	ID         string
	Window     string // "" for the first one
	Workspace  string // by name, "" for the sessions outside of all
	Name       string
	Cwd        string
	Parent     string
	Context    string
	Content    string
	RemoteHost string
	Tint       string
	TintOn     []string
	Selected   bool

	Left         Pane
	Right        *Pane // nil without a split
	SplitHidden  bool
	SplitFocused bool
	Scratch      *Pane
	ScratchShown bool

	Status          string // "" for one that is idle
	StatusPane      string
	StatusBlink     bool
	StatusChangedAt float64
	ActivePanes     []string

	SnoozedUntil  float64
	SnoozeWake    string
	SnoozeShowing bool
	Flagged       bool
	Asks          string // id of a dialog over its terminal
	HUD           string
	Mirrors       int // devices that show it
	Overlays      []Overlay
}

// Pane is one terminal with what is on its screen.
type Pane struct {
	ID         string
	Lead       string // leader, follower or unowned
	Device     string
	Screen     string
	Scrollback string // what is over the screen
	Cursor     int    // column, from 0
	Foreground []string
	Shell      string // name of the shell that has the pane, "" for a program and as long as nobody knows
	PID        int
	Mail       []Mail
	Live       func(screen string) string // draws the screen as it is at a read, for one with a clock. It must not call the App

	Settles int  // reads of the tree until its terminal is there
	Unnamed bool // agterm cannot say yet what runs in it, so it names no program and no shell
}

// Mail is a message in the mailbox of a pane.
type Mail struct {
	ID   string
	From string
	Sent float64
	Body string
}

// Overlay is what is open over a session or a pane.
type Overlay struct {
	ID     string
	Pane   string // "" over the whole session
	Kind   string // url, markdown, pdf, image, text, folder, review or session, "" for a program
	Source string // the address, the path, or the id of the review or the session
	State  string
	Error  string
	Hidden bool
	Remote bool
	// how it was opened
	SizePercent int
	Follow      bool
	Chromeless  bool
	JavaScript  bool
	CtrlTab     bool
	Navigation  bool
	Browse      bool
	Persistent  bool
	TitleBar    bool
}

func (s Session) clone() Session {
	s.TintOn, s.ActivePanes = slices.Clone(s.TintOn), slices.Clone(s.ActivePanes)
	s.Overlays, s.Left = slices.Clone(s.Overlays), s.Left.clone()
	if s.Right != nil {
		p := s.Right.clone()
		s.Right = &p
	}
	if s.Scratch != nil {
		p := s.Scratch.clone()
		s.Scratch = &p
	}
	return s
}

func (p Pane) clone() Pane {
	p.Foreground, p.Mail = slices.Clone(p.Foreground), slices.Clone(p.Mail)
	return p
}

// at is the pane at a place, nil when there is none.
func (s *Session) at(place string) *Pane {
	switch place {
	case left:
		return &s.Left
	case right:
		return s.Right
	case scratch:
		return s.Scratch
	}
	return nil
}

// panes are the panes there are, by their place.
func (s *Session) panes() map[string]*Pane {
	res := map[string]*Pane{left: &s.Left}
	if s.Right != nil {
		res[right] = s.Right
	}
	if s.Scratch != nil {
		res[scratch] = s.Scratch
	}
	return res
}

// byID is the place of the pane with this id, "" when none has it.
func (s *Session) byID(id string) string {
	for place, p := range s.panes() {
		if p.Settles == 0 && strings.EqualFold(p.ID, id) {
			return place
		}
	}
	return ""
}

// overlay is the one at a place, -1 for none.
func (s *Session) overlay(pane string) int {
	return slices.IndexFunc(s.Overlays, func(o Overlay) bool { return o.Pane == pane })
}

// Review is a review with what the user has on it. What is not named gets a value when it is added.
type Review struct {
	ID       string
	Session  string // the one that opened it
	Pane     string
	Kind     string // document, diff or html
	Title    string
	Path     string
	Tag      string
	Content  string
	Pictures bool
	Cards    []Card

	Revision  int
	Notes     []Note
	Replies   map[string]Reply
	ShownOver string
	Later     float64
	Unsaved   bool

	State   string // agterm's word, open until it has ended
	By      string
	EndedAt float64
}

// Card is a question or a remark on a place of the text. One of a question has the kind question.
type Card struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Anchor  Anchor   `json:"anchor"`
	Multi   bool     `json:"multi"`
	Options []Option `json:"options"`
}

// Option is a likely answer of a card.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Recommended bool   `json:"recommended"`
	Checked     bool   `json:"checked"`
}

// Anchor is a place in the text, the whole file without lines.
type Anchor struct {
	Path  string `json:"path,omitempty"`
	Side  string `json:"side,omitempty"`
	Lines *Lines `json:"lines,omitempty"`
}

// Lines are lines from 1, the last one included.
type Lines struct {
	First int `json:"first"`
	Last  int `json:"last"`
}

// Note is a remark of the user.
type Note struct {
	Anchor Anchor `json:"anchor"`
	Text   string `json:"text"`
}

// Reply is what a card holds.
type Reply struct {
	Picks  []string `json:"picks"`
	Text   string   `json:"text"`
	None   bool     `json:"none"`
	Seeded bool     `json:"seeded"`
}

func (r Review) clone() Review {
	r.Cards, r.Notes, r.Replies = slices.Clone(r.Cards), slices.Clone(r.Notes), maps.Clone(r.Replies)
	return r
}

func (r Reply) answers() bool { return r.None || len(r.Picks) > 0 || strings.TrimSpace(r.Text) != "" }
