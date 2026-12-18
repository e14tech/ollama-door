package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/e14tech/ollama-door/internal/config"
)

const (
	// MaxOutput is the most stdout a tool may write. More is an error.
	MaxOutput = 64 * 1024
	// maxStderr is how much stderr we keep while draining the pipe.
	// It is never returned to the caller, and never sent to the model.
	maxStderr = 8 * 1024
	// MaxArgLen is the longest one argument value may be.
	MaxArgLen = 1024
)

// Failure is a tool that did not return JSON the model can use.
// Reason is a short code: bad_args, start, timeout, canceled,
// output_limit, bad_json, or exit.
type Failure struct {
	Reason string
	Err    error
}

func (f *Failure) Error() string {
	if f == nil {
		return "tool failed"
	}
	if f.Err != nil {
		return f.Reason + ": " + f.Err.Error()
	}
	return f.Reason
}

func (f *Failure) Unwrap() error { return f.Err }

// SoftFailure means stdout was valid JSON, but the tool reported an
// error or exited non-zero. The JSON is still the result for the model.
// Summary is a short code or message, not the whole stdout.
type SoftFailure struct {
	Summary string
}

func (s *SoftFailure) Error() string {
	if s == nil || s.Summary == "" {
		return "tool error"
	}
	return s.Summary
}

// Run substitutes args into the command and executes it directly.
// The command is not passed through a shell. Each {param} is replaced
// literally, with no extra quoting.
//
// If an argv element contains a placeholder for an optional param the
// model left out, that whole element is dropped. A required param that
// is missing is an error. Example: ["gowx","-json","{location}","{units}"]
// with units omitted runs as gowx -json 97214.
//
// Stdout must be one JSON value. A non-zero exit still returns that
// JSON when it is valid, so a tool can report {"error":...} and exit 1.
// Stderr is drained and dropped.
func (t *commandTool) Run(ctx context.Context, args map[string]any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	values, present, err := stringArgs(t.params, args)
	if err != nil {
		return nil, &Failure{Reason: "bad_args", Err: err}
	}
	argv, err := buildArgv(t.command, values, present, t.caller)
	if err != nil {
		return nil, &Failure{Reason: "bad_args", Err: err}
	}

	runCtx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, &Failure{Reason: "start", Err: err}
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, &Failure{Reason: "start", Err: err}
	}
	if err := cmd.Start(); err != nil {
		return nil, &Failure{Reason: "start", Err: err}
	}

	outCh := make(chan pipeResult, 1)
	errCh := make(chan struct{}, 1)
	go func() {
		b, err := readLimited(stdout, MaxOutput)
		outCh <- pipeResult{b: b, err: err}
	}()
	go func() {
		_, _ = readLimited(stderr, maxStderr)
		errCh <- struct{}{}
	}()
	out := <-outCh
	<-errCh
	if errors.Is(out.err, errTooBig) {
		cancel()
	}
	waitErr := cmd.Wait()

	if errors.Is(out.err, errTooBig) {
		return nil, &Failure{Reason: "output_limit", Err: errTooBig}
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return nil, &Failure{Reason: "timeout", Err: runCtx.Err()}
	}
	if ctx.Err() != nil {
		return nil, &Failure{Reason: "canceled", Err: ctx.Err()}
	}
	if out.err != nil {
		return nil, &Failure{Reason: "output", Err: out.err}
	}

	body := bytes.TrimSpace(out.b)
	if json.Valid(body) {
		if summary := resultProblem(body, waitErr); summary != "" {
			return json.RawMessage(body), &SoftFailure{Summary: summary}
		}
		return json.RawMessage(body), nil
	}
	if waitErr != nil {
		return nil, &Failure{Reason: "exit", Err: waitErr}
	}
	return nil, &Failure{Reason: "bad_json"}
}

type pipeResult struct {
	b   []byte
	err error
}

var errTooBig = errors.New("output exceeded limit")

func resultProblem(body []byte, waitErr error) string {
	var parts []string
	if waitErr != nil {
		parts = append(parts, exitSummary(waitErr))
	}
	if msg := jsonErrorSummary(body); msg != "" {
		parts = append(parts, msg)
	}
	return strings.Join(parts, ": ")
}

func exitSummary(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Sprintf("exit %d", ee.ExitCode())
	}
	return "exit"
}

func jsonErrorSummary(body []byte) string {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil {
		return ""
	}
	raw, ok := top["error"]
	if !ok || string(bytes.TrimSpace(raw)) == "" || string(bytes.TrimSpace(raw)) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return clipOneLine(text)
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		code, _ := obj["code"].(string)
		msg, _ := obj["message"].(string)
		switch {
		case code != "" && msg != "":
			return clipOneLine(code + ": " + msg)
		case msg != "":
			return clipOneLine(msg)
		case code != "":
			return clipOneLine(code)
		}
	}
	return clipOneLine(string(raw))
}

