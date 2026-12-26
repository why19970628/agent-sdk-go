// Package otel 提供基于 OpenTelemetry API 的监控插件：记录 Run / Model / Tool span 与指标。
// 业务侧负责初始化 TracerProvider / MeterProvider 与具体 exporter（OTLP、Prometheus 等）。
package otel

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/why19970628/agent-sdk-go/model"
	agentplugin "github.com/why19970628/agent-sdk-go/plugin"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/telemetry"

	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const instrumentationName = "github.com/why19970628/agent-sdk-go/telemetry/otel"

type options struct {
	tracerProvider trace.TracerProvider
	meterProvider  metric.MeterProvider
	pluginName     string
}

// Option 配置 OpenTelemetry 监控插件。
type Option func(*options)

// WithTracerProvider 设置 TracerProvider，默认使用全局 otel.GetTracerProvider()。
func WithTracerProvider(tp trace.TracerProvider) Option {
	return func(o *options) {
		if tp != nil {
			o.tracerProvider = tp
		}
	}
}

// WithMeterProvider 设置 MeterProvider，默认使用全局 otel.GetMeterProvider()。
func WithMeterProvider(mp metric.MeterProvider) Option {
	return func(o *options) {
		if mp != nil {
			o.meterProvider = mp
		}
	}
}

// WithPluginName 设置插件名称。
func WithPluginName(name string) Option {
	return func(o *options) {
		if strings.TrimSpace(name) != "" {
			o.pluginName = strings.TrimSpace(name)
		}
	}
}

// Plugin 同时产生 OpenTelemetry trace span 与 metrics。
type Plugin struct {
	name           string
	tracer         trace.Tracer
	runsTotal      metric.Int64Counter
	errorsTotal    metric.Int64Counter
	runDuration    metric.Float64Histogram
	modelDuration  metric.Float64Histogram
	toolDuration   metric.Float64Histogram
	tokenUsage     metric.Int64Histogram
	timeToFirstTok metric.Float64Histogram

	mu         sync.Mutex
	runSpans   map[string]trace.Span
	modelSpans map[string]trace.Span
	toolSpans  map[string]trace.Span
}

var _ agentplugin.Plugin = (*Plugin)(nil)
var _ agentplugin.Closer = (*Plugin)(nil)

// NewPlugin 创建 OpenTelemetry 监控插件。
func NewPlugin(opts ...Option) (*Plugin, error) {
	o := options{}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.tracerProvider == nil {
		o.tracerProvider = otelapi.GetTracerProvider()
	}
	if o.meterProvider == nil {
		o.meterProvider = otelapi.GetMeterProvider()
	}
	if o.pluginName == "" {
		o.pluginName = "otel"
	}
	tracer := o.tracerProvider.Tracer(instrumentationName)
	meter := o.meterProvider.Meter(instrumentationName)

	p := &Plugin{
		name:       o.pluginName,
		tracer:     tracer,
		runSpans:   make(map[string]trace.Span),
		modelSpans: make(map[string]trace.Span),
		toolSpans:  make(map[string]trace.Span),
	}
	var err error
	if p.runsTotal, err = meter.Int64Counter("agent.run.count",
		metric.WithDescription("Total number of agent runs"),
		metric.WithUnit("1")); err != nil {
		return nil, fmt.Errorf("telemetry/otel: 创建 agent.run.count 失败: %w", err)
	}
	if p.errorsTotal, err = meter.Int64Counter("agent.errors",
		metric.WithDescription("Total number of errors"),
		metric.WithUnit("1")); err != nil {
		return nil, fmt.Errorf("telemetry/otel: 创建 agent.errors 失败: %w", err)
	}
	if p.runDuration, err = meter.Float64Histogram("agent.run.duration",
		metric.WithDescription("Agent run duration"),
		metric.WithUnit("s")); err != nil {
		return nil, fmt.Errorf("telemetry/otel: 创建 agent.run.duration 失败: %w", err)
	}
	if p.modelDuration, err = meter.Float64Histogram("gen_ai.client.operation.duration",
		metric.WithDescription("GenAI client operation duration"),
		metric.WithUnit("s")); err != nil {
		return nil, fmt.Errorf("telemetry/otel: 创建 gen_ai.client.operation.duration 失败: %w", err)
	}
	if p.toolDuration, err = meter.Float64Histogram("agent.tool.duration",
		metric.WithDescription("Tool execution duration"),
		metric.WithUnit("s")); err != nil {
		return nil, fmt.Errorf("telemetry/otel: 创建 agent.tool.duration 失败: %w", err)
	}
	if p.tokenUsage, err = meter.Int64Histogram("gen_ai.client.token.usage",
		metric.WithDescription("Token usage for model calls"),
		metric.WithUnit("{token}")); err != nil {
		return nil, fmt.Errorf("telemetry/otel: 创建 gen_ai.client.token.usage 失败: %w", err)
	}
	if p.timeToFirstTok, err = meter.Float64Histogram("gen_ai.server.time_to_first_token",
		metric.WithDescription("Time to first token"),
		metric.WithUnit("s")); err != nil {
		return nil, fmt.Errorf("telemetry/otel: 创建 gen_ai.server.time_to_first_token 失败: %w", err)
	}
	return p, nil
}

