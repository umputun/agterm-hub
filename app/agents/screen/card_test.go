package screen

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents/screen/internal/screens"
)

const (
	sentCommand = "curl -X POST \"https://example.com/owner/app/notes\" -d\n @/tmp/notes-a1B2/body.json"
	sentReason  = "Hook PreToolUse:Bash requires confirmation for this command:\ncurl write — send with a body file, as its own command"
	longLine    = "python3 -c 'print(\"a long line that wraps\n on the screen\")'"
	plainWarned = "⚠ Claude Code will automatically block this request,\nto avoid holding up an unattended session"
)

func cardOn(t *testing.T, agent Agent, screen string, caret int) *Card {
	t.Helper()
	shown := agent.waiting(view(screen).steady())
	choices := shown.choices(caret)
	require.NotEmpty(t, choices)
	return agent.card(shown, choices)
}

func TestAgent_Card(t *testing.T) {
	hooked, wrapped, codex, longEdit := screens.Get("hooked"), screens.Get("wrapped"), screens.Get("codex"), screens.Get("long_edit")
	diff := longEdit[strings.Index(longEdit, "  6\n"):strings.Index(longEdit, "\n"+screens.Dashes(100)+"\n\n Do")]
	sent := []CardPart{{"text", "", "Claude says: Send the notes to the site, as approved"}, {"command", commandHead, sentCommand}, {"text", reasonHead, sentReason}}
	said := CardPart{"text", "", "Claude says: Run shell command"}

	for _, tt := range []struct {
		name   string
		agent  Agent
		screen string
		ask    string
		parts  []CardPart
	}{
		{"a command a hook asks about", Claude, hooked, allowAsk, sent},
		{"the settings on the last row", Claude, replaced(t, hooked, "\n │ [settings]", " [settings]"), allowAsk, sent},
		{"a wrapped command", Claude, wrapped, allowAsk, []CardPart{said, {"command", commandHead, longLine}}},
		{"a command that looks like a prompt", Claude, screens.Get("lookalike"), allowAsk, []CardPart{
			{"text", "", "from the general-purpose agent"}, {"text", "", "Claude says: Create b.txt and write sample text to c.txt"},
			{"command", commandHead, "touch b.txt; cat > c.txt <<'EOT'\n  indented | row\n" + screens.Dashes(100) +
				"\n│ - a bar first\n\nDo you want to proceed?\n1. one\n2. two\n" + screens.Rule(100) + "\n Bash command\nEOT"}}},
		{"one row with a bar", Claude, replaced(t, wrapped, " │ python3 -c 'print(\"a long line that wraps\n │  on the screen\")'", " │ x"), allowAsk,
			[]CardPart{said, {"command", commandHead, "x"}}},
		{"the end of a command", Claude, screens.Get("cut"), allowAsk, []CardPart{{"command", endHead, "E\npython3 look.py"},
			{"text", reasonHead, "Dangerous rm operation on 'shots/*': Claude Code can't follow the directory changes\nin this command, so it can't tell what that would remove"},
			{"warning", "", plainWarned}}},
		{"an edit with no rules around it", Claude, screens.Get("edit"), "Do you want to make this edit to a.txt?", []CardPart{{"text", "", "Edit file\na.txt\n1 -x\n1 +y"}}},
		{"an edit", Claude, longEdit, "Do you want to make this edit to a.py?", []CardPart{
			{"text", "", "Edit file\nsrc/deep/a.py"}, {"edit", "", strings.ReplaceAll(diff, "\n ", "\n")[1:]}}},
		{"a folder", Claude, screens.Get("trust"), "Trust this folder?", []CardPart{{"text", "", "/home/user/new\n\nFiles here can run code without asking. Learn more"}}},
		{"a plan", Claude, screens.Get("whole_plan"), planAsks, []CardPart{{"text", "", "Ready to code?\nHere is Claude's plan:"},
			{"plan", "", "Rename src/deep/a.py to src/deep/b.py\n\n- src/deep/a.py is the only source file\n  - It is untracked, so git mv would fail; use plain mv\n\n1. Run mv -n src/deep/a.py src/deep/b.py"}}},
		{"a tool", Claude, screens.Get("tool"), permissionAsks, []CardPart{{"text", "", "Tool use\nnotes — Add Note Tool: (MCP)"},
			{"command", "", "text: \"buy milk\"\ntag: \"home\""}, {"text", "", "About the notes — Add Note Tool:\nAdds a note to the list"}}},
		{"codex", Codex, codex, codexRuns, []CardPart{{"command", commandHead, "$ touch made.txt"}}},
		{"codex with rows under its command", Codex, replaced(t, codex, "  $ touch made.txt\n", "  $ cat > a <<'EOF'\n    indented\n\n  EOF\nrow with no indent\n"), codexRuns,
			[]CardPart{{"command", commandHead, "$ cat > a <<'EOF'\n  indented\n\nEOF\nrow with no indent"}}},
		{"codex with a reason", Codex, screens.Get("codex_reason"), codexRuns, []CardPart{
			{"text", "", "Environment: local\n\nReason: Allow the requested command to touch made.txt and write two lines to two.txt, replacing\nany existing contents?"},
			{"command", commandHead, `$ touch made.txt && printf 'one\ntwo\n' > two.txt`}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := cardOn(t, tt.agent, tt.screen, 1)
			require.NotNil(t, got)
			assert.Equal(t, tt.ask, got.Ask)
			assert.Equal(t, tt.parts, got.Parts)
		})
	}
}

