// Package model 定义模型客户端抽象与 OpenAI 兼容实现。
package model

import (
	"context"

	"github.com/why19970628/agent-sdk-go/schema"
)

// GenerationConfig 是模型生成参数。
type GenerationConfig struct {
	Model       string
	Temperature *float64
	MaxTokens   *int
}

// Request 是一次模型请求。
type Request struct {
	Model       string
	Messages    []schema.Message
	Tools       []schema.ToolSpec
	Temperature *float64
	MaxTokens   *int
}

// ToolCallDelta 是流式响应中的工具调用增量片段。
type ToolCallDelta struct {
	Index     int
	ID        string
	Name      string
	Arguments string // 增量 JSON 片段
}

// Chunk 是流式响应的一次增量。
type Chunk struct {
	Content          string
	ReasoningContent string
	ToolCalls        []ToolCallDelta
	FinishReason     string
	Usage            *schema.Usage
}

// Response 是一次完整模型响应。
type Response struct {
	Message      schema.Message
	FinishReason string
	Usage        schema.Usage
}

// StreamReader 是流式响应读取器。读取结束后 Recv 返回 io.EOF。
type StreamReader interface {
	Recv() (*Chunk, error)
	Close() error
}

// ChatModel 是模型客户端接口。
type ChatModel interface {
	Generate(ctx context.Context, req Request) (Response, error)
	Stream(ctx context.Context, req Request) (StreamReader, error)
}
