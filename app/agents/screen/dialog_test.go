package screen

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents/screen/internal/screens"
)

var (
	sizeAsked     = Question{Text: "Pick a size", Header: "Size", Options: []string{"Small", "Medium", "Large"}}
	toppingsAsked = Question{Text: "Pick toppings", Header: "Toppings", Multi: true, Options: []string{"Cheese", "Olives", "Basil"}}
	fruitAsked    = Question{Text: "Pick a fruit", Header: "Fruit", Options: []string{"Apple", "Pear"}}
)

func regionOf(screen string) dialogRows { return view(screen).region() }

func replaced(t *testing.T, text string, pairs ...string) string {
	t.Helper()
	for pair := range slices.Chunk(pairs, 2) {
		require.Contains(t, text, pair[0])
		text = strings.ReplaceAll(text, pair[0], pair[1])
	}
	return text
}

func from(t *testing.T, text, start string) string {
	t.Helper()
	_, rest, ok := strings.Cut(text, start)
	require.True(t, ok, start)
	return start + rest
}

func TestView_Region(t *testing.T) {
	got := regionOf(screens.Get("size"))
	assert.Equal(t, "  Ask  Size   Toppings   Submit", got[0])
	assert.True(t, got.footed())
	assert.Empty(t, regionOf("⏺ done\n❯ \n"))
	assert.Empty(t, regionOf(""))
	assert.True(t, dialogRows{"Enter to select · Esc to cancel"}.footed())
}

func TestDialogRows_MarksOf(t *testing.T) {
	barred := screens.Get("barred")
	day := Question{Text: "Pick a day for this screen test, which only checks that the widget displays and returns a single choice and " +
		"nothing else: Monday or Tuesday changes no file.", Options: []string{"Monday", "Tuesday"}}
	size := screens.Get("size")
	options := func(names ...string) Question { return Question{Text: "Pick a size", Options: names} }
	multi := sizeAsked
	multi.Multi = true

	tests := []struct {
		name   string
		screen string
		q      Question
		want   []string
	}{
		{"one choice", size, sizeAsked, []string{"", "", ""}},
		{"boxes", screens.Toppings{Olives: true}.Screen(), toppingsAsked, []string{" ", "✔", " "}},
		{"an own answer is begun in the session", replaced(t, screens.Toppings{}.Screen(), "4. [ ]", "4. [✔]"), toppingsAsked, nil},
		{"another order", size, options("Small", "Large", "Medium"), nil},
		{"fewer options", size, options("Small", "Medium"), nil},
		{"a cut label", size, options("Sma", "Medium", "Large"), nil},
		{"boxes expected", size, multi, nil},
		{"the question is only in the echo of the prompt", size, toppingsAsked, nil},
		{"output under the dialog", size + "\nmore output\n", sizeAsked, nil},
		{"the text field is open", screens.FruitReply(""), fruitAsked, nil},
		{"alone in its dialog", screens.Fruit(), fruitAsked, []string{"", ""}},
		{"a longer question", replaced(t, size, "Pick a size\n", "Pick a size for the other item\n"), sizeAsked, nil},
		{"the question is only in a description", replaced(t, size, "  Pick a size\n", "  Pick a color\n", "       Medium\n", "       Pick a size\n"), sizeAsked, nil},
		{"wider than the pane", barred, day, []string{"", ""}},
		{"wider and different", replaced(t, barred, "nothing else", "no more"), day, nil},
		{"no question dialog", replaced(t, barred, "  Ask · Day\n", ""), day, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := regionOf(tt.screen).marksOf(tt.q, false)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want != nil, ok)
		})
	}
}

func TestDialogRows_Reviewed(t *testing.T) {
	qs, picks := []Question{sizeAsked, toppingsAsked}, []Pick{{Choices: []int{2}}, {Choices: []int{0, 2}}}
	good := screens.Review("Large", "Cheese, Basil")
	wrapped := screens.Review("Large", "Cheese,\n             Basil")
	for _, tt := range []struct {
		name   string
		screen string
		picks  []Pick
		want   bool
	}{
		{"these answers", good, picks, true},
		{"an own answer", screens.Review("size 42", "Cheese, Basil"), []Pick{{Text: "size 42"}, picks[1]}, true},
		{"one missing", screens.Review("Large", "Cheese"), picks, false},
		{"another size", screens.Review("Small", "Cheese, Basil"), picks, false},
		{"output under it", good + "\nlater line\n", picks, false},
		{"a question", screens.Get("size"), picks, false},
		{"nothing", "", picks, false},
		{"wrapped", wrapped, picks, true},
		{"a third answer", replaced(t, wrapped, "Basil", "Basil\n  Other:     x"), picks, false},
	} {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, regionOf(tt.screen).reviewed(qs, tt.picks)) })
	}
}

