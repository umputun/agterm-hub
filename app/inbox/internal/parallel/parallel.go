// Package parallel runs a number of calls side by side, a few at a time, and cancels the others at the first failure.
//
// A list asks for many repos, threads or chats at once, and one after the other would take minutes. Do runs them with a
// limit, and Safely turns a panic in one into an error, so that odd data from outside does not end the server.
//
// It is for the packages of the lists alone.
package parallel

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
)

// Do runs fn for 0 to n-1, a few at once. The first error ends the others and is returned.
func Do(ctx context.Context, n, atOnce int, fn func(ctx context.Context, n int) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(n, atOnce) {
		wg.Go(func() {
			for i := range next {
				if err := Safely(func() error { return fn(ctx, i) }); err != nil {
					cancel(err)
				}
			}
		})
	}
	for i := range n {
		select {
		case next <- i:
		case <-ctx.Done():
		}
	}
	close(next)
	wg.Wait()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return nil
}

// Safely turns a panic of fn into an error: the server and all tasks on its page run on.
func Safely(fn func() error) (err error) {
	defer func() {
		if what := recover(); what != nil {
			err = fmt.Errorf("it broke: %v\n%s", what, debug.Stack())
		}
	}()
	return fn()
}
