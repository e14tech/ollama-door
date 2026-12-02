package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewTrimsSlash(t *testing.T) {
	c := New("http://localhost:11434/")
	if c.BaseURL != "http://localhost:11434" {
		t.Fatalf("BaseURL = %q", c.BaseURL)
	}
}

func TestChatStream(t *testing.T) {
	var got ChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		if r.URL.Path != "/api/chat" {
			t.Errorf("path %s", r.URL.Path)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type %s", ct)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		io.WriteString(w, "{\"model\":\"llama3.2\",\"message\":{\"role\":\"assistant\",\"content\":\"Hello\"},\"done\":false}\n")
		io.WriteString(w, "\n")
		io.WriteString(w, "{\"model\":\"llama3.2\",\"message\":{\"role\":\"assistant\",\"content\":\" world\"},\"done\":false}\n")
		io.WriteString(w, "{\"model\":\"llama3.2\",\"message\":{\"role\":\"assistant\",\"content\":\"\"},\"done\":true,\"done_reason\":\"stop\"}\n")
	}))
	defer srv.Close()

	c := New(srv.URL)
	c.HTTP = srv.Client()

	var chunks []string
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model:    "llama3.2",
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Stream:   true,
	}, func(ch ChatResponse) error {
		chunks = append(chunks, ch.Message.Content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Stream || got.Model != "llama3.2" {
		t.Fatalf("request = %+v", got)
	}
	if len(got.Messages) != 1 || got.Messages[0].Content != "hi" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	wantChunks := []string{"Hello", " world", ""}
	if strings.Join(chunks, "|") != strings.Join(wantChunks, "|") {
		t.Fatalf("chunks = %#v", chunks)
	}
	if resp.Message.Content != "Hello world" {
		t.Fatalf("full message = %q", resp.Message.Content)
	}
	if !resp.Done || resp.DoneReason != "stop" {
		t.Fatalf("final = %+v", resp)
	}
}

func TestChatStreamKeepsToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "{\"message\":{\"role\":\"assistant\",\"content\":\"\",\"tool_calls\":[{\"function\":{\"name\":\"get_weather\",\"arguments\":{\"location\":\"97214\"}}}]},\"done\":false}\n")
		io.WriteString(w, "{\"message\":{\"role\":\"assistant\",\"content\":\"\"},\"done\":true}\n")
	}))
	defer srv.Close()
	c := New(srv.URL)
	c.HTTP = srv.Client()
	resp, err := c.Chat(context.Background(), ChatRequest{Model: "m", Stream: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Message.ToolCalls) != 1 || resp.Message.ToolCalls[0].Function.Name != "get_weather" {
		t.Fatalf("calls %+v", resp.Message.ToolCalls)
	}
}

func TestChatStreamReplacesRepeatedToolCalls(t *testing.T) {
	one := `{"message":{"role":"assistant","tool_calls":[{"function":{"index":0,"name":"get_weather","arguments":{"location":"97214"}}},{"function":{"index":1,"name":"other","arguments":{"q":"x"}}}]},"done":false}` + "\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, one)
		io.WriteString(w, one)
		io.WriteString(w, "{\"message\":{\"role\":\"assistant\",\"content\":\"\"},\"done\":true}\n")
	}))
	defer srv.Close()
	c := New(srv.URL)
	c.HTTP = srv.Client()
	resp, err := c.Chat(context.Background(), ChatRequest{Model: "m", Stream: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Message.ToolCalls) != 2 {
		t.Fatalf("calls %d: %+v", len(resp.Message.ToolCalls), resp.Message.ToolCalls)
	}
	if resp.Message.ToolCalls[0].Function.Name != "get_weather" || resp.Message.ToolCalls[1].Function.Name != "other" {
		t.Fatalf("calls %+v", resp.Message.ToolCalls)
	}
}

