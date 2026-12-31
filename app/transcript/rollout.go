package transcript

import (
	"context"
	"io"
	"slices"
	"strings"
)

// a rollout reports cumulative output tokens. Read the counter outside the
// spans too, so time spent on other tasks never gets charged to this one.
type rolloutRow struct {
	Type      string `json:"type"`
	Timestamp stamp  `json:"timestamp"`
	Payload   struct {
		Type   string `json:"type"`
		Model  string `json:"model"`
		Effort string `json:"effort"`
		Info   *struct {
			Total struct {
				Output int `json:"output_tokens"`
			} `json:"total_token_usage"`
		} `json:"info"`
		Item struct {
			Type    string   `json:"type"`
			ID      string   `json:"id"`
			Command []string `json:"command"`
			Exit    *int     `json:"exit_code"`
			Output  string   `json:"aggregated_output"`
		} `json:"item"`
	} `json:"payload"`
}

func (c *counter) rollout(ctx context.Context, r io.Reader, id string, spans []Span) (bool, error) {
	found, previous := false, 0
	err := eachLine(r, func(line []byte) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var row rolloutRow
		if !decode(line, &row) || row.Timestamp == 0 {
			return nil
		}
		at := float64(row.Timestamp)
		inside := slices.ContainsFunc(spans, func(s Span) bool { return s.Since <= at && at <= s.Until })
		p := row.Payload
		if row.Type == "event_msg" && p.Type == "token_count" && p.Info != nil {
			total := p.Info.Total.Output
			if inside && total > previous {
				c.tokens[id] += total - previous
				found = true
			}
			previous = total
			return nil
		}
		if inside && c.rolloutWork(row) {
			found = true
		}
		return nil
	})
	return found, err
}

// context and tool records precede finish. task_complete can arrive after
// finish and by itself carries none of the statistics shown on the page.
func (c *counter) rolloutWork(row rolloutRow) bool {
	p := row.Payload
	if row.Type == "turn_context" && p.Model != "" {
		add(&c.facts.Models, p.Model)
		if p.Effort != "" {
			add(&c.facts.Efforts, p.Effort)
		}
		return true
	}
	item := p.Item
	if row.Type != "event_msg" || p.Type != "item_completed" || item.Type != "CommandExecution" || len(item.Command) == 0 {
		return false
	}
	c.command(item.ID, strings.Join(item.Command, " "))
	if item.Exit != nil && *item.Exit == 0 && item.ID != "" {
		c.output(item.ID, item.Output)
	}
	return true
}
