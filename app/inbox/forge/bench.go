package forge

import (
	"cmp"
	"fmt"
	"strings"
)

const errText = shownError("The text for the judge cannot be read")

// Settings are those of the user that this package goes by.
type Settings struct {
	Repos   []string // at GitHub as owner/name, empty for those of the open sessions
	Hosts   Hosts
	Minutes int // between two checks
	// CheckoutFolders are looked through for the checkouts of items
	CheckoutFolders []string

	Judge        string // of public repos at GitHub: claude, codex, agy, local, jev or rules
	JudgePrivate string // of private ones there, or same
	JudgeGitLab  string // or same
	Models       []string
	JevKeyFile   string
	HiddenFolder string // "" to keep what is hidden with the lists
	Home         string // the home folder of the user, for the paths here that start with ~
	// Agents can judge, by their names in the settings. One without a command is here too, and refuses each question
	Agents map[string]Asker
}

// Agent is an agent of the user as a judge.
type Agent struct {
	Asker Asker
	Name  string // for the user, with its model
	Model string // "" for its default
}

// model is the one a judge is set to, "" for its own default.
func (s Settings) model(judge string) string {
	for _, one := range s.Models {
		if name, model, ok := strings.Cut(one, "="); ok && strings.TrimSpace(name) == judge {
			return strings.TrimSpace(model)
		}
	}
	return ""
}

// called is a judge as the user reads it, with its model.
func (s Settings) called(judge string) string {
	name := map[string]string{judgeClaude: "Claude", judgeCodex: "Codex", judgeAgy: "Antigravity", judgeLocal: "Local model", judgeJev: "jev"}[judge]
	if name == "" {
		return "plain rules"
	}
	if model := s.model(judge); model != "" {
		return name + " (" + model + ")"
	}
	return name
}

func (s Settings) public() string { return cmp.Or(s.Judge, judgeClaude) }

// closed is the judge of what is not public. It is jev only when the setting itself says so: the same as jev is claude.
func (s Settings) closed(own string) string {
	if own != "" && own != judgeSame {
		return own
	}
	if s.public() == judgeJev {
		return judgeClaude
	}
	return s.public()
}

// Agent is the agent that judges for a list that is no forge. Own is the setting of that list, same for the judge of
// private repos. Only an agent can judge there, so jev and the rules become Claude.
func (s Settings) Agent(own string) Agent {
	who := s.closed(s.JudgePrivate)
	if own != "" && own != judgeSame {
		who = own
	}
	if who == judgeJev || who == judgeRules {
		who = judgeClaude
	}
	return Agent{Asker: s.Agents[who], Name: s.called(who), Model: s.model(who)}
}

// judges names who judges the items of a forge.
func (s Settings) judges(forge string) string {
	if forge == GitLab {
		return s.called(s.closed(s.JudgeGitLab))
	}
	public, closed := s.called(s.public()), s.called(s.closed(s.JudgePrivate))
	if public == closed {
		return public
	}
	return public + ", private repos by " + closed
}

// bench makes the judges of a check.
type bench struct {
	items  *items
	client Doer
	text   func(name string) (string, error)
	set    Settings
	agents chan struct{} // the places of agents that judge, over all checks
	jevs   chan struct{}
}

// judge is one for the items of a forge, with the login the user has there.
func (b bench) judge(who, forge, login string) (*judge, error) {
	if asker, ok := b.set.Agents[who]; ok {
		name, schema := textGitHub, verdictSchema
		if forge == GitLab {
			name, schema = textGitLab, ticketSchema
		}
		text, err := b.text(name)
		if err == nil {
			text, err = filled(text, struct{ Login string }{login})
		}
		if err != nil {
			return nil, b.unread(name, err)
		}
		return &judge{
			items:  b.items,
			name:   b.set.called(who),
			places: b.agents,
			model:  agent{asker: asker, name: who, model: b.set.model(who), prompt: text, schema: schema},
		}, nil
	}
	if who != judgeJev {
		return &judge{items: b.items, name: b.set.called(who)}, nil
	}
	text, err := b.text(textJev)
	if err != nil {
		return nil, b.unread(textJev, err)
	}
	questions, err := readSheet(text)
	if err != nil {
		return nil, b.unread(textJev, err)
	}
	return &judge{
		items:  b.items,
		name:   b.set.called(who),
		places: b.jevs,
		model: jev{
			client:  b.client,
			keyFile: b.set.JevKeyFile,
			home:    b.set.Home,
			model:   cmp.Or(b.set.model(judgeJev), jevModel),
			text:    text,
			sheet:   questions,
			gitlab:  forge == GitLab,
		},
	}, nil
}

func (bench) unread(name string, err error) error {
	return fmt.Errorf("%w: %s: %w", errText, name, err)
}
