// Package activity counts what was done: the last 30 days and the year of a forge, and what changed in the code of a
// day.
//
// GitHub and GitLab give the month of the user, each for the tab of its forge. Changes counts the changed lines in the
// projects of a window on one day, for the page about the day.
//
// It exists apart from forge because it asks other questions of the same places, and nothing in it depends on the
// lists.
//
// It is given what runs a program and what asks a forge. When a month is due and where it is kept is up to forge. What
// it gives are numbers, dates, links and the names of repos and tags, and no text of a stranger.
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
