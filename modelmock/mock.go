// Package modelmock 提供脚本化模型，用于单测与离线评测。
package modelmock

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/why19970628/agent-sdk-go/model"
)

// Step 描述一次模型调用期望返回的结果。
type Step struct {
	Response model.Response
	Chunks   []model.Chunk
	Err      error
	// WaitForCtx 为 true 时，流式调用会阻塞直到 ctx 取消。
	WaitForCtx bool
}

// Scripted 是按调用顺序返回预置结果的模型。
type Scripted struct {
	mu    sync.Mutex
	steps []Step
	idx   int
	reqs  []model.Request
}

// New 创建脚本化模型。
func New(steps ...Step) *Scripted {
	return &Scripted{steps: steps}
}

// FromResponses 用完整响应序列创建脚本化模型。
func FromResponses(responses ...model.Response) *Scripted {
	steps := make([]Step, 0, len(responses))
	for _, resp := range responses {
		steps = append(steps, Step{Response: resp})
	}
	return New(steps...)
}

// Requests 返回已收到的请求快照。
func (s *Scripted) Requests() []model.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]model.Request(nil), s.reqs...)
}

func (s *Scripted) next(req model.Request) (Step, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
	if s.idx >= len(s.steps) {
		return Step{}, errors.New("modelmock: script exhausted")
	}
	step := s.steps[s.idx]
	s.idx++
	if step.Err != nil {
		return Step{}, step.Err
	}
	return step, nil
}

// Generate 实现 model.ChatModel。
func (s *Scripted) Generate(_ context.Context, req model.Request) (model.Response, error) {
	step, err := s.next(req)
	if err != nil {
		return model.Response{}, err
	}
	return step.Response, nil
}

// Stream 实现 model.ChatModel。
func (s *Scripted) Stream(ctx context.Context, req model.Request) (model.StreamReader, error) {
	step, err := s.next(req)
	if err != nil {
		return nil, err
	}
	if step.WaitForCtx {
		return &scriptedStream{ctx: ctx, waitForCtx: true}, nil
	}
	chunks := step.Chunks
	if len(chunks) == 0 {
		chunks = chunksFromResponse(step.Response)
	}
	return &scriptedStream{ctx: ctx, chunks: chunks}, nil
}

func chunksFromResponse(resp model.Response) []model.Chunk {
	chunks := make([]model.Chunk, 0, 4)
	msg := resp.Message
	if msg.ReasoningContent != "" {
		chunks = append(chunks, model.Chunk{ReasoningContent: msg.ReasoningContent})
	}
	if msg.Content != "" {
		chunks = append(chunks, model.Chunk{Content: msg.Content})
	}
	for i, tc := range msg.ToolCalls {
		chunks = append(chunks, model.Chunk{ToolCalls: []model.ToolCallDelta{{
			Index:     i,
			ID:        tc.ID,
			Name:      tc.Name,
			Arguments: tc.Arguments,
		}}})
	}
	finish := resp.FinishReason
	if finish == "" {
		finish = "stop"
	}
	usage := resp.Usage
	last := model.Chunk{FinishReason: finish}
	if usage.TotalTokens > 0 || usage.PromptTokens > 0 || usage.CompletionTokens > 0 {
		last.Usage = &usage
	}
	chunks = append(chunks, last)
	return chunks
}

type scriptedStream struct {
	ctx        context.Context
	chunks     []model.Chunk
	idx        int
	waitForCtx bool
	closed     bool
}

func (s *scriptedStream) Recv() (*model.Chunk, error) {
	if s.waitForCtx {
		<-s.ctx.Done()
		return nil, s.ctx.Err()
	}
	if s.ctx.Err() != nil {
		return nil, s.ctx.Err()
	}
	if s.idx >= len(s.chunks) {
		return nil, io.EOF
	}
	chunk := s.chunks[s.idx]
	s.idx++
	return &chunk, nil
}

func (s *scriptedStream) Close() error {
	s.closed = true
	return nil
}

// Ensure compile-time interface checks.
var (
	_ model.ChatModel    = (*Scripted)(nil)
	_ model.StreamReader = (*scriptedStream)(nil)
)
