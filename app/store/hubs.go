package store

import "context"

// SaveHub records the session that has the page of a window, in place of the one before.
func (s *Store) SaveHub(ctx context.Context, h Hub) error {
	return s.tx(ctx, "save the hub of a window", func(c *conn) error {
		h.Machine = c.machine
		c.put(`INSERT OR REPLACE INTO hubs (window, machine, socket, session, pane, launcher, url, agent)
			VALUES (:window, :machine, :socket, :session, :pane, :launcher, :url, :agent)`, h)
		return nil
	})
}

// Hubs is the recorded hub of every window, one whose session is gone included.
func (s *Store) Hubs(ctx context.Context) ([]Hub, error) {
	res := []Hub{}
	err := s.view(ctx, "read the hubs", func(c *conn) error {
		c.all(&res, "SELECT * FROM hubs ORDER BY rowid")
		return nil
	})
	return res, err
}

// Hub is that of one window, ErrNotFound for a window that never had one.
func (s *Store) Hub(ctx context.Context, window string) (Hub, error) {
	var res Hub
	err := s.view(ctx, "read the hub of a window", func(c *conn) error {
		if !c.one(&res, "SELECT * FROM hubs WHERE window = ?", window) {
			return ErrNotFound
		}
		return nil
	})
	return res, err
}
