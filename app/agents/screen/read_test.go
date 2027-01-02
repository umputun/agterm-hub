package screen_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agents/screen/internal/screens"
)

const touch = "touch /tmp/probe/made.txt"

func TestDriver_ReadGivesTheFormOfAQuestion(t *testing.T) {
	inBubble(t, "first question", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.turn.Context = "Both are built."
		f.shows(screens.Get("size"), 2)
		got, err := f.Read(t.Context(), claudeLook())
		require.NoError(t, err)
		require.NotNil(t, got.Ask)
		assert.Equal(t, "Both are built.", got.Ask.Context)
		assert.Equal(t, []string{size.Text, toppings.Text}, []string{got.Ask.Questions[0].Text, got.Ask.Questions[1].Text})
		assert.NotNil(t, got.Ask.Questions[0].Notes)
		assert.Nil(t, f.turn.Questions[0].Notes)

		again, err := f.Read(t.Context(), claudeLook())
		require.NoError(t, err)
		assert.Equal(t, got.Key(), again.Key())
		f.asks("q2", size, toppings)
		again, err = f.Read(t.Context(), claudeLook())
		require.NoError(t, err)
		assert.NotEqual(t, got.Key(), again.Key())
	})
	wrapped := func(t *testing.T) string { return swap(t, screens.Get("size"), "2. Medium", "2. Medi\n       um") }
	for name, text := range map[string]string{"a later question": screens.Toppings{}.Screen(), "the last step": screens.Review("Large", "Basil"), "a wrapped option": wrapped(t)} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			f.asks("q", size, toppings)
			f.shows(text, 2)
			got, err := f.Read(t.Context(), claudeLook())
			require.NoError(t, err)
			assert.NotNil(t, got.Keys)
		})
	}
	inBubble(t, "its text field is open", func(t *testing.T, f *fake) {
		f.asks("q", size)
		f.shows(screens.SizeReply("a text"), 13)
		got, err := f.Read(t.Context(), claudeLook())
		require.NoError(t, err)
		assert.Empty(t, got.Key())
		assert.Contains(t, got.Error, `the session is not showing "Pick a size" right now`)
	})
	inBubble(t, "a failed read does not take the form away", func(t *testing.T, f *fake) {
		f.asks("q", size)
		f.textErr = errAway
		_, err := f.Read(t.Context(), claudeLook())
		require.ErrorIs(t, err, errAway)
	})
}

func TestDriver_ReadGivesTheFormOfAPermission(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		look := claudeLook()
		f.turn.Calls = []screen.Call{{ID: "b", Command: touch}}
		f.shows(screens.Get("permission"), 1)
		got, err := f.Read(t.Context(), look)
		require.NoError(t, err)
		require.NotNil(t, got.Permission)
		assert.Equal(t, touch, got.Permission.Command)
		assert.Len(t, got.Permission.Options, 4)

		f.turn.Calls[0].Command = "touch /tmp/probe/ma de.txt"
		got, err = f.Read(t.Context(), look)
		require.NoError(t, err)
		assert.NotNil(t, got.Keys, "a command that the screen does not show")

		f.shows("Running", 2)
		got, err = f.Read(t.Context(), look)
		require.NoError(t, err)
		assert.Equal(t, screen.Prompt{Error: "The session is not showing this prompt right now. Open it to answer."}, got)

		f.textErr = errAway
		got, err = f.Read(t.Context(), look)
		require.NoError(t, err)
		assert.Contains(t, got.Error, "cannot read the pane: ")
		f.textErr = nil

		f.turn.Calls[0].Command = ""
		got, err = f.Read(t.Context(), look)
		require.NoError(t, err)
		assert.Contains(t, got.Error, "it is not a single shell command")

		f.turn.Conversation = "/home/user/another.jsonl"
		got, err = f.Read(t.Context(), look)
		require.NoError(t, err)
		assert.Equal(t, screen.Prompt{}, got)
	})
}

func TestDriver_ReadSaysWhyItCannot(t *testing.T) {
	for name, tt := range map[string]struct {
		state screen.TurnState
		err   error
		want  string
	}{
		"ended":     {screen.Ended, nil, "the session's prompt changed; check it in the session"},
		"too long":  {screen.Unknown, nil, "this request started too far back to check safely; answer it in the session"},
		"no record": {screen.Running, errAway, "this session's history cannot be read here; answer it in the session"},
	} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			f.turn.State, f.turnErr = tt.state, tt.err
			got, err := f.Read(t.Context(), claudeLook())
			require.NoError(t, err)
			assert.Equal(t, screen.Prompt{Error: tt.want}, got)
		})
	}
}