func clipOneLine(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " "))
	if len(s) > 120 {
		return s[:120]
	}
	return s
}

// readLimited reads at most n bytes, then drains the rest so the
// writer is not stuck on a full pipe.
func readLimited(r io.Reader, n int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, int64(n)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > n {
		_, _ = io.Copy(io.Discard, r)
		return nil, errTooBig
	}
	return b, nil
}

func stringArgs(params config.Params, in map[string]any) (map[string]string, map[string]bool, error) {
	if in == nil {
		in = map[string]any{}
	}
	out := make(map[string]string, len(params))
	present := map[string]bool{}
	for name, param := range params {
		raw, ok := in[name]
		if !ok || raw == nil {
			if param.Required {
				return nil, nil, fmt.Errorf("missing %s", name)
			}
			continue
		}
		s, err := formatArg(param, raw)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		out[name] = s
		present[name] = true
	}
	for name := range in {
		if _, ok := params[name]; !ok {
			return nil, nil, fmt.Errorf("unknown %s", name)
		}
	}
	return out, present, nil
}

func formatArg(param config.Param, raw any) (string, error) {
	var s string
	switch param.Type {
	case "string":
		v, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf("must be a string")
		}
		s = v
	case "number":
		v, ok := raw.(float64)
		if !ok {
			return "", fmt.Errorf("must be a number")
		}
		s = strconv.FormatFloat(v, 'f', -1, 64)
	case "boolean":
		v, ok := raw.(bool)
		if !ok {
			return "", fmt.Errorf("must be a boolean")
		}
		s = strconv.FormatBool(v)
	default:
		return "", fmt.Errorf("bad type")
	}
	if len(s) > MaxArgLen {
		return "", fmt.Errorf("longer than %d bytes", MaxArgLen)
	}
	if strings.ContainsRune(s, 0) || strings.ContainsAny(s, "\r\n") {
		return "", fmt.Errorf("contains a NUL or newline")
	}
	if err := checkEnum(param, raw); err != nil {
		return "", err
	}
	return s, nil
}

func checkEnum(param config.Param, raw any) error {
	if len(param.Enum) == 0 {
		return nil
	}
	for _, item := range param.Enum {
		switch param.Type {
		case "string":
			if item == raw {
				return nil
			}
		case "boolean":
			if item == raw {
				return nil
			}
		case "number":
			want, ok1 := item.(float64)
			got, ok2 := raw.(float64)
			if ok1 && ok2 && want == got {
				return nil
			}
		}
	}
	return fmt.Errorf("not one of the allowed values")
}

// buildArgv copies command, replacing placeholders. An element that
// names an omitted optional param is left out entirely.
// Door placeholders are filled from caller. If one is used and that
// value is unavailable, the call fails instead of running with "0" or "".
func buildArgv(command []string, values map[string]string, present map[string]bool, caller config.Caller) ([]string, error) {
	filled := make(map[string]string, len(values)+3)
	for name, value := range values {
		filled[name] = value
	}
	argv := make([]string, 0, len(command))
	for _, part := range command {
		names, err := placeholderNames(part)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if !config.IsDoorPlaceholder(name) {
				continue
			}
			value, ok := caller.Value(name)
			if !ok {
				return nil, fmt.Errorf("missing {%s}", name)
			}
			if len(value) > MaxArgLen {
				return nil, fmt.Errorf("{%s} longer than %d bytes", name, MaxArgLen)
			}
			if strings.ContainsRune(value, 0) || strings.ContainsAny(value, "\r\n") {
				return nil, fmt.Errorf("{%s} contains a NUL or newline", name)
			}
			filled[name] = value
		}
		skip := false
		for _, name := range names {
			if config.IsDoorPlaceholder(name) {
				continue
			}
			if !present[name] {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		s, err := substitute(part, filled)
		if err != nil {
			return nil, err
		}
		argv = append(argv, s)
	}
	if len(argv) == 0 {
		return nil, fmt.Errorf("command is empty")
	}
	return argv, nil
}

func placeholderNames(s string) ([]string, error) {
	var names []string
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		rel := strings.IndexByte(s[i:], '}')
		if rel < 0 {
			return nil, fmt.Errorf("unclosed placeholder")
		}
		names = append(names, s[i+1:i+rel])
		i += rel
	}
	return names, nil
}

// substitute replaces each {name} in s. The replacement is literal.
// It is not scanned again, so a value cannot grow a new placeholder.
func substitute(s string, args map[string]string) (string, error) {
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
		v, ok := args[name]
		if !ok {
			return "", fmt.Errorf("missing {%s}", name)
		}
		b.WriteString(v)
		i += rel
	}
	return b.String(), nil
}
