package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/e14tech/ollama-door/internal/config"
)

const (
	// maxRecallOutput is the most stdout the login recall hook may write.
	maxRecallOutput = 64 * 1024
	// maxRecallFacts is how many facts may be appended to the system prompt.
	maxRecallFacts = 20
	// maxFactLen is the longest one recalled fact may be after sanitizing.
	maxFactLen = 200
	// maxFactsSection is the longest "Things you know..." block.
	maxFactsSection = 2048
)

// recallSkip is returned when recall_command names a door placeholder
// that this session cannot fill. Startup continues without facts.
type recallSkip struct {
	reason string
}

func (s recallSkip) Error() string {
	if s.reason == "" {
		return "recall skipped"
	}
	return s.reason
}

// runRecall executes recall_command and returns sanitized facts.
// An empty command does nothing. A missing door placeholder skips
// quietly. Any other failure is returned so the caller can log it
// and continue the session.
func runRecall(ctx context.Context, command []string, timeout time.Duration, caller config.Caller) ([]string, error) {
	if len(command) == 0 {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = config.DefaultRecallTimeout
	}
	argv, err := fillRecallArgv(command, caller)
	if err != nil {
		return nil, err
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, n: maxRecallOutput}
	cmd.Stderr = &limitedWriter{buf: &stderr, n: 8 * 1024}
	waitErr := cmd.Run()
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("timeout")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if stdout.Len() > maxRecallOutput {
		return nil, fmt.Errorf("output_limit")
	}
	body := bytes.TrimSpace(stdout.Bytes())
	if waitErr != nil {
		if len(body) == 0 {
			return nil, waitErr
		}
		if msg := recallErrorSummary(body); msg != "" {
			return nil, fmt.Errorf("%s", msg)
		}
		return nil, waitErr
	}
	if !json.Valid(body) {
		return nil, fmt.Errorf("bad_json")
	}
	if msg := recallErrorSummary(body); msg != "" {
		return nil, fmt.Errorf("%s", msg)
	}
	var out struct {
		Facts []string `json:"facts"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("bad_json")
	}
	return cleanFacts(out.Facts), nil
}

func fillRecallArgv(command []string, caller config.Caller) ([]string, error) {
	argv := make([]string, 0, len(command))
	for _, part := range command {
		s, err := fillDoorPlaceholders(part, caller)
		if err != nil {
			return nil, err
		}
		argv = append(argv, s)
	}
	return argv, nil
}

func fillDoorPlaceholders(s string, caller config.Caller) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			b.WriteByte(s[i])
			continue
		}
		rel := strings.IndexByte(s[i:], '}')
		if rel < 0 {
			return "", fmt.Errorf("unclosed placeholder")
		}
		name := s[i+1 : i+rel]
		if !config.IsDoorPlaceholder(name) {
			return "", fmt.Errorf("{%s} is not a door placeholder", name)
		}
		value, ok := caller.Value(name)
		if !ok {
			return "", recallSkip{reason: "missing {" + name + "}"}
		}
		b.WriteString(value)
		i += rel
	}
	return b.String(), nil
}

func recallErrorSummary(body []byte) string {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil {
		return ""
	}
	raw, ok := top["error"]
	if !ok {
		return ""
	}
	trim := bytes.TrimSpace(raw)
	if len(trim) == 0 || string(trim) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return clipRecall(text)
	}
	return clipRecall(string(trim))
}

func clipRecall(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " "))
	if len(s) > 120 {
		return s[:120]
	}
	if s == "" {
		return "error"
	}
	return s
}

// cleanFacts trims each fact to one line and caps the list so a huge
// recall file cannot blow up the system prompt.
func cleanFacts(in []string) []string {
	out := make([]string, 0, len(in))
	used := 0
	for _, fact := range in {
		line := sanitizeFact(fact)
		if line == "" {
			continue
		}
		next := used + len(line)
		if len(out) > 0 {
			next += 3 // "\n- "
		} else {
			next += len("Things you know about this caller:\n- ")
		}
		if len(out) >= maxRecallFacts || next > maxFactsSection {
			break
		}
		out = append(out, line)
		used = next
	}
	return out
}

func sanitizeFact(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if r < 32 || r == 127 {
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
		if b.Len() >= maxFactLen {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// withFacts appends recalled caller facts to the system prompt.
// Facts are data. They never replace the existing prompt.
func withFacts(system string, facts []string) string {
	facts = cleanFacts(facts)
	if len(facts) == 0 {
		return system
	}
	var b strings.Builder
	system = strings.TrimSpace(system)
	if system != "" {
		b.WriteString(system)
		b.WriteString("\n\n")
	}
	b.WriteString("Things you know about this caller:")
	for _, fact := range facts {
		b.WriteString("\n- ")
		b.WriteString(fact)
	}
	return b.String()
}

// limitedWriter keeps at most n bytes and then discards the rest so a
// chatty recall command cannot fill memory. Len reports how many bytes
// were offered, including discarded ones, so the caller can see overflow.
type limitedWriter struct {
	buf *bytes.Buffer
	n   int
	got int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	w.got += len(p)
	if w.buf.Len() < w.n {
		remain := w.n - w.buf.Len()
		if remain > len(p) {
			remain = len(p)
		}
		_, _ = w.buf.Write(p[:remain])
	}
	return len(p), nil
}

func (w *limitedWriter) Len() int { return w.got }
