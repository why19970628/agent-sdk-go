package model

import (
	"context"
	"errors"
	"io"
)

// FallbackModel 按顺序尝试多个模型，主模型失败时切换备用模型。
// 流式调用时，在尚未产出首个有意义片段前的错误会继续切换下一个模型。
type FallbackModel struct {
	models []ChatModel
}

// NewFallback 创建故障转移模型，忽略 nil 模型。
func NewFallback(models ...ChatModel) *FallbackModel {
	out := make([]ChatModel, 0, len(models))
	for _, m := range models {
		if m != nil {
			out = append(out, m)
		}
	}
	return &FallbackModel{models: out}
}

// ModelName 返回首个声明了模型名的候选模型名称。
func (m *FallbackModel) ModelName() string {
	for _, cm := range m.models {
		if named, ok := cm.(interface{ ModelName() string }); ok {
			if name := named.ModelName(); name != "" {
				return name
			}
		}
	}
	return ""
}

// Generate 依次尝试每个模型，直到成功或全部失败。
func (m *FallbackModel) Generate(ctx context.Context, req Request) (Response, error) {
	if len(m.models) == 0 {
		return Response{}, errors.New("model: no fallback models configured")
	}
	var errs []error
	for _, cm := range m.models {
		resp, err := cm.Generate(ctx, req)
		if err == nil {
			return resp, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			return Response{}, err
		}
	}
	return Response{}, errors.Join(errs...)
}

// Stream 建立流；建立失败时切换下一个模型，全部失败返回聚合错误。
func (m *FallbackModel) Stream(ctx context.Context, req Request) (StreamReader, error) {
	if len(m.models) == 0 {
		return nil, errors.New("model: no fallback models configured")
	}
	var errs []error
	for i, cm := range m.models {
		stream, err := cm.Stream(ctx, req)
		if err == nil {
			return &fallbackStream{
				ctx:       ctx,
				req:       req,
				current:   stream,
				remaining: m.models[i+1:],
			}, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			return nil, err
		}
	}
	return nil, errors.Join(errs...)
}

type fallbackStream struct {
	ctx       context.Context
	req       Request
	current   StreamReader
	remaining []ChatModel
	emitted   bool
	closed    bool
	errs      []error
}

func (s *fallbackStream) Recv() (*Chunk, error) {
	for {
		if s.closed {
			return nil, io.EOF
		}
		if s.current == nil {
			if len(s.errs) > 0 {
				return nil, errors.Join(s.errs...)
			}
			return nil, io.EOF
		}
		chunk, err := s.current.Recv()
		if err == nil {
			if chunk != nil && (chunk.Content != "" || chunk.ReasoningContent != "" || len(chunk.ToolCalls) > 0) {
				s.emitted = true
			}
			return chunk, nil
		}
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		_ = s.current.Close()
		s.current = nil
		if s.emitted || len(s.remaining) == 0 {
			return nil, err
		}
		if s.ctx.Err() != nil {
			return nil, s.ctx.Err()
		}
		s.errs = append(s.errs, err)
		for len(s.remaining) > 0 {
			next := s.remaining[0]
			s.remaining = s.remaining[1:]
			stream, nextErr := next.Stream(s.ctx, s.req)
			if nextErr != nil {
				s.errs = append(s.errs, nextErr)
				if s.ctx.Err() != nil {
					return nil, s.ctx.Err()
				}
				continue
			}
			s.current = stream
			break
		}
	}
}

func (s *fallbackStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.current != nil {
		err := s.current.Close()
		s.current = nil
		return err
	}
	return nil
}
