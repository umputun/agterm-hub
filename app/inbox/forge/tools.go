package forge

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/proc"
)

const (
	// a look runs a program that asks the forge
	toolAgain  = time.Hour
	awayAgain  = 2 * time.Minute // while it is missing or signed out, so that the list comes soon after a login
	toolLimit  = 20 * time.Second
	startLimit = 3 * time.Second // the first look holds up the page
)

// what gh and glab say when nobody is logged in there. An expired login and no network keep the list, which has words
// for these.
var signedOut = regexp.MustCompile(`not logged into any|has not been authenticated with glab|No token found`)

// tool says whether the program for a host can be used.
type tool struct {
	away    bool
	next    time.Time // zero until the first look
	looking bool
}

// lookAt is why the program for a host cannot be used, nil when it can.
func lookAt(ctx context.Context, run Runner, host string, limit time.Duration) error {
	name, missing, login := "glab", errNoGlab, errGlabLogin
	if host == githubHost {
		name, missing, login = "gh", errNoGh, errGhSignedOut
	}
	_, err := run.Run(ctx, proc.Command{Args: []string{name, "auth", "status", "--hostname", host}, Limit: limit})
	if errors.Is(err, exec.ErrNotFound) {
		return missing
	}
	if exit, ok := errors.AsType[*proc.ExitError](err); ok && signedOut.MatchString(string(exit.Output)+exit.Errors) {
		return login
	}
	return nil
}

// lookFirst looks at the programs for these hosts that nobody looked at yet.
func (m *Manager) lookFirst(ctx context.Context, hosts []string) {
	for _, host := range hosts {
		m.mu.Lock()
		_, known := m.tools[host]
		m.mu.Unlock()
		if !known {
			m.found(host, lookAt(ctx, m.opts.Run, host, startLimit))
		}
	}
}

func (m *Manager) found(host string, missing error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	last, wait := m.tools[host], toolAgain
	if missing != nil {
		wait = awayAgain
		if !last.away {
			log.Printf("[INFO] no list of %s: %v", host, missing)
		}
	}
	m.tools[host] = tool{away: missing != nil, next: m.now().Add(wait)}
}

// lookAgain looks at the programs that are due, in the background. The lock is held.
func (m *Manager) lookAgain() {
	hosts := map[string]bool{}
	for _, own := range m.windows {
		for _, host := range own.hosts {
			hosts[host] = true
		}
	}
	for host := range hosts {
		one := m.tools[host]
		if one.looking || m.now().Before(one.next) {
			continue
		}
		one.looking = true
		m.tools[host] = one
		m.wg.Go(func() {
			missing := lookAt(m.ctx, m.opts.Run, host, toolLimit)
			if m.ctx.Err() == nil {
				m.found(host, missing)
			}
		})
	}
}

// readable are the forges of a window whose program can be used, that of most sessions first. The lock is held.
func (m *Manager) readable(own *window) []string {
	var res []string
	for _, host := range own.hosts {
		// the settings can have lost it since
		at := m.set.Hosts.forge(host)
		if one, known := m.tools[host]; at != "" && known && !one.away && !one.next.IsZero() && !slices.Contains(res, at) {
			res = append(res, at)
		}
	}
	return res
}

// Gap is a host that has no list, and why.
type Gap struct {
	Host string
	Why  string
}

// Missing are the hosts of these folders and of the settings that have no list, for one look without a Manager.
func Missing(ctx context.Context, run Runner, set Settings, folders []string) []Gap {
	addresses := make([]string, 0, len(folders))
	for _, folder := range folders {
		addresses = append(addresses, Origin(ctx, run, folder))
	}
	var res []Gap
	for _, host := range set.hostsOf(addresses) {
		if err := lookAt(ctx, run, host, toolLimit); err != nil {
			res = append(res, Gap{Host: host, Why: err.Error()})
		}
	}
	return res
}

// hostsOf are the hosts of these addresses that have a list, those of the forge with most of them first. The repos of the
// settings are for all windows, so with an address at another forge they give no list: it can be a window for work.
func (s Settings) hostsOf(addresses []string) []string {
	count := map[string]int{}
	var res []string
	for _, address := range addresses {
		host, _, _ := strings.Cut(address, "/")
		at := s.Hosts.forge(host)
		if at == "" {
			continue
		}
		count[at]++
		if !slices.Contains(res, host) {
			res = append(res, host)
		}
	}
	slices.SortStableFunc(res, func(a, b string) int { return count[s.Hosts.forge(b)] - count[s.Hosts.forge(a)] })
	if len(s.Repos) > 0 && len(res) == 0 {
		return []string{githubHost}
	}
	return res
}
