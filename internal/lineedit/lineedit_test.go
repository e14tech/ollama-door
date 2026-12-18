package lineedit

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestLines(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		max    int
		quiet  bool
		lines  []string
		echoed string
	}{
		{name: "cr", in: "hi\r", lines: []string{"hi"}, echoed: "hi\r\n"},
		{name: "crlf", in: "hi\r\n", lines: []string{"hi"}, echoed: "hi\r\n"},
		{name: "cr nul", in: "hi\r\x00", lines: []string{"hi"}, echoed: "hi\r\n"},
		{name: "lf", in: "hi\n", lines: []string{"hi"}, echoed: "hi\r\n"},
		{name: "lfcr", in: "hi\n\r", lines: []string{"hi"}, echoed: "hi\r\n"},
		{name: "two enters", in: "\r\n\n", lines: []string{"", ""}, echoed: "\r\n\r\n"},
		{name: "cr cr", in: "\r\r", lines: []string{"", ""}, echoed: "\r\n\r\n"},
		{
			name:   "del",
			in:     "hel\x7flo\r",
			lines:  []string{"helo"},
			echoed: "hel\b \blo\r\n",
		},
		{
			name:   "backspace",
			in:     "hel\x08lo\r",
			lines:  []string{"helo"},
			echoed: "hel\b \blo\r\n",
		},
		{name: "backspace empty", in: "\x7f\x08hi\r", lines: []string{"hi"}, echoed: "hi\r\n"},
		{name: "arrow", in: "hi\x1b[D\r", lines: []string{"hi"}, echoed: "hi\r\n"},
		{name: "csi", in: "\x1b[1;5Aok\n", lines: []string{"ok"}, echoed: "ok\r\n"},
		{name: "ss3", in: "x\x1bOA\r", lines: []string{"x"}, echoed: "x\r\n"},
		{
			name:   "overflow",
			in:     "abcdef\r",
			max:    4,
			lines:  []string{"abcd"},
			echoed: "abcd\a\a\r\n",
		},
		{
			name:   "ctrl-u",
			in:     "abcd\x15hi\r",
			lines:  []string{"hi"},
			echoed: "abcd\b \b\b \b\b \b\b \bhi\r\n",
		},
		{name: "ctrl-c empty", in: "\x03", lines: []string{"quit"}, echoed: "\r\n"},
		{name: "ctrl-d empty", in: "\x04", lines: []string{"quit"}, echoed: "\r\n"},
		{name: "ctrl-c mid line", in: "ab\x03c\r", lines: []string{"abc"}, echoed: "abc\r\n"},
		{name: "nonascii", in: "a\xc3\xa9b\r", lines: []string{"ab"}, echoed: "ab\r\n"},
		{name: "iac will", in: "\xff\xfb\x01hi\r", lines: []string{"hi"}, echoed: "hi\r\n"},
		{name: "iac sb", in: "\xff\xfa\x1f\x00\xff\xf0hi\r", lines: []string{"hi"}, echoed: "hi\r\n"},
		{name: "echo off", in: "hi\r", quiet: true, lines: []string{"hi"}, echoed: ""},
		{name: "partial eof", in: "hi", lines: []string{"hi"}, echoed: "hi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines, echoed := readAll(t, tt.in, !tt.quiet, tt.max)
			if strings.Join(lines, "|") != strings.Join(tt.lines, "|") {
				t.Fatalf("lines %#v, want %#v", lines, tt.lines)
			}
			if echoed != tt.echoed {
				t.Fatalf("echoed %q, want %q", echoed, tt.echoed)
			}
		})
	}
}

func readAll(t *testing.T, in string, echo bool, max int) ([]string, string) {
	t.Helper()
	return readOpt(t, in, Options{Echo: echo, Max: max})
}

func readOpt(t *testing.T, in string, opt Options) ([]string, string) {
	t.Helper()
	var out bytes.Buffer
	rd := New(strings.NewReader(in), &out, opt)
	var lines []string
	for {
		line, err := rd.Next()
		if err == nil || line != "" {
			lines = append(lines, line)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			break
		}
	}
	return lines, out.String()
}

