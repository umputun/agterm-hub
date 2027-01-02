package config

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"gopkg.in/ini.v1"
)

// File is the settings file in the user's folder.
const File = "config"

//go:embed defaults
var defaults embed.FS

// Config is the user's folder over the built-in defaults. A project has no such folder: a cloned repo could then
// change how the hub judges and acts.
type Config struct {
	dir  string
	mu   sync.RWMutex
	opts []Option
	set  Settings
}

// Load reads the folder, which need not be there. It writes nothing.
func Load(dir string) (*Config, error) {
	c := &Config{dir: dir}
	if err := c.Reload(); err != nil {
		return nil, err
	}
	return c, nil
}

// Dir is the user's folder.
func (c *Config) Dir() string { return c.dir }

// Reload reads the settings file again. On an error the settings stay as they were.
func (c *Config) Reload() error {
	// from the reading on, or a value that is set meanwhile would go again
	c.mu.Lock()
	defer c.mu.Unlock()
	path := filepath.Join(c.dir, File)
	data, err := os.ReadFile(path) //nolint:gosec // the user's own folder
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read settings: %w", err)
	}
	opts, err := parse(data)
	if err != nil {
		return fmt.Errorf("read settings from %s: %w", path, err)
	}
	c.opts, c.set = opts, settingsOf(opts)
	return nil
}

// Settings are the values in force. The lists in it are shared and not to be changed.
func (c *Config) Settings() Settings {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.set
}

// Options are all settings with what the settings screen says about them.
func (c *Config) Options() []Option {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.opts)
}

// Set writes one setting into the file and leaves every other line of it as it is. A nil value takes it out again.
func (c *Config) Set(name string, value *string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.opts, func(o Option) bool { return o.Name == name })
	if i < 0 {
		return fmt.Errorf("there is no setting %q", name)
	}
	line := ""
	if value != nil {
		cleaned, err := c.opts[i].clean(*value)
		if err != nil {
			return err
		}
		line = name + " = " + cleaned
	}
	path := filepath.Join(c.dir, File)
	data, err := os.ReadFile(path) //nolint:gosec // the user's own folder
	if errors.Is(err, fs.ErrNotExist) {
		data, err = []byte(template()), nil
	}
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	changed := withLine(string(data), name, line)
	opts, err := parse([]byte(changed))
	if err != nil {
		return fmt.Errorf("read settings from %s: %w", path, err)
	}
	if err := c.write(File, []byte(changed)); err != nil {
		return err
	}
	c.opts, c.set = opts, settingsOf(opts)
	return nil
}

// Text is the user's own text of that name, else the built-in one. A file of the user that is empty counts as empty,
// but as none for a summary, which nothing can write without words.
func (c *Config) Text(name string) (string, error) {
	builtin, err := c.Builtin(name)
	if err != nil {
		return "", err
	}
	own, err := os.ReadFile(filepath.Join(c.dir, filepath.FromSlash(name)))
	if errors.Is(err, fs.ErrNotExist) || err == nil && wordless(name, string(own)) {
		return builtin, nil
	}
	if err != nil {
		return "", fmt.Errorf("read the text %s: %w", name, err)
	}
	return string(own), nil
}

// Builtin is the text of that name as it comes with the program.
func (c *Config) Builtin(name string) (string, error) {
	data, err := defaults.ReadFile("defaults/" + name)
	if err != nil {
		return "", fmt.Errorf("there is no text %q", name)
	}
	return string(data), nil
}

// SetText writes the user's own text of that name. A nil text takes his away, and the built-in one is back.
func (c *Config) SetText(name string, text *string) error {
	if _, err := c.Builtin(name); err != nil {
		return err
	}
	if text != nil {
		if wordless(name, *text) {
			return errors.New("this text has to say something")
		}
		return c.write(name, []byte(*text))
	}
	if err := os.Remove(filepath.Join(c.dir, filepath.FromSlash(name))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("take the text %s away: %w", name, err)
	}
	return nil
}