func TestDialogRows_ReviewedQuotesAnOwnAnswer(t *testing.T) {
	qs := []Question{sizeAsked, toppingsAsked}
	for own, shown := range map[string]string{
		"no meat": "no meat", `say "hi", ok`: `"say \"hi\", ok"`, `a\b, c`: `"a\\b, c"`, "none, it’s late": "\"none, it’s\n             late\"", "a <b>, c": `"a <b>, c"`,
	} {
		t.Run(own, func(t *testing.T) {
			got := regionOf(screens.Review("Large", "Basil, "+shown))
			assert.True(t, got.reviewed(qs, []Pick{{Choices: []int{2}}, {Choices: []int{2}, Text: own}}))
			assert.False(t, got.reviewed(qs, []Pick{{Choices: []int{2}}, {Text: own}}))
			assert.False(t, got.reviewed(qs, []Pick{{Choices: []int{2}}, {Choices: []int{2}, Text: own + "!"}}))
		})
	}
}

func TestDialogRows_ReplyField(t *testing.T) {
	const long = "large but thin, 2. and then say it"
	for _, tt := range []struct {
		name   string
		screen string
		q      Question
		want   []string
		holds  string
	}{
		{"not open", screens.Fruit(), fruitAsked, nil, ""},
		{"empty", screens.FruitReply(""), fruitAsked, []string{ownAnswer}, ownAnswer},
		{"typed", screens.FruitReply("a ripe mango"), fruitAsked, []string{"a ripe mango"}, "a ripe mango"},
		{"a row that begins like an option", screens.FruitReply("large but thin,\n       2. and then say it"), fruitAsked, []string{"large but thin,", "2. and then say it"}, long},
		{"the same under boxes", screens.Toppings{Own: "large but thin,\n           2. and then say it", Field: true}.Screen(), toppingsAsked, []string{"large but thin,", "2. and then say it"}, long},
		{"empty under boxes", screens.Toppings{Field: true}.Screen(), toppingsAsked, []string{ownAnswer}, ownAnswer},
		{"words like a box", screens.FruitReply("[1] is best"), fruitAsked, []string{"[1] is best"}, "[1] is best"},
		{"words like a box after one", screens.Toppings{Own: "[1] is best", Field: true}.Screen(), toppingsAsked, []string{"[1] is best"}, "[1] is best"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := regionOf(tt.screen).replyField(tt.q)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want != nil, ok)
			assert.Equal(t, tt.want != nil, fieldHolds(got, tt.holds))
			assert.False(t, fieldHolds(got, tt.holds+" please"))
		})
	}
	assert.False(t, fieldHolds([]string{"a ripe", "mango"}, "a ripemango"))
}

func TestDialogRows_PermissionLabels(t *testing.T) {
	const command = "touch /tmp/probe/made.txt"
	got := regionOf(screens.Get("permission"))
	want := []string{"Yes", "Yes, and don’t ask again for: touch *", "Yes, and switch to auto mode · auto mode handles these prompts for you", "No"}
	assert.Equal(t, want, got.permissionLabels(command))
	assert.Empty(t, got.permissionNote())
	for _, other := range []string{"ls /tmp/x", "", "touch /tmp/probe/made", command + "\nls ~", "touch /tmp/probe/ma de.txt", "touch  /tmp/probe/made.txt", command + " "} {
		assert.Empty(t, got.permissionLabels(other), other)
	}
	assert.Empty(t, regionOf(screens.Get("size")).permissionLabels(command))
	assert.Empty(t, regionOf(replaced(t, screens.Get("permission"), "   4. No", "   5. No")).permissionLabels(command))
	assert.Empty(t, regionOf(replaced(t, screens.Get("permission"), "   4. No", "   A notice")).permissionLabels(command))
	assert.Empty(t, regionOf(replaced(t, screens.Get("permission"), " Bash command\n", " Other tool\n")).permissionLabels(command))

	noted := replaced(t, screens.Get("permission"), "\n Do you want to proceed?", "\n Runs in /home/user/\n probe\n\n Do you want to proceed?")
	assert.Equal(t, want, regionOf(noted).permissionLabels(command))
	assert.Equal(t, "Runs in /home/user/\nprobe", regionOf(noted).permissionNote())
}
