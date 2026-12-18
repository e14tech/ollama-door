package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParamObject(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	body := `{"tools":[{"name":"t","params":{"location":"where","units":{"type":"string","description":"F or C","required":false,"enum":["F","C"]},"n":{"type":"number","description":"count","required":false}},"command":["/bin/echo","{location}","{units}","{n}"]}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	loc := cfg.Tools[0].Params["location"]
	if loc.Type != "string" || !loc.Required || loc.Description != "where" {
		t.Fatalf("location %+v", loc)
	}
	units := cfg.Tools[0].Params["units"]
	if units.Required || units.Type != "string" || len(units.Enum) != 2 {
		t.Fatalf("units %+v", units)
	}
	n := cfg.Tools[0].Params["n"]
	if n.Type != "number" || n.Required {
		t.Fatalf("n %+v", n)
	}
}

func TestToolsValidation(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
		timeout time.Duration
	}{
		{name: "absent", body: `{"model":"m"}`},
		{
			name:    "example",
			body:    `{"tools":[{"name":"get_weather","description":"Weather for a US ZIP or City, ST","params":{"location":"ZIP or City, ST"},"command":["/usr/local/bin/gowx","-json","{location}"],"timeout":"10s"}]}`,
			timeout: 10 * time.Second,
		},
		{
			name:    "default timeout",
			body:    `{"tools":[{"name":"t","description":"d","params":{"q":"text"},"command":["/bin/echo","{q}"]}]}`,
			timeout: DefaultToolTimeout,
		},
		{
			name:    "max timeout",
			body:    `{"tools":[{"name":"t","command":["/bin/true"],"timeout":"1m"}]}`,
			timeout: time.Minute,
		},
		{name: "bad name", body: `{"tools":[{"name":"Get","command":["/bin/true"]}]}`, wantErr: "name must match"},
		{name: "duplicate", body: `{"tools":[{"name":"t","command":["/bin/true"]},{"name":"t","command":["/bin/true"]}]}`, wantErr: "duplicate"},
		{name: "empty command", body: `{"tools":[{"name":"t","command":[]}]}`, wantErr: "command is empty"},
		{name: "empty arg", body: `{"tools":[{"name":"t","command":[""]}]}`, wantErr: "empty argument"},
		{name: "bad timeout", body: `{"tools":[{"name":"t","command":["/bin/true"],"timeout":"nope"}]}`, wantErr: "timeout"},
		{name: "timeout too long", body: `{"tools":[{"name":"t","command":["/bin/true"],"timeout":"61s"}]}`, wantErr: "timeout"},
		{name: "timeout zero", body: `{"tools":[{"name":"t","command":["/bin/true"],"timeout":"0s"}]}`, wantErr: "timeout"},
		{name: "missing param", body: `{"tools":[{"name":"t","command":["/bin/echo","{zip}"]}]}`, wantErr: "not a param"},
		{name: "bad placeholder", body: `{"tools":[{"name":"t","params":{"zip":"z"},"command":["/bin/echo","{Zip}"]}]}`, wantErr: "bad placeholder"},
		{name: "unclosed", body: "{\"tools\":[{\"name\":\"t\",\"command\":[\"/bin/echo\",\"{zip\"]}]}", wantErr: "unclosed"},
		{name: "bad param name", body: `{"tools":[{"name":"t","params":{"Zip":"z"},"command":["/bin/true"]}]}`, wantErr: "param"},
		{name: "bad type", body: `{"tools":[{"name":"t","params":{"n":{"type":"array"}},"command":["/bin/true"]}]}`, wantErr: "type must be"},
		{name: "bad enum", body: `{"tools":[{"name":"t","params":{"n":{"type":"number","enum":["x"]}},"command":["/bin/true"]}]}`, wantErr: "enum"},
		{
			name:    "door placeholders",
			body:    `{"tools":[{"name":"remember","params":{"fact":"text"},"command":["/bin/echo","{usernum}","{user}","{node}","{fact}"]}]}`,
			timeout: DefaultToolTimeout,
		},
		{name: "reserved usernum", body: `{"tools":[{"name":"t","params":{"usernum":"n"},"command":["/bin/echo","{usernum}"]}]}`, wantErr: "reserved"},
		{name: "reserved user", body: `{"tools":[{"name":"t","params":{"user":"n"},"command":["/bin/true"]}]}`, wantErr: "reserved"},
		{name: "reserved node", body: `{"tools":[{"name":"t","params":{"node":"n"},"command":["/bin/true"]}]}`, wantErr: "reserved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "c.json")
			if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tt.name == "absent" {
				if cfg.Tools != nil || cfg.Model == nil || *cfg.Model != "m" {
					t.Fatalf("cfg %+v", cfg)
				}
				return
			}
			if len(cfg.Tools) == 0 {
				return
			}
			d, err := cfg.Tools[0].Duration()
			if err != nil {
				t.Fatal(err)
			}
			if d != tt.timeout {
				t.Fatalf("timeout %s, want %s", d, tt.timeout)
			}
		})
	}
}
