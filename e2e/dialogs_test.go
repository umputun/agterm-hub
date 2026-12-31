//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/hooks"
)

// recordedLeft is the time left in a recorded screen whose prompt blocks itself.
const recordedLeft = "in 1:46,"

const rule = "────────────────────────────────────────────────────────────\n"

// question is one of a question dialog, as Claude's tool has it.
type question struct {
	Question string   `json:"question"`
	Header   string   `json:"header"`
	Multi    bool     `json:"multiSelect"`
	Options  []option `json:"options"`
}

type option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// choice is a question with these answers, each with a note after ": " when it has one.
func choice(text string, answers ...string) question {
	res := question{Question: text, Header: "Pick"}
	for _, one := range answers {
		label, note, _ := strings.Cut(one, ": ")
		res.Options = append(res.Options, option{Label: label, Description: note})
	}
	return res
}

// asks opens a question dialog in the pane of a Claude, after some words. What it gives waits for the answer from the
// page, which ends the dialog, and returns it by the words of each question.
func (c *claude) asks(words string, questions ...question) (answers func() map[string]string) {
	c.h.t.Helper()
	id := c.dialog("ASK")
	input := row{"questions": questions}
	c.talk(prompt("go"), said(words), calls(id, "AskUserQuestion", input))
	about := row{"tool_name": "AskUserQuestion", "tool_use_id": id, "tool_input": input}
	c.hook(hooks.Tool, about)

	got := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	c.h.t.Cleanup(cancel)
	delete(about, "tool_use_id") // the hook of the dialog does not have it
	// before the dialog is on the screen, or the server could take it for one that no hook holds
	conn, err := c.tell(ctx, hooks.Permission, about)
	require.NoError(c.h.t, err)
	c.shows(questionScreen(questions...), true)
	go func() {
		reply, err := c.hears(ctx, conn)
		if err == nil && reply.Stdout != "" {
			c.shows(idleScreen, false)
			_ = c.write(os.O_APPEND, []row{returned(id)})
			c.hook(hooks.ToolDone, row{"tool_name": "AskUserQuestion", "tool_use_id": id})
		}
		got <- reply.Stdout
	}()
	return func() map[string]string {
		c.h.t.Helper()
		var reply string
		c.h.eventually("the session has an answer", func() bool {
			select {
			case reply = <-got:
				return true
			default:
				return false
			}
		})
		var out struct {
			Specific struct {
				Decision struct {
					Input struct {
						Answers map[string]string `json:"answers"`
					} `json:"updatedInput"`
				} `json:"decision"`
			} `json:"hookSpecificOutput"`
		}
		require.NoError(c.h.t, json.Unmarshal([]byte(reply), &out), reply)
		return out.Specific.Decision.Input.Answers
	}
}

const idleScreen = rule + "❯ \n" + rule

// questionScreen is a dialog with its first question open.
func questionScreen(questions ...question) string {
	var res strings.Builder
	top := questions[0]
	bar := " · " + top.Header
	if len(questions) > 1 {
		var names []string
		for _, one := range questions {
			names = append(names, one.Header)
		}
		bar = "  " + strings.Join(names, "   ") + "   Submit"
	}
	res.WriteString(rule + "  Ask" + bar)
	mark, box := "❯", ""
	if top.Multi {
		box = "[ ] "
	}
	res.WriteString("\n\n  " + top.Question + "\n")
	for i, one := range top.Options {
		fmt.Fprintf(&res, "  %s %d. %s%s\n", mark, i+1, box, one.Label)
		if one.Description != "" {
			res.WriteString("       " + one.Description + "\n")
		}
		mark = " "
	}
	fmt.Fprintf(&res, "    %d. %sType something else\n\n  ↑/↓ to navigate · enter to select · esc to cancel\n", len(top.Options)+1, box)
	return res.String()
}

// permission is the prompt for a shell command, with what Claude says it does.
func permission(command, about string) string {
	dashes := strings.Repeat("╌", 60)
	return rule + " Bash command\n " + about + "\n\n" + dashes + "\n " + strings.ReplaceAll(command, "\n", "\n ") + "\n" + dashes + `

 Do you want to proceed?
 ❯ 1. Yes
   2. Yes, and don’t ask again for this
   3. No

 tab to amend · esc to cancel
`
}

// shows puts a screen into the pane of a Claude. One that waits has the session need the user.
func (c *claude) shows(screen string, waits bool) {
	if c.blocks.IsZero() && strings.Contains(screen, recordedLeft) {
		c.blocks = time.Now().Add(106 * time.Second)
	}
	blocks := c.blocks
	// for the server one that stands still is soon that of another prompt
	counts := func(screen string) string {
		left := max(0, time.Until(blocks).Round(time.Second))
		return strings.Replace(screen, recordedLeft, fmt.Sprintf("in %d:%02d,", int(left.Minutes()), int(left.Seconds())%60), 1)
	}
	c.h.app.ChangeSession(c.session, func(s *agtermtest.Session) {
		s.Left.Screen, s.Left.Cursor, s.Left.Live = screen, 2, counts
		for line := range strings.Lines(screen) {
			if before, _, found := strings.Cut(line, "❯"); waits && found {
				s.Left.Cursor = len([]rune(before))
			}
		}
		s.Status, s.StatusPane = "active", "left"
		if waits {
			s.Status = "blocked"
		}
	})
}

// permits has a Claude wait with the prompt for a command. A key of one of its rows or Esc takes it away, as in its terminal.
func (c *claude) permits(command, about string) {
	c.h.t.Helper()
	id := c.dialog("RUN")
	c.talk(prompt("go"), said(about), calls(id, "Bash", row{"command": command, "description": about}))
	c.h.onKeys(c.session, func(keys string) {
		if !slices.Contains([]string{"1", "2", "3", "\x1b"}, keys) {
			return
		}
		c.h.onKeys(c.session, nil)
		c.shows(idleScreen, false)
		_ = c.write(os.O_APPEND, []row{returned(id)})
	})
	c.hook(hooks.Permission, row{"tool_name": "Bash", "tool_input": row{"command": command, "description": about}})
	c.shows(permission(command, about), true)
}

// onKeys has keys that the server types into a session answered by a new screen, or by whatever do does.
func (w *world) onKeys(session string, do func(keys string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.keys[idOf(session)] = do
}

// typed is what the server typed into a session, oldest first.
func (w *world) typed(session string) []string {
	res := []string{}
	for _, one := range w.app.Requests("session.type", "session.paste") {
		if text, _ := one.Args["text"].(string); one.Target == idOf(session) {
			res = append(res, text)
		}
	}
	return res
}
