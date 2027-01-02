package live

import (
	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
)

// SeePanel keeps when a program came up over a session that the user does not look at. agterm does not tell who opened it.
func (r *Reader) SeePanel(s Found, l *Look) {
	_, open := s.OpenProgram()
	hub := l.Sessions[r.p.Hub.Session]
	// what is selected here says nothing about a user who has the page on another Mac
	away := hub != nil && hub.LedElsewhere(agterm.Left)
	if !open || s.Selected && !away {
		delete(r.panels, s.ID)
		return
	}
	if _, seen := r.panels[s.ID]; !seen {
		r.panels[s.ID] = r.Now()
	}
}

// PanelWaits tells whether a program over a session at work can wait for the user. A short one is gone before it counts,
// and what a pane beside it asks can be answered on the page.
func (r *Reader) PanelWaits(s Found, turn agents.Turn, asks bool) bool {
	place, open := s.OpenProgram()
	if !open || turn.Ask != nil || asks && place != agterm.Whole && place != r.owner(s.Session) {
		return false
	}
	at, seen := r.panels[s.ID]
	return seen && r.Now() >= at+panelSeconds && (turn.State == agents.Running || Runs(s.Session))
}