func TestChatStreamGemmaToolShape(t *testing.T) {
	// Shortened from a real gemma4:e4b stream with think:true.
	// Thinking arrives as message.thinking, then one tool_calls object
	// with an id and function.index, then a done line with neither.
	lines := []string{
		`{"message":{"role":"assistant","content":"","thinking":"The"},"done":false}`,
		`{"message":{"role":"assistant","content":"","thinking":" user"},"done":false}`,
		`{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_w2h6lwy3","function":{"index":0,"name":"get_weather","arguments":{"location":"50583"}}}]},"done":false}`,
		`{"message":{"role":"assistant","content":""},"done":true}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, line := range lines {
			io.WriteString(w, line+"\n")
		}
	}))
	defer srv.Close()
	c := New(srv.URL)
	c.HTTP = srv.Client()
	var seenThink string
	resp, err := c.Chat(context.Background(), ChatRequest{Model: "m", Stream: true}, func(ch ChatResponse) error {
		seenThink += ch.Message.Thinking
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != "" {
		t.Fatalf("thinking leaked into content %q", resp.Message.Content)
	}
	if seenThink != "The user" {
		t.Fatalf("thinking chunks %q", seenThink)
	}
	if len(resp.Message.ToolCalls) != 1 {
		t.Fatalf("calls %+v", resp.Message.ToolCalls)
	}
	call := resp.Message.ToolCalls[0]
	if call.ID != "call_w2h6lwy3" || call.Function.Name != "get_weather" {
		t.Fatalf("call %+v", call)
	}
	if !strings.Contains(string(call.Function.Arguments), `"location":"50583"`) && !strings.Contains(string(call.Function.Arguments), `"location": "50583"`) {
		t.Fatalf("args %s", call.Function.Arguments)
	}
}

func TestChatLongLine(t *testing.T) {
	big := strings.Repeat("x", 80*1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := json.Marshal(ChatResponse{
			Model:   "m",
			Message: Message{Role: RoleAssistant, Content: big},
			Done:    true,
		})
		if err != nil {
			t.Errorf("marshal: %v", err)
		}
		w.Write(append(payload, '\n'))
	}))
	defer srv.Close()

	c := New(srv.URL)
	c.HTTP = srv.Client()
	resp, err := c.Chat(context.Background(), ChatRequest{Model: "m", Stream: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != big {
		t.Fatalf("len %d, want %d", len(resp.Message.Content), len(big))
	}
}

func TestThinkFieldJSON(t *testing.T) {
	off := false
	on := true
	cases := []struct {
		name  string
		think *bool
		want  bool
	}{
		{name: "omit", think: nil, want: false},
		{name: "false", think: &off, want: true},
		{name: "true", think: &on, want: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			b, err := json.Marshal(ChatRequest{Model: "m", Stream: true, Think: tt.think})
			if err != nil {
				t.Fatal(err)
			}
			has := strings.Contains(string(b), `"think"`)
			if has != tt.want {
				t.Fatalf("body %s, think present %v", b, has)
			}
			if tt.think != nil && *tt.think && !strings.Contains(string(b), `"think":true`) {
				t.Fatalf("body %s", b)
			}
			if tt.think != nil && !*tt.think && !strings.Contains(string(b), `"think":false`) {
				t.Fatalf("body %s", b)
			}
		})
	}
}

func TestThinkRejected(t *testing.T) {
	err := statusErr(http.StatusBadRequest, "400 Bad Request", `"llama3.2:3b" does not support thinking`)
	if !ThinkRejected(err) {
		t.Fatal(err)
	}
	missing := statusErr(http.StatusNotFound, "404 Not Found", "model not found")
	if ThinkRejected(missing) {
		t.Fatal(missing)
	}
}

func TestChatStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "model not found", http.StatusNotFound)
	}))
	defer srv.Close()

	c := New(srv.URL)
	c.HTTP = srv.Client()
	_, err := c.Chat(context.Background(), ChatRequest{Model: "missing", Stream: true}, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "model not found") {
		t.Fatalf("error = %v", err)
	}
	if !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("errors.Is model: %v", err)
	}
	var status *StatusError
	if !errors.As(err, &status) || status.Code != http.StatusNotFound {
		t.Fatalf("errors.As: %v", err)
	}
}

func TestChatContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		io.WriteString(w, "{\"message\":{\"role\":\"assistant\",\"content\":\"Hi\"},\"done\":false}\n")
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()

	c := New(srv.URL)
	c.HTTP = srv.Client()
	ctx, cancel := context.WithCancel(context.Background())
	_, err := c.Chat(ctx, ChatRequest{Model: "m", Stream: true}, func(ChatResponse) error {
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

func TestChatChunkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "{\"message\":{\"role\":\"assistant\",\"content\":\"x\"},\"done\":false}\n")
	}))
	defer srv.Close()

	c := New(srv.URL)
	c.HTTP = srv.Client()
	want := errors.New("stop")
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Stream: true}, func(ChatResponse) error {
		return want
	})
	if !errors.Is(err, want) {
		t.Fatalf("error = %v", err)
	}
}

func TestChatNotStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(ChatResponse{
			Message: Message{Role: RoleAssistant, Content: "full"},
			Done:    true,
		})
	}))
	defer srv.Close()

	c := New(srv.URL)
	c.HTTP = srv.Client()
	resp, err := c.Chat(context.Background(), ChatRequest{Model: "m", Stream: false}, func(ChatResponse) error {
		t.Error("onChunk should not run for a single object")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != "full" || !resp.Done {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestChatBadJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "not-json\n")
	}))
	defer srv.Close()

	c := New(srv.URL)
	c.HTTP = srv.Client()
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Stream: true}, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !errors.Is(err, ErrBadStream) {
		t.Fatalf("error = %v", err)
	}
}

func TestChatUnreachable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	c := New("http://" + addr)
	_, err = c.Chat(context.Background(), ChatRequest{Model: "m", Stream: true}, nil)
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("error = %v", err)
	}
}

func TestChatServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := New(srv.URL)
	c.HTTP = srv.Client()
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Stream: true}, nil)
	var status *StatusError
	if !errors.As(err, &status) || status.Code != http.StatusInternalServerError {
		t.Fatalf("error = %v", err)
	}
	if errors.Is(err, ErrModelNotFound) {
		t.Fatal("500 looked like a missing model")
	}
}
