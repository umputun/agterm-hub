package setup

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// DefaultKey opens the page unless the user picks another key.
const DefaultKey = "cmd+shift+h"

// KeyTakenError is a key that something else in agterm has. agterm would give it to neither of the two.
type KeyTakenError struct {
	Key string
	By  string
}

func (e *KeyTakenError) Error() string {
	return fmt.Sprintf("the key %s is taken by %s, so pick another one", e.Key, e.By)
}

// KeyError is a key agterm cannot have.
type KeyError struct {
	Key string
	Why string
}

func (e *KeyError) Error() string { return fmt.Sprintf("the key %q cannot be used: %s", e.Key, e.Why) }

var (
	// namedKeys is a key with a name, up to f20.
	namedKeys = regexp.MustCompile(`^(tab|space|return|delete|left|right|up|down|f([1-9]|1[0-9]|20))$`)
	// functionKey is f and a number, also one that no keyboard has.
	functionKey = regexp.MustCompile(`^f\d+$`)
	modifiers   = map[string]string{"ctrl": "ctrl", "control": "ctrl", "cmd": "cmd", "command": "cmd", "opt": "opt",
		"option": "opt", "alt": "opt", "shift": "shift"}
)

// chords takes a key of agterm's keymap apart, such as ctrl+a>h, and gives each part one spelling.
func chords(key string) ([]string, bool) {
	var res []string
	for part := range strings.SplitSeq(strings.ToLower(strings.Join(strings.Fields(key), "")), ">") {
		// in ctrl++ the second plus is the key
		rest, base := strings.CutSuffix(part, "++")
		var words []string
		if base {
			words = append(strings.Split(rest, "+"), "+")
		} else {
			words = strings.Split(part, "+")
		}
		last := words[len(words)-1]
		if utf8.RuneCountInString(last) != 1 && !namedKeys.MatchString(last) {
			return nil, false
		}
		var held []string
		for _, word := range words[:len(words)-1] {
			mod, ok := modifiers[word]
			if !ok {
				return nil, false
			}
			held = append(held, mod)
		}
		slices.Sort(held)
		res = append(res, strings.Join(append(slices.Compact(held), last), "+"))
	}
	return res, true
}

// bindable tells whether agterm can bind a key at all.
func bindable(key string) error {
	if strings.ContainsAny(key, `|'"\`+"`") {
		return &KeyError{Key: key, Why: "it has to be one key without quotes"}
	}
	parts, ok := chords(key)
	if !ok {
		return &KeyError{Key: key, Why: "write it like cmd+shift+h or ctrl+a>h"}
	}
	if !strings.Contains(strings.TrimSuffix(parts[0], "+"), "+") && !functionKey.MatchString(parts[0]) {
		return &KeyError{Key: key, Why: "it has to start with ctrl, cmd, opt or shift, or be a function key"}
	}
	if slices.ContainsFunc(parts, func(p string) bool { return strings.HasSuffix(p, "+tab") && strings.Contains(p, "ctrl+") }) {
		return &KeyError{Key: key, Why: "agterm switches sessions with ctrl+tab"}
	}
	return nil
}

// keymap is what agterm says about its keys.
type keymap struct {
	Path    string `json:"path"`
	Actions []struct {
		Action     string   `json:"action"`
		Chord      string   `json:"chord"`
		Alternates []string `json:"alternates"`
	} `json:"actions"`
	Commands []struct {
		Name     string `json:"name"`
		Shortcut string `json:"shortcut"`
	} `json:"commands"`
	Menu []struct {
		Title string `json:"title"`
		Chord string `json:"chord"`
	} `json:"menu"`
}

// command is the key of a command in it.
func (k keymap) command(name string) (key string, ok bool) {
	for _, c := range k.Commands {
		if c.Name == name {
			return c.Shortcut, true
		}
	}
	return "", false
}

// taker says what has a key already, "" when it is free. One key also blocks each longer one that starts with it.
func (k keymap) taker(key string, file lineFile) string {
	for one := range strings.SplitSeq(key, "|") {
		if by := k.takerOf(one, file); by != "" {
			return by
		}
	}
	return ""
}

func (k keymap) takerOf(key string, file lineFile) string {
	for _, a := range k.Actions {
		by := "“" + strings.ReplaceAll(a.Action, "_", " ") + "”"
		if clash(key, a.Chord) || slices.ContainsFunc(a.Alternates, func(alt string) bool { return clash(key, alt) }) {
			return by
		}
	}
	for _, c := range k.Commands {
		if c.Name != name && slices.ContainsFunc(strings.Split(c.Shortcut, "|"), func(alt string) bool { return clash(key, alt) }) {
			return "your command “" + c.Name + "”"
		}
	}
	for _, m := range k.Menu {
		if clash(key, m.Chord) {
			return "“" + m.Title + "” in the menu"
		}
	}
	// agterm does not list this one, and the system takes the key before agterm sees it
	for _, line := range file.lines {
		if words := strings.Fields(line); len(words) > 1 && words[0] == "global-hotkey" && clash(key, words[1]) {
			return "the key for agterm’s quick terminal"
		}
	}
	return ""
}

// clash tells whether one key is the other one or the start of it.
func clash(one, other string) bool {
	a, ok := chords(one)
	b, also := chords(other)
	if !ok || !also {
		return false
	}
	n := min(len(a), len(b))
	return slices.Equal(a[:n], b[:n])
}
