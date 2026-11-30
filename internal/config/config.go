// Package config reads the optional JSON file a sysop uses to set
// door defaults. Command-line flags still win when they are typed.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// File is the JSON object in -config.
// A nil pointer means the key was left out, so the door keeps the
// built-in default (or a flag) instead of treating 0 or "" as a choice.
type File struct {
	Host     *string `json:"host"`
	Model    *string `json:"model"`
	System   *string `json:"system"`
	Theme    *string `json:"theme"`
	Width    *int    `json:"width"`
	Idle     *string `json:"idle"`
	Timeout  *string `json:"timeout"`
	MaxMin   *int    `json:"maxmin"`
	Log      *string `json:"log"`
	LogChat  *bool   `json:"logchat"`
	Verbose  *bool   `json:"verbose"`
	Echo     *string `json:"echo"`
	MaxInput *int    `json:"maxinput"`
	Think    *bool   `json:"think"`
	// Tools is nil when the key is left out. The door then behaves as
	// it does today. An empty array means the sysop listed no tools.
	Tools []Tool `json:"tools,omitempty"`
}

// Tool is one command the model may call. The definition lives only in
// the JSON file. Nothing in Go is special to a particular tool.
type Tool struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Params      map[string]string `json:"params"`
	Command     []string          `json:"command"`
	Timeout     string            `json:"timeout,omitempty"`
}

const (
	// DefaultToolTimeout is used when a tool omits timeout.
	DefaultToolTimeout = 10 * time.Second
	// MaxToolTimeout is the longest a tool may run.
	MaxToolTimeout = 60 * time.Second
)

// toolName is the allowed shape of a tool name and a param name.
var toolName = regexp.MustCompile(`^[a-z0-9_]+$`)

// Load reads a JSON config file. Unknown keys are an error so a typo
// does not silently do nothing.
func Load(path string) (File, error) {
	f, err := os.Open(path)
	if err != nil {
		return File{}, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var cfg File
	if err := dec.Decode(&cfg); err != nil {
		return File{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := ValidateTools(cfg.Tools); err != nil {
		return File{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, nil
}

// ValidateTools checks a tools list. Nil is valid.
func ValidateTools(list []Tool) error {
	return File{Tools: list}.validateTools()
}

// validateTools checks the tools array. A missing key (nil slice) is
// valid and changes nothing.
func (f File) validateTools() error {
	seen := map[string]bool{}
	for _, t := range f.Tools {
		if !toolName.MatchString(t.Name) {
			return fmt.Errorf("tool %q: name must match [a-z0-9_]+", t.Name)
		}
		if seen[t.Name] {
			return fmt.Errorf("tool %q: duplicate name", t.Name)
		}
		seen[t.Name] = true
		if len(t.Command) == 0 {
			return fmt.Errorf("tool %q: command is empty", t.Name)
		}
		for _, arg := range t.Command {
			if arg == "" {
				return fmt.Errorf("tool %q: command has an empty argument", t.Name)
			}
		}
		if _, err := t.Duration(); err != nil {
			return err
		}
		for name := range t.Params {
			if !toolName.MatchString(name) {
				return fmt.Errorf("tool %q: param %q must match [a-z0-9_]+", t.Name, name)
			}
		}
		for _, arg := range t.Command {
			if err := checkPlaceholders(t, arg); err != nil {
				return err
			}
		}
	}
	return nil
}

// Duration parses timeout. An empty value is DefaultToolTimeout.
// The result must be greater than zero and at most MaxToolTimeout.
func (t Tool) Duration() (time.Duration, error) {
	if strings.TrimSpace(t.Timeout) == "" {
		return DefaultToolTimeout, nil
	}
	d, err := time.ParseDuration(t.Timeout)
	if err != nil {
		return 0, fmt.Errorf("tool %q: timeout: %w", t.Name, err)
	}
	if d <= 0 || d > MaxToolTimeout {
		return 0, fmt.Errorf("tool %q: timeout %s must be > 0 and <= %s", t.Name, d, MaxToolTimeout)
	}
	return d, nil
}

// checkPlaceholders requires every {name} in arg to be a declared param.
func checkPlaceholders(t Tool, arg string) error {
	for i := 0; i < len(arg); i++ {
		if arg[i] != '{' {
			continue
		}
		rel := strings.IndexByte(arg[i:], '}')
		if rel < 0 {
			return fmt.Errorf("tool %q: unclosed placeholder in %q", t.Name, arg)
		}
		name := arg[i+1 : i+rel]
		if !toolName.MatchString(name) {
			return fmt.Errorf("tool %q: bad placeholder {%s}", t.Name, name)
		}
		if _, ok := t.Params[name]; !ok {
			return fmt.Errorf("tool %q: {%s} is not a param", t.Name, name)
		}
		i += rel
	}
	return nil
}
