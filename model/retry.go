package model

import (
	"context"
	"errors"
	"net"
	"time"
)

// RetryConfig 控制模型调用的重试行为。
type RetryConfig struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

func (c RetryConfig) withDefaults() RetryConfig {
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 3
	}
	if c.BaseDelay <= 0 {
		c.BaseDelay = 200 * time.Millisecond
	}
	if c.MaxDelay <= 0 {
		c.MaxDelay = 2 * time.Second
	}
	return c
}

// RetryModel 为任意 ChatModel 增加可重试错误的重试能力。
// 流式调用仅在建立流阶段重试；流建立后中断不会重放，避免重复消费。
type RetryModel struct {
	inner ChatModel
	cfg   RetryConfig
}

// NewRetrying 包装模型客户端增加重试能力。
func NewRetrying(inner ChatModel, cfg RetryConfig) *RetryModel {
	return &RetryModel{inner: inner, cfg: cfg.withDefaults()}
}

// ModelName 透传内部模型客户端声明的模型名。
func (m *RetryModel) ModelName() string {
	if named, ok := m.inner.(interface{ ModelName() string }); ok {
		return named.ModelName()
	}
	return ""
}

// Generate 执行带重试的非流式调用。
func (m *RetryModel) Generate(ctx context.Context, req Request) (Response, error) {
	var lastErr error
	for attempt := 1; attempt <= m.cfg.MaxAttempts; attempt++ {
		resp, err := m.inner.Generate(ctx, req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if attempt == m.cfg.MaxAttempts || !IsRetryable(err) {
			break
		}
		if !sleepWithContext(ctx, backoff(m.cfg, attempt)) {
			return Response{}, ctx.Err()
		}
	}
	return Response{}, lastErr
}

// Stream 执行带重试的流式调用（仅重试建流阶段错误）。
func (m *RetryModel) Stream(ctx context.Context, req Request) (StreamReader, error) {
	var lastErr error
	for attempt := 1; attempt <= m.cfg.MaxAttempts; attempt++ {
		stream, err := m.inner.Stream(ctx, req)
		if err == nil {
			return stream, nil
		}
		lastErr = err
		if attempt == m.cfg.MaxAttempts || !IsRetryable(err) {
			break
		}
		if !sleepWithContext(ctx, backoff(m.cfg, attempt)) {
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

func backoff(cfg RetryConfig, attempt int) time.Duration {
	delay := cfg.BaseDelay
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= cfg.MaxDelay {
			return cfg.MaxDelay
		}
	}
	if delay > cfg.MaxDelay {
		return cfg.MaxDelay
	}
	return delay
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// IsRetryable 判断一个错误是否适合重试。
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Retryable
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return false
}
