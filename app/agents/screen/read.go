package screen

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// recordAhead is how long before its dialog a hook can report a command.
const recordAhead = 5

// trusts is an option of what Claude Code asks before its first turn in a folder.
const trusts = "Yes, I trust this folder"

// offer is a prompt with the keys that answer it.
type offer struct {
	Keys

	choices []choice
	ask     string   // the call of a question its turn has open
	calls   []string // the other open calls
	command string   // the id of the reported command its card was completed with
}

// Read is what the agent in a pane asks, empty when nothing is asked there. It fails only when the pane of an open
// question cannot be read, which says nothing about the question.
//
// A question or a Bash command of the task's own Claude is a form, everything else is its screen with its keys.
func (d *Driver) Read(ctx context.Context, look Look) (Prompt, error) {
	var form Prompt
	if look.Pane.Slot == Left && look.Conversation != "" {
		var err error
		if form, err = d.form(ctx, look); err != nil {
			return Prompt{}, err
		}
	}
	if form.Key() != "" {
		return form, nil
	}
	if keys := d.Keys(ctx, look); keys != nil {
		return Prompt{Keys: keys}, nil
	}
	return form, nil
}

// Keys is the prompt on the screen of a pane with the keys it takes, nil when there is nothing to press or the pane
// cannot be read.
func (d *Driver) Keys(ctx context.Context, look Look) *Keys {
	if o := d.offered(ctx, look); o != nil {
		return &o.Keys
	}
	return nil
}

// form is the question or the command the task's Claude waits with, as its log has it, or why it cannot be answered so.
func (d *Driver) form(ctx context.Context, look Look) (Prompt, error) {
	turn, err := d.openTurn(ctx, look)
	if errors.Is(err, errOtherLog) {
		return Prompt{}, nil
	}
	if err != nil {
		return refusedPrompt(err)
	}
	if len(turn.Questions) > 0 {
		if _, err = d.checkQuestion(ctx, asking{look, turn}, turn.Questions[0]); err != nil {
			return refusedPrompt(err)
		}
		return Prompt{Ask: &Ask{
			Kind:      "ask",
			Key:       turn.questionKey(look.Pane),
			Questions: turn.shown(),
			Context:   tailOf(turn.Context, contextMax),
		}}, nil
	}
	bash, ok := turn.onlyShell()
	if !ok {
		return Prompt{Error: "This one can only be answered in the session: it is not a single shell command."}, nil
	}
	region, readErr := d.dialog(ctx, look.Pane)
	if readErr != nil {
		return Prompt{Error: fmt.Sprintf("cannot read the pane: %v", readErr)}, nil
	}
	labels := region.permissionLabels(bash.Command)
	if len(labels) == 0 {
		return Prompt{Error: "The session is not showing this prompt right now. Open it to answer."}, nil
	}
	return Prompt{Permission: &Permission{
		Kind:    "permission",
		Command: bash.Command,
		Note:    region.permissionNote(),
		Options: labels,
		Key:     turn.permissionKey(look.Pane, bash, labels),
	}}, nil
}

// refusedPrompt is a refusal as the page shows it in place of a form.
func refusedPrompt(err error) (Prompt, error) {
	if refused, ok := errors.AsType[*RefusedError](err); ok {
		return Prompt{Error: refused.Error()}, nil
	}
	return Prompt{}, err
}

// shown are the questions without a list that is nil.
func (t Turn) shown() []Question {
	res := slices.Clone(t.Questions)
	for i := range res {
		if res[i].Options == nil {
			res[i].Options = []string{}
		}
		if res[i].Notes == nil {
			res[i].Notes = []string{}
		}
	}
	return res
}

func (d *Driver) view(ctx context.Context, p Pane) (view, error) {
	text, err := d.term.Text(ctx, p)
	if err != nil {
		return "", fmt.Errorf("read the pane: %w", err)
	}
	return view(text), nil
}

