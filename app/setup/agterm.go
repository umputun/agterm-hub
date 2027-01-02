package setup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/umputun/agterm-hub/app/agterm"
)

//go:generate moq -out mocks/agterm.go -pkg mocks -skip-ensure -fmt goimports . Agterm

// OldestAgterm is the first version of agterm the hub works with.
const OldestAgterm = "0.50.0"

const (
	keymapFile = "keymap.conf"
	hooksFile  = "hooks.conf"
)

// Agterm is the running agterm.
type Agterm interface {
	Version(ctx context.Context) (string, error)
	Restoring(ctx context.Context) (agterm.Restoring, error)
}

// versionNumbers is the first number of a version with up to two more after dots: 1.2.3, 1.2 or 1.
var versionNumbers = regexp.MustCompile(`(\d+)(?:\.(\d+))?(?:\.(\d+))?`)

// ownKey is the line of the keymap that has the hub's key, which is the group: command "agterm-hub" ctrl+a>h.
var ownKey = regexp.MustCompile(`^command "` + name + `"\s+(\S+)`)

func (s *Setup) agtermctl() string {
	return s.find("agtermctl", filepath.Join(s.Apps, "agterm.app", "Contents", "MacOS", "agtermctl"))
}

func (s *Setup) control(tool string, args ...string) Command {
	if s.Socket != "" {
		args = append(args, "--socket", s.Socket)
	}
	return Command{Program: tool, Args: args}
}

// said is what agterm answers to one of its list commands.
type said struct {
	Result struct {
		Keymap *keymap `json:"keymap"`
		Hooks  *struct {
			Path string `json:"path"`
		} `json:"hooks"`
	} `json:"result"`
}

func (s *Setup) keymap(ctx context.Context, tool string) (keymap, error) {
	var res said
	if err := s.read(ctx, s.control(tool, "keymap", "list", "--json"), &res); err != nil {
		return keymap{}, err
	}
	if res.Result.Keymap == nil || res.Result.Keymap.Path == "" {
		return keymap{}, errors.New("agterm did not say where its keymap is")
	}
	return *res.Result.Keymap, nil
}

func (s *Setup) hooksPath(ctx context.Context, tool string) (string, error) {
	var res said
	if err := s.read(ctx, s.control(tool, "hooks", "list", "--json"), &res); err != nil {
		return "", err
	}
	if res.Result.Hooks == nil || res.Result.Hooks.Path == "" {
		return "", errors.New("agterm did not say where its hooks are")
	}
	return res.Result.Hooks.Path, nil
}

func (s *Setup) keyLine(key string) string {
	if key != "" {
		key += " "
	}
	return fmt.Sprintf("command %q %s--error-hud %s open %s", name, key, Quote(s.Program), marker)
}

func (s *Setup) startLine() string {
	return "on app.launched " + Quote(s.Program) + " restore " + marker
}

// confPath is where agterm keeps a file when nobody set another folder.
func (s *Setup) confPath(file string) string { return filepath.Join(s.Home, ".config", "agterm", file) }

func leave(path, why string) []Change { return []Change{{Kind: Leave, Path: path, About: why}} }

// planStart is the line that brings the page back.
func (s *Setup) planStart(ctx context.Context, tool string, r *receipt) []Change {
	path, err := s.hooksPath(ctx, tool)
	if err != nil {
		return leave(s.confPath(hooksFile), "agterm did not say where its hooks are: "+err.Error()+".")
	}
	file, err := readLines(path)
	if err != nil {
		return leave(path, "The start hook cannot go into this file: "+err.Error()+".")
	}
	return s.planLine(tool, file, s.startLine(), "A line for agterm that brings the page back after its start.", r)
}

// planKey is the line with the key. The error is a KeyTakenError or a KeyError.
func (s *Setup) planKey(ctx context.Context, tool string, r *receipt) ([]Change, error) {
	keys, file, left := s.keymapFile(ctx, tool)
	if left != nil {
		return left, nil
	}
	own, there := file.own()
	key := strings.ToLower(strings.Join(strings.Fields(s.Key), ""))
	if key == "" {
		key = keyOf(own)
		if !there {
			key = DefaultKey
		}
	}
	about := "An entry in agterm’s command palette that opens the page."
	if key != "" {
		// what the user put into the line can be more than setup writes, such as two keys
		if key != keyOf(own) {
			if err := bindable(key); err != nil {
				return nil, err
			}
		}
		if by := keys.taker(key, file); by != "" {
			return nil, &KeyTakenError{Key: key, By: by}
		}
		about = "A key in agterm that opens the page: " + key + "."
	}
	return s.planLine(tool, file, s.keyLine(key), about, r), nil
}

