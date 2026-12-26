package model_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
)

func TestRetryGenerateOnServerError(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) < 3 {
			http.Error(w, "temporary", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	base := model.NewOpenAI(model.OpenAIConfig{BaseURL: server.URL, Model: "m"})
	retrying := model.NewRetrying(base, model.RetryConfig{MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond})
	resp, err := retrying.Generate(context.Background(), model.Request{Messages: []schema.Message{schema.UserMessage("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != "ok" {
		t.Fatalf("content = %q", resp.Message.Content)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3", attempts.Load())
	}
}

func TestRetryGenerateStopsOn4xx(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	defer server.Close()

	base := model.NewOpenAI(model.OpenAIConfig{BaseURL: server.URL, Model: "m"})
	retrying := model.NewRetrying(base, model.RetryConfig{MaxAttempts: 3, BaseDelay: time.Millisecond})
	_, err := retrying.Generate(context.Background(), model.Request{Messages: []schema.Message{schema.UserMessage("hi")}})
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *model.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected APIError, got %T", err)
	}
	if apiErr.Retryable {
		t.Fatalf("400 should not be retryable")
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1", attempts.Load())
	}
}

func TestRetryStreamInitialFailure(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("content-type = %s", r.Header.Get("Content-Type"))
		}
		if attempts.Add(1) == 1 {
			http.Error(w, "overloaded", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	base := model.NewOpenAI(model.OpenAIConfig{BaseURL: server.URL, Model: "m"})
	retrying := model.NewRetrying(base, model.RetryConfig{MaxAttempts: 2, BaseDelay: time.Millisecond})
	stream, err := retrying.Stream(context.Background(), model.Request{Messages: []schema.Message{schema.UserMessage("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var content string
	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		content += chunk.Content
	}
	if content != "ok" {
		t.Fatalf("content = %q", content)
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2", attempts.Load())
	}
}

func TestIsRetryable(t *testing.T) {
	if model.IsRetryable(context.Canceled) {
		t.Fatal("context.Canceled must not be retryable")
	}
	if !model.IsRetryable(&model.APIError{StatusCode: 503, Retryable: true}) {
		t.Fatal("503 should be retryable")
	}
	var jsonErr = &json.SyntaxError{}
	if model.IsRetryable(jsonErr) {
		t.Fatal("json syntax error should not be retryable")
	}
}
