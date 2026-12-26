package ollama_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/model/ollama"
	"github.com/why19970628/agent-sdk-go/schema"
)

func TestOllamaGenerate(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("X-Test") != "1" {
			t.Errorf("header X-Test = %q", r.Header.Get("X-Test"))
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
  "model":"llama3",
  "message":{
    "role":"assistant",
    "content":"回答",
    "thinking":"思考过程",
    "tool_calls":[{"function":{"name":"lookup","arguments":{"vin":"V1"}}}]
  },
  "done":true,
  "done_reason":"stop",
  "prompt_eval_count":12,
  "eval_count":8
}`)
	}))
	defer srv.Close()

	client := ollama.New(ollama.Config{
		BaseURL:   srv.URL,
		Model:     "llama3",
		Headers:   map[string]string{"X-Test": "1"},
		Options:   map[string]any{"temperature": 0.2},
		KeepAlive: "5m",
	})
	resp, err := client.Generate(context.Background(), model.Request{
		Messages: []schema.Message{
			schema.SystemMessage("sys"),
			schema.UserMessage("hi"),
			{Role: schema.RoleAssistant, ToolCalls: []schema.ToolCall{{ID: "c0", Name: "lookup", Arguments: `{"vin":"V0"}`}}},
			{Role: schema.RoleTool, ToolCallID: "c0", Content: "result"},
		},
		Tools: []schema.ToolSpec{{Name: "lookup", Description: "lookup vin", Parameters: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotBody["model"] != "llama3" || gotBody["keep_alive"] != "5m" {
		t.Fatalf("request body = %+v", gotBody)
	}
	if opts, ok := gotBody["options"].(map[string]any); !ok || opts["temperature"] != 0.2 {
		t.Fatalf("options = %+v", gotBody["options"])
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("messages = %+v", msgs)
	}
	toolMsg, _ := msgs[3].(map[string]any)
	if toolMsg["tool_name"] != "lookup" || toolMsg["role"] != "tool" {
		t.Fatalf("tool message = %+v", toolMsg)
	}
	if resp.Message.Content != "回答" || resp.Message.ReasoningContent != "思考过程" {
		t.Fatalf("message = %+v", resp.Message)
	}
	if len(resp.Message.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v", resp.Message.ToolCalls)
	}
	call := resp.Message.ToolCalls[0]
	if call.Name != "lookup" || call.ID == "" || !strings.Contains(call.Arguments, "V1") {
		t.Fatalf("tool call = %+v", call)
	}
	if resp.FinishReason != "tool_calls" {
		t.Fatalf("finish = %q", resp.FinishReason)
	}
	if resp.Usage.PromptTokens != 12 || resp.Usage.CompletionTokens != 8 || resp.Usage.TotalTokens != 20 {
		t.Fatalf("usage = %+v", resp.Usage)
	}
}

func TestOllamaStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] != true {
			t.Errorf("stream = %v", body["stream"])
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		lines := []string{
			`{"model":"llama3","message":{"role":"assistant","content":"你"},"done":false}`,
			`{"model":"llama3","message":{"role":"assistant","content":"好","thinking":"想想"},"done":false}`,
			`{"model":"llama3","message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"lookup","arguments":{"vin":"V3"}}}]},"done":true,"done_reason":"stop","prompt_eval_count":5,"eval_count":3}`,
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	client := ollama.New(ollama.Config{BaseURL: srv.URL, Model: "llama3"})
	stream, err := client.Stream(context.Background(), model.Request{Messages: []schema.Message{schema.UserMessage("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	var content, reasoning, args strings.Builder
	var toolName, finish string
	var usage schema.Usage
	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		content.WriteString(chunk.Content)
		reasoning.WriteString(chunk.ReasoningContent)
		for _, tc := range chunk.ToolCalls {
			toolName = tc.Name
			args.WriteString(tc.Arguments)
		}
		if chunk.FinishReason != "" {
			finish = chunk.FinishReason
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		}
	}
	if content.String() != "你好" || reasoning.String() != "想想" {
		t.Fatalf("content=%q reasoning=%q", content.String(), reasoning.String())
	}
	if toolName != "lookup" || !strings.Contains(args.String(), "V3") {
		t.Fatalf("tool name=%q args=%q", toolName, args.String())
	}
	if finish != "tool_calls" {
		t.Fatalf("finish = %q", finish)
	}
	if usage.PromptTokens != 5 || usage.CompletionTokens != 3 || usage.TotalTokens != 8 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestOllamaAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":"model loading"}`)
	}))
	defer srv.Close()
	client := ollama.New(ollama.Config{BaseURL: srv.URL, Model: "llama3"})
	_, err := client.Generate(context.Background(), model.Request{})
	var apiErr *model.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %T %v", err, err)
	}
	if apiErr.StatusCode != 503 || !apiErr.Retryable {
		t.Fatalf("apiErr = %+v", apiErr)
	}
}