func (d *Driver) dialog(ctx context.Context, p Pane) (dialogRows, error) {
	v, err := d.view(ctx, p)
	if err != nil {
		return nil, err
	}
	return v.region(), nil
}

// offered is the prompt on the screen of a pane, nil for none.
func (d *Driver) offered(ctx context.Context, look Look) *offer {
	if look.Agent == "" || look.Covered {
		return nil
	}
	drawn, err := d.view(ctx, look.Pane)
	if err != nil {
		return nil
	}
	at := time.Now()
	caret, err := d.term.Caret(ctx, look.Pane)
	if err != nil {
		return nil
	}
	turn, ok := d.turnBehind(ctx, look, drawn)
	if !ok {
		return nil
	}
	screen, whole := drawn.steady(), false
	var blocks time.Time
	if look.Agent.claude() {
		screen, whole = screen.dialog()
		if wait, counts := screen.timeLeft(); counts {
			blocks = d.blocksAt(look.Pane, at.Add(wait))
		}
	}
	screen = look.Agent.waiting(screen)
	choices := screen.choices(caret)
	if len(choices) == 0 {
		return nil
	}
	res := look.offer(screen, choices)
	if look.Pane.Slot == Left {
		res.ask = turn.AskID
		for _, c := range turn.Calls {
			res.calls = append(res.calls, c.ID)
		}
	}
	if res.Card == nil {
		res.name(turn, drawn)
	}
	res.About = turn.callOn(res.Ask)
	parts := []any{"keys", look.Task, look.Pane, look.Conversation, res.Screen, blocks, d.presses(look.Pane)}
	if !whole {
		// one that is whole on the screen is the same whatever else runs, and of another only the calls tell it from the next
		parts = append(parts, res.ask, res.calls)
	}
	if res.Logged != "" {
		parts = append(parts, "logged", turn.AskID)
	}
	res.Key = keyOf(parts...)
	if look.Agent.claude() && res.Card != nil {
		d.complete(res, look, blocks)
	}
	return res
}

// offer is a prompt as its screen alone tells it.
func (l Look) offer(screen view, choices []choice) *offer {
	res := &offer{choices: choices}
	res.Kind, res.Screen, res.Agent = "keys", string(screen), l.Agent
	res.Card, res.Cut = l.Agent.card(screen, choices), l.Agent.claude() && screen.cut()
	// Esc on what a Claude asks before its first turn ends it, and the agent beside it reads nothing from the box
	res.Stays = l.Pane.Slot != Left || l.Conversation == ""
	res.Options = make([]string, 0, len(choices))
	for _, c := range choices {
		res.Options = append(res.Options, c.label)
	}
	return res
}

// name finds the words of a question that has no card: those of the log, else those on the screen.
func (o *offer) name(turn Turn, drawn view) {
	if o.Logged = turn.loggedOn(drawn); o.Logged != "" {
		o.Context = tailOf(turn.Context, contextMax)
		return
	}
	o.Ask = o.Agent.asked(view(o.Screen))
}

// turnBehind is the turn whose prompt a pane can show, false when its screen is not one of this task.
func (d *Driver) turnBehind(ctx context.Context, look Look, drawn view) (Turn, bool) {
	if look.Pane.Slot != Left {
		if !look.Agent.claude() {
			return Turn{}, true
		}
		turn, err := d.turns.Turn(ctx, look.Pane)
		if err != nil {
			return Turn{}, true // its screen alone still says what it asks
		}
		return turn, true
	}
	if look.Conversation != "" {
		turn, err := d.turns.Turn(ctx, look.Pane)
		return turn, err == nil && turn.Conversation == look.Conversation
	}
	folder, err := filepath.EvalSymlinks(look.Folder)
	if err != nil || look.Folder == "" || !strings.Contains(string(drawn), trusts) {
		return Turn{}, false
	}
	return Turn{}, slices.ContainsFunc(drawn.rows(), func(ln string) bool { return strings.TrimSpace(ln) == folder })
}

