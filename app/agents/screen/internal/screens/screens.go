// Package screens has terminal screens for the tests of agents/screen.
//
// Their words are made up, and their layout is that of Claude Code, Codex and Antigravity: the rows, rules, marks and
// hints that the patterns look for. Get gives one by the name of its file in the folder text, and the functions build
// those that differ in a part, such as the options or what is typed.
package screens

import (
	"embed"
	"fmt"
	"strings"
)

//go:embed text/*.txt
var files embed.FS

const own = "Type something else"

// Get is a recorded screen by its name.
func Get(name string) string {
	data, err := files.ReadFile("text/" + name + ".txt")
	if err != nil {
		panic(fmt.Sprintf("no such screen: %v", err))
	}
	return string(data)
}

// Rule is the solid line over a dialog, of so many columns.
func Rule(n int) string { return strings.Repeat("─", n) }

// Dashes is the dashed line around a block of a dialog, of so many columns.
func Dashes(n int) string { return strings.Repeat("╌", n) }

// SizeReply is the size question with its text field open.
func SizeReply(text string) string {
	if text == "" {
		text = own
	}
	return strings.NewReplacer("  ❯ 1. Small", "    1. Small", "    4. "+own, "  ❯ 4. "+text,
		"↑/↓ to navigate · ←/→ to switch · enter to select", "enter to submit · ctrl+g to edit in Micro").Replace(Get("size"))
}

// Toppings is a question with boxes to tick.
type Toppings struct {
	Cheese, Olives, Basil bool
	Single                bool   // it is the only question of its dialog
	Submit                bool   // the cursor is on its last row
	Field                 bool   // the cursor is in its text field
	Own                   string // what that holds
}

// Screen is the question as the terminal shows it.
func (q Toppings) Screen() string {
	box := func(on bool) string {
		if on {
			return "[✔]"
		}
		return "[ ]"
	}
	mark := func(on bool) string {
		if on {
			return "❯"
		}
		return " "
	}
	bar, last, text, foot := "Ask  Size ✔   Toppings   Submit", "Next", own, "←/→ to switch · enter to select"
	if q.Single {
		bar, last = "Ask · Toppings", "Submit"
	}
	if q.Own != "" {
		text = q.Own
	}
	if q.Field {
		foot = "enter to confirm · ctrl+g to edit in Micro"
	}
	return Get("echo") + fmt.Sprintf(`  %s

  Pick toppings
  %s 1. %s Cheese
           Cheese
    2. %s Olives
           Olives
    3. %s Basil
           Basil
  %s 4. %s %s
  %s    %s

  ↑/↓ to navigate · %s · esc to cancel
`, bar, mark(!q.Submit && !q.Field), box(q.Cheese), box(q.Olives), box(q.Basil), mark(q.Field), box(q.Own != ""), text, mark(q.Submit), last, foot)
}

// Review is the last step of a dialog with two questions.
func Review(size, toppings string) string {
	return Get("echo") + fmt.Sprintf(`  Ask  Size ✔   Toppings ✔   Submit

  Size:      %s
  Toppings:  %s

  ❯ 1. Submit answers
    2. Cancel

  ↑/↓ to navigate · ←/→ to switch · enter to select · esc to cancel
`, size, toppings)
}

// Fruit is a question alone in its dialog.
func Fruit() string { return fruit("❯", " ", own, "↑/↓ to navigate · enter to select") }

// FruitReply is that question with its text field open.
func FruitReply(text string) string {
	if text == "" {
		text = own
	}
	return fruit(" ", "❯", text, "enter to submit · ctrl+g to edit in Micro")
}

func fruit(first, last, text, foot string) string {
	return Get("echo") + fmt.Sprintf(`  Ask · Fruit

  Pick a fruit
  %s 1. Apple
       Apple
    2. Pear
       Pear
  %s 3. %s

  %s · esc to cancel
`, first, last, text, foot)
}