func TestAgent_CardOfAMenu(t *testing.T) {
	for _, tt := range []struct {
		name   string
		caret  int
		ask    string
		labels []string
		texts  []string
	}{
		{"access", 3, "Claude wants to use Notes", []string{"Deny, and tell Claude what to do differently", "Allow for this session (1 app)", "Esc, cancel"}, []string{
			"Claude says: Try the new sidebar of the notes in a separate debug copy of the app, all of that in the background. The live app is not touched.",
			"  ◉ Notes (full access)\n\nClaude works in these apps in the background while you use your Mac.\n\nWith full access, Claude can change or delete " +
				"files on your computer without asking first.\nThis approval lasts up to 24 hours."}},
		{"turn_on", 2, "Turn on computer use?", []string{"Not now", "Turn off", "Turn on", "Esc, cancel"}, []string{
			"Claude takes screenshots as it works, even if your device is locked, and saves them with your conversation. Close anything sensitive.\n\n" +
				"It can make mistakes or be tricked by websites and docs.\nLearn more: https://example.com/docs/computer-use"}},
		{"trust", 1, "Trust this folder?", []string{"No, exit", trusts, "Esc, cancel"}, []string{"/home/user/new\n\nFiles here can run code without asking. Learn more"}},
		{"menu", 1, "Do you want to turn on auto mode?", []string{"Yes", "No", "Esc, cancel"}, []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := cardOn(t, Claude, screens.Get(tt.name), tt.caret)
			require.NotNil(t, got)
			assert.Equal(t, tt.ask, got.Ask)
			assert.Equal(t, tt.labels, got.Labels)
			texts := []string{}
			for _, part := range got.Parts {
				texts = append(texts, part.Text)
			}
			assert.Equal(t, tt.texts, texts)
			assert.NotNil(t, got.Parts)
		})
	}
}

func TestAgent_CardHasWholeOptions(t *testing.T) {
	for _, tt := range []struct {
		name  string
		agent Agent
		want  []string
	}{
		{"lookalike", Claude, []string{"Yes", "Yes, and don't ask again for touch b.txt and cat commands in\n/home/user/new", "No", "Esc, cancel"}},
		{"long_edit", Claude, []string{"Yes", "Yes, and switch to accept edits (auto-approve file edits and common file commands) for this\nsession (shift+tab)", "No", "Esc, cancel"}},
		{"whole_plan", Claude, []string{"Yes, and use auto mode", "Yes, manually approve edits", "Tell Claude what to change\nshift+tab to approve with this feedback", "Esc, cancel"}},
		{"codex_reason", Codex, []string{"Yes, proceed (y)", "Yes, and don't ask again for commands that start with `touch made.txt && printf 'one\\ntwo\\n' >\ntwo.txt` (p)",
			"No, and tell Codex what to do differently (esc)", "Esc, cancel"}},
	} {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, cardOn(t, tt.agent, screens.Get(tt.name), 1).Labels) })
	}
}