// wordless tells whether a text that needs words has none. Those are the texts with no placeholders, where nothing else
// can be wrong.
func wordless(name, text string) bool {
	return (strings.HasPrefix(name, "texts/summary-") || name == "texts/judge-messages.md") && strings.TrimSpace(text) == ""
}

// Export writes the settings with all built-in values commented out, and every built-in text, into a folder. It
// leaves files that are there alone and names those it wrote.
func (c *Config) Export(dir string) ([]string, error) {
	files := map[string]string{File: template()}
	names := []string{File}
	for _, t := range c.Texts() {
		text, err := c.Builtin(t.Name)
		if err != nil {
			return nil, err
		}
		files[t.Name] = text
		names = append(names, t.Name)
	}
	to := &Config{dir: dir}
	written := []string{}
	for _, name := range names {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if err := to.write(name, []byte(files[name])); err != nil {
			return written, err
		}
		written = append(written, path)
	}
	return written, nil
}

// write puts a file into the folder in one step, so a reader never sees half of it.
func (c *Config) write(name string, data []byte) error {
	path := filepath.Join(c.dir, filepath.FromSlash(name))
	// a file that links into a folder of the user's own stays a link
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("make the settings folder: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	_, err = tmp.Write(data)
	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("write %s: %w", name, err), os.Remove(tmp.Name()))
	}
	return nil
}

func parse(data []byte) ([]Option, error) {
	// a value stands in its line as it is: its quotes are for a shell, and a backslash at its end takes no other line in
	file, err := ini.LoadSources(ini.LoadOptions{
		IgnoreInlineComment:     true,
		IgnoreContinuation:      true,
		PreserveSurroundedQuote: true,
	}, data)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	if names := file.SectionStrings(); len(names) > 1 {
		return nil, fmt.Errorf("the file has no sections, so take [%s] out", names[1])
	}
	opts := options()
	for _, key := range file.Section("").Keys() {
		i := slices.IndexFunc(opts, func(o Option) bool { return o.Name == key.Name() })
		if i < 0 {
			return nil, fmt.Errorf("there is no setting %q", key.Name())
		}
		if opts[i].Value, err = opts[i].clean(key.Value()); err != nil {
			return nil, err
		}
		opts[i].Own = true
	}
	return opts, nil
}

// template is the settings file with every setting explained and commented out.
func template() string {
	var b strings.Builder
	b.WriteString("# settings of agterm-hub. Take the # away from a line to change it.\n")
	group := ""
	for _, o := range options() {
		if o.Group != group {
			group = o.Group
			fmt.Fprintf(&b, "\n# --- %s ---\n", group)
			if o.Intro != "" {
				fmt.Fprintf(&b, "# %s\n", o.Intro)
			}
		}
		fmt.Fprintf(&b, "\n# %s\n# %s\n", o.Title, o.About)
		if len(o.Choices) > 0 {
			fmt.Fprintf(&b, "# one of: %s\n", strings.Join(o.Choices, ", "))
		}
		fmt.Fprintf(&b, "# %s = %s\n", o.Name, o.Default)
	}
	return b.String()
}

// withLine puts a line in place of those that set name, else right after the comment that shows its built-in value,
// else at the end. An empty line takes the setting out.
func withLine(text, name, line string) string {
	names := func(l string) bool {
		i := strings.IndexAny(l, "=:") // the parser takes both
		return i >= 0 && strings.TrimSpace(l[:i]) == name
	}
	var lines []string
	at := -1
	for l := range strings.SplitSeq(text, "\n") {
		if names(l) {
			at = len(lines) // the last one was in force
			continue
		}
		lines = append(lines, l)
	}
	if line == "" {
		return strings.Join(lines, "\n")
	}
	if at < 0 {
		shown := func(l string) bool { return strings.HasPrefix(l, "#") && names(strings.TrimLeft(l, "# ")) }
		if i := slices.IndexFunc(lines, shown); i >= 0 {
			at = i + 1
		}
	}
	if at >= 0 {
		return strings.Join(slices.Insert(lines, at, line), "\n")
	}
	return strings.TrimRight(text, "\n") + "\n" + line + "\n"
}