func TestWrapEchoAt40And80(t *testing.T) {
	for _, width := range []int{40, 80} {
		t.Run(fmtWidth(width), func(t *testing.T) {
			usable := width - 1
			// Prompt "> " takes 2 columns, so the first row holds usable-2 keys.
			first := usable - 2
			in := strings.Repeat("a", first+3) + "\r"
			lines, echoed := readOpt(t, in, Options{Echo: true, Width: width, Prompt: "> "})
			if len(lines) != 1 || lines[0] != strings.Repeat("a", first+3) {
				t.Fatalf("lines %#v", lines)
			}
			if !strings.Contains(echoed, "\r\n") {
				t.Fatalf("expected explicit wrap, got %q", echoed)
			}
			// No echoed row may fill the screen. Split on the CRLF we emit.
			body := strings.TrimSuffix(echoed, "\r\n")
			for _, row := range strings.Split(body, "\r\n") {
				if len(row) >= width {
					t.Fatalf("row %q fills width %d", row, width)
				}
			}
			if strings.Contains(echoed, "\x1b") {
				t.Fatalf("plain wrap wrote ANSI: %q", echoed)
			}
		})
	}
}

func fmtWidth(n int) string {
	if n == 40 {
		return "40"
	}
	return "80"
}

func TestANSIBackspaceAcrossWrap(t *testing.T) {
	width := 10
	usable := width - 1
	prompt := "> "
	first := usable - len(prompt)
	// Fill the first row so the editor emits CRLF and the cursor sits at
	// column 0 of the next row, then backspace across that boundary.
	in := strings.Repeat("b", first) + "\x7f\r"
	lines, echoed := readOpt(t, in, Options{Echo: true, Width: width, ANSI: true, Prompt: prompt})
	if len(lines) != 1 || lines[0] != strings.Repeat("b", first-1) {
		t.Fatalf("lines %#v", lines)
	}
	if !strings.Contains(echoed, "\x1b[A") {
		t.Fatalf("wrap backspace did not climb a row: %q", echoed)
	}
	if !strings.Contains(echoed, "\x1b[8C") {
		t.Fatalf("wrap backspace did not move to the previous column: %q", echoed)
	}
}

func TestANSILeftRightInsertBackspace(t *testing.T) {
	// Type "abcd", left twice, insert X, right, backspace (deletes c? wait)
	// "abcd" pos 4; left left -> pos 2; insert X -> "abXcd" pos 3;
	// right -> pos 4; backspace deletes c -> "abXd"
	in := "abcd\x1b[D\x1b[DX\x1b[C\x7f\r"
	lines, echoed := readOpt(t, in, Options{Echo: true, Width: 80, ANSI: true, Prompt: "> "})
	if len(lines) != 1 || lines[0] != "abXd" {
		t.Fatalf("lines %#v echoed %q", lines, echoed)
	}
	if !strings.Contains(echoed, "\x1b[") {
		t.Fatalf("ANSI redraw missing: %q", echoed)
	}
}

func TestANSIArrowsIgnoredInPlainMode(t *testing.T) {
	in := "hi\x1b[D\x1b[C\r"
	lines, echoed := readOpt(t, in, Options{Echo: true, Width: 80, ANSI: false, Prompt: "> "})
	if len(lines) != 1 || lines[0] != "hi" {
		t.Fatalf("lines %#v", lines)
	}
	if strings.Contains(echoed, "\x1b") {
		t.Fatalf("plain mode wrote ANSI: %q", echoed)
	}
}

func TestPlainModeEmitsNoANSI(t *testing.T) {
	in := "hello world this is a long line that should wrap\x7f\x7f\x1b[D\x1b[A\r"
	_, echoed := readOpt(t, in, Options{Echo: true, Width: 40, ANSI: false, Prompt: "> "})
	if strings.Contains(echoed, "\x1b") {
		t.Fatalf("plain mode wrote escape: %q", echoed)
	}
}

func TestANSIMidlineBackspaceRedraw(t *testing.T) {
	in := "abcd\x1b[D\x1b[D\x7f\r"
	lines, echoed := readOpt(t, in, Options{Echo: true, Width: 80, ANSI: true, Prompt: "> "})
	if len(lines) != 1 || lines[0] != "acd" {
		t.Fatalf("lines %#v", lines)
	}
	if !strings.Contains(echoed, "\x1b[K") && !strings.Contains(echoed, "acd") {
		t.Fatalf("redraw missing: %q", echoed)
	}
}
