package anthropic_test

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
	"github.com/why19970628/agent-sdk-go/model/anthropic"
	"github.com/why19970628/agent-sdk-go/schema"
)

func TestAnthropicGenerate(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "test-key" {
			t.Errorf("x-api-key = %q", r.Header.Get("x-api-key"))
		}
		if r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Errorf("anthropic-version = %q", r.Header.Get("anthropic-version"))
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
  "id":"msg_1","type":"message","role":"assistant","model":"claude-x",
  "content":[
    {"type":"thinking","thinking":"先分析"},
    {"type":"text","text":"hello"},
    {"type":"tool_use","id":"toolu_1","name":"lookup","input":{"vin":"V1"}}
  ],
  "stop_reason":"tool_use",
  "usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}
}`)
	}))
	defer srv.Close()

	client := anthropic.New(anthropic.Config{
		BaseURL: srv.URL,
		APIKey:  "test-key",
		Model:   "claude-default",
	})
	resp, err := client.Generate(context.Background(), model.Request{
		Messages: []schema.Message{
			schema.SystemMessage("sys prompt"),
			schema.UserMessage("hi"),
			{Role: schema.RoleAssistant, ToolCalls: []schema.ToolCall{{ID: "c0", Name: "lookup", Arguments: `{"vin":"V0"}`}}},
			{Role: schema.RoleTool, ToolCallID: "c0", Content: "result"},
		},
		Tools: []schema.ToolSpec{{Name: "lookup", Description: "lookup vin", Parameters: json.RawMessage(`{"type":"object","properties":{"vin":{"type":"string"}}}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotBody["model"] != "claude-default" {
		t.Fatalf("request body = %+v", gotBody)
	}
	if stream, ok := gotBody["stream"]; ok && stream != false {
		t.Fatalf("generate stream = %v", stream)
	}
	if gotBody["system"] != "sys prompt" {
		t.Fatalf("system = %+v", gotBody["system"])
	}
	if resp.Message.Content != "hello" || resp.Message.ReasoningContent != "先分析" {
		t.Fatalf("message = %+v", resp.Message)
	}
	if resp.FinishReason != "tool_calls" || len(resp.Message.ToolCalls) != 1 {
		t.Fatalf("finish=%q calls=%+v", resp.FinishReason, resp.Message.ToolCalls)
	}
	call := resp.Message.ToolCalls[0]
	if call.ID != "toolu_1" || call.Name != "lookup" || !strings.Contains(call.Arguments, "V1") {
		t.Fatalf("tool call = %+v", call)
	}
	if resp.Usage.PromptTokens != 15 || resp.Usage.CompletionTokens != 5 || resp.Usage.TotalTokens != 20 {
		t.Fatalf("usage = %+v", resp.Usage)
	}
	if resp.Usage.CachedTokens != 3 || resp.Usage.CacheCreationTokens != 2 {
		t.Fatalf("cache usage = %+v", resp.Usage)
	}
}

func TestAnthropicStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] != true {
			t.Errorf("stream = %v", body["stream"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		events := []string{
			`event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":7,"cache_read_input_tokens":2,"cache_creation_input_tokens":1}}}`,
			`event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"思考中"}}`,
			`event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
			`event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"你好"}}`,
			`event: content_block_start
data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_9","name":"lookup","input":{}}}`,
			`event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"vin\":"}}`,
			`event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"V2\"}"}}`,
			`event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":4}}`,
			`event: message_stop
data: {"type":"message_stop"}`,
		}
		for _, ev := range events {
			fmt.Fprint(w, ev+"\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	client := anthropic.New(anthropic.Config{BaseURL: srv.URL, APIKey: "k", Model: "claude-default"})
	stream, err := client.Stream(context.Background(), model.Request{Messages: []schema.Message{schema.UserMessage("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	var content, reasoning, args strings.Builder
	var toolID, toolName, finish string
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
			if tc.ID != "" {
				toolID = tc.ID
			}
			if tc.Name != "" {
				toolName = tc.Name
			}
			args.WriteString(tc.Arguments)
		}
		if chunk.FinishReason != "" {
			finish = chunk.FinishReason
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		}
	}
	if content.String() != "你好" || reasoning.String() != "思考中" {
		t.Fatalf("content=%q reasoning=%q", content.String(), reasoning.String())
	}
	if toolID != "toolu_9" || toolName != "lookup" || args.String() != `{"vin":"V2"}` {
		t.Fatalf("tool id=%q name=%q args=%q", toolID, toolName, args.String())
	}
	if finish != "tool_calls" {
		t.Fatalf("finish = %q", finish)
	}
	if usage.PromptTokens != 10 || usage.CompletionTokens != 4 || usage.TotalTokens != 14 || usage.CachedTokens != 2 || usage.CacheCreationTokens != 1 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestAnthropicAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
	}))
	defer srv.Close()
	client := anthropic.New(anthropic.Config{BaseURL: srv.URL, APIKey: "k", Model: "claude-default"})
	_, err := client.Generate(context.Background(), model.Request{})
	var apiErr *model.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %T %v", err, err)
	}
	if apiErr.StatusCode != 429 || !apiErr.Retryable {
		t.Fatalf("apiErr = %+v", apiErr)
	}
	if _, err := client.Stream(context.Background(), model.Request{}); err == nil {
		t.Fatal("expected stream establishment error")
	}
}
