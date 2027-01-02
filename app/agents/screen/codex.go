package screen

import (
	"regexp"
	"slices"
	"strings"
)

const codexRuns = "Would you like to run the following command?"

// codexAsksRow is all that codex asks before it does something; other words on its screen can be the conversation above.
var codexAsksRow = pattern(`^\s*(?:` + regexp.QuoteMeta(codexRuns) +
	`|Would you like to (?:make the following edits|grant these permissions|send input to (?:the existing terminal|terminal [^\s]+))\?` +
	`|Do you want to approve network access to ".+"\?)$`)

// codexAsked is the question among the rows over the options. Codex writes more under it, so it has to be one of its own.
func codexAsked(above []string) string {
	asks := slices.DeleteFunc(above, func(ln string) bool { return !codexAsksRow.MatchString(ln) })
	if len(asks) != 1 {
		return ""
	}
	return strings.TrimSpace(asks[0])
}

// codexCard is a command codex asks for. An edit has its lines in the conversation above and gets none.
func codexCard(rows []string) *Card {
	ask, run := -1, -1
	for i, ln := range rows {
		switch {
		case asksRow.MatchString(ln):
			if ask >= 0 {
				return nil
			}
			ask = i
		case ask >= 0 && strings.HasPrefix(ln, "  $ "):
			if run >= 0 {
				return nil
			}
			run = i
		}
	}
	if run < 0 || strings.TrimSpace(rows[ask]) != codexRuns {
		return nil
	}
	command := make([]string, 0, len(rows)-run)
	for _, ln := range rows[run:] {
		command = append(command, strings.TrimPrefix(ln, "  "))
	}
	parts := prose(rows[ask+1:run], "")
	return &Card{
		Ask:   codexRuns,
		Parts: append(parts, CardPart{Kind: "command", Head: commandHead, Text: strings.Join(command, "\n")}),
	}
}
