package board

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// errHasTask is a text for an item that has a task, which would be lost.
const errHasTask = store.RefusedError("A task works on it already. Open it to send this there")

const errNoItem = store.RefusedError("It is not in the list any more")

// listOf is where an item is listed, and its number there.
func (w *Window) listOf(item inbox.ID) (Lists, int64, error) {
	name, number := item.Split()
	for _, one := range w.Lists {
		if one.Name() == name && number > 0 {
			return one, number, nil
		}
	}
	return nil, 0, errNoItem
}

// Item is what the open item shows beside its row.
func (w *Window) Item(ctx context.Context, id inbox.ID) (any, error) {
	list, number, err := w.listOf(id)
	if err != nil {
		return nil, err
	}
	res, err := list.Details(ctx, number)
	if err != nil {
		return nil, fmt.Errorf("read the item: %w", err)
	}
	return res, nil
}

// ItemPicture is a picture in the thread of an item, by its address there.
func (w *Window) ItemPicture(ctx context.Context, id inbox.ID, address string) (Picture, error) {
	name, number := id.Split()
	if name != w.Forges.Name() {
		return Picture{}, errNoItem
	}
	data, kind, err := w.Forges.Picture(ctx, number, address)
	if err != nil {
		return Picture{}, fmt.Errorf("read a picture of the item: %w", err)
	}
	return Picture{Data: data, Type: kind}, nil
}

// Image is a picture of this window by its name, false for any other name.
func (w *Window) Image(name string) (Picture, bool) {
	data, kind, ok := w.Images.Read(name)
	return Picture{Data: data, Type: kind}, ok
}

// CheckList has a list read again, by its own name. The user pressed for it, or only opened the list.
func (w *Window) CheckList(name string, pressed bool) {
	for _, one := range w.Lists {
		one.Check(name, pressed)
	}
}

// Hide hides an item for as long as it is as the user saw it, or shows it again.
func (w *Window) Hide(ctx context.Context, item inbox.ID, changed string, hide bool) error {
	list, number, err := w.listOf(item)
	if err != nil {
		return err
	}
	if err = list.Hide(ctx, number, changed, hide); err != nil {
		return fmt.Errorf("hide the item: %w", err)
	}
	return nil
}

// SeeItem keeps the version of an item the user has read.
func (w *Window) SeeItem(ctx context.Context, item inbox.ID, changed string) error {
	list, number, err := w.listOf(item)
	if err != nil {
		return err
	}
	if err = list.Look(ctx, w.id, number, changed); err != nil {
		return fmt.Errorf("keep that the item was read: %w", err)
	}
	return nil
}

// Begin starts a task from an item, with the user's own words or with those for a review. An item that has a task gets no
// other one.
func (w *Window) Begin(ctx context.Context, item inbox.ID, text string, pilot int) error {
	return w.write(ctx, func() error { return w.beginOne(ctx, begun{item: item, box: item, text: text, pilot: pilot}) })
}

// BeginAll starts a task from each item the user picked, and gives those that got none with the reason.
func (w *Window) BeginAll(ctx context.Context, items []inbox.ID, text string, pilot int) []tasks.Refusal {
	w.busy.Lock()
	defer w.busy.Unlock()
	defer w.again(ctx)
	res := []tasks.Refusal{}
	if len(items) == 0 {
		return append(res, tasks.Refusal{Error: "Nothing is picked"})
	}
	for _, id := range items {
		if err := w.beginOne(ctx, begun{item: id, text: text, pilot: pilot}); err != nil {
			res = append(res, tasks.Refusal{Item: id, Error: err.Error()})
		}
	}
	return res
}

// begun is an item the user starts a task from.
type begun struct {
	item  inbox.ID
	box   inbox.ID // the item whose box the text was typed in, "" for that over the list
	text  string
	pilot int
}

