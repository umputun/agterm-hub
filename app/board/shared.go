package board

import (
	"context"

	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
)

// shared is what the parts of the board get of their window. Each of them names what it needs in an interface of its own.
type shared struct{ w *Window }

func (s shared) Lock() { s.w.busy.Lock() }

func (s shared) Unlock() { s.w.busy.Unlock() }

func (s shared) Again(ctx context.Context) { s.w.again(ctx) }

func (s shared) Rows() []*rows.Row { return s.w.rows }

func (s shared) ShowLight(ctx context.Context) error { return s.w.showLight(ctx) }

func (s shared) Write(ctx context.Context, what func() error) error { return s.w.write(ctx, what) }

func (s shared) Refresh(ctx context.Context) error { return s.w.refresh(ctx) }

func (s shared) Look() *live.Look { return s.w.last.Load().look }

func (s shared) Projects() []string { return s.w.last.Load().projects }

func (s shared) Wake() { s.w.Wake() }

func (s shared) Later(do func()) { s.w.job(do) }