// keymapFile reads agterm's keys and the file they come from, or says why no line can go into it.
func (s *Setup) keymapFile(ctx context.Context, tool string) (keys keymap, file lineFile, left []Change) {
	keys, err := s.keymap(ctx, tool)
	if err != nil {
		return keys, file, leave(s.confPath(keymapFile), "agterm did not say where its keymap is: "+err.Error()+".")
	}
	if file, err = readLines(keys.Path); err != nil {
		return keys, file, leave(keys.Path, "The key cannot go into this file: "+err.Error()+".")
	}
	_, there := file.own()
	if _, taken := keys.command(name); taken && !there {
		return keys, file, leave(keys.Path, "It has a command named "+name+" that setup did not write. Take that out to get the one of setup.")
	}
	return keys, file, nil
}

// keyOf is the key in the hub's line, or several with a bar between them, "" when the user took it out.
func keyOf(line string) string {
	m := ownKey.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	for one := range strings.SplitSeq(m[1], "|") {
		if _, ok := chords(one); !ok {
			return ""
		}
	}
	return m[1]
}

func (s *Setup) planLine(tool string, file lineFile, line, about string, r *receipt) []Change {
	r.file(file.path)
	// one the user turned off stays off
	if own, there := file.own(); own == line || there && strings.HasPrefix(own, "#") {
		return nil
	}
	return []Change{{Kind: SetLine, Path: file.path, Text: line, About: about}, s.reload(tool, file.path)}
}

func (s *Setup) reload(tool, path string) Change {
	what := "keymap"
	if filepath.Base(path) == hooksFile {
		what = "hooks"
	}
	return Change{
		Kind:    Start,
		Path:    path,
		Command: s.control(tool, what, "reload"),
		About:   "Has agterm read the file again.",
	}
}

// bound looks whether agterm took the key, since it drops one that clashes without an error.
func (s *Setup) bound(ctx context.Context) error {
	keys, err := s.keymap(ctx, s.agtermctl())
	if err != nil {
		return fmt.Errorf("look whether agterm took the key: %w", err)
	}
	file, err := readLines(keys.Path)
	if err != nil {
		return fmt.Errorf("look at the key: %w", err)
	}
	own, _ := file.own()
	key, there := keys.command(name)
	if !there || key == "" && keyOf(own) != "" {
		return errors.New("agterm did not take the key: `agtermctl keymap list` says why, and setup takes another one")
	}
	return nil
}

// removeLine takes the hub's line out of a file, and the file too when setup made it and nothing else is in it.
func (s *Setup) removeLine(path, tool string, r *receipt) []Change {
	file, err := readLines(path)
	if err != nil {
		return leave(path, "The line of the hub, if there is one, has to go by hand: "+err.Error()+".")
	}
	if _, there := file.own(); !there {
		return nil
	}
	res := []Change{{Kind: DropLine, Path: path, About: "Takes the line of the hub out, all else stays."}}
	if strings.TrimSpace(file.without()) == "" && r.made(path) {
		res[0] = Change{Kind: Delete, Path: path, About: "Setup made this file, and only the line of the hub is in it."}
	}
	if tool != "" {
		res = append(res, s.reload(tool, path))
	}
	return res
}

// Older compares versions by their numbers. One without numbers is a build of somebody's own and counts as new.
func Older(version, than string) bool {
	a, b := numbers(version), numbers(than)
	if len(a) == 0 {
		return false
	}
	for i := range b {
		n := 0
		if i < len(a) {
			n = a[i]
		}
		if n != b[i] {
			return n < b[i]
		}
	}
	return false
}

func numbers(version string) []int {
	found := versionNumbers.FindStringSubmatch(version)
	if found == nil {
		return nil
	}
	var res []int
	for _, m := range found[1:] {
		if n, err := strconv.Atoi(m); err == nil {
			res = append(res, n)
		}
	}
	return res
}
