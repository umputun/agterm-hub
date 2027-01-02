package store

import "context"

// states of an approval
const (
	ApprovalAsked    = "asked"
	ApprovalApproved = "approved"
	ApprovalUnknown  = "unknown" // nobody can tell how the submit ended
)

// ByAutopilot approved a draft and not AuthorUser.
const ByAutopilot = "autopilot"

// AskApproval records who approves a draft before the submit goes out. One that is approved already stays as it is.
func (s *Store) AskApproval(ctx context.Context, review, by string) error {
	return s.tx(ctx, "record the approval of a draft", func(c *conn) error {
		c.exec(`INSERT INTO approvals (review, state, "by", at) VALUES (?, ?, ?, ?) ON CONFLICT DO UPDATE
			SET state = excluded.state, "by" = excluded."by", at = excluded.at WHERE state != ?`,
			review, ApprovalAsked, by, c.now(), ApprovalApproved)
		return nil
	})
}

// EndApproval says that the submit ended the draft at a revision.
func (s *Store) EndApproval(ctx context.Context, review string, revision int64) error {
	return s.endApproval(ctx, review, ApprovalApproved, revision)
}

// LoseApproval says that nobody can tell how the submit ended.
func (s *Store) LoseApproval(ctx context.Context, review string) error {
	return s.endApproval(ctx, review, ApprovalUnknown, 0)
}

func (s *Store) endApproval(ctx context.Context, review, state string, revision int64) error {
	return s.tx(ctx, "record how an approval ended", func(c *conn) error {
		c.exec("UPDATE approvals SET state = ?, revision = ? WHERE review = ? AND state = ?", state, revision, review, ApprovalAsked)
		return nil
	})
}

// DropApproval forgets a submit that was refused.
func (s *Store) DropApproval(ctx context.Context, review string) error {
	return s.tx(ctx, "drop an approval", func(c *conn) error {
		c.exec("DELETE FROM approvals WHERE review = ? AND state = ?", review, ApprovalAsked)
		return nil
	})
}

// Approval is how the submit of a draft from the hub went, ErrNotFound when none went out.
func (s *Store) Approval(ctx context.Context, review string) (Approval, error) {
	var res Approval
	err := s.view(ctx, "read an approval", func(c *conn) error {
		if !c.one(&res, "SELECT * FROM approvals WHERE review = ?", review) {
			return ErrNotFound
		}
		return nil
	})
	return res, err
}