// Name 实现 plugin.Plugin。
func (p *Plugin) Name() string { return p.name }

func modelSpanKey(runID string, step int) string {
	return fmt.Sprintf("%s:%d", runID, step)
}

func toolSpanKey(runID string, step int, callID string) string {
	return fmt.Sprintf("%s:%d:%s", runID, step, callID)
}

func (p *Plugin) parentCtx(ctx context.Context, runID string) context.Context {
	p.mu.Lock()
	span := p.runSpans[runID]
	p.mu.Unlock()
	if span == nil {
		return ctx
	}
	return trace.ContextWithSpan(ctx, span)
}

// Register 实现 plugin.Plugin。
func (p *Plugin) Register(r *agentplugin.Registry) {
	if p == nil || r == nil {
		return
	}
	r.BeforeRun(p.beforeRun)
	r.AfterRun(p.afterRun)
	r.BeforeModel(p.beforeModel)
	r.AfterModel(p.afterModel)
	r.BeforeTool(p.beforeTool)
	r.AfterTool(p.afterTool)
}

func (p *Plugin) beforeRun(ctx context.Context, info *agentplugin.RunInfo) error {
	if info == nil {
		return nil
	}
	name := "invoke_agent"
	if info.AgentName != "" {
		name += " " + info.AgentName
	}
	attrs := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "invoke_agent"),
		attribute.String("gen_ai.agent.name", info.AgentName),
		attribute.String("gen_ai.conversation.id", info.SessionID),
		attribute.String("gen_ai.user.id", info.UserID),
		attribute.String("agent.app.name", info.AppName),
		attribute.String("agent.run.id", info.RunID),
	}
	_, span := p.tracer.Start(ctx, name,
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(attrs...))
	p.mu.Lock()
	p.runSpans[info.RunID] = span
	p.mu.Unlock()
	return nil
}

func (p *Plugin) afterRun(ctx context.Context, info *agentplugin.RunInfo, err error) {
	if info == nil {
		return
	}
	p.mu.Lock()
	span := p.runSpans[info.RunID]
	delete(p.runSpans, info.RunID)
	p.mu.Unlock()
	attrs := []attribute.KeyValue{
		attribute.String("agent.run.outcome", info.Outcome),
		attribute.Int("agent.run.steps", info.Steps),
		attribute.Int("agent.run.tool_calls", info.ToolCalls),
		attribute.Int64("gen_ai.usage.input_tokens", int64(info.Usage.PromptTokens)),
		attribute.Int64("gen_ai.usage.output_tokens", int64(info.Usage.CompletionTokens)),
		attribute.Int64("gen_ai.usage.total_tokens", int64(info.Usage.TotalTokens)),
		attribute.Float64("agent.run.duration_ms", float64(info.Duration.Milliseconds())),
	}
	if span != nil {
		span.SetAttributes(attrs...)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}
	metricAttrs := metric.WithAttributes(
		attribute.String("agent.name", info.AgentName),
		attribute.String("agent.run.outcome", info.Outcome),
	)
	p.runsTotal.Add(ctx, 1, metricAttrs)
	p.runDuration.Record(ctx, info.Duration.Seconds(), metricAttrs)
	if err != nil {
		p.recordError(ctx, "invoke_agent", telemetry.ErrorKind(err))
	}
}

func (p *Plugin) beforeModel(ctx context.Context, info *agentplugin.ModelInfo) error {
	if info == nil {
		return nil
	}
	modelName := ""
	if info.Request != nil {
		modelName = info.Request.Model
	}
	name := "chat"
	if modelName != "" {
		name += " " + modelName
	}
	attrs := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("gen_ai.request.model", modelName),
		attribute.Bool("gen_ai.request.is_stream", true),
	}
	_, span := p.tracer.Start(p.parentCtx(ctx, info.RunID), name,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attrs...))
	p.mu.Lock()
	p.modelSpans[modelSpanKey(info.RunID, info.Step)] = span
	p.mu.Unlock()
	return nil
}