// beginOne records the task of one item.
func (w *Window) beginOne(ctx context.Context, from begun) error {
	if from.text != "" {
		if err := mail.CheckText(from.text); err != nil {
			return err
		}
	}
	list, number, err := w.listOf(from.item)
	if err != nil {
		return err
	}
	item, err := list.Item(ctx, number)
	if err != nil {
		return err //nolint:wrapcheck // words for the user
	}
	version := ""
	if of, ok := w.request(from.item); ok {
		version = w.Messages.Version(of)
		// the judge can have named a project of another window
		if _, err = w.starts.In(item.Cwd); err != nil {
			item.Cwd = ""
		}
	}
	if item.Cwd == "" {
		return store.RefusedError(item.Begin.NoFolder)
	}
	title, prompt, brief := w.workOn(item, from.text)
	b := store.Beginning{
		Task: store.Task{
			Window:      w.id,
			Project:     item.Cwd,
			Agent:       w.Settings().WorkerAgent,
			Title:       title,
			Pilot:       from.pilot,
			Item:        string(from.item),
			ItemVersion: version,
		},
		Box:   string(from.box),
		Words: prompt,
		Brief: brief,
	}

	// the repo of a project is read from its checkout, which the write must not wait for
	if b.There, err = w.taskOf(ctx, item.Ref); err != nil {
		return err
	}
	_, isNew, err := w.Store.Begin(ctx, b)
	switch {
	case err != nil:
		return store.ForUser(err)
	case from.text != "" && !isNew:
		return errHasTask
	}
	return nil
}

// taskOf is the newest unfinished task that works on an item, 0 for none.
func (w *Window) taskOf(ctx context.Context, ref string) (int64, error) {
	all, err := w.Store.Tasks(ctx, w.id)
	if err != nil {
		return 0, fmt.Errorf("read the tasks: %w", err)
	}
	all = slices.DeleteFunc(all, func(t store.Task) bool { return t.Result > 0 || t.Stage == store.StageHalted })
	lines, err := w.Store.LinesOf(ctx, w.id, store.Filter{Tasks: store.IDs(all)})
	if err != nil {
		return 0, err
	}
	var res int64
	for _, t := range all {
		if slices.Contains(w.maker.WorksFor(ctx, t, store.Typed(lines[t.ID])), ref) {
			res = max(res, t.ID)
		}
	}
	return res, nil
}

// workOn is the title, the first text and the instructions of a task about an item.
func (w *Window) workOn(item inbox.Item, text string) (title, first, brief string) {
	own := w.wordsFor(w.Settings().WorkerAgent)
	it := words.Item{Link: item.URL, About: item.Begin.About}
	typed, names := w.Images.Split(text)
	if strings.TrimSpace(typed) == "" && len(names) == 0 {
		return item.Begin.Title, own.StartItem(item.Begin.Text, it), own.Report()
	}
	// a link in the user's own words would leave it open which of them it is about, so the item comes on its own line
	var parts []string
	for _, part := range []string{typed, item.URL} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	for _, name := range names {
		parts = append(parts, w.Images.Dir()+"/"+name)
	}
	return it.About, strings.Join(parts, "\n"), own.TypedItem(item.Begin.Typed, it)
}

// ReviewLink starts a review of an item at GitHub that a session named by its link.
func (w *Window) ReviewLink(ctx context.Context, item Linked) error {
	link := fmt.Sprintf("https://github.com/%s/%s/%d", item.Repo, item.Kind, item.Number)
	about := fmt.Sprintf("%s %s %d", path.Base(item.Repo), map[string]string{"pull": "PR", "issues": "issue", "discussions": "discussion"}[item.Kind], item.Number)
	return w.write(ctx, func() error {
		d, err := w.Store.Draft(ctx, store.Box{Window: w.id, View: store.ViewTasks})
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("read the box: %w", err)
		}
		if strings.TrimSpace(d.Text) != "" {
			return store.RefusedError("Send or clear the text in the box for a new task first")
		}
		text := store.Entry{
			Window:  w.id,
			View:    store.ViewTasks,
			Text:    w.Words.StartItem("review-item", words.Item{Link: link, About: about}),
			Context: store.ContextSeparate,
		}
		_, err = w.ToSupervisor(ctx, text, store.Draft{Window: w.id, View: store.ViewTasks})
		return err
	})
}