// cut is whether a dialog says that its start is hidden. That row stands between the options and the foot, which
// can wrap.
func (v view) cut() bool {
	rows := filled(v.rows())
	return slices.ContainsFunc(rows[max(0, len(rows)-3):], cutRow.MatchString)
}

func (d *Driver) presses(p Pane) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pressed[p.ID]
}

// blocksAt is when the prompt of a pane blocks itself, the same for all reads of one countdown.
func (d *Driver) blocksAt(p Pane, at time.Time) time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	if known, ok := d.blocks[p.ID]; !ok || at.Sub(known).Abs() > countdownSlack {
		d.blocks[p.ID] = at
	}
	return d.blocks[p.ID]
}

// complete gives a command that is not read at a glance all of its text, "" when only its end is known.
func (d *Driver) complete(o *offer, look Look, blocks time.Time) {
	at := slices.IndexFunc(o.Card.Parts, func(part CardPart) bool { return part.Kind == "command" && part.Head != "" })
	if at < 0 {
		return
	}
	whole := Command{Text: o.Card.Parts[at].Text}
	if o.Card.Hidden > 0 {
		whole = d.reported(look, o, whole.Text, blocks)
		o.command = whole.ID
		// the report can come a moment after the dialog, and the page never draws one key anew
		o.Key = keyOf(o.Key, whole.Text, whole.Folder)
	}
	known := whole
	if known.Text == "" {
		known.Text = o.Card.Parts[at].Text
	}
	if !known.atAGlance() {
		o.LongCommand = &LongCommand{Whole: whole.Text, Folder: whole.Folder}
		if whole.Text == "" {
			o.Does = new(string)
		}
		return
	}
	if o.Card.Hidden > 0 && whole.Text != "" {
		o.Card.Parts[at] = CardPart{Kind: "command", Head: commandHead, Text: whole.Text}
		o.Card.Hidden, o.Cut = 0, false
	}
}

// reported is the command of a dialog that shows only the end of it, an empty one when it cannot be told.
func (d *Driver) reported(look Look, o *offer, shown string, blocks time.Time) Command {
	width := 0
	for _, ln := range rowsOf(o.Screen) {
		if isRule(ln, "╌") {
			width = max(width, size(ln))
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	waiting := make([]Command, 0, len(look.Commands))
	for _, c := range look.Commands {
		if c.At >= d.clear[look.Pane.ID] && !d.taken[c.ID].answered {
			waiting = append(waiting, c)
		}
	}
	// one taken for a dialog with another countdown is not the one of this, but its text can still be what is on the screen
	for _, c := range wholeOf(waiting, shown, o.Card.Hidden, width) {
		if used := d.taken[c.ID].blocks; !used.IsZero() && !used.Equal(blocks) {
			continue
		}
		d.taken[c.ID] = commandUse{blocks: blocks}
		return c
	}
	return Command{}
}

// answered keeps a command from being taken for a later dialog that ends the same.
func (d *Driver) answered(o *offer) {
	if o.command == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.taken[o.command] = commandUse{answered: true}
}

// LookClear notes the panes that ask nothing now, also under what covers them: a command reported before that is not
// the one of a later dialog. newest is when the last command was reported, and no pane is read again before a newer one.
func (d *Driver) LookClear(ctx context.Context, panes []Pane, newest float64) {
	for _, p := range panes {
		if p.ID == "" {
			continue // a session without a split
		}
		d.mu.Lock()
		known := d.clear[p.ID]
		d.mu.Unlock()
		if known > newest {
			continue
		}
		now := epoch()
		if d.promptOpen(ctx, p) {
			continue
		}
		d.mu.Lock()
		d.clear[p.ID] = math.Max(d.clear[p.ID], now-recordAhead)
		d.mu.Unlock()
	}
}
