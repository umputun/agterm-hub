package board

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/umputun/agterm-hub/app/store"
)

// recent is how many texts and finished tasks a look goes back.
const recent = 20

// chat is one chat that was not cleared, with all of its lines.
type chat struct {
	store.Chat
	lines []store.Entry
}

// chats are those that were not cleared, the one with the user's newest question first.
func (w *Window) chats(ctx context.Context) ([]chat, error) {
	all, err := w.Store.Chats(ctx, w.id)
	if err != nil {
		return nil, fmt.Errorf("read the chats: %w", err)
	}
	if len(all) == 0 {
		return nil, nil
	}
	lines, err := w.Store.Entries(ctx, w.id, store.Filter{OpenChats: true})
	if err != nil {
		return nil, fmt.Errorf("read the lines of the chats: %w", err)
	}
	of, newest := map[int64][]store.Entry{}, map[int64]int64{}
	for _, e := range lines {
		of[e.Chat] = append(of[e.Chat], e)
		if e.Author == store.AuthorUser {
			newest[e.Chat] = e.ID
		}
	}
	var res []chat
	for _, c := range all {
		if len(of[c.ID]) > 0 {
			res = append(res, chat{Chat: c, lines: of[c.ID]})
		}
	}
	slices.SortStableFunc(res, func(a, b chat) int { return cmp.Compare(newest[b.ID], newest[a.ID]) })
	return res, nil
}

// talk is what Tasks shows of it: what the user typed there, and what was said to that since the last text and is not
// hidden.
func (w *Window) talk(ctx context.Context, chats []chat) (given, said []store.Entry, err error) {
	views := []string{store.ViewTasks, store.ViewAsked}
	given, err = w.Store.Newest(ctx, w.id, recent, store.Filter{Views: views, Authors: []string{store.AuthorUser}, NoTask: true})
	if err != nil {
		return nil, nil, fmt.Errorf("read the texts: %w", err)
	}
	said, err = w.Store.Newest(ctx, w.id, recent, store.Filter{Views: views, Authors: []string{store.AuthorSupervisor}, Kinds: []string{store.KindText}})
	if err != nil {
		return nil, nil, fmt.Errorf("read what was said: %w", err)
	}
	// a question that was taken back has no line any more, only what was said to it. One in a chat that was cleared counts
	// here too, or an older answer would come up again
	newest := int64(0)
	for _, e := range given {
		newest = max(newest, e.ID)
	}
	for _, e := range said {
		newest = max(newest, e.ReplyTo)
	}
	gone := func(e store.Entry) bool {
		return e.Chat > 0 && !slices.ContainsFunc(chats, func(c chat) bool { return c.ID == e.Chat })
	}
	given = slices.DeleteFunc(given, gone)
	said = slices.DeleteFunc(said, func(e store.Entry) bool { return e.ID <= newest || e.State == store.StateHidden || gone(e) })
	return given, said, nil
}

// entry is a line of the record, an empty one when it is not there.
func (w *Window) entry(ctx context.Context, id int64) (store.Entry, error) {
	if id == 0 {
		return store.Entry{}, nil
	}
	e, err := w.Store.Entry(ctx, w.id, id)
	if err != nil {
		return store.Entry{}, ignoreMissing(err)
	}
	return e, nil
}

func ignoreMissing(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return fmt.Errorf("read the record: %w", err)
}
