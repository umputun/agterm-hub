package screen

import (
	"context"
	"slices"
	"time"
)

const closedMeanwhile = "The session shows something else now, so nothing was closed"

// Press answers a prompt with the key of one of its options, only while its screen is the one that key names.
//
// A row of a menu has no key: the mark is moved there one row at a time, then Enter goes out, each only while nothing
// but the mark has changed.
func (d *Driver) Press(ctx context.Context, look Look, key string, choice int) (Result, error) {
	defer d.hold(look.Pane)()
	o := d.offered(ctx, look)
	if o == nil || o.Key != key || choice < 0 || choice >= len(o.choices) {
		return "", refuse("The session shows something else now, so no key was sent")
	}
	ctx = context.WithoutCancel(ctx) // a page that is closed meanwhile must not leave a menu half way
	d.countPress(look.Pane)
	seen, data := view(o.Screen), o.choices[choice].key
	if data == toMark {
		var err error
		if seen, err = d.moveMark(ctx, look, o, o.choices[choice].label); err != nil {
			return "", err
		}
		data = enter
	}
	screen, err := d.send(ctx, look, o, data, seen)
	if err != nil {
		return "", err
	}
	if screen != "" && screen.foot() == "" && look.Pane.Slot == Left {
		if call := d.callAsked(ctx, look, o); call != "" {
			d.allow(call)
		}
	}
	if screen == seen {
		return Sent, nil
	}
	d.answered(o)
	return Resolved, nil
}

// Close sends Esc to a prompt, only while it is the one that key names: on anything else Esc would stop the work of the
// session. It is whether the turn ended with that, so that what was asked is left to the task.
func (d *Driver) Close(ctx context.Context, look Look, key string) (bool, error) {
	defer d.hold(look.Pane)()
	o := d.offered(ctx, look)
	if o == nil || o.Stays {
		return false, refuse(closedMeanwhile)
	}
	now, err := d.Read(ctx, look)
	if err != nil {
		return false, err
	}
	if now.Key() != key {
		return false, refuse(closedMeanwhile)
	}
	ctx = context.WithoutCancel(ctx)
	d.countPress(look.Pane)
	sent := epoch()
	screen, err := d.send(ctx, look, o, esc, view(o.Screen))
	if err != nil {
		return false, err
	}
	if screen == view(o.Screen) {
		return false, refuse("The session did not close it. Open the session to close it there")
	}
	d.answered(o)
	for deadline := time.Now().Add(resultWait); time.Now().Before(deadline); time.Sleep(settle) {
		if turn, err := d.turns.Turn(ctx, look.Pane); err == nil && turn.Conversation == look.Conversation && turn.State == Stopped && turn.Ended >= sent {
			return true, nil
		}
		// a prompt that Esc only refuses lets the turn go on to the next one
		if v, err := d.view(ctx, look.Pane); err == nil && v.steady().foot() != "" {
			break
		}
	}
	return false, nil
}

// countPress makes the key of the prompt an old one: a second press of the same button was meant for this screen and not
// for the next one.
func (d *Driver) countPress(p Pane) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pressed[p.ID]++
}

// send types one key and is what the pane shows once that is no more what was seen, or after a while.
func (d *Driver) send(ctx context.Context, look Look, o *offer, key string, seen view) (view, error) {
	if err := d.put(ctx, look.Pane, key); err != nil {
		return "", err
	}
	moves := (key == up || key == down) && o.choices[0].key == toMark
	screen := seen
	for deadline := time.Now().Add(resultWait); time.Now().Before(deadline); {
		// a menu can be seen between two marks
		between := moves && screen.foot() != "" && !slices.Contains(o.Options, screen.markedRow())
		if screen != seen && !between {
			break
		}
		time.Sleep(settle)
		v, err := d.view(ctx, look.Pane)
		if err != nil {
			return "", err
		}
		screen = look.Agent.waiting(v.steady())
	}
	return screen, nil
}

// moveMark moves the mark of a menu to a row and is the screen then, only while nothing but the mark changes there.
func (d *Driver) moveMark(ctx context.Context, look Look, o *offer, row string) (view, error) {
	screen, want := view(o.Screen), slices.Index(o.Options, row)
	for range o.Options {
		at := slices.Index(o.Options, screen.markedRow())
		if at == want {
			return screen, nil
		}
		way := down
		if at > want {
			way = up
		}
		next, err := d.send(ctx, look, o, way, screen)
		if err != nil {
			return "", err
		}
		if next == screen || next.unmarked() != screen.unmarked() || !slices.Contains(o.Options, next.markedRow()) {
			break
		}
		screen = next
	}
	return "", refuse("The session's menu did not follow the keys, so nothing was picked")
}

// callAsked is the call a prompt that was just answered was about: the one its log has since then, else the only one it
// had, "" when several can be.
func (d *Driver) callAsked(ctx context.Context, look Look, o *offer) string {
	turn, err := d.turns.Turn(ctx, look.Pane)
	if err == nil && turn.Conversation == look.Conversation {
		var came []string
		for _, c := range turn.Calls {
			if !slices.Contains(o.calls, c.ID) {
				came = append(came, c.ID)
			}
		}
		if len(came) == 1 {
			return came[0]
		}
		if len(came) > 1 {
			return ""
		}
	}
	if o.ask == "" && len(o.calls) == 1 {
		return o.calls[0]
	}
	return ""
}
