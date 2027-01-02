package transcript

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
)

// typedOnly is Claude Code's own words on a skill the model may not start, and a text from the page never counts as typed.
const typedOnly = "only a line that the user types starts it"

var (
	// listedSkill is a line of the list of skills, "- name (args): what it does": its name, which can have colons, and the text.
	listedSkill = regexp.MustCompile(`(?m)^- ([^\s:]+(?::[^\s:]+)*)(?: \([^)]*\))?(?:: (.*))?$`)
	// description is that line of the head of a skill: plain, quoted or folded onto the next line.
	description = regexp.MustCompile(`(?m)^description:[ \t]*(?:[>|][-+]?[ \t]*\n[ \t]+)?(.+)$`)
)

// Skills are those the Claude of a log can run, as Claude Code listed them to it, sorted by name. There are none in a log
// that does not exist or has no listing yet.
func Skills(path string) ([]agents.Skill, error) {
	res := []agents.Skill{}
	f, err := os.Open(path) //nolint:gosec // the path of a log
	if errors.Is(err, fs.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("open the transcript: %w", err)
	}
	defer f.Close()
	found := map[string]string{}
	err = eachLine(f, func(line []byte) error {
		var r struct {
			Attachment struct {
				Type    string   `json:"type"`
				Initial bool     `json:"isInitial"`
				Content string   `json:"content"`
				Names   []string `json:"names"`
			} `json:"attachment"`
		}
		if !bytes.Contains(line, []byte(`"skill_listing"`)) || !decode(line, &r) || r.Attachment.Type != "skill_listing" {
			return nil
		}
		// a listing that is no first one holds only what was added since
		if r.Attachment.Initial {
			clear(found)
		}
		about := map[string]string{}
		for _, m := range listedSkill.FindAllStringSubmatch(r.Attachment.Content, -1) {
			about[m[1]] = m[2]
		}
		for _, name := range r.Attachment.Names {
			found[name] = about[name]
		}
		return nil
	})
	if err != nil {
		return res, fmt.Errorf("read the transcript: %w", err)
	}
	config := filepath.Dir(filepath.Dir(filepath.Dir(path)))
	for _, name := range slices.Sorted(maps.Keys(found)) {
		about := found[name]
		if strings.Contains(about, typedOnly) {
			continue
		}
		if about == "" {
			// the listing has a limited length, and past it the less used skills have their names alone
			about = describedIn(config, name)
		}
		res = append(res, agents.Skill{Name: name, About: about})
	}
	return res, nil
}

// SkillsBefore are the skills in the newest other log of the same project that lists any, for a session that had no turn yet.
func SkillsBefore(path string) ([]agents.Skill, error) {
	type log struct {
		path    string
		changed time.Time
	}
	found, err := os.ReadDir(filepath.Dir(path))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return []agents.Skill{}, fmt.Errorf("list the transcripts: %w", err)
	}
	logs := make([]log, 0, len(found))
	for _, entry := range found {
		at := filepath.Join(filepath.Dir(path), entry.Name())
		if at == path || filepath.Ext(at) != ".jsonl" {
			continue
		}
		// Claude Code deletes old logs, also between two looks
		if st, statErr := os.Stat(at); statErr == nil {
			logs = append(logs, log{path: at, changed: st.ModTime()})
		}
	}
	slices.SortStableFunc(logs, func(a, b log) int { return b.changed.Compare(a.changed) })
	for _, l := range logs {
		if skills, err := Skills(l.path); err != nil || len(skills) > 0 {
			return skills, err
		}
	}
	return []agents.Skill{}, nil
}

// describedIn is what the own file of a skill in a config folder says it is for, "" for a skill from elsewhere.
func describedIn(config, name string) string {
	command := strings.ReplaceAll(name, ":", "/")
	if !filepath.IsLocal(command) {
		return ""
	}
	for _, rel := range []string{filepath.Join("skills", name, "SKILL.md"), filepath.Join("commands", command+".md")} {
		head, err := headOf(filepath.Join(config, rel))
		if err != nil {
			continue
		}
		if m := description.FindStringSubmatch(head); m != nil {
			return strings.Trim(strings.TrimSpace(m[1]), `"'`)
		}
	}
	return ""
}

// headOf is the start of a file, which is where a skill says what it is for.
func headOf(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // a file of the user's own config folder
	if err != nil {
		return "", fmt.Errorf("open the skill: %w", err)
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, 4000))
	if err != nil {
		return "", fmt.Errorf("read the skill: %w", err)
	}
	return strings.ToValidUTF8(string(head), ""), nil
}
