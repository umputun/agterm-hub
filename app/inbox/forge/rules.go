package forge

import "slices"

// ruled is what the rules make of a candidate, by who wrote last. They read no words, so whatever they do not know
// needs the user.
func ruled(c candidate, reason string) verdict {
	needs := verdict{Verdict: "keep", OwedBy: byMaintainer, Reason: reason, Action: reason}
	if c.Kind == kindPR {
		return needs
	}
	humans := c.humans()
	last := c.Author
	if len(humans) > 0 {
		last = humans[len(humans)-1].Author
	}
	if last == c.Login {
		return verdict{Verdict: "keep", OwedBy: byContributor, Reason: "you wrote last", Action: "you wrote last"}
	}
	if slices.Contains([]bucket{ownIssues, assignedIssues}, c.Bucket) && len(humans) > 0 {
		needs.Reason = last + " wrote last"
		needs.Action = needs.Reason
	}
	return needs
}
