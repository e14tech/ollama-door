// Package tools runs commands declared in the door's JSON config.
// A tool is not written in Go. The config names the program and its
// arguments. Output must be JSON on stdout.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/e14tech/ollama-door/internal/config"
)

// Tool is one command the model may call.
type Tool interface {
	Name() string
	Description() string
	// Status is the caller-visible line while the tool runs.
	// Empty means the door prints a generic line.
	Status() string
	// Schema is the JSON Schema for the tool's parameters, the object
	// Ollama puts under function.parameters.
	Schema() json.RawMessage
	Run(ctx context.Context, args map[string]any) (json.RawMessage, error)
}

// OllamaTool is one entry in the tools array of a chat request.
type OllamaTool struct {
	Type     string   `json:"type"`
	Function OllamaFn `json:"function"`
}

// OllamaFn is the function object inside an Ollama tool.
type OllamaFn struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// Registry is the set of tools from one config file.
type Registry struct {
	list   []Tool
	by     map[string]Tool
	caller config.Caller
}

// Build checks defs and keeps them in file order.
// A nil or empty list is an empty registry, which renders no tools.
func Build(defs []config.Tool) (*Registry, error) {
	if err := config.ValidateTools(defs); err != nil {
		return nil, err
	}
	r := &Registry{by: map[string]Tool{}}
	for _, def := range defs {
		tool, err := newCommand(def)
		if err != nil {
			return nil, err
		}
		r.list = append(r.list, tool)
		r.by[tool.Name()] = tool
	}
	return r, nil
}

// SetCaller stores the drop-file identity used for {usernum}, {user},
// and {node}. The model cannot supply or override those values.
func (r *Registry) SetCaller(c config.Caller) {
	if r == nil {
		return
	}
	r.caller = c
	for _, tool := range r.list {
		if cmd, ok := tool.(*commandTool); ok {
			cmd.caller = c
		}
	}
}

// Get returns the tool with that name.
func (r *Registry) Get(name string) (Tool, bool) {
	if r == nil {
		return nil, false
	}
	t, ok := r.by[name]
	return t, ok
}

// OllamaTools renders the tools array for a chat request.
// Nil when the registry is empty, so the caller can omit the field.
func (r *Registry) OllamaTools() []OllamaTool {
	if r == nil || len(r.list) == 0 {
		return nil
	}
	out := make([]OllamaTool, len(r.list))
	for i, t := range r.list {
		out[i] = OllamaTool{
			Type: "function",
			Function: OllamaFn{
				Name:        t.Name(),
				Description: t.Description(),
				Parameters:  t.Schema(),
			},
		}
	}
	return out
}

type commandTool struct {
	name        string
	description string
	status      string
	params      config.Params
	command     []string
	timeout     time.Duration
	schema      json.RawMessage
	caller      config.Caller
}

func newCommand(def config.Tool) (*commandTool, error) {
	d, err := def.Duration()
	if err != nil {
		return nil, err
	}
	schema, err := paramSchema(def.Params)
	if err != nil {
		return nil, err
	}
	params := make(config.Params, len(def.Params))
	for k, v := range def.Params {
		params[k] = v
	}
	return &commandTool{
		name:        def.Name,
		description: def.Description,
		status:      def.Status,
		params:      params,
		command:     append([]string(nil), def.Command...),
		timeout:     d,
		schema:      schema,
	}, nil
}

func (t *commandTool) Name() string            { return t.name }
func (t *commandTool) Description() string     { return t.description }
func (t *commandTool) Status() string          { return t.status }
func (t *commandTool) Schema() json.RawMessage { return t.schema }

func paramSchema(params config.Params) (json.RawMessage, error) {
	props := map[string]schemaProp{}
	required := make([]string, 0)
	for name, param := range params {
		prop := schemaProp{Type: param.Type, Description: param.Description}
		if len(param.Enum) > 0 {
			prop.Enum = param.Enum
		}
		props[name] = prop
		if param.Required {
			required = append(required, name)
		}
	}
	sort.Strings(required)
	raw, err := json.Marshal(schemaDoc{
		Type:       "object",
		Properties: props,
		Required:   required,
	})
	if err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	return raw, nil
}

type schemaDoc struct {
	Type       string                `json:"type"`
	Properties map[string]schemaProp `json:"properties"`
	Required   []string              `json:"required"`
}

type schemaProp struct {
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	Enum        []any  `json:"enum,omitempty"`
}
