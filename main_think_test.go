package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/e14tech/ollama-door/internal/ollama"
)

type safeBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *safeBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestThinkAnimCyclesAndClears(t *testing.T) {
	tick := make(chan time.Time)
	var buf safeBuf
	anim := startThinkAnim(&buf, tick, 40)
	waitThink(t, &buf, "\rThinking")
	if strings.Contains(buf.String(), "\x1b") {
		t.Fatal("animation used ANSI")
	}
	tick <- time.Now()
	waitThink(t, &buf, "Thinking.")
	tick <- time.Now()
	waitThink(t, &buf, "Thinking..")
	tick <- time.Now()
	waitThink(t, &buf, "Thinking...")
	for _, frame := range thinkFrames {
		if len(frame) >= 39 {
			t.Fatalf("%q is not narrower than a 40-column row", frame)
		}
	}
	anim.Stop()
	if !strings.HasSuffix(buf.String(), "\r") {
		t.Fatalf("row not cleared: %q", buf.String())
	}
	if _, err := io.WriteString(&buf, "Hi"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(buf.String(), "\rHi") {
		t.Fatalf("answer mixed into the wait row: %q", buf.String())
	}
}

func TestAskShowsThinkingThenAnswer(t *testing.T) {
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			w.WriteHeader(http.StatusOK)
			return
		}
		<-hold
		io.WriteString(w, "{\"message\":{\"role\":\"assistant\",\"thinking\":\"secret\",\"content\":\"Hi\"},\"done\":true}\n")
	}))
	defer srv.Close()
	client := ollamaClient(srv)
	tick := make(chan time.Time)
	var buf safeBuf
	s := session{
		client:    client,
		model:     "m",
		width:     40,
		thinks:    newThinkCtrl(true),
		thinkTick: tick,
		timeout:   time.Hour,
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.takeTurn(context.Background(), &buf, io.Discard, nil, "hi")
		done <- err
	}()
	waitThink(t, &buf, "Thinking")
	close(hold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if strings.Contains(got, "secret") || strings.Contains(got, "\x1b") {
		t.Fatalf("thinking leaked: %q", got)
	}
	if !strings.Contains(got, "Hi") || !strings.Contains(got, "Thinking") {
		t.Fatalf("out %q", got)
	}
	if strings.Index(got, "Thinking") > strings.Index(got, "Hi") {
		t.Fatalf("answer before the wait row: %q", got)
	}
}

func TestNoAnimationWhenThinkOff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			w.WriteHeader(http.StatusOK)
			return
		}
		io.WriteString(w, "{\"message\":{\"role\":\"assistant\",\"content\":\"Hi\"},\"done\":true}\n")
	}))
	defer srv.Close()
	var buf safeBuf
	s := session{
		client:  ollamaClient(srv),
		model:   "m",
		width:   80,
		thinks:  newThinkCtrl(false),
		timeout: time.Hour,
	}
	if _, err := s.takeTurn(context.Background(), &buf, io.Discard, nil, "hi"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "Thinking") {
		t.Fatalf("animation while think is off: %q", buf.String())
	}
	if !strings.Contains(buf.String(), "Hi") {
		t.Fatalf("out %q", buf.String())
	}
}

func ollamaClient(srv *httptest.Server) *ollama.Client {
	c := ollama.New(srv.URL)
	c.HTTP = srv.Client()
	return c
}

func waitThink(t *testing.T, buf *safeBuf, sub string) {
	t.Helper()
	dead := time.Now().Add(2 * time.Second)
	for time.Now().Before(dead) {
		if strings.Contains(buf.String(), sub) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q in %q", sub, buf.String())
}
