package plugin

import (
	"context"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
)

// Plugin 是可注册到 Runner 的具名插件，便于把日志、护栏、指标等横切能力模块化。
type Plugin interface {
	Name() string
	Register(r *Registry)
}

// Closer 是需要在 Runner 关闭时释放资源的插件。
type Closer interface {
	Close(ctx context.Context) error
}

// Registry 收集插件注册的钩子。
type Registry struct {
	hooks []Hooks
}

// NewRegistry 创建插件注册器。
func NewRegistry() *Registry {
	return &Registry{}
}

// Hooks 返回插件已注册的钩子列表。
func (r *Registry) Hooks() []Hooks {
	if r == nil {
		return nil
	}
	return append([]Hooks(nil), r.hooks...)
}

// AddHooks 追加一组钩子。
func (r *Registry) AddHooks(h Hooks) {
	if r == nil {
		return
	}
	r.hooks = append(r.hooks, h)
}

// BeforeRun 注册运行前钩子。
func (r *Registry) BeforeRun(fn func(ctx context.Context, info *RunInfo) error) {
	r.AddHooks(Hooks{BeforeRun: fn})
}

// AfterRun 注册运行后钩子。
func (r *Registry) AfterRun(fn func(ctx context.Context, info *RunInfo, err error)) {
	r.AddHooks(Hooks{AfterRun: fn})
}

// BeforeModel 注册模型调用前钩子。
func (r *Registry) BeforeModel(fn func(ctx context.Context, info *ModelInfo) error) {
	r.AddHooks(Hooks{BeforeModel: fn})
}

// AfterModel 注册模型调用后钩子。
func (r *Registry) AfterModel(fn func(ctx context.Context, info *ModelInfo, resp *model.Response, err error)) {
	r.AddHooks(Hooks{AfterModel: fn})
}

// BeforeTool 注册工具调用前钩子。
func (r *Registry) BeforeTool(fn func(ctx context.Context, info *ToolInfo) (*BeforeToolResult, error)) {
	r.AddHooks(Hooks{BeforeTool: fn})
}

// AfterTool 注册工具调用后钩子。
func (r *Registry) AfterTool(fn func(ctx context.Context, info *ToolInfo, res *schema.ToolResult, err error) (*AfterToolResult, error)) {
	r.AddHooks(Hooks{AfterTool: fn})
}
