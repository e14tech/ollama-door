package term

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestFindCPR(t *testing.T) {
	tests := []struct {
		name       string
		in         string
		rows, cols int
		start, end int
		found      bool
	}{
		{name: "80 cols", in: "\x1b[24;80R", rows: 24, cols: 80, start: 0, end: 8, found: true},
		{name: "40 cols", in: "\x1b[25;40R", rows: 25, cols: 40, start: 0, end: 8, found: true},
		{name: "noisy prefix", in: "xx\x1b[24;80Ryy", rows: 24, cols: 80, start: 2, end: 10, found: true},
		{name: "optional question", in: "\x1b[?24;80R", rows: 24, cols: 80, start: 0, end: 9, found: true},
		{name: "incomplete", in: "\x1b[24;80", found: false},
		{name: "no esc", in: "hello", found: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows, cols, start, end, found, _ := findCPR([]byte(tt.in))
			if found != tt.found {
				t.Fatalf("found %v, want %v", found, tt.found)
			}
			if !tt.found {
				return
			}
			if rows != tt.rows || cols != tt.cols || start != tt.start || end != tt.end {
				t.Fatalf("got %d %d [%d:%d], want %d %d [%d:%d]", rows, cols, start, end, tt.rows, tt.cols, tt.start, tt.end)
			}
		})
	}
}

func TestProbeParsesCPR(t *testing.T) {
	tests := []struct {
		name string
		in   string
		cols int
		rows int
		left string
	}{
		{name: "24x80", in: "\x1b[24;80R", rows: 24, cols: 80},
		{name: "25x40", in: "\x1b[25;40R", rows: 25, cols: 40},
		{name: "noisy prefix", in: "zz\x1b[24;80R", rows: 24, cols: 80, left: "zz"},
		{name: "typeahead after", in: "\x1b[24;80Rquit\r", rows: 24, cols: 80, left: "quit\r"},
		{name: "noise both sides", in: "ab\x1b[25;40Rcd", rows: 25, cols: 40, left: "abcd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := NewInput(strings.NewReader(tt.in))
			var out bytes.Buffer
			got := Probe(in, &out, 200*time.Millisecond)
			if out.String() != ProbeQuery {
				t.Fatalf("query %q", out.String())
			}
			if got.Mode != ANSI || got.Cols != tt.cols || got.Rows != tt.rows {
				t.Fatalf("size %+v", got)
			}
			rest, _ := io.ReadAll(in)
			if string(rest) != tt.left {
				t.Fatalf("leftover %q, want %q", rest, tt.left)
			}
		})
	}
}

func TestProbeRejectsBadSize(t *testing.T) {
	tests := []string{
		"\x1b[24;10R", // cols < 20
		"\x1b[0;80R",  // rows < 1
		"\x1b[24;0R",  // cols 0
		"\x1b[1000;80R",
		"\x1b[24;1000R",
	}
	for _, in := range tests {
		t.Run(in, func(t *testing.T) {
			rd := NewInput(strings.NewReader(in + "Z"))
			got := Probe(rd, io.Discard, 80*time.Millisecond)
			if got.Mode != Plain {
				t.Fatalf("mode %v for %q", got.Mode, in)
			}
			rest, _ := io.ReadAll(rd)
			if string(rest) != "Z" {
				t.Fatalf("leftover %q, CPR should be consumed", rest)
			}
		})
	}
}

func TestProbeTimeoutFallsBackToPlain(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	in := NewInput(r)
	start := time.Now()
	got := Probe(in, io.Discard, 40*time.Millisecond)
	if time.Since(start) > time.Second {
		t.Fatalf("timeout took %s", time.Since(start))
	}
	if got.Mode != Plain || got.Cols != 0 {
		t.Fatalf("got %+v", got)
	}
	// Bytes that arrive after the timeout must still be readable.
	go io.WriteString(w, "hi\r")
	buf := make([]byte, 8)
	n, err := in.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if string(buf[:n]) != "hi\r" {
		t.Fatalf("read %q", buf[:n])
	}
}

func TestProbeKeepsBytesThatArriveDuringWait(t *testing.T) {
	r, w := io.Pipe()
	in := NewInput(r)
	go func() {
		time.Sleep(10 * time.Millisecond)
		io.WriteString(w, "typed")
		w.Close()
	}()
	got := Probe(in, io.Discard, 80*time.Millisecond)
	if got.Mode != Plain {
		t.Fatalf("got %+v", got)
	}
	rest, err := io.ReadAll(in)
	if err != nil {
		t.Fatal(err)
	}
	if string(rest) != "typed" {
		t.Fatalf("lost typeahead %q", rest)
	}
}

func TestProbeEOFWithoutReply(t *testing.T) {
	in := NewInput(strings.NewReader("quit\r"))
	got := Probe(in, io.Discard, time.Second)
	if got.Mode != Plain {
		t.Fatalf("got %+v", got)
	}
	rest, _ := io.ReadAll(in)
	if string(rest) != "quit\r" {
		t.Fatalf("leftover %q", rest)
	}
}
