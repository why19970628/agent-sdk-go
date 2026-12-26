package model_test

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
	"github.com/why19970628/agent-sdk-go/schema"
)

func TestOpenAIStream(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected auth header: %s", r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		lines := []string{
			`data: {"choices":[{"delta":{"reasoning_content":"think"}}]}`,
			`data: {"choices":[{"delta":{"content":"hello "}}]}`,
			`data: {"choices":[{"delta":{"content":"world"}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"echo","arguments":"{\"a\":"}}]}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`data: {"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`,
			`data: [DONE]`,
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer server.Close()

	m := model.NewOpenAI(model.OpenAIConfig{
		BaseURL: server.URL,
		APIKey:  "test-key",
		Model:   "test-model",
	})
	temp := 0.2
	req := model.Request{
		Messages: []schema.Message{
			schema.SystemMessage("sys"),
			schema.UserMessage("hi"),
		},
		Tools: []schema.ToolSpec{{
			Name:        "echo",
			Description: "echo tool",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"}}}`),
		}},
		Temperature: &temp,
	}
	stream, err := m.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var content, reasoning, toolArgs, finish string
	var usage *schema.Usage
	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		content += chunk.Content
		reasoning += chunk.ReasoningContent
		if chunk.FinishReason != "" {
			finish = chunk.FinishReason
		}
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
		for _, tc := range chunk.ToolCalls {
			toolArgs += tc.Arguments
			if tc.ID != "" && tc.Name != "" {
				if tc.ID != "call_1" || tc.Name != "echo" {
					t.Fatalf("unexpected tool delta: %+v", tc)
				}
			}
		}
	}
	stream.Close()
	if content != "hello world" {
		t.Fatalf("content = %q", content)
	}
	if reasoning != "think" {
		t.Fatalf("reasoning = %q", reasoning)
	}
	if toolArgs != `{"a":1}` {
		t.Fatalf("toolArgs = %q", toolArgs)
	}
	if finish != "tool_calls" {
		t.Fatalf("finish = %q", finish)
	}
	if usage == nil || usage.TotalTokens != 3 {
		t.Fatalf("usage = %+v", usage)
	}
	if gotBody["stream"] != true {
		t.Fatalf("request stream = %v", gotBody["stream"])
	}
	if gotBody["model"] != "test-model" {
		t.Fatalf("request model = %v", gotBody["model"])
	}
}

func TestOpenAIGenerate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"choices":[{
				"message":{
					"role":"assistant",
					"content":"answer",
					"reasoning_content":"why",
					"tool_calls":[{"id":"c1","type":"function","function":{"name":"lookup","arguments":"{\"code\":\"P0301\"}"}}]
				},
				"finish_reason":"tool_calls"
			}],
			"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}
		}`)
	}))
	defer server.Close()

	m := model.NewOpenAI(model.OpenAIConfig{BaseURL: server.URL + "/", Model: "m"})
	resp, err := m.Generate(context.Background(), model.Request{Messages: []schema.Message{schema.UserMessage("q")}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != "answer" || resp.Message.ReasoningContent != "why" {
		t.Fatalf("unexpected message: %+v", resp.Message)
	}
	if len(resp.Message.ToolCalls) != 1 || resp.Message.ToolCalls[0].Name != "lookup" {
		t.Fatalf("unexpected tool calls: %+v", resp.Message.ToolCalls)
	}
	if resp.Usage.TotalTokens != 5 || resp.FinishReason != "tool_calls" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
}

func TestOpenAIErrorStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()
	m := model.NewOpenAI(model.OpenAIConfig{BaseURL: server.URL, Model: "m"})
	_, err := m.Generate(context.Background(), model.Request{Messages: []schema.Message{schema.UserMessage("q")}})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected error with body, got %v", err)
	}
	_, err = m.Stream(context.Background(), model.Request{Messages: []schema.Message{schema.UserMessage("q")}})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected stream error with body, got %v", err)
	}
}
