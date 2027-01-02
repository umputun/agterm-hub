package screen

import (
	"context"
	"slices"
	"strings"
)

// The status of a session does not tell all: Claude Code runs no hook for some dialogs, and a call that ends beside the
// one that asks sets its session back to work. So a round looks at the screen for these.

// promptOpen is whether a prompt is on the screen of a pane, also when that cannot be read now.
func (d *Driver) promptOpen(ctx context.Context, p Pane) bool {
	v, err := d.view(ctx, p)
	return err != nil || v.steady().foot() != ""
}

// Asks is whether an agent asks something on the screen of a pane, also when that cannot be read now. A list the user
// opened there asks nothing.
func (d *Driver) Asks(ctx context.Context, p Pane) bool {
	v, err := d.view(ctx, p)
	if err != nil {
		return true
	}
	foot := v.steady().foot()
	return foot != "" && !closesList.MatchString(foot)
}

// Midway is the pane of a session that got a key while its prompt is still open, false for none. A key takes the
// status that said so away. panes are those of one session.
func (d *Driver) Midway(ctx context.Context, panes []Pane) (Pane, bool) {
	if len(panes) == 0 {
		return Pane{}, false
	}
	session := panes[0].Session
	d.mu.Lock()
	id := d.midway[session]
	d.mu.Unlock()
	if id == "" {
		return Pane{}, false
	}
	at := slices.IndexFunc(panes, func(p Pane) bool { return p.ID == id })
	if at >= 0 && d.promptOpen(ctx, panes[at]) {
		return panes[at], true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.midway[session] == id {
		delete(d.midway, session)
	}
	return Pane{}, false
}

// Unsaid is whether the task's Claude shows a prompt that the status of its session does not tell. While the pane
// cannot be read it is what the last round said.
func (d *Driver) Unsaid(ctx context.Context, st Status) bool {
	works := st.Turn.State == Running || st.Turn.State == Ended && st.Works
	if !works || st.Blocked || st.Covered {
		return false
	}
	v, err := d.view(ctx, st.Pane)
	if err != nil {
		return st.Waited
	}
	v = v.steady()
	foot := v.foot()
	if foot == "" || closesList.MatchString(foot) {
		return false
	}
	caret, err := d.term.Caret(ctx, st.Pane)
	if err != nil {
		return st.Waited
	}
	return len(v.choices(caret)) > 0
}

// LeftOver is whether a blocked status of the task's Claude says nothing any more: its turn ended with a report, it runs
// what the user allowed, or it went on after a prompt that timed out, for which Claude Code runs no hook.
func (d *Driver) LeftOver(ctx context.Context, st Status) bool {
	// an agent it started can ask after the turn that reported
	if st.Turn.State == Ended && st.Reported && !d.promptOpen(ctx, st.Pane) {
		return true
	}
	if st.Turn.AskID != "" || st.Covered {
		return false
	}
	over := st.WentOn
	if n := len(st.Turn.Calls); n > 0 && !over {
		d.mu.Lock()
		over = d.allowed[st.Turn.Calls[n-1].ID]
		d.mu.Unlock()
	}
	// an agent it started can ask again
	return over && !d.promptOpen(ctx, st.Pane)
}

// Drawn is whether the question of a turn is on the screen. One that is only in the log can still be refused by a check
// that runs before its dialog, so the turn counts as one without it, and without its last words, until it is.
//
// One held for another device has no dialog either, and there the status of its session tells.
func (d *Driver) Drawn(ctx context.Context, st Status) bool {
	if len(st.Turn.Questions) == 0 {
		return false
	}
	v, err := d.view(ctx, st.Pane)
	if err != nil {
		return st.Asked == st.Turn.AskID
	}
	if v.foot() == "" {
		st.Turn.AskID, st.Turn.Questions = "", nil
		return st.Blocked && !d.LeftOver(ctx, st)
	}
	return !v.otherPrompt()
}

// Fronted is whether the prompt of an agent stands in a pane before the question that waits there. A question can be
// open without its dialog, so a screen that does not say so for sure has none.
func (d *Driver) Fronted(ctx context.Context, p Pane) bool {
	v, err := d.view(ctx, p)
	if err != nil {
		return false
	}
	foot := v.steady().foot()
	return foot != "" && !closesList.MatchString(foot) && v.otherPrompt()
}

// otherPrompt is whether the dialog on the screen is not a question. Its foot tells when its top is out of sight.
func (v view) otherPrompt() bool {
	rows := v.rows()
	for _, top := range slices.Backward(edges(rows, "─")) {
		if top+1 < len(rows) {
			return !strings.HasPrefix(rows[top+1], "  Ask ")
		}
	}
	return !strings.Contains(words(v.foot()), "to select")
}

// Begun is whether the user has begun to answer the question of a turn in the session, so that an answer from here
// would undo that. A question that is not on the screen as its dialog opened counts as begun.
func (d *Driver) Begun(ctx context.Context, st Status) (bool, error) {
	if len(st.Turn.Questions) == 0 {
		return true, nil
	}
	region, err := d.dialog(ctx, st.Pane)
	if err != nil {
		return false, err
	}
	marks, ok := region.marksOf(st.Turn.Questions[0], false)
	// the bar over the questions ticks each one that has its answer
	return !ok || slices.ContainsFunc(marks, ticked) || strings.Contains(region[0], "✔"), nil
}
