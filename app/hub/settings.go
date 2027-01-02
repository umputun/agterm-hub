package hub

import (
	"errors"
	"maps"
	"slices"

	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/words"
)

// preferences are the user's folder as the settings screen writes it: a text with an error in it does not get there.
type preferences struct {
	*config.Origins
	words *words.Words
	home  string
	saved func() // called after a text was written or taken away
}

const jev = "jev" // the judge that needs a key

// Options are all settings. Without a key jev is not among the choices, unless it is chosen already.
func (p preferences) Options() []config.Option {
	res := p.Config.Options()
	if forge.HasKey(p.Settings().JevKeyFile, p.home) {
		return res
	}
	for i, o := range res {
		if o.Value != jev {
			res[i].Choices = slices.DeleteFunc(slices.Clone(o.Choices), func(c string) bool { return c == jev })
		}
	}
	return res
}

// SetText writes a text of the user that has no error, or takes it away.
func (p preferences) SetText(name string, text *string) error {
	if text != nil {
		if err := errors.Join(p.words.Check(name, *text), forge.CheckText(name, *text)); err != nil {
			return err
		}
	}
	if err := p.Origins.SetText(name, text); err != nil {
		return err //nolint:wrapcheck // the user reads it beside the text
	}
	p.saved()
	return nil
}

// Problems are the errors in the user's own texts, which can have been written in an editor.
func (p preferences) Problems() map[string]string {
	res := maps.Clone(p.words.Problems())
	for _, t := range p.Texts() {
		if !t.Own {
			continue
		}
		text, err := p.Text(t.Name)
		if err == nil {
			err = forge.CheckText(t.Name, text)
		}
		if err != nil {
			res[t.Name] = err.Error()
		}
	}
	return res
}