func TestDriver_KeysOfAnEdit(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		edit := screens.Get("edit")
		f.shows(edit, 1)
		got := f.keys(t, claudeLook())
		assert.Equal(t, strings.Trim(from(t, edit, "─"), "\n"), got.Screen)
		assert.Equal(t, []string{"Yes", "Yes, and switch to accept edits for this session (shift+tab)", "No", "Esc, cancel"}, got.Options)
		assert.False(t, got.Stays)
		assert.False(t, got.Cut)
		assert.Nil(t, got.LongCommand)
		assert.Equal(t, "Do you want to make this edit to a.txt?", got.Line())
	})
}

func TestDriver_KeysOnlyOfAPromptThatCanBeAnswered(t *testing.T) {
	for name, change := range map[string]func(f *fake, look *screen.Look){
		"no agent":             func(_ *fake, look *screen.Look) { look.Agent = "" },
		"covered":              func(_ *fake, look *screen.Look) { look.Covered = true },
		"another conversation": func(f *fake, _ *screen.Look) { f.turn.Conversation = "/home/user/another.jsonl" },
		"no log":               func(f *fake, _ *screen.Look) { f.turnErr = errAway },
		"a text field":         func(f *fake, _ *screen.Look) { f.carets[f.at] = 11 },
		"not readable":         func(f *fake, _ *screen.Look) { f.textErr = errAway },
	} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			f.shows(screens.Get("edit"), 1)
			look := claudeLook()
			require.NotNil(t, f.Keys(t.Context(), look))
			change(f, &look)
			assert.Nil(t, f.Keys(t.Context(), look))
		})
	}
}

func TestDriver_KeysKeepTheWordsOfAQuestion(t *testing.T) {
	asked := func(k *screen.Keys) []string { return []string{string(k.Agent), k.Logged, k.Ask, k.Context, k.About} }
	inBubble(t, "from the log", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.turn.Context = "Both are built."
		f.shows(screens.Toppings{}.Screen(), 2)
		assert.Equal(t, []string{"Claude", toppings.Text, "", "Both are built.", ""}, asked(f.keys(t, claudeLook())))
		f.shows(screens.Review("Large", "Basil"), 2)
		assert.Equal(t, []string{"Claude", "", "", "", ""}, asked(f.keys(t, claudeLook())))
	})
	inBubble(t, "from the row under the boxes", func(t *testing.T, f *fake) {
		f.asks("q", size, toppings)
		f.shows(screens.Toppings{Submit: true}.Screen(), 2)
		got := f.keys(t, claudeLook())
		assert.Equal(t, toppings.Text, got.Logged)
		assert.Nil(t, got.Card)
	})
	inBubble(t, "from the other pane", func(t *testing.T, f *fake) {
		look := otherLook(screen.Claude)
		f.asks("q", size)
		f.turn.Context, f.turn.Conversation = "One thing is open.", look.Conversation
		f.shows(screens.Get("size"), 2)
		got := f.keys(t, look)
		assert.Equal(t, []string{"Claude", size.Text, "", "One thing is open.", ""}, asked(got))
		assert.True(t, got.Stays)
		f.turn.AskID = "q2"
		assert.NotEqual(t, got.Key, f.keys(t, look).Key)
		f.turnErr = errAway
		assert.Empty(t, f.keys(t, look).Logged)
	})
	for agent, want := range map[screen.Agent][]string{
		screen.Codex: {"Codex", "", "Would you like to make the following edits?", "", ""}, screen.Agy: {"agy", "", "Tea or coffee?", "", ""}} {
		inBubble(t, string(agent), func(t *testing.T, f *fake) {
			name, caret := "codex_edit", 1
			if agent == screen.Agy {
				name, caret = "agy", 0
			}
			f.shows(screens.Get(name), caret)
			assert.Equal(t, want, asked(f.keys(t, otherLook(agent))))
		})
	}
	inBubble(t, "about a call", func(t *testing.T, f *fake) {
		f.turn.Calls = []screen.Call{{ID: "a", About: "An agent that Claude started asks this."}}
		f.shows(screens.Get("cut_tool"), 1)
		got := f.keys(t, claudeLook())
		assert.Equal(t, []string{"Claude", "", "Do you want to proceed?", "", "An agent that Claude started asks this."}, asked(got))
		assert.True(t, got.Cut)
	})
}

