package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
