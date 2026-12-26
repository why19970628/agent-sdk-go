// Package plugin 定义运行时的横切回调钩子。
package plugin

import (
	"context"
	"time"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/tool"
)

// RunInfo 是运行级钩子参数。
type RunInfo struct {
	RunID     string
	AppName   string
	SessionID string
	UserID    string
	AgentName string
	Metadata  map[string]string
	// 以下字段在 AfterRun 阶段填充。
	Outcome   string
	Steps     int
	ToolCalls int
	Usage     schema.Usage
	Duration  time.Duration
}

// ModelInfo 是模型调用钩子参数。
type ModelInfo struct {
	RunID   string
	Step    int
	Request *model.Request
	// 以下字段在 AfterModel 阶段填充。
	Duration         time.Duration
	TimeToFirstToken time.Duration
}

// ToolInfo 是工具调用钩子参数。
type ToolInfo struct {
	RunID       string
	Step        int
	Call        schema.ToolCall
	Declaration *tool.Declaration
	// 以下字段在 AfterTool 阶段填充。
	Duration time.Duration
}

// BeforeToolResult 允许 BeforeTool 钩子短路工具执行或改写参数。
type BeforeToolResult struct {
	// CustomResult 不为 nil 时跳过真实工具执行，直接使用该结果。
	CustomResult *schema.ToolResult
	// ModifiedArguments 非空时替换模型传入的参数。
	ModifiedArguments string
}

// AfterToolResult 允许 AfterTool 钩子覆盖工具结果。
type AfterToolResult struct {
	// OverrideResult 不为 nil 时替换执行结果。
	OverrideResult *schema.ToolResult
}

// Hooks 汇总可选的生命周期回调。字段为 nil 时跳过。
type Hooks struct {
	BeforeRun   func(ctx context.Context, info *RunInfo) error
	AfterRun    func(ctx context.Context, info *RunInfo, err error)
	BeforeModel func(ctx context.Context, info *ModelInfo) error
	AfterModel  func(ctx context.Context, info *ModelInfo, resp *model.Response, err error)
	BeforeTool  func(ctx context.Context, info *ToolInfo) (*BeforeToolResult, error)
	AfterTool   func(ctx context.Context, info *ToolInfo, res *schema.ToolResult, err error) (*AfterToolResult, error)
}
