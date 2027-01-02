// Package activity counts what was done: the last 30 days and the year of each forge, and what changed in the code of a
// day. It keeps numbers, dates and names of repos, and no word of a stranger.
//
// How a forge is asked, when a month is due and where it is kept is for its caller.
package activity

import (
	"context"
	"encoding/json"

	"github.com/umputun/agterm-hub/app/proc"
)

//go:generate moq -out mocks/runner.go -pkg mocks -skip-ensure -fmt goimports . Runner
//go:generate moq -out mocks/asker.go -pkg mocks -skip-ensure -fmt goimports . Asker
//go:generate moq -out mocks/host.go -pkg mocks -skip-ensure -fmt goimports . Host

// Runner runs git. A proc.Exec is one.
type Runner interface {
	Run(ctx context.Context, cmd proc.Command) ([]byte, error)
}

// Asker asks GitHub.
type Asker interface {
	// Ask puts the data of the answer to a GraphQL query into to.
	Ask(ctx context.Context, query string, values map[string]string, to any) error
}

// Host is one GitLab, as the user signed in there.
type Host interface {
	Name() string
	// Rows is a whole list of the API by its path.
	Rows(ctx context.Context, path string) ([]json.RawMessage, error)
}
