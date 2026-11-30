package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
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

// Run substitutes args into the command and executes it directly.
// The command is not passed through a shell. Each {param} becomes one
// argv value, or part of one, with no extra quoting.
//
// Stdout must be one JSON value. A non-zero exit still returns that
// JSON when it is valid, so a tool can report {"error":...} and exit 1.
// Stderr is drained and dropped.
func (t *commandTool) Run(ctx context.Context, args map[string]any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	values, err := stringArgs(t.params, args)
	if err != nil {
		return nil, &Failure{Reason: "bad_args", Err: err}
	}
	argv := make([]string, len(t.command))
	for i, part := range t.command {
		argv[i], err = substitute(part, values)
		if err != nil {
			return nil, &Failure{Reason: "bad_args", Err: err}
		}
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

func stringArgs(params map[string]string, in map[string]any) (map[string]string, error) {
	if in == nil {
		in = map[string]any{}
	}
	out := make(map[string]string, len(params))
	for name := range params {
		raw, ok := in[name]
		if !ok {
			return nil, fmt.Errorf("missing %s", name)
		}
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("%s must be a string", name)
		}
		if len(s) > MaxArgLen {
			return nil, fmt.Errorf("%s is longer than %d bytes", name, MaxArgLen)
		}
		if strings.ContainsRune(s, 0) || strings.ContainsAny(s, "\r\n") {
			return nil, fmt.Errorf("%s contains a NUL or newline", name)
		}
		out[name] = s
	}
	for name := range in {
		if _, ok := params[name]; !ok {
			return nil, fmt.Errorf("unknown %s", name)
		}
	}
	return out, nil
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
