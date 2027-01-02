package mail

import (
	"context"
	"fmt"
	"slices"
	"sync"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/images"
	"github.com/umputun/agterm-hub/app/store"
)

// UnsentStore is the part of the record that Unsent needs.
type UnsentStore interface {
	Draft(ctx context.Context, b store.Box) (store.Draft, error)
	SaveDraft(ctx context.Context, d store.Draft) error
	Entries(ctx context.Context, window string, anyOf ...store.Filter) ([]store.Entry, error)
	Texts(ctx context.Context, window string) ([]string, error)
	Lists(ctx context.Context, window string) (current, filed []store.Task, err error)
}

// UnsentParams is what an Unsent needs.
type UnsentParams struct {
	Window string // its id
	Store  UnsentStore
	Images *images.Images
	Board  Board
}

// Unsent keeps the texts that were not sent, and the pictures that texts name.
type Unsent struct {
	p UnsentParams
	// saving has room for one: who saves a draft, or ends a task with nothing unsent in its box
	saving chan struct{}

	picturing sync.Mutex
	pictured  int64 // the last line whose pictures were looked for
}

// NewUnsent makes an Unsent.
func NewUnsent(p UnsentParams) *Unsent { return &Unsent{p: p, saving: make(chan struct{}, 1)} }

// SaveImage keeps a pasted picture and returns the path a text names it by.
func (u *Unsent) SaveImage(_ context.Context, data []byte) (string, error) {
	path, err := u.p.Images.Save(data)
	if err != nil {
		return "", err //nolint:wrapcheck // words for the user
	}
	return path, nil
}

// SaveDraft keeps an unsent text, and deletes the pictures that nothing names any more.
func (u *Unsent) SaveDraft(ctx context.Context, d store.Draft) error {
	d.Window = u.p.Window
	before, err := u.p.Store.Draft(ctx, d.Box())
	if err != nil {
		return fmt.Errorf("read the unsent text: %w", err)
	}
	return u.tidied(ctx, before.Text, d.Text, func() error {
		// the task of the box can be ending, which an unsent text would stop half way
		defer u.Hold()()
		if err := u.p.Store.SaveDraft(ctx, d); err != nil {
			return fmt.Errorf("keep the unsent text: %w", err)
		}
		return nil
	})
}

// Hold keeps every unsent text from being saved until its result is called.
func (u *Unsent) Hold() (release func()) {
	u.saving <- struct{}{}
	return func() { <-u.saving }
}

// tidied does a write after which a picture can have no text that names it, and deletes those.
func (u *Unsent) tidied(ctx context.Context, before, after string, write func() error) error {
	if !u.p.Images.Drops(before, after) {
		return write()
	}
	// without a round or a send in between, whose new text could name the same picture
	u.p.Board.Lock()
	defer u.p.Board.Unlock()
	had, err := u.p.Store.Texts(ctx, u.p.Window)
	if err != nil {
		return fmt.Errorf("read the texts: %w", err)
	}
	if err = write(); err != nil {
		return err
	}
	has, err := u.p.Store.Texts(ctx, u.p.Window)
	if err != nil {
		return fmt.Errorf("read the texts: %w", err)
	}
	if err := u.p.Images.Tidy(had, has); err != nil {
		// the write is done, and must not be reported as failed
		log.Printf("[WARN] pictures of no text are left: %v", err)
	}
	return nil
}

// KeepPictures copies the pictures that were named since the last look.
func (u *Unsent) KeepPictures(ctx context.Context) error {
	u.picturing.Lock()
	defer u.picturing.Unlock()
	reports := store.Filter{
		After:   u.pictured,
		AnyTask: true,
		Kinds:   []string{store.KindStage, store.KindSaid, store.KindNeed, store.KindResult},
	}
	answers := store.Filter{
		After:   u.pictured,
		Authors: []string{store.AuthorSupervisor},
		Kinds:   []string{store.KindText},
	}
	lines, err := u.p.Store.Entries(ctx, u.p.Window, reports, answers)
	if err != nil {
		return fmt.Errorf("read the new lines: %w", err)
	}
	if len(lines) == 0 {
		return nil
	}
	current, filed, err := u.p.Store.Lists(ctx, u.p.Window)
	if err != nil {
		return fmt.Errorf("read the tasks: %w", err)
	}
	projects := map[int64]string{0: ""}
	for _, t := range slices.Concat(current, filed) {
		projects[t.ID] = t.Project
	}
	for _, line := range lines {
		if project, ok := projects[line.Task]; ok {
			u.p.Images.Keep(line, project)
		}
		u.pictured = line.ID
	}
	return nil
}