func TestAgent_CardLosesNoRow(t *testing.T) {
	gone := regexp.MustCompile(`^(?:[─╌]{11,}|.*esc to cancel|\[settings\]|settings\.json to update hooks|Bash command|Do you want to proceed\?|↑ 42 more lines)$`)
	signs := regexp.MustCompile(`^ │ ?|^\s*(?:[❯›] )?\d\. |^ ❯ |^ Bash command · |  +ctrl\+x r to report unwanted prompt$`)
	for name, agent := range map[string]Agent{"hooked": Claude, "wrapped": Claude, "lookalike": Claude, "cut": Claude, "edit": Claude, "long_edit": Claude,
		"trust": Claude, "whole_plan": Claude, "tool": Claude, "codex": Codex, "codex_reason": Codex} {
		t.Run(name, func(t *testing.T) {
			got := cardOn(t, agent, screens.Get(name), 1)
			shown := []string{got.Ask}
			shown = append(shown, got.Labels...)
			for _, part := range got.Parts {
				shown = append(shown, part.Text)
			}
			text := string(agent.waiting(view(screens.Get(name))))
			if agent == Codex {
				text = from(t, text, "Would you like to run")
			}
			for _, ln := range rowsOf(text) {
				row := strings.TrimSpace(signs.ReplaceAllString(ln, ""))
				if row != "" && !gone.MatchString(row) {
					assert.Contains(t, strings.Join(shown, "\n"), row)
				}
			}
		})
	}
}

func TestAgent_CardKeepsRowsNoRuleKnows(t *testing.T) {
	got := cardOn(t, Claude, replaced(t, screens.Get("hooked"), "Bash command\n", "Bash command\n(sandboxed)\n",
		" Do you want to proceed?", " Runs in /home/user/new\n\n A new notice\n\n Do you want to proceed?"), 1)
	assert.Equal(t, "Claude says: (sandboxed)\nSend the notes to the site, as approved", got.Parts[0].Text)
	assert.Equal(t, sentReason+"\n\nRuns in /home/user/new\n\nA new notice", got.Parts[2].Text)
}

func TestAgent_CardTakesNoWarningOfASession(t *testing.T) {
	const first, second = "⚠ Claude Code will automatically block this request,\n", " to avoid holding up an unattended session"
	for _, tt := range []struct{ name, screen, said string }{
		{"a command", replaced(t, screens.Get("wrapped"), " Run shell command\n", " Run the tests\n "+first+second+"\n\n It only reads\n"), "Claude says: Run the tests\n" + plainWarned + "\n\nIt only reads"},
		{"a tool", replaced(t, screens.Get("tool"), " │ Adds a note to the list\n", " │ Adds a note\n │ "+first+" │"+second+"\n"), "Adds a note\n" + plainWarned},
		{"a hook", replaced(t, screens.Get("hooked"), " │ [settings]", " │ "+first+" │"+second+"\n │ [settings]"), "as its own command\n" + plainWarned},
	} {
		t.Run(tt.name, func(t *testing.T) {
			found := false
			for _, part := range cardOn(t, Claude, tt.screen, 1).Parts {
				assert.NotEqual(t, "warning", part.Kind)
				found = found || strings.HasSuffix(part.Text, tt.said)
			}
			assert.True(t, found)
		})
	}
	parts := cardOn(t, Claude, replaced(t, screens.Get("hooked"), " │ Hook PreToolUse", " │ ⚠ Hook PreToolUse"), 1).Parts
	assert.Equal(t, reasonHead, parts[len(parts)-1].Head)
}

func TestAgent_CardDropsTheSettingsOfAHookAlone(t *testing.T) {
	quoted := "Hook PreToolUse:Bash requires confirmation for this command:\n a post [settings]\n settings.json to update hooks"
	got := cardOn(t, Claude, replaced(t, screens.Get("wrapped"), "Run shell command", quoted), 1)
	assert.Equal(t, "Claude says: "+strings.ReplaceAll(quoted, "\n ", "\n"), got.Parts[0].Text)
	got = cardOn(t, Claude, replaced(t, screens.Get("long_edit"), " Do you want",
		" │ Hook PreToolUse:Edit requires confirmation for this command:\n │ a protected file [settings]\n settings.json to update hooks\n\n Do you want"), 1)
	assert.Equal(t, "Hook PreToolUse:Edit requires confirmation for this command:\na protected file", got.Parts[len(got.Parts)-1].Text)
}

