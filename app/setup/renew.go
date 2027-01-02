package setup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	log "github.com/go-pkgz/lgr"
)

// Renew brings what setup installed in the agents and the skills up to date with this release, once for each. It adds
// nothing where setup installed nothing or the user took it out, and leaves the files of agterm and those the user has
// changed alone. After an error the next start tries again.
func (s *Setup) Renew(ctx context.Context) error {
	had := s.receipt()
	if s.Version == "" || had.Version == s.Version || len(had.Configs) == 0 && len(had.Files) == 0 && len(had.Sums) == 0 {
		return nil
	}
	r := s.receipt()
	plan, err := s.renewal(ctx, &r)
	if err != nil {
		return err
	}
	had.Sums = r.Sums
	if slices.ContainsFunc(plan, func(c Change) bool { return c.Kind == Write }) {
		if err = writeFile(s.receiptPath(), had.text(), 0o600, 0o700); err != nil {
			return err
		}
	}
	for _, c := range plan {
		log.Printf("[INFO] renew: %s", c)
	}
	if err = s.Apply(ctx, plan); err != nil {
		return err
	}
	old, err := s.Outdated(ctx)
	if err == nil && old {
		err = errors.New("an agent still has the old files")
	}
	if err != nil {
		return fmt.Errorf("look at what was renewed: %w", err)
	}
	had.Version = s.Version
	return writeFile(s.receiptPath(), had.text(), 0o600, 0o700)
}

// renewal is what each agent has to renew, and the skills that are still where setup put them.
func (s *Setup) renewal(ctx context.Context, r *receipt) ([]Change, error) {
	var plan []Change
	for _, a := range s.maintained(r) {
		changes, err := a.Renewal(ctx)
		if err != nil {
			return nil, fmt.Errorf("look what to renew: %w", err)
		}
		plan = append(plan, changes...)
	}
	had := slices.Clone(r.Files)
	skills, err := s.checkSkills(r)
	if err != nil {
		return nil, err
	}
	for _, c := range skills {
		for _, one := range c.Changes {
			if one.Kind == Write && slices.Contains(had, one.Path) && isThere(one.Path) {
				plan = append(plan, one)
			}
		}
	}
	return plan, nil
}

// Edited are the files the user has changed that this program has another text for than setup last knew of.
func (s *Setup) Edited() []string {
	files := s.left()
	res := make([]string, 0, len(files))
	for _, c := range files {
		res = append(res, c.Path)
	}
	return res
}

// Keep notes that the user keeps those files as they are, so Edited has them again only with the next new text.
func (s *Setup) Keep() error {
	r, files := s.receipt(), s.left()
	if len(files) == 0 {
		return nil
	}
	for _, c := range files {
		r.wrote(c.Path, c.Text)
	}
	return writeFile(s.receiptPath(), r.text(), 0o600, 0o700)
}

// left are those files with the text of this program.
func (s *Setup) left() []Change {
	r := s.receipt()
	var res []Change
	for _, a := range s.maintained(&r) {
		res = append(res, a.Edited()...)
	}
	text, err := s.skill("")
	for _, path := range r.Files {
		if err == nil && filepath.Base(path) == skillFile && foreign(path) == "" && r.edited(path, text) {
			res = append(res, Change{Kind: Leave, Path: path, Text: text})
		}
	}
	return slices.DeleteFunc(res, func(c Change) bool { return slices.Contains(r.Sums[c.Path], sum(c.Text)) })
}
