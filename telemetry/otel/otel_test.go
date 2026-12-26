package otel_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/modelmock"
	"github.com/why19970628/agent-sdk-go/runner"
	"github.com/why19970628/agent-sdk-go/schema"
	oteltelemetry "github.com/why19970628/agent-sdk-go/telemetry/otel"
	"github.com/why19970628/agent-sdk-go/tool"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestOTelPluginRecordsSpansAndMetrics(t *testing.T) {
	ctx := context.Background()
	spanExporter := tracetest.NewInMemoryExporter()
	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spanExporter))
	defer func() { _ = tracerProvider.Shutdown(ctx) }()

	reader := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = meterProvider.Shutdown(ctx) }()

	plug, err := oteltelemetry.NewPlugin(
		oteltelemetry.WithTracerProvider(tracerProvider),
		oteltelemetry.WithMeterProvider(meterProvider),
	)
	if err != nil {
		t.Fatal(err)
	}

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
	ag := agent.NewLLMAgent("otel-agent",
		agent.WithModel(mock),
		agent.WithTools(toolEcho),
		agent.WithModelName("test-model"),
	)
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-otel"}),
		runner.WithAgent(ag),
		runner.WithPlugin(plug),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	for range ch {
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}

	// 再跑一次模型失败的运行，验证错误指标与错误状态。
	errMock := modelmock.New(modelmock.Step{Err: errors.New("boom")})
	agErr := agent.NewLLMAgent("otel-agent", agent.WithModel(errMock), agent.WithModelName("test-model"))
	rErr, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-otel"}),
		runner.WithAgent(agErr),
		runner.WithPlugin(plug),
	)
	if err != nil {
		t.Fatal(err)
	}
	chErr, err := rErr.Run(ctx, runner.RunRequest{SessionID: "s2", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	for range chErr {
	}
	if err := rErr.Close(); err != nil {
		t.Fatal(err)
	}

	spans := spanExporter.GetSpans()
	names := make(map[string]int)
	for _, s := range spans {
		names[s.Name]++
	}
	if names["invoke_agent otel-agent"] != 2 {
		t.Fatalf("run spans = %d, want 2 (%+v)", names["invoke_agent otel-agent"], names)
	}
	if names["chat test-model"] != 3 {
		t.Fatalf("model spans = %d, want 3 (%+v)", names["chat test-model"], names)
	}
	if names["execute_tool echo"] != 1 {
		t.Fatalf("tool span missing: %+v", names)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatal(err)
	}
	metricNames := make(map[string]bool)
	var foundTokenDataPoint bool
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			metricNames[m.Name] = true
			if m.Name == "gen_ai.client.token.usage" {
				if hist, ok := m.Data.(metricdata.Histogram[int64]); ok && len(hist.DataPoints) > 0 {
					for _, dp := range hist.DataPoints {
						if dp.Sum == 10 || dp.Sum == 5 {
							foundTokenDataPoint = true
						}
					}
				}
			}
		}
	}
	for _, want := range []string{
		"agent.run.count",
		"agent.run.duration",
		"agent.errors",
		"gen_ai.client.operation.duration",
		"gen_ai.client.token.usage",
		"gen_ai.server.time_to_first_token",
		"agent.tool.duration",
	} {
		if !metricNames[want] {
			t.Fatalf("metric %q missing; got %v", want, keys(metricNames))
		}
	}
	if !foundTokenDataPoint {
		t.Fatalf("expected token usage data points: %+v", metricNames)
	}
}

func keys(in map[string]bool) string {
	out := make([]string, 0, len(in))
	for k := range in {
		out = append(out, k)
	}
	return strings.Join(out, ",")
}
