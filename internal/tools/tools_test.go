package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/e14tech/ollama-door/internal/config"
)

func TestOllamaToolsSchema(t *testing.T) {
	empty, err := Build(nil)
	if err != nil {
		t.Fatal(err)
	}
	if empty.OllamaTools() != nil {
		t.Fatal("empty registry should render no tools")
	}

	reg, err := Build([]config.Tool{{
		Name:        "get_weather",
		Description: "Weather for a US ZIP or City, ST",
		Params:      config.Params{"location": {Type: "string", Description: "ZIP or City, ST", Required: true}},
		Command:     []string{"/usr/local/bin/gowx", "-json", "{location}"},
		Timeout:     "10s",
	}})
	if err != nil {
		t.Fatal(err)
	}
	got := reg.OllamaTools()
	if len(got) != 1 || got[0].Type != "function" {
		t.Fatalf("tools %+v", got)
	}
	fn := got[0].Function
	if fn.Name != "get_weather" || fn.Description != "Weather for a US ZIP or City, ST" {
		t.Fatalf("function %+v", fn)
	}
	var schema struct {
		Type       string `json:"type"`
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(fn.Parameters, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Type != "object" || len(schema.Required) != 1 || schema.Required[0] != "location" {
		t.Fatalf("schema %s", fn.Parameters)
	}
	loc := schema.Properties["location"]
	if loc.Type != "string" || loc.Description != "ZIP or City, ST" {
		t.Fatalf("location %+v", loc)
	}
	if _, ok := reg.Get("get_weather"); !ok {
		t.Fatal("missing get_weather")
	}
}

func TestRun(t *testing.T) {
	t.Setenv("GO_WANT_HELPER_PROCESS", "1")
	long := strings.Repeat("a", MaxArgLen+1)
	tests := []struct {
		name    string
		mode    string
		timeout string
		arg     string
		want    string
		reason  string
		soft    string
		cmd     []string
		literal bool
	}{
		{name: "success", mode: "ok", arg: "97214", want: `{"arg":"97214"}`},
		{name: "invalid json", mode: "badjson", arg: "x", reason: "bad_json"},
		{name: "timeout", mode: "sleep", timeout: "500ms", arg: "x", reason: "timeout"},
		{name: "output too big", mode: "big", arg: "x", reason: "output_limit"},
		{name: "exit json", mode: "exitjson", arg: "x", want: `{"error":{"message":"no data"}}`, soft: "exit 1: no data"},
		{name: "missing binary", arg: "x", reason: "start", cmd: []string{"/no/such/ollama-door-tool"}},
		{name: "shell metacharacters", mode: "args", arg: "; rm -rf / $(id) && echo hi", literal: true},
		{name: "newline rejected", mode: "ok", arg: "a\nb", reason: "bad_args"},
		{name: "nul rejected", mode: "ok", arg: "a\x00b", reason: "bad_args"},
		{name: "arg too long", mode: "ok", arg: long, reason: "bad_args"},
		{name: "stderr ignored", mode: "stderr", arg: "x", want: `{"ok":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HELPER_MODE", tt.mode)
			timeout := tt.timeout
			if timeout == "" {
				timeout = "2s"
			}
			cmd := tt.cmd
			if cmd == nil {
				cmd = []string{os.Args[0], "-test.run=^TestHelperProcess$", "--", "{q}"}
			}
			reg, err := Build([]config.Tool{{
				Name:        "probe",
				Description: "test tool",
				Params:      config.Params{"q": {Type: "string", Description: "text", Required: true}},
				Command:     cmd,
				Timeout:     timeout,
			}})
			if err != nil {
				t.Fatal(err)
			}
			tool, _ := reg.Get("probe")
			raw, err := tool.Run(context.Background(), map[string]any{"q": tt.arg})
			if tt.reason != "" {
				var fail *Failure
				if !errors.As(err, &fail) || fail.Reason != tt.reason {
					t.Fatalf("err %v, want reason %s", err, tt.reason)
				}
				if strings.Contains(err.Error(), "HELPER") {
					t.Fatalf("stderr leaked into error: %v", err)
				}
				return
			}
			if tt.soft != "" {
				var soft *SoftFailure
				if !errors.As(err, &soft) || soft.Summary != tt.soft {
					t.Fatalf("err %v, want soft %q", err, tt.soft)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if tt.literal {
				var argv []string
				if err := json.Unmarshal(raw, &argv); err != nil {
					t.Fatalf("argv json %s: %v", raw, err)
				}
				if len(argv) != 1 || argv[0] != tt.arg {
					t.Fatalf("argv %#v, want one literal %q", argv, tt.arg)
				}
				return
			}
			if string(raw) != tt.want {
				t.Fatalf("got %s, want %s", raw, tt.want)
			}
		})
	}
}

func TestOptionalAndTypedArgs(t *testing.T) {
	t.Setenv("GO_WANT_HELPER_PROCESS", "1")
	t.Setenv("HELPER_MODE", "args")
	reg, err := Build([]config.Tool{{
		Name: "probe",
		Params: config.Params{
			"location": {Type: "string", Description: "where", Required: true},
			"units":    {Type: "string", Description: "F or C", Required: false, Enum: []any{"F", "C"}},
			"count":    {Type: "number", Description: "n", Required: false},
			"verbose":  {Type: "boolean", Description: "v", Required: true},
		},
		Command: []string{os.Args[0], "-test.run=^TestHelperProcess$", "--", "{location}", "{units}", "{count}", "{verbose}"},
		Timeout: "2s",
	}})
	if err != nil {
		t.Fatal(err)
	}
	tool, _ := reg.Get("probe")
	raw, err := tool.Run(context.Background(), map[string]any{
		"location": "97214",
		"verbose":  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	if err := json.Unmarshal(raw, &argv); err != nil {
		t.Fatal(err)
	}
	if strings.Join(argv, "|") != "97214|true" {
		t.Fatalf("omitted optional argv %#v", argv)
	}
	raw, err = tool.Run(context.Background(), map[string]any{
		"location": "97214",
		"units":    "F",
		"count":    float64(2),
		"verbose":  false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &argv); err != nil {
		t.Fatal(err)
	}
	if strings.Join(argv, "|") != "97214|F|2|false" {
		t.Fatalf("typed argv %#v", argv)
	}
	_, err = tool.Run(context.Background(), map[string]any{
		"location": "97214",
		"units":    "K",
		"verbose":  true,
	})
	var fail *Failure
	if !errors.As(err, &fail) || fail.Reason != "bad_args" {
		t.Fatalf("enum: %v", err)
	}
	_, err = tool.Run(context.Background(), map[string]any{
		"location": float64(1),
		"verbose":  true,
	})
	if !errors.As(err, &fail) || fail.Reason != "bad_args" {
		t.Fatalf("type: %v", err)
	}
}

func TestDoorPlaceholders(t *testing.T) {
	t.Setenv("GO_WANT_HELPER_PROCESS", "1")
	t.Setenv("HELPER_MODE", "args")
	reg, err := Build([]config.Tool{{
		Name: "remember",
		Params: config.Params{
			"fact": {Type: "string", Description: "fact", Required: true},
		},
		Command: []string{os.Args[0], "-test.run=^TestHelperProcess$", "--", "{usernum}", "{user}", "{node}", "{fact}"},
		Timeout: "2s",
	}})
	if err != nil {
		t.Fatal(err)
	}
	reg.SetCaller(config.Caller{UserNum: 7, User: "Josh", Node: 2})
	tool, _ := reg.Get("remember")
	raw, err := tool.Run(context.Background(), map[string]any{
		"fact":    "likes coffee",
		"usernum": "999",
	})
	var fail *Failure
	if !errors.As(err, &fail) || fail.Reason != "bad_args" {
		t.Fatalf("model must not supply usernum: %v", err)
	}

	raw, err = tool.Run(context.Background(), map[string]any{"fact": "likes coffee"})
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	if err := json.Unmarshal(raw, &argv); err != nil {
		t.Fatal(err)
	}
	if strings.Join(argv, "|") != "7|Josh|2|likes coffee" {
		t.Fatalf("argv %#v", argv)
	}

	missing := []config.Caller{
		{},
		{UserNum: 0, User: "Josh", Node: 2},
		{UserNum: 7, User: "", Node: 2},
		{UserNum: 7, User: "Josh", Node: 0},
	}
	for _, caller := range missing {
		reg.SetCaller(caller)
		_, err = tool.Run(context.Background(), map[string]any{"fact": "likes coffee"})
		if !errors.As(err, &fail) || fail.Reason != "bad_args" {
			t.Fatalf("caller %+v: %v", caller, err)
		}
		if strings.Contains(err.Error(), "HELPER") {
			t.Fatalf("ran the binary: %v", err)
		}
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	os.Exit(helperMain())
}

func helperMain() int {
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	switch os.Getenv("HELPER_MODE") {
	case "ok":
		fmt.Printf("{\"arg\":%q}\n", args[0])
	case "badjson":
		fmt.Print("not json")
	case "exitjson":
		fmt.Print(`{"error":{"message":"no data"}}`)
		return 1
	case "big":
		fmt.Print(strings.Repeat("x", MaxOutput+1))
	case "sleep":
		time.Sleep(30 * time.Second)
		fmt.Print(`{"ok":true}`)
	case "args":
		b, err := json.Marshal(args)
		if err != nil {
			fmt.Fprint(os.Stderr, err)
			return 2
		}
		os.Stdout.Write(b)
	case "stderr":
		fmt.Fprint(os.Stderr, strings.Repeat("e", 100*1024))
		fmt.Print(`{"ok":true}`)
	default:
		fmt.Fprintf(os.Stderr, "bad mode %s\n", os.Getenv("HELPER_MODE"))
		return 2
	}
	return 0
}