func TestDriver_KeysBeforeTheFirstTurnAreAboutTheFolder(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		link := filepath.Join(t.TempDir(), "link")
		require.NoError(t, os.Symlink(dir, link))
		f.shows(swap(t, screens.Get("trust"), "/home/user/new", dir), 1)
		look := claudeLook()
		look.Conversation = ""
		for folder, want := range map[string]bool{dir: true, link: true, filepath.Dir(dir): false, "": false, dir + "/gone": false} {
			look.Folder = folder
			assert.Equal(t, want, f.Keys(t.Context(), look) != nil, folder)
		}
		look.Folder = dir
		assert.True(t, f.keys(t, look).Stays)
		got, err := f.Read(t.Context(), look)
		require.NoError(t, err)
		assert.NotNil(t, got.Keys)
		f.shows(screens.Get("edit"), 1)
		assert.Nil(t, f.Keys(t.Context(), look))
	})
}

func TestDriver_KeyStaysWhileOnlyTheConversationMoves(t *testing.T) {
	above := "\n⏺ Running 4 commands · 2m 57s…\n"
	for name, tt := range map[string]struct {
		screen string
		caret  int
	}{"a menu": {screens.Get("access"), 3}, "a command": {above + screens.Get("wrapped"), 1}, "a plan": {above + screens.Get("whole_plan"), 1}} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			f.shows(tt.screen, tt.caret)
			got := f.keys(t, claudeLook())
			assert.NotContains(t, got.Screen, "2m 57s")
			f.shows(swap(t, tt.screen, "2m 57s", "2m 59s"), tt.caret)
			f.runs("another")
			assert.Equal(t, got.Key, f.keys(t, claudeLook()).Key)
		})
	}
	inBubble(t, "the mark of a waiting call blinks", func(t *testing.T, f *fake) {
		plan := screens.Get("whole_plan")
		tall := "⏺ Editing\n" + from(t, plan, " Rename src")
		f.shows(tall, 1)
		key := f.keys(t, claudeLook()).Key
		f.shows(swap(t, tall, "⏺", " "), 1)
		assert.Equal(t, key, f.keys(t, claudeLook()).Key)
	})
	inBubble(t, "a countdown quoted over a menu", func(t *testing.T, f *fake) {
		f.shows(" ⚠ Claude Code will automatically block this request in 4:59, to avoid holding up an unattended session\n Do you want to proceed?\n\n"+screens.Get("access"), 3)
		key := f.keys(t, claudeLook()).Key
		time.Sleep(30 * time.Second)
		assert.Equal(t, key, f.keys(t, claudeLook()).Key)
	})
}

func TestDriver_KeyIsOfOnePrompt(t *testing.T) {
	inBubble(t, "the marked row", func(t *testing.T, f *fake) {
		f.shows(screens.Get("wrapped"), 1)
		key := f.keys(t, claudeLook()).Key
		f.shows(swap(t, screens.Get("wrapped"), "❯ 1", "  1", "  2.", "❯ 2."), 1)
		assert.NotEqual(t, key, f.keys(t, claudeLook()).Key)
	})
	// the rule over the question of a plan was taken for the top of a dialog whose top was out of sight
	inBubble(t, "a tall plan", func(t *testing.T, f *fake) {
		plan := screens.Get("whole_plan")
		tall := from(t, plan, " Ready to code?")
		f.shows(tall, 1)
		first := f.keys(t, claudeLook())
		assert.Contains(t, first.Screen, "untracked, so git mv would fail")
		f.shows(swap(t, tall, "src/deep/b.py", "src/deep/c.py"), 1)
		second := f.keys(t, claudeLook())
		assert.NotEqual(t, first.Key, second.Key)
		f.runs("next")
		assert.NotEqual(t, second.Key, f.keys(t, claudeLook()).Key)
	})
	inBubble(t, "the conversation in the other pane", func(t *testing.T, f *fake) {
		f.shows(screens.Get("codex"), 1)
		look := otherLook(screen.Codex)
		key := f.keys(t, look).Key
		f.runs("next")
		assert.Equal(t, key, f.keys(t, look).Key)
		look.Conversation = "/home/user/c.jsonl"
		assert.NotEqual(t, key, f.keys(t, look).Key)
	})
}

