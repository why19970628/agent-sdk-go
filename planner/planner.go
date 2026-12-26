// Package planner 定义可插拔的规划器抽象与 ReAct 风格默认实现。
package planner

import (
	"context"

	"github.com/why19970628/agent-sdk-go/model"
)

// Planner 只负责补充规划指令与处理模型响应，不接管运行控制流。
type Planner interface {
	// BuildPlanningInstruction 返回追加到 system prompt 的规划指令，返回空字符串表示不追加。
	BuildPlanningInstruction(ctx context.Context, req *model.Request) string
	// ProcessPlanningResponse 可修正模型响应，返回 nil 表示不修改。
	ProcessPlanningResponse(ctx context.Context, resp *model.Response) *model.Response
}

// ReactPlanner 是通用 ReAct 风格提示词规划器。
type ReactPlanner struct{}

// NewReact 创建 ReAct 规划器。
func NewReact() *ReactPlanner { return &ReactPlanner{} }

// BuildPlanningInstruction 在有工具可用时注入通用工作方式提示。
func (p *ReactPlanner) BuildPlanningInstruction(_ context.Context, req *model.Request) string {
	if req == nil || len(req.Tools) == 0 {
		return ""
	}
	return "工作方式：先简要分析用户目标与已知信息，再决定是否需要调用工具；只调用必要的工具，根据结果判断信息是否充分，最后给出清晰、直接的最终回答。"
}

// ProcessPlanningResponse 默认不修改响应。
func (p *ReactPlanner) ProcessPlanningResponse(_ context.Context, _ *model.Response) *model.Response {
	return nil
}

// FuncPlanner 允许业务用函数快速定义规划器。
type FuncPlanner struct {
	Build   func(ctx context.Context, req *model.Request) string
	Process func(ctx context.Context, resp *model.Response) *model.Response
}

// BuildPlanningInstruction 实现 Planner。
func (f *FuncPlanner) BuildPlanningInstruction(ctx context.Context, req *model.Request) string {
	if f == nil || f.Build == nil {
		return ""
	}
	return f.Build(ctx, req)
}

// ProcessPlanningResponse 实现 Planner。
func (f *FuncPlanner) ProcessPlanningResponse(ctx context.Context, resp *model.Response) *model.Response {
	if f == nil || f.Process == nil {
		return nil
	}
	return f.Process(ctx, resp)
}
