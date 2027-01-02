package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
)

const (
	limitsWait = 10 * time.Second // the command can ask a server
	allUsed    = 100
)

// Limits is how much of its week each account has used, for the page.
type Limits struct {
	Rows    []Limit           `json:"rows"`
	Full    float64           `json:"full"`    // the percent from which an account counts as full
	Instead map[string]string `json:"instead"` // the account that new tasks of a full one start on
}

// Limit is one account. What nobody knows of it is null.
type Limit struct {
	Name    string   `json:"name"`
	Used    *float64 `json:"used"`    // percent of the week
	Resets  *float64 `json:"resets"`  // when the week ends
	Sampled *float64 `json:"sampled"` // when the number was read
}

// Limits reads the weekly limits with the command of the settings.
func (s *Sessions) Limits(ctx context.Context) (Limits, error) {
	set := s.p.Settings()
	if set.LimitsCommand == "" {
		return Limits{}, refused("the settings have no command for them")
	}
	rows, err := s.readLimits(ctx, set.LimitsCommand)
	if err != nil {
		return Limits{}, err
	}
	res := Limits{Rows: rows, Full: allUsed, Instead: map[string]string{}}
	if set.AccountFull == 0 {
		return res, nil
	}
	res.Full = float64(set.AccountFull)
	l := agents.Limits{Used: usedNow(rows), Full: res.Full}
	for _, a := range s.p.Agents.All() {
		maps.Copy(res.Instead, a.Instead(l))
	}
	return res, nil
}

// readLimits runs the command. docs/limits.md says what it prints.
func (s *Sessions) readLimits(ctx context.Context, command string) ([]Limit, error) {
	ctx, cancel := context.WithTimeout(ctx, limitsWait)
	defer cancel()
	out, err := s.p.Run(ctx, command)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("the command took over %.0f seconds: %w", limitsWait.Seconds(), ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("the command failed: %w", err)
	}
	var read struct {
		Accounts []struct {
			Name   string   `json:"name"`
			Used   *float64 `json:"used"`
			Resets *float64 `json:"resets"`
			Read   *float64 `json:"read"`
			Error  string   `json:"error"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(out, &read); err != nil {
		return nil, fmt.Errorf("the command did not print what docs/limits.md says: %w", err)
	}
	res := make([]Limit, 0, len(read.Accounts))
	for _, a := range read.Accounts {
		if a.Error != "" {
			log.Printf("[WARN] the limit of %s cannot be read: %s", a.Name, a.Error)
		}
		if a.Name != "" {
			res = append(res, Limit{Name: a.Name, Used: a.Used, Resets: a.Resets, Sampled: a.Read})
		}
	}
	return res, nil
}

// usedNow is the used percent of each account with a number. A week that is over has used nothing.
func usedNow(rows []Limit) map[string]float64 {
	now, res := float64(time.Now().UnixMilli())/1e3, map[string]float64{}
	for _, r := range rows {
		if r.Used == nil || r.Sampled == nil || *r.Sampled == 0 {
			continue
		}
		res[r.Name] = math.Max(0, *r.Used)
		if r.Resets != nil && *r.Resets > 0 && *r.Resets <= now {
			res[r.Name] = 0
		}
	}
	return res
}