func TestDriver_TheCountdownChangesNothing(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		cut := screens.Get("cut")
		f.runs("b", "r")
		f.shows(cut, 1)
		got := f.keys(t, claudeLook())
		assert.Contains(t, got.Screen, "automatically block this request,\n to avoid holding up")
		start := time.Now()
		for _, tt := range []struct {
			after    int
			from, to string
		}{{1, "1:46", "1:45"}, {3, "in 1:46, to avoid", "in\n 1:43, to avoid"}, {46, "1:46", "1m 0s"}, {47, "1:46", "0:59"}, {48, "1:46", "58s"}, {60, "1:46", "0:48"}} {
			time.Sleep(time.Until(start.Add(time.Duration(tt.after) * time.Second)))
			f.shows(swap(t, cut, tt.from, tt.to), 1)
			assert.Equal(t, got.Key, f.keys(t, claudeLook()).Key, tt.to)
		}
	})
	for name, tt := range map[string]struct {
		later time.Duration
		left  string
	}{"the last one ran out": {110 * time.Second, "1:59"}, "it was answered at once": {3 * time.Second, "1:47"}, "nobody looked for a while": {130 * time.Second, "1:30"}} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			f.shows(screens.Get("cut"), 1)
			key := f.keys(t, claudeLook()).Key
			time.Sleep(tt.later)
			f.shows(swap(t, screens.Get("cut"), "1:46", tt.left), 1)
			assert.NotEqual(t, key, f.keys(t, claudeLook()).Key)
			_, err := f.Press(t.Context(), claudeLook(), key, 0)
			refused(t, err, "The session shows something else now, so no key was sent", false)
			assert.Empty(t, f.sent)
		})
	}
	inBubble(t, "codex has no such warning", func(t *testing.T, f *fake) {
		f.shows(swap(t, screens.Get("cut"), "esc to cancel", "press enter to confirm or esc to cancel"), 1)
		assert.Contains(t, f.keys(t, otherLook(screen.Codex)).Screen, "in 1:46")
	})
}

func TestDriver_APromptSaysThatItsStartIsHidden(t *testing.T) {
	cut := screens.Get("cut")
	const row = " ↑ 42 more lines"
	for name, tt := range map[string]struct {
		screen string
		want   bool
	}{"cut": {cut, true}, "one line": {swap(t, cut, row, " ↑ 1 more line"), true}, "whole": {swap(t, cut, row, ""), false},
		"the words in a command": {swap(t, cut, row, "", " │ E", row), false}} {
		inBubble(t, name, func(t *testing.T, f *fake) {
			f.shows(tt.screen, 1)
			assert.Equal(t, tt.want, f.keys(t, claudeLook()).Cut)
		})
	}
}

func longCut(t *testing.T) (shown, script string) {
	t.Helper()
	counted := swap(t, screens.Get("cut"), " │ E\n", strings.Repeat(" │ E\n", 10))
	var b strings.Builder
	for n := range 37 {
		fmt.Fprintf(&b, "echo %d\n", n)
	}
	return counted, b.String() + strings.Repeat("E\n", 10) + "python3 look.py"
}

func uncounted(t *testing.T, text string) string {
	t.Helper()
	return swap(t, text, " in 1:46, to avoid holding up an\n unattended session", ",\n to avoid holding up an unattended session")
}

func reported(id, text string) screen.Command {
	return screen.Command{ID: id, Text: text, Folder: "/home/user/app", At: float64(time.Now().Unix())}
}

func TestDriver_ALongCommandIsKnownWhole(t *testing.T) {
	inBubble(t, "one that is cut", func(t *testing.T, f *fake) {
		counted, script := longCut(t)
		look := claudeLook()
		f.shows(uncounted(t, counted), 1)
		before := f.keys(t, look)
		require.NotNil(t, before.LongCommand)
		assert.Empty(t, before.Whole)
		require.NotNil(t, before.Does)
		assert.Empty(t, *before.Does)

		look.Commands = []screen.Command{reported("a", script)}
		got := f.keys(t, look)
		assert.Equal(t, script, got.Whole)
		assert.Equal(t, "/home/user/app", got.Folder)
		assert.Nil(t, got.Does)
		assert.NotEqual(t, before.Key, got.Key)
		assert.Equal(t, got.Key, f.keys(t, look).Key)
		assert.Equal(t, screen.PermissionLine, got.Line())

		look.Commands = append(look.Commands, reported("b", strings.Replace(script, "echo 0", "echo x", 1)))
		assert.Empty(t, f.keys(t, look).Whole, "two that end so")
	})
	inBubble(t, "one on the screen", func(t *testing.T, f *fake) {
		wrapped := screens.Get("wrapped")
		block := wrapped[strings.Index(wrapped, " │ python3"):strings.Index(wrapped, screens.Dashes(60)+"\n Do you")]
		f.shows(swap(t, wrapped, block, strings.Repeat(" │ echo\n", 9)), 1)
		got := f.keys(t, claudeLook())
		require.NotNil(t, got.LongCommand)
		assert.Equal(t, strings.TrimSpace(strings.Repeat("echo\n", 9)), got.Whole)
		assert.Nil(t, got.Does)
		f.shows(swap(t, wrapped, block, strings.Repeat(" │ echo\n", 5)), 1)
		assert.Nil(t, f.keys(t, claudeLook()).LongCommand)
	})
	inBubble(t, "a short one that is cut", func(t *testing.T, f *fake) {
		const command = "cd a\nmake\nE\npython3 look.py"
		look := claudeLook()
		f.shows(swap(t, uncounted(t, screens.Get("cut")), "42 more", "9 more"), 1)
		cut := f.keys(t, look)
		assert.Equal(t, screen.CardPart{Kind: "command", Head: "End of the command", Text: "E\npython3 look.py"}, cut.Card.Parts[0])
		assert.Equal(t, 9, cut.Card.Hidden)
		look.Commands = []screen.Command{reported("a", command)}
		whole := f.keys(t, look)
		assert.Equal(t, screen.CardPart{Kind: "command", Head: "Command", Text: command}, whole.Card.Parts[0])
		assert.Zero(t, whole.Card.Hidden)
		assert.False(t, whole.Cut)
		assert.Nil(t, whole.LongCommand)
		assert.NotEqual(t, cut.Key, whole.Key)
	})
}