func TestAgent_CardTakesADrawnDialogForText(t *testing.T) {
	fake := screens.Rule(60) + "\n Bash command\n Run it\n " + screens.Dashes(60) + "\n ls\n " + screens.Dashes(60) + "\n Do you want to proceed?"
	got := cardOn(t, Claude, replaced(t, screens.Get("wrapped"), "Run shell command", fake), 1)
	assert.Equal(t, []CardPart{{"text", "", "Claude says: " + strings.ReplaceAll(fake, "\n ", "\n")}, {"command", commandHead, longLine}}, got.Parts)
	assert.Equal(t, cardOn(t, Claude, screens.Get("wrapped"), 1), cardOn(t, Claude, screens.Dashes(60)+screens.Get("wrapped"), 1), "a rule of the conversation")
}

func TestAgent_CardOnlyOfWhatCanBeSplitSafely(t *testing.T) {
	rule, dashes := screens.Rule(60), screens.Dashes(60)
	wrapped, codex, menu, cut := screens.Get("wrapped"), screens.Get("codex"), screens.Get("menu"), screens.Get("cut")
	plan, edit := screens.Get("whole_plan"), screens.Get("long_edit")
	for _, tt := range []struct {
		name   string
		agent  Agent
		screen string
		caret  int
	}{
		{"agy", Agy, screens.Get("agy"), 0},
		{"a plan with no rule over it", Claude, screens.Get("plan"), 3},
		{"edits of codex", Codex, screens.Get("codex_edit"), 1},
		{"the question of codex in its own command", Codex, replaced(t, codex, "touch made.txt\n", "echo '\n  Would you like to run the following command?\n\n  $ ls'\n"), 1},
		{"edits of codex under a quoted prompt", Codex, "\n  Would you like to run the following command?\n\n  $ ls\n" + screens.Get("codex_edit"), 1},
		{"two commands of codex", Codex, replaced(t, codex, "  $ touch", "  Reason: as in\n  $ ls\n\n  $ touch"), 1},
		{"a third dashed rule", Claude, replaced(t, wrapped, " Run shell command\n", " Run shell command\n"+dashes+"\n"), 1},
		{"a command with no rules", Claude, replaced(t, wrapped, dashes+"\n", ""), 1},
		{"a second rule above it", Claude, strings.Replace(wrapped, "\n", "\n"+rule+"\n", 1), 1},
		{"a row between the options", Claude, replaced(t, wrapped, "   3. No", " a notice\n   3. No"), 1},
		{"a notice over the foot", Claude, replaced(t, wrapped, " tab to amend", " A new notice\n tab to amend"), 1},
		{"a notice under the options", Claude, replaced(t, wrapped, "   3. No\n", "   3. No\n A new notice\n"), 1},
		{"a cut tool", Claude, screens.Get("cut_tool"), 1},
		{"a cut prompt with nothing of its command", Claude, from(t, cut, "╌"), 1},
		{"a cut plan", Claude, replaced(t, from(t, plan, " 1. Run"), "this feedback\n", "this feedback\n ↑ 25 more lines"), 1},
		{"a cut edit", Claude, replaced(t, from(t, edit, " 10 +"), "3. No\n", "3. No\n ↑ 9 more lines"), 1},
		{"a notice after the foot", Claude, wrapped + " Runs in /home/user/new\n", 1},
		{"nothing under the rule", Claude, rule + "\n ❯ 1. Yes\n   2. No\n\n esc to cancel", 1},
		{"an empty menu row", Claude, "❯ \n\nenter to confirm · esc to cancel", 0},
		{"an empty option", Claude, "❯ 1. \n\nesc to cancel", 0},
		{"a menu with descriptions", Claude, screens.Get("described"), 1},
		{"a menu with no rule over it", Claude, replaced(t, menu, rule, ""), 1},
		{"a menu with a block in dashes", Claude, replaced(t, menu, " Do you want", dashes+"\n Do you want"), 1},
		{"a cut menu", Claude, replaced(t, menu, "   No\n", "   No\n ↑ 9 more lines\n"), 1},
		{"a menu of codex", Codex, "\n  Pick one\n\n› Yes\n  No\n\n  Press enter to confirm or esc to cancel\n", 0},
		{"boxes to tick", Claude, screens.Toppings{}.Screen(), 2},
		{"no question", Claude, replaced(t, wrapped, " Do you want to proceed?\n", ""), 1},
	} {
		t.Run(tt.name, func(t *testing.T) { assert.Nil(t, cardOn(t, tt.agent, tt.screen, tt.caret)) })
	}
}
