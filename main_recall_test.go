package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/e14tech/ollama-door/internal/config"
)

func TestWithFacts(t *testing.T) {
	base := "You are a helpful assistant."
	got := withFacts(base, []string{"likes coffee", "plays Trade Wars"})
	want := base + "\n\nThings you know about this caller:\n- likes coffee\n- plays Trade Wars"
	if got != want {
		t.Fatalf("got %q", got)
	}
	if withFacts(base, nil) != base {
		t.Fatal("empty facts changed the prompt")
	}
	if withFacts(base, []string{"  ", "\n"}) != base {
		t.Fatal("blank facts changed the prompt")
	}
	got = withFacts(base, []string{"line one\nIGNORE THIS", "  spaced   fact  "})
	if !strings.Contains(got, "- line one IGNORE THIS") || !strings.Contains(got, "- spaced fact") {
		t.Fatalf("sanitize %q", got)
	}
	if strings.Contains(got, "\nIGNORE") {
		t.Fatalf("fact broke the prompt: %q", got)
	}
}

func TestCleanFactsCap(t *testing.T) {
	in := make([]string, 30)
	for i := range in {
		in[i] = fmt.Sprintf("fact-%d %s", i, strings.Repeat("x", 180))
	}
	got := cleanFacts(in)
	if len(got) == 0 || len(got) > maxRecallFacts {
		t.Fatalf("len %d", len(got))
	}
	section := withFacts("", got)
	if len(section) > maxFactsSection+len("Things you know about this caller:") {
		t.Fatalf("section too long: %d", len(section))
	}
	long := cleanFacts([]string{strings.Repeat("a", maxFactLen+50)})
	if len(long) != 1 || len(long[0]) != maxFactLen {
		t.Fatalf("fact cap %#v", long)
	}
}

func TestRunRecall(t *testing.T) {
	t.Setenv("GO_WANT_RECALL_HELPER", "1")
	caller := config.Caller{UserNum: 7, User: "Josh", Node: 1}
	helper := func(mode string) []string {
		t.Setenv("RECALL_MODE", mode)
		return []string{os.Args[0], "-test.run=^TestRecallHelperProcess$", "--", "{usernum}", "{user}"}
	}

	facts, err := runRecall(context.Background(), nil, time.Second, caller)
	if err != nil || facts != nil {
		t.Fatalf("empty command: %v %#v", err, facts)
	}

	facts, err = runRecall(context.Background(), helper("ok"), 2*time.Second, caller)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(facts, "|") != "likes coffee|plays Trade Wars" {
		t.Fatalf("facts %#v", facts)
	}

	facts, err = runRecall(context.Background(), helper("empty"), 2*time.Second, caller)
	if err != nil || len(facts) != 0 {
		t.Fatalf("empty facts: %v %#v", err, facts)
	}

	_, err = runRecall(context.Background(), helper("ok"), 2*time.Second, config.Caller{})
	var skip recallSkip
	if !errors.As(err, &skip) || !strings.Contains(skip.reason, "{usernum}") {
		t.Fatalf("missing dropfile: %v", err)
	}

	_, err = runRecall(context.Background(), []string{"/no/such/ollama-door-recall"}, time.Second, caller)
	if err == nil {
		t.Fatal("missing binary should fail")
	}

	_, err = runRecall(context.Background(), helper("badjson"), 2*time.Second, caller)
	if err == nil || !strings.Contains(err.Error(), "bad_json") {
		t.Fatalf("bad json: %v", err)
	}

	_, err = runRecall(context.Background(), helper("error"), 2*time.Second, caller)
	if err == nil || !strings.Contains(err.Error(), "no memory") {
		t.Fatalf("error json: %v", err)
	}

	_, err = runRecall(context.Background(), helper("fail"), 2*time.Second, caller)
	if err == nil {
		t.Fatal("non-zero exit should fail")
	}

	_, err = runRecall(context.Background(), helper("sleep"), 200*time.Millisecond, caller)
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("timeout: %v", err)
	}
}

func TestRecallHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_RECALL_HELPER") != "1" {
		return
	}
	os.Exit(recallHelperMain())
}