func TestDriver_AnEarlierCommandIsNotTakenForTheNextDialog(t *testing.T) {
	press := func(t *testing.T, f *fake, look screen.Look, after string) {
		t.Helper()
		f.moves[[2]string{f.at, "1"}] = after
		_, err := f.Press(t.Context(), look, f.keys(t, look).Key, 0)
		require.NoError(t, err)
	}
	inBubble(t, "", func(t *testing.T, f *fake) {
		counted, script := longCut(t)
		long := uncounted(t, counted)
		for name, tt := range map[string]struct {
			between func(look screen.Look)
			stays   bool
		}{
			"answered in the session": {func(look screen.Look) {
				f.at = done
				f.LookClear(t.Context(), []screen.Pane{look.Pane}, look.Commands[0].At)
			}, false},
			"answered here":          {func(look screen.Look) { press(t, f, look, done) }, false},
			"a key that did nothing": {func(look screen.Look) { press(t, f, look, long) }, true},
			"looked at while it waits": {func(look screen.Look) {
				f.LookClear(t.Context(), []screen.Pane{look.Pane}, look.Commands[0].At)
			}, true},
		} {
			f.shows(long, 1)
			look := claudeLook()
			look.Pane.ID, look.Commands = name, []screen.Command{reported(name, script)}
			assert.Equal(t, script, f.keys(t, look).Whole, name)
			time.Sleep(time.Minute)
			tt.between(look)
			f.shows(long, 1)
			want := ""
			if tt.stays {
				want = script
			}
			assert.Equal(t, want, f.keys(t, look).Whole, name)
			if !tt.stays {
				look.Commands = append(look.Commands, reported(name+" 2", script))
				assert.Equal(t, script, f.keys(t, look).Whole, name)
			}
		}
	})
	inBubble(t, "by its countdown", func(t *testing.T, f *fake) {
		counted, script := longCut(t)
		look := claudeLook()
		look.Commands = []screen.Command{reported("a", script)}
		for _, tt := range []struct {
			left  string
			after time.Duration
			want  string
		}{{"0:20", 0, script}, {"0:05", 15 * time.Second, script}, {"4:59", time.Second, ""}, {"4:50", 9 * time.Second, ""}} {
			time.Sleep(tt.after)
			f.shows(swap(t, counted, "1:46", tt.left), 1)
			assert.Equal(t, tt.want, f.keys(t, look).Whole, tt.left)
		}
		f.shows(uncounted(t, counted), 1)
		assert.Empty(t, f.keys(t, look).Whole)
	})
}

func TestDriver_LookClearLeavesOutASplitThatIsNotThere(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		f.LookClear(t.Context(), []screen.Pane{{Window: "W1", Session: "S1", Slot: "right"}}, 1)
		assert.Empty(t, f.term.TailCalls())
		assert.Empty(t, f.term.TextCalls())
	})
}

func TestDriver_LookClearReadsNoPaneTwiceForOneCommand(t *testing.T) {
	inBubble(t, "", func(t *testing.T, f *fake) {
		f.shows("Running", 2)
		now := float64(time.Now().Unix())
		panes := []screen.Pane{leftPane, rightPane}
		f.LookClear(t.Context(), panes, now-60)
		assert.Len(t, f.term.TextCalls(), 2)
		f.LookClear(t.Context(), panes, now-60)
		assert.Len(t, f.term.TextCalls(), 2)
		f.LookClear(t.Context(), panes, now)
		assert.Len(t, f.term.TextCalls(), 4)
	})
}
