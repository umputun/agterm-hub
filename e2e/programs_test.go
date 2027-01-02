//go:build e2e

package e2e

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/umputun/agterm-hub/app/proc"
)

// programs stand for all that the server runs or asks outside of agterm: gh, glab, git, claude -p and jev. What a test
// gives no answer for fails, as it does without a network.
type programs struct {
	mu      sync.Mutex
	answers []programAnswer
	calls   []proc.Command
	web     func(*http.Request) (*http.Response, error)
}

type programAnswer struct {
	start string // of the command line
	give  func(proc.Command) ([]byte, error)
}

// answer has every command line with this start answered by give. A later answer goes before an earlier one.
func (p *programs) answer(start string, give func(proc.Command) ([]byte, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answers = append(p.answers, programAnswer{start: start, give: give})
}

// says is an answer that is always the same.
func says(text string) func(proc.Command) ([]byte, error) {
	return func(proc.Command) ([]byte, error) { return []byte(text), nil }
}

// ran are the command lines with this start that came so far.
func (p *programs) ran(start string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	res := []string{}
	for _, one := range p.calls {
		if line := lineOf(one); strings.HasPrefix(line, start) {
			res = append(res, line)
		}
	}
	return res
}

// lineOf is the command line, which starts with claude whatever starts that on this Mac.
func lineOf(c proc.Command) string {
	line := strings.Join(c.Args, " ")
	if c.Model.Line != "" {
		return "claude " + line
	}
	return line
}

// Run is a program as the server starts one.
func (p *programs) Run(_ context.Context, c proc.Command) ([]byte, error) {
	line := lineOf(c)
	p.mu.Lock()
	p.calls = append(p.calls, c)
	var give func(proc.Command) ([]byte, error)
	for _, one := range p.answers {
		if strings.HasPrefix(line, one.start) {
			give = one.give
		}
	}
	p.mu.Unlock()
	if give == nil {
		return nil, &proc.ExitError{Code: 1}
	}
	return give(c)
}

// Do is a request of the server to a service.
func (p *programs) Do(r *http.Request) (*http.Response, error) {
	p.mu.Lock()
	web := p.web
	p.mu.Unlock()
	if web == nil {
		return nil, errors.New("no network")
	}
	return web(r)
}
