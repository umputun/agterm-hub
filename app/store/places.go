package store

import "context"

// Place is where the user was on the page of a window, that of a page never opened when there is none.
func (s *Store) Place(ctx context.Context, window string) (Place, error) {
	res := NewPlace(window)
	err := s.view(ctx, "read the place on the page", func(c *conn) error {
		c.one(&res, "SELECT * FROM places WHERE window = ?", window)
		return nil
	})
	return res, err
}

// SavePlace keeps the place of a window, in place of the one before.
func (s *Store) SavePlace(ctx context.Context, p Place) error {
	return s.tx(ctx, "save the place on the page", func(c *conn) error {
		c.put(`INSERT OR REPLACE INTO places
				(window, view, task, chat, sorted, tasks_sorted, full_names, sorted_lists, split)
			VALUES (:window, :view, :task, :chat, :sorted, :tasks_sorted, :full_names, :sorted_lists, :split)`, p)
		return nil
	})
}