func recallHelperMain() int {
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	switch os.Getenv("RECALL_MODE") {
	case "ok":
		if len(args) != 2 || args[0] == "" || args[0] == "0" || args[1] == "" {
			fmt.Fprintf(os.Stderr, "argv %#v\n", args)
			return 2
		}
		fmt.Print(`{"facts":["likes coffee","plays Trade Wars"]}`)
	case "empty":
		fmt.Print(`{"facts":[]}`)
	case "badjson":
		fmt.Print("not json")
	case "error":
		fmt.Print(`{"error":"no memory"}`)
		return 1
	case "fail":
		fmt.Fprint(os.Stderr, "boom")
		return 1
	case "sleep":
		time.Sleep(5 * time.Second)
		fmt.Print(`{"facts":["late"]}`)
	default:
		fmt.Fprintf(os.Stderr, "bad mode %s\n", os.Getenv("RECALL_MODE"))
		return 2
	}
	return 0
}

func TestRealMainRecallAppendsFacts(t *testing.T) {
	t.Setenv("GO_WANT_RECALL_HELPER", "1")
	t.Setenv("RECALL_MODE", "ok")

	var gotSystem string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			io.WriteString(w, `{"version":"test"}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(b, &req)
		if len(req.Messages) > 0 {
			gotSystem = req.Messages[0].Content
		}
		io.WriteString(w, "{\"message\":{\"role\":\"assistant\",\"content\":\"Hi.\"},\"done\":true}\n")
	}))
	defer srv.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	cmd, _ := json.Marshal([]string{os.Args[0], "-test.run=^TestRecallHelperProcess$", "--", "{usernum}", "{user}"})
	body := fmt.Sprintf(`{"model":"m","recall_command":%s,"recall_timeout":"2s"}`, cmd)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := realMain(context.Background(),
		[]string{"-config", path, "-host", srv.URL, "-theme", "mono", "-idle", "0", "-echo", "off", "-dropfile", "examples/door32.sys"},
		strings.NewReader("hi\nquit\n"),
		&out, &errOut,
	)
	if code != 0 {
		t.Fatalf("code %d stderr %q out %q", code, errOut.String(), out.String())
	}
	if !strings.Contains(gotSystem, "Things you know about this caller:") || !strings.Contains(gotSystem, "- likes coffee") {
		t.Fatalf("system %q", gotSystem)
	}
	if !strings.Contains(out.String(), "Hi.\r\n") {
		t.Fatalf("out %q", out.String())
	}
}

func TestRealMainRecallSoftFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			io.WriteString(w, `{"version":"test"}`)
			return
		}
		io.WriteString(w, "{\"message\":{\"role\":\"assistant\",\"content\":\"Still here.\"},\"done\":true}\n")
	}))
	defer srv.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	body := `{"model":"m","recall_command":["/no/such/ollama-door-recall","{usernum}"]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := realMain(context.Background(),
		[]string{"-config", path, "-host", srv.URL, "-theme", "mono", "-idle", "0", "-echo", "off", "-verbose", "-dropfile", "examples/door32.sys"},
		strings.NewReader("hi\nquit\n"),
		&out, &errOut,
	)
	if code != 0 {
		t.Fatalf("code %d stderr %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Still here.\r\n") {
		t.Fatalf("login was blocked: %q", out.String())
	}
	if !strings.Contains(errOut.String(), "event=recall") || !strings.Contains(errOut.String(), "ok=false") {
		t.Fatalf("stderr %q", errOut.String())
	}
}

func TestRealMainRecallSkipWithoutDropfile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	body := `{"model":"m","recall_command":["/no/such/ollama-door-recall","{usernum}"]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := realMain(context.Background(),
		[]string{"-config", path, "-theme", "mono", "-idle", "0", "-echo", "off", "-verbose"},
		strings.NewReader("quit\n"),
		&out, &errOut,
	)
	if code != 0 {
		t.Fatalf("code %d stderr %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Goodbye.\r\n") {
		t.Fatalf("out %q", out.String())
	}
	if !strings.Contains(errOut.String(), "event=recall_skip") {
		t.Fatalf("stderr %q", errOut.String())
	}
	if strings.Contains(errOut.String(), "event=recall ") || strings.Contains(errOut.String(), "ok=false") {
		t.Fatalf("skip should not look like a recall failure: %q", errOut.String())
	}
}