func (p *Plugin) afterModel(ctx context.Context, info *agentplugin.ModelInfo, resp *model.Response, err error) {
	if info == nil {
		return
	}
	key := modelSpanKey(info.RunID, info.Step)
	p.mu.Lock()
	span := p.modelSpans[key]
	delete(p.modelSpans, key)
	p.mu.Unlock()

	modelName := ""
	if info.Request != nil {
		modelName = info.Request.Model
	}
	var usage schema.Usage
	toolCalls := 0
	if resp != nil {
		usage = resp.Usage
		toolCalls = len(resp.Message.ToolCalls)
	}
	attrs := []attribute.KeyValue{
		attribute.Float64("agent.model.duration_ms", float64(info.Duration.Milliseconds())),
		attribute.Int("gen_ai.response.tool_calls", toolCalls),
		attribute.Int64("gen_ai.usage.input_tokens", int64(usage.PromptTokens)),
		attribute.Int64("gen_ai.usage.output_tokens", int64(usage.CompletionTokens)),
		attribute.Int64("gen_ai.usage.total_tokens", int64(usage.TotalTokens)),
	}
	if info.TimeToFirstToken > 0 {
		attrs = append(attrs, attribute.Float64("agent.model.time_to_first_token_ms", float64(info.TimeToFirstToken.Milliseconds())))
	}
	if span != nil {
		span.SetAttributes(attrs...)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}
	errKind := telemetry.ErrorKind(err)
	metricAttrs := metric.WithAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("gen_ai.request.model", modelName),
		attribute.String("error.type", errKind),
	)
	p.modelDuration.Record(ctx, info.Duration.Seconds(), metricAttrs)
	if info.TimeToFirstToken > 0 {
		p.timeToFirstTok.Record(ctx, info.TimeToFirstToken.Seconds(), metric.WithAttributes(
			attribute.String("gen_ai.request.model", modelName),
		))
	}
	if usage.PromptTokens > 0 {
		p.tokenUsage.Record(ctx, int64(usage.PromptTokens), metric.WithAttributes(
			attribute.String("gen_ai.token.type", "input"),
			attribute.String("gen_ai.request.model", modelName),
		))
	}
	if usage.CompletionTokens > 0 {
		p.tokenUsage.Record(ctx, int64(usage.CompletionTokens), metric.WithAttributes(
			attribute.String("gen_ai.token.type", "output"),
			attribute.String("gen_ai.request.model", modelName),
		))
	}
	if err != nil {
		p.recordError(ctx, "chat", errKind)
	}
}

func (p *Plugin) beforeTool(ctx context.Context, info *agentplugin.ToolInfo) (*agentplugin.BeforeToolResult, error) {
	if info == nil {
		return nil, nil
	}
	risk := ""
	if info.Declaration != nil {
		risk = string(info.Declaration.Risk)
	}
	attrs := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "execute_tool"),
		attribute.String("gen_ai.tool.name", info.Call.Name),
		attribute.String("agent.tool.call_id", info.Call.ID),
		attribute.String("agent.tool.risk", risk),
	}
	_, span := p.tracer.Start(p.parentCtx(ctx, info.RunID), "execute_tool "+info.Call.Name,
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(attrs...))
	p.mu.Lock()
	p.toolSpans[toolSpanKey(info.RunID, info.Step, info.Call.ID)] = span
	p.mu.Unlock()
	return nil, nil
}

func (p *Plugin) afterTool(ctx context.Context, info *agentplugin.ToolInfo, res *schema.ToolResult, execErr error) (*agentplugin.AfterToolResult, error) {
	if info == nil {
		return nil, nil
	}
	key := toolSpanKey(info.RunID, info.Step, info.Call.ID)
	p.mu.Lock()
	span := p.toolSpans[key]
	delete(p.toolSpans, key)
	p.mu.Unlock()

	isError := execErr != nil || (res != nil && res.IsError)
	errKind := "none"
	if execErr != nil {
		errKind = telemetry.ErrorKind(execErr)
	} else if res != nil && res.IsError {
		errKind = "tool_error"
	}
	if span != nil {
		span.SetAttributes(
			attribute.Float64("agent.tool.duration_ms", float64(info.Duration.Milliseconds())),
			attribute.Bool("agent.tool.is_error", isError),
		)
		if execErr != nil {
			span.RecordError(execErr)
			span.SetStatus(codes.Error, execErr.Error())
		} else if res != nil && res.IsError {
			span.SetStatus(codes.Error, res.Content)
		}
		span.End()
	}
	metricAttrs := metric.WithAttributes(
		attribute.String("gen_ai.tool.name", info.Call.Name),
		attribute.String("error.type", errKind),
	)
	p.toolDuration.Record(ctx, info.Duration.Seconds(), metricAttrs)
	if isError {
		p.recordError(ctx, "execute_tool", errKind)
	}
	return nil, nil
}

func (p *Plugin) recordError(ctx context.Context, operation, kind string) {
	p.errorsTotal.Add(ctx, 1, metric.WithAttributes(
		attribute.String("gen_ai.operation.name", operation),
		attribute.String("error.type", kind),
	))
}

// Close 实现 plugin.Closer，结束残留 span。
func (p *Plugin) Close(context.Context) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, span := range p.runSpans {
		span.End()
		delete(p.runSpans, key)
	}
	for key, span := range p.modelSpans {
		span.End()
		delete(p.modelSpans, key)
	}
	for key, span := range p.toolSpans {
		span.End()
		delete(p.toolSpans, key)
	}
	return nil
}
