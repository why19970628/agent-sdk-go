package telemetry_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/modelmock"
	"github.com/why19970628/agent-sdk-go/runner"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/telemetry"
	"github.com/why19970628/agent-sdk-go/tool"
)

func TestErrorKind(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "nil", err: nil, want: "none"},
		{name: "canceled", err: context.Canceled, want: "cancelled"},
		{name: "deadline", err: context.DeadlineExceeded, want: "timeout"},
		{name: "rate limit", err: &model.APIError{StatusCode: 429}, want: "rate_limit"},
		{name: "server", err: &model.APIError{StatusCode: 503}, want: "server"},
		{name: "auth", err: &model.APIError{StatusCode: 401}, want: "auth"},
		{name: "bad request", err: &model.APIError{StatusCode: 400}, want: "bad_request"},
		{name: "timeout string", err: errors.New("network timeout happened"), want: "timeout"},
		{name: "unknown", err: errors.New("boom"), want: "error"},
	}
	for _, tc := range cases {
		if got := telemetry.ErrorKind(tc.err); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestInMemoryPluginRecordsRunnerMetrics(t *testing.T) {
	ctx := context.Background()
	toolEcho := tool.NewFuncTool("echo", "echo", []schema.ParamSpec{{Name: "text", Type: "string"}},
		func(_ context.Context, _ json.RawMessage) (string, error) { return "ok", nil })
	mock := modelmock.New(
		modelmock.Step{Response: model.Response{
			Message: schema.Message{
				Role:      schema.RoleAssistant,
				ToolCalls: []schema.ToolCall{{ID: "c1", Name: "echo", Arguments: `{"text":"hi"}`}},
			},
			FinishReason: "tool_calls",
		}},
		modelmock.Step{Response: model.Response{
			Message:      schema.Message{Role: schema.RoleAssistant, Content: "done"},
			FinishReason: "stop",
			Usage:        schema.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		}},
	)
	ag := agent.NewLLMAgent("mem-agent", agent.WithModel(mock), agent.WithTools(toolEcho))
	recorder := telemetry.NewInMemoryRecorder()
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-telemetry"}),
		runner.WithAgent(ag),
		runner.WithPlugin(telemetry.NewPlugin(recorder)),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q", Metadata: map[string]string{"tenant": "t1"}})
	if err != nil {
		t.Fatal(err)
	}
	var events []*event.Event
	for ev := range ch {
		events = append(events, ev)
	}
	if len(events) == 0 || events[len(events)-1].Type != event.TypeRunCompleted {
		t.Fatalf("run did not complete: %d events", len(events))
	}
	snap := recorder.Snapshot()
	if snap.Runs.Total != 1 || snap.Runs.Completed != 1 {
		t.Fatalf("run stats = %+v", snap.Runs)
	}
	if snap.Runs.TotalToolCalls != 1 {
		t.Fatalf("run tool calls = %d", snap.Runs.TotalToolCalls)
	}
	if snap.Models.Calls != 2 || snap.Models.Errors != 0 {
		t.Fatalf("model stats = %+v", snap.Models)
	}
	if snap.Models.TotalTokens != 15 || snap.Models.TTFTCount == 0 {
		t.Fatalf("model tokens/ttft = %+v", snap.Models)
	}
	if snap.Tools["echo"].Calls != 1 || snap.Tools["echo"].Errors != 0 {
		t.Fatalf("tool stats = %+v", snap.Tools)
	}
	if snap.ToolTotal.Calls != 1 {
		t.Fatalf("tool total = %+v", snap.ToolTotal)
	}

	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}
