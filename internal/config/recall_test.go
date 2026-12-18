package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadRecall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	body := `{"recall_command":["/usr/local/bin/gomem","-dir","/var/lib/gomem","recall","-usernum","{usernum}","-user","{user}"],"recall_timeout":"5s"}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.RecallCommand) != 8 || cfg.RecallCommand[5] != "{usernum}" {
		t.Fatalf("command %#v", cfg.RecallCommand)
	}
	d, err := cfg.RecallDuration()
	if err != nil {
		t.Fatal(err)
	}
	if d != 5*time.Second {
		t.Fatalf("timeout %s", d)
	}

	plain := filepath.Join(dir, "plain.json")
	if err := os.WriteFile(plain, []byte(`{"model":"m"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(plain)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.RecallCommand) != 0 {
		t.Fatalf("missing recall should stay empty: %#v", cfg.RecallCommand)
	}
	d, err = cfg.RecallDuration()
	if err != nil || d != DefaultRecallTimeout {
		t.Fatalf("default timeout %s %v", d, err)
	}
}

func TestRecallValidation(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{name: "empty command", body: `{"recall_command":[]}`},
		{name: "door placeholders", body: `{"recall_command":["gomem","{usernum}","{user}","{node}"]}`},
		{name: "empty arg", body: `{"recall_command":["gomem",""]}`, wantErr: "empty argument"},
		{name: "model placeholder", body: `{"recall_command":["gomem","{fact}"]}`, wantErr: "not a door placeholder"},
		{name: "bad placeholder", body: `{"recall_command":["gomem","{User}"]}`, wantErr: "bad placeholder"},
		{name: "unclosed", body: "{\"recall_command\":[\"gomem\",\"{usernum\"]}", wantErr: "unclosed"},
		{name: "bad timeout", body: `{"recall_command":["gomem"],"recall_timeout":"nope"}`, wantErr: "recall_timeout"},
		{name: "timeout too long", body: `{"recall_command":["gomem"],"recall_timeout":"61s"}`, wantErr: "recall_timeout"},
		{name: "timeout zero", body: `{"recall_timeout":"0s"}`, wantErr: "recall_timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "c.json")
			if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestShippedMemoryExample(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "examples", "ollama-door-memory.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.RecallCommand) == 0 || cfg.RecallCommand[5] != "{usernum}" {
		t.Fatalf("recall %#v", cfg.RecallCommand)
	}
	if len(cfg.Tools) != 1 || cfg.Tools[0].Name != "remember" {
		t.Fatalf("tools %#v", cfg.Tools)
	}
}

func TestCallerValue(t *testing.T) {
	c := Caller{UserNum: 7, User: " Josh ", Node: 2}
	if v, ok := c.Value("usernum"); !ok || v != "7" {
		t.Fatalf("usernum %q %v", v, ok)
	}
	if v, ok := c.Value("user"); !ok || v != "Josh" {
		t.Fatalf("user %q %v", v, ok)
	}
	if v, ok := c.Value("node"); !ok || v != "2" {
		t.Fatalf("node %q %v", v, ok)
	}
	empty := Caller{}
	for _, name := range []string{"usernum", "user", "node"} {
		if _, ok := empty.Value(name); ok {
			t.Fatalf("%s should be unavailable", name)
		}
	}
	if _, ok := c.Value("fact"); ok {
		t.Fatal("fact is not a door value")
	}
}
