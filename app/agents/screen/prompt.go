package screen

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// Prompt is what a session asks, as the page draws it: at most one of its fields is set, none when nothing can be
// answered here.
type Prompt struct {
	Ask        *Ask
	Permission *Permission
	Keys       *Keys
	Error      string // why it cannot be answered here
}

// Ask is a question dialog, answered with Driver.Answer.
type Ask struct {
	Kind      string     `json:"kind"`
	Key       string     `json:"key"`
	Questions []Question `json:"questions"`
	Context   string     `json:"context"` // what the session said before it, markdown
}

// Permission is a Bash command to allow, answered with Driver.Permit.
type Permission struct {
	Kind    string   `json:"kind"`
	Command string   `json:"command"`
	Note    string   `json:"note"` // what the dialog says of it, such as the folder it runs in
	Options []string `json:"options"`
	Key     string   `json:"key"`
}

// Keys is any other prompt, answered with Driver.Press.
type Keys struct {
	Kind    string   `json:"kind"`
	Key     string   `json:"key"`
	Screen  string   `json:"screen"`
	Cut     bool     `json:"cut"`    // its start is not on that screen
	Card    *Card    `json:"card"`   // nil for one that can only be shown as the screen
	Agent   Agent    `json:"agent"`  // who asks
	Logged  string   `json:"logged"` // the question as the log has it, markdown
	About   string   `json:"about"`
	Ask     string   `json:"ask"` // the question as the screen has it, plain text
	Context string   `json:"context"`
	Options []string `json:"options"`
	Stays   bool     `json:"stays"` // Esc would do harm, so it cannot be closed
	*LongCommand
}

// LongCommand is a command that is not read at a glance.
type LongCommand struct {
	Whole string `json:"whole"` // "" when only its end is known
	// Does is what the command does. It is nil here for one that is known whole, for the caller to have it explained.
	Does   *string `json:"does"`
	Folder string  `json:"-"` // where it runs
}

// Card is a prompt taken apart.
type Card struct {
	Ask    string     `json:"ask"`
	Parts  []CardPart `json:"parts"`
	Labels []string   `json:"labels"` // the options, the wrapped ones whole
	Hidden int        `json:"hidden"` // rows of the command that the pane hides
}

// CardPart is one block of a card. Kind is text, command, edit, plan or warning.
type CardPart struct {
	Kind string `json:"kind"`
	Head string `json:"head"`
	Text string `json:"text"`
}

// MarshalJSON writes the prompt in the shape of its kind, {} for none.
func (p Prompt) MarshalJSON() ([]byte, error) {
	var v any = struct{}{}
	switch {
	case p.Ask != nil:
		v = p.Ask
	case p.Permission != nil:
		v = p.Permission
	case p.Keys != nil:
		v = p.Keys
	case p.Error != "":
		v = map[string]string{"error": p.Error}
	}
	res, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("write a prompt: %w", err)
	}
	if p.Permission != nil || p.Keys != nil {
		return []byte(Visible(string(res))), nil
	}
	return res, nil
}

// Visible is a text with the characters written out that are not drawn themselves. Some of them turn the order of the
// text around them, so a command would read as another one than runs.
func Visible(text string) string {
	var res strings.Builder
	for _, r := range text {
		if unicode.Is(unicode.Cf, r) {
			fmt.Fprintf(&res, "<U+%04X>", r)
			continue
		}
		res.WriteRune(r)
	}
	return res.String()
}

// Key names the very prompt an answer is for, "" for one that takes none.
func (p Prompt) Key() string {
	switch {
	case p.Ask != nil:
		return p.Ask.Key
	case p.Permission != nil:
		return p.Permission.Key
	case p.Keys != nil:
		return p.Keys.Key
	}
	return ""
}

// PermissionLine is what a row says of a prompt that does not tell what it asks.
const PermissionLine = "It waits for a permission"

// Line is what the prompt asks in one line for its row, from its screen alone: the log can name a call that only runs
// beside it.
func (k *Keys) Line() string {
	if k.Card == nil {
		for _, s := range []string{k.Ask, k.Logged} {
			if s != "" {
				return s
			}
		}
		return PermissionLine
	}
	for _, part := range k.Card.Parts {
		if part.Head == commandHead {
			return "It wants to run: " + part.Text
		}
	}
	if k.Card.Hidden > 0 {
		return PermissionLine
	}
	return k.Card.Ask
}

// keyOf is a short name for exactly these values.
func keyOf(parts ...any) string {
	h := sha256.New()
	for _, part := range parts {
		_, _ = fmt.Fprintf(h, "%#v\n", part) // a hash takes everything, and a quoted text has no line end
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}
