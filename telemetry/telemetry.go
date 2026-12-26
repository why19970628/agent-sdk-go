// Package telemetry 提供无外部依赖的监控采集接口、内存聚合与插件。
package telemetry

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
)

// RunRecord 描述一次运行的监控记录。
type RunRecord struct {
	RunID     string
	AppName   string
	SessionID string
	UserID    string
	AgentName string
	Outcome   string
	Steps     int
	ToolCalls int
	Duration  time.Duration
	Usage     schema.Usage
	Err       error
	Metadata  map[string]string
}

// ModelRecord 描述一次模型调用的监控记录。
type ModelRecord struct {
	RunID            string
	Step             int
	Model            string
	Duration         time.Duration
	TimeToFirstToken time.Duration
	Usage            schema.Usage
	ToolCalls        int
	Err              error
}

// ToolRecord 描述一次工具调用的监控记录。
type ToolRecord struct {
	RunID    string
	Step     int
	CallID   string
	ToolName string
	Risk     string
	Duration time.Duration
	IsError  bool
	Err      error
}

// Recorder 是监控记录的写入目标。
type Recorder interface {
	RecordRun(ctx context.Context, record RunRecord)
	RecordModel(ctx context.Context, record ModelRecord)
	RecordTool(ctx context.Context, record ToolRecord)
}

// Closer 是可选接口，支持在 Runner 关闭时释放上报资源。
type Closer interface {
	Close(ctx context.Context) error
}

// NoopRecorder 丢弃所有记录。
type NoopRecorder struct{}

// RecordRun 实现 Recorder。
func (NoopRecorder) RecordRun(context.Context, RunRecord) {}

// RecordModel 实现 Recorder。
func (NoopRecorder) RecordModel(context.Context, ModelRecord) {}

// RecordTool 实现 Recorder。
func (NoopRecorder) RecordTool(context.Context, ToolRecord) {}

// ErrorKind 将错误归一化为适合作为指标标签的类别。
func ErrorKind(err error) string {
	if err == nil {
		return "none"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	var apiErr *model.APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.StatusCode == 429:
			return "rate_limit"
		case apiErr.StatusCode == 401 || apiErr.StatusCode == 403:
			return "auth"
		case apiErr.StatusCode >= 500:
			return "server"
		case apiErr.StatusCode >= 400:
			return "bad_request"
		}
		if apiErr.Retryable {
			return "retryable"
		}
		return "api_error"
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "cancel") {
		return "cancelled"
	}
	if strings.Contains(lower, "timeout") {
		return "timeout"
	}
	return "error"
}
