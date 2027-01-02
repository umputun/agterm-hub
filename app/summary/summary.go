// Package summary has an agent write the short texts on a card: what a review is about, and what a long command does.
//
// One sentence in plain words above a diff or a command of twenty lines is meant to make the decision faster. The user
// can turn that off, and pick the model.
//
// There is one Writer for all windows. Review is asked for a review whose text says no decisions by itself, Command for
// a long command that came without a description. Neither waits: the text is nil until it is there. Run writes what was
// asked for, one review and one command at a time, and the last ones are kept in memory.
//
// A stranger can have written what these texts are about, and so can steer them. They are for the eyes of the user
// alone. They never get into a mail, and autopilot does not go by them.
//
// Which agent writes is decided in app/hub, and the prompts are in config.
package summary

import (
	"context"
	"sync"
	"time"
	"unicode/utf8"
)

// names of the texts that tell the agent what to write
const (
	ReviewText  = "texts/summary-review.md"
	CommandText = "texts/summary-command.md"
)

const (
	keptFor   = time.Hour // how long a text stays that nobody looks at
	readMax   = 20_000    // how much of a text the agent gets
	reviewMax = 300
	// a sentence cut short could lose the part that matters, so this is far over the words it is asked for
	commandMax = 600
)

// Settings are those of the user about these texts.
type Settings struct {
	On    bool
	Asker Asker // writes them
	Model string
}

// Texts gives a text the user can replace, by its name.
type Texts interface {
	Text(name string) (string, error)
}

// Writer writes both kinds of texts, one at a time of each. Each is asked for once, also when that failed. It is kept
// in memory alone and forgotten an hour after the last look at it.
type Writer struct {
	settings func() Settings
	reviews  *worker[string]
	commands *worker[command]
}

// command is what an explanation is about.
type command struct {
	Command string `json:"command"`
	Folder  string `json:"folder"`
}

type review struct {
	Title  string   `json:"title"`
	Text   string   `json:"text"`
	Pinned []string `json:"pinned"`
}

// New makes a Writer that does nothing before Run. The settings are read for every text.
func New(texts Texts, settings func() Settings) *Writer {
	a := author{texts: texts}
	return &Writer{
		settings: settings,
		reviews: newWorker[string]("review", func(ctx context.Context, input any) (string, error) {
			return a.ask(ctx, settings(), ReviewText, input, reviewMax)
		}),
		commands: newWorker[command]("command", func(ctx context.Context, input any) (string, error) {
			return a.ask(ctx, settings(), CommandText, input, commandMax)
		}),
	}
}

// Run writes what is wanted until the context ends.
func (w *Writer) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { w.reviews.run(ctx) })
	wg.Go(func() { w.commands.run(ctx) })
	wg.Wait()
}

// Review is what a review is about, by its id, since its text never changes. It is nil while that is written and ""
// when there is none. With whole there is none for a text too long to be read to its end.
func (w *Writer) Review(id, title, text string, pinned []string, whole bool) *string {
	if !w.settings().On || whole && utf8.RuneCountInString(text) > readMax {
		return new("")
	}
	return w.reviews.want(id, func() any {
		return review{Title: title, Text: head(text, readMax), Pinned: append([]string{}, pinned...)}
	})
}

// Command is what a command does, nil while that is written and "" when there is none. One too long to be read whole
// gets none, since its end could be the part that matters.
func (w *Writer) Command(text, folder string) *string {
	if !w.settings().On || utf8.RuneCountInString(text) > readMax {
		return new("")
	}
	key := command{Command: text, Folder: folder}
	return w.commands.want(key, func() any { return key })
}

// head is the first runes of a text.
func head(text string, size int) string {
	n := 0
	for i := range text {
		if n == size {
			return text[:i]
		}
		n++
	}
	return text
}
