// Package config reads the optional JSON file a sysop uses to set
// door defaults. Command-line flags still win when they are typed.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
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
	// RecallCommand is an optional argv run once at session startup.
	// Empty or omitted means the door does not recall caller facts.
	RecallCommand []string `json:"recall_command,omitempty"`
	// RecallTimeout is an optional Go duration for recall_command.
	// Empty means DefaultRecallTimeout.
	RecallTimeout *string `json:"recall_timeout,omitempty"`
}

// Caller is the drop-file identity the door fills into {usernum},
// {user}, and {node}. The model never supplies these values.
type Caller struct {
	UserNum int
	User    string
	Node    int
}

// Value returns the door-filled string for a reserved placeholder.
// ok is false when that value is unavailable.
func (c Caller) Value(name string) (string, bool) {
	switch name {
	case "usernum":
		if c.UserNum > 0 {
			return strconv.Itoa(c.UserNum), true
		}
	case "user":
		user := strings.TrimSpace(c.User)
		if user != "" {
			return user, true
		}
	case "node":
		if c.Node > 0 {
			return strconv.Itoa(c.Node), true
		}
	}
	return "", false
}

// IsDoorPlaceholder reports whether name is filled by the door.
func IsDoorPlaceholder(name string) bool {
	switch name {
	case "usernum", "user", "node":
		return true
	default:
		return false
	}
}

// Tool is one command the model may call. The definition lives only in
// the JSON file. Nothing in Go is special to a particular tool.
type Tool struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Params      Params   `json:"params"`
	Command     []string `json:"command"`
	Timeout     string   `json:"timeout,omitempty"`
	// Status is the line shown to the caller while this tool runs.
	// Empty means the door prints "Checking...".
	Status string `json:"status,omitempty"`
}

// Params is the tool's argument list. A JSON string is a required
// string parameter. An object can set type, description, required, and enum.
type Params map[string]Param

// Param is one argument. Type is string, number, or boolean.
// Required defaults to true. An omitted optional placeholder is not
// passed on the command line: that whole argv element is dropped.
type Param struct {
	Type        string
	Description string
	Required    bool
	Enum        []any
}

func (p *Param) UnmarshalJSON(b []byte) error {
	b = bytesTrim(b)
	if len(b) > 0 && b[0] == '"' {
		var desc string
		if err := json.Unmarshal(b, &desc); err != nil {
			return err
		}
		*p = Param{Type: "string", Description: desc, Required: true}
		return nil
	}
	var raw struct {
		Type        string `json:"type"`
		Description string `json:"description"`
		Required    *bool  `json:"required"`
		Enum        []any  `json:"enum"`
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	typ := raw.Type
	if typ == "" {
		typ = "string"
	}
	req := true
	if raw.Required != nil {
		req = *raw.Required
	}
	*p = Param{Type: typ, Description: raw.Description, Required: req, Enum: raw.Enum}
	return nil
}

func bytesTrim(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

const (
	// DefaultToolTimeout is used when a tool omits timeout.
	DefaultToolTimeout = 10 * time.Second
	// MaxToolTimeout is the longest a tool may run.
	MaxToolTimeout = 60 * time.Second
	// DefaultRecallTimeout is used when recall_command omits recall_timeout.
	DefaultRecallTimeout = 5 * time.Second
	// MaxRecallTimeout is the longest the login recall hook may run.
	MaxRecallTimeout = 60 * time.Second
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
	if err := cfg.ValidateRecall(); err != nil {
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
		for name, param := range t.Params {
			if !toolName.MatchString(name) {
				return fmt.Errorf("tool %q: param %q must match [a-z0-9_]+", t.Name, name)
			}
			if IsDoorPlaceholder(name) {
				return fmt.Errorf("tool %q: param %q is reserved for the door", t.Name, name)
			}
			if err := param.validate(t.Name, name); err != nil {
				return err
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

func (p Param) validate(tool, name string) error {
	switch p.Type {
	case "string", "number", "boolean":
	default:
		return fmt.Errorf("tool %q: param %q: type must be string, number, or boolean", tool, name)
	}
	for _, item := range p.Enum {
		if !enumTypeOK(p.Type, item) {
			return fmt.Errorf("tool %q: param %q: enum value does not match %s", tool, name, p.Type)
		}
	}
	return nil
}

func enumTypeOK(typ string, item any) bool {
	switch typ {
	case "string":
		_, ok := item.(string)
		return ok
	case "number":
		_, ok := item.(float64)
		return ok
	case "boolean":
		_, ok := item.(bool)
		return ok
	default:
		return false
	}
}

// checkPlaceholders requires every {name} in arg to be a declared param
// or a built-in door placeholder ({usernum}, {user}, {node}).
// An optional param may be left out at run time. Its argv element is then dropped.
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
		if IsDoorPlaceholder(name) {
			i += rel
			continue
		}
		if _, ok := t.Params[name]; !ok {
			return fmt.Errorf("tool %q: {%s} is not a param", t.Name, name)
		}
		i += rel
	}
	return nil
}

// ValidateRecall checks the optional login recall hook.
// An empty command is valid and means the hook is off.
func (f File) ValidateRecall() error {
	if len(f.RecallCommand) == 0 {
		if f.RecallTimeout != nil {
			if _, err := parseRecallTimeout(*f.RecallTimeout); err != nil {
				return err
			}
		}
		return nil
	}
	for _, arg := range f.RecallCommand {
		if arg == "" {
			return fmt.Errorf("recall_command has an empty argument")
		}
		if err := checkRecallPlaceholders(arg); err != nil {
			return err
		}
	}
	if f.RecallTimeout != nil {
		if _, err := parseRecallTimeout(*f.RecallTimeout); err != nil {
			return err
		}
	}
	return nil
}

// RecallDuration is the timeout for recall_command.
func (f File) RecallDuration() (time.Duration, error) {
	if f.RecallTimeout == nil || strings.TrimSpace(*f.RecallTimeout) == "" {
		return DefaultRecallTimeout, nil
	}
	return parseRecallTimeout(*f.RecallTimeout)
}

func parseRecallTimeout(s string) (time.Duration, error) {
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("recall_timeout: %w", err)
	}
	if d <= 0 || d > MaxRecallTimeout {
		return 0, fmt.Errorf("recall_timeout %s must be > 0 and <= %s", d, MaxRecallTimeout)
	}
	return d, nil
}

func checkRecallPlaceholders(arg string) error {
	for i := 0; i < len(arg); i++ {
		if arg[i] != '{' {
			continue
		}
		rel := strings.IndexByte(arg[i:], '}')
		if rel < 0 {
			return fmt.Errorf("recall_command: unclosed placeholder in %q", arg)
		}
		name := arg[i+1 : i+rel]
		if !toolName.MatchString(name) {
			return fmt.Errorf("recall_command: bad placeholder {%s}", name)
		}
		if !IsDoorPlaceholder(name) {
			return fmt.Errorf("recall_command: {%s} is not a door placeholder", name)
		}
		i += rel
	}
	return nil
}
