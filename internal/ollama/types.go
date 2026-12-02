package ollama

import (
	"encoding/json"
	"time"
)

// Role values for Message.Role. Ollama expects these exact strings.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Message is one turn in a chat, matching Ollama's message object.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// Thinking is the model's private reasoning. The door never shows it.
	Thinking string `json:"thinking,omitempty"`
	// ToolCalls is set on an assistant message that wants to run tools.
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	// ToolName is set on a role:"tool" result.
	ToolName string `json:"tool_name,omitempty"`
}

// ToolCall is one function call from the model.
// ID is the id Ollama sends (for example call_abc). It is kept so the
// follow-up message matches the call the model just made.
type ToolCall struct {
	ID       string           `json:"id,omitempty"`
	Function ToolCallFunction `json:"function"`
}

// ToolCallFunction is the name and arguments of a tool call.
// Arguments is a JSON object. A JSON string of an object is also accepted
// when the door parses it. Index is the stream slot. A later chunk with
// the same index replaces the earlier call instead of adding another.
type ToolCallFunction struct {
	Index     *int            `json:"index,omitempty"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// ChatRequest is the JSON body of POST /api/chat.
//
// A streaming request looks like:
//
//	{"model":"llama3.2","messages":[{"role":"user","content":"hi"}],"stream":true}
//
// Stream true asks for NDJSON (one JSON object per line). Stream false
// asks for a single JSON object. The field is always sent; Ollama's
// default when the field is omitted is to stream.
type ChatRequest struct {
	Model    string         `json:"model"`
	Messages []Message      `json:"messages"`
	Stream   bool           `json:"stream"`
	Options  map[string]any `json:"options,omitempty"`
	// KeepAlive is a duration Ollama understands, such as "5m".
	// Empty omits the field and leaves the server default.
	KeepAlive string `json:"keep_alive,omitempty"`
	// Think asks the model to reason before it answers.
	// Nil omits the field. A pointer to false is still sent as false,
	// which is the door's default. Some models reject the field; the
	// door then retries once with Think left nil.
	Think *bool `json:"think,omitempty"`
	// Tools is the Ollama tools array. Empty omits the field.
	Tools json.RawMessage `json:"tools,omitempty"`
}

// ChatResponse is one JSON object from POST /api/chat.
//
// While a streamed reply is in progress, Done is false and Message.Content
// holds the next piece of text (often a single token). The last object has
// Done set, usually an empty Message.Content, and the timing fields filled in.
// A non-streaming call returns one object with the full reply and Done set.
//
// Duration fields are nanoseconds, which is the unit Ollama puts in JSON.
// created_at is RFC3339, decoded into CreatedAt by encoding/json.
type ChatResponse struct {
	Model      string    `json:"model"`
	CreatedAt  time.Time `json:"created_at"`
	Message    Message   `json:"message"`
	Done       bool      `json:"done"`
	DoneReason string    `json:"done_reason,omitempty"`

	TotalDuration      int64 `json:"total_duration,omitempty"`
	LoadDuration       int64 `json:"load_duration,omitempty"`
	PromptEvalCount    int   `json:"prompt_eval_count,omitempty"`
	PromptEvalDuration int64 `json:"prompt_eval_duration,omitempty"`
	EvalCount          int   `json:"eval_count,omitempty"`
	EvalDuration       int64 `json:"eval_duration,omitempty"`
}
