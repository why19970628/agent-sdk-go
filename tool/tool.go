// Package tool 定义工具抽象与注册表。
package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/why19970628/agent-sdk-go/schema"
)

// RiskLevel 描述工具风险等级，用于审批策略参考。
type RiskLevel string

const (
	RiskLow    RiskLevel = "low"
	RiskMedium RiskLevel = "medium"
	RiskHigh   RiskLevel = "high"
)

// Declaration 是工具元信息。
type Declaration struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"input_schema,omitempty"`
	OutputSchema json.RawMessage `json:"output_schema,omitempty"`
	Risk         RiskLevel       `json:"risk,omitempty"`
}

// Tool 是所有工具的基础接口。
type Tool interface {
	Declaration() *Declaration
}

// InvokableTool 是可被 Agent 调用的工具。
type InvokableTool interface {
	Tool
	Invoke(ctx context.Context, args json.RawMessage) (*schema.ToolResult, error)
}

// StateDelta 描述工具执行成功后需要写入会话状态的变更。
type StateDelta struct {
	// Set 写入或覆盖状态键，值会被 JSON 序列化。
	Set map[string]any
	// Delete 删除状态键。
	Delete []string
}

// StateDeltaProvider 是可选接口，工具可声明执行成功后对会话状态的影响。
type StateDeltaProvider interface {
	StateDelta(ctx context.Context, args json.RawMessage, result *schema.ToolResult) *StateDelta
}

// ToolSet 是工具集合抽象，便于按场景或技能激活一组工具。
type ToolSet interface {
	Name() string
	Tools(ctx context.Context) ([]Tool, error)
}

// Registry 管理一组建工具。
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

// NewRegistry 创建工具注册表。
func NewRegistry() *Registry {
	return &Registry{tools: make(map[string]Tool)}
}

// Register 注册工具，重复名称返回错误。
func (r *Registry) Register(tools ...Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range tools {
		if t == nil || t.Declaration() == nil {
			return fmt.Errorf("tool: 工具不能为空")
		}
		name := t.Declaration().Name
		if name == "" {
			return fmt.Errorf("tool: 工具名称不能为空")
		}
		if _, exists := r.tools[name]; exists {
			return fmt.Errorf("tool: 工具重名: %s", name)
		}
		r.tools[name] = t
	}
	return nil
}

// RegisterSet 把 ToolSet 展开注册。
func (r *Registry) RegisterSet(ctx context.Context, set ToolSet) error {
	if set == nil {
		return nil
	}
	tools, err := set.Tools(ctx)
	if err != nil {
		return err
	}
	return r.Register(tools...)
}

// Get 按名称查询工具。
func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

// List 按名称排序返回所有工具。
func (r *Registry) List() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]Tool, 0, len(names))
	for _, name := range names {
		out = append(out, r.tools[name])
	}
	return out
}

// Specs 生成提供给模型的工具声明列表。
func (r *Registry) Specs() []schema.ToolSpec {
	tools := r.List()
	specs := make([]schema.ToolSpec, 0, len(tools))
	for _, t := range tools {
		decl := t.Declaration()
		specs = append(specs, schema.ToolSpec{
			Name:        decl.Name,
			Description: decl.Description,
			Parameters:  decl.InputSchema,
		})
	}
	return specs
}

// FuncTool 是基于函数的通用工具实现。
type FuncTool struct {
	decl *Declaration
	fn   func(ctx context.Context, args json.RawMessage) (string, error)
}

// NewFuncTool 使用参数声明快速创建工具。
func NewFuncTool(name, description string, params []schema.ParamSpec, fn func(ctx context.Context, args json.RawMessage) (string, error)) *FuncTool {
	return NewTool(name, description, schema.BuildObjectSchema(params), fn)
}

// NewTool 使用完整 JSON Schema 创建工具。
func NewTool(name, description string, inputSchema json.RawMessage, fn func(ctx context.Context, args json.RawMessage) (string, error)) *FuncTool {
	if len(inputSchema) == 0 {
		inputSchema = schema.BuildObjectSchema(nil)
	}
	return &FuncTool{
		decl: &Declaration{
			Name:        name,
			Description: description,
			InputSchema: inputSchema,
			Risk:        RiskLow,
		},
		fn: fn,
	}
}

// WithRisk 设置工具风险等级。
func (t *FuncTool) WithRisk(risk RiskLevel) *FuncTool {
	t.decl.Risk = risk
	return t
}

// Declaration 返回工具声明。
func (t *FuncTool) Declaration() *Declaration {
	return t.decl
}

// Invoke 执行工具函数。
func (t *FuncTool) Invoke(ctx context.Context, args json.RawMessage) (*schema.ToolResult, error) {
	if t.fn == nil {
		return nil, fmt.Errorf("tool: %s 未实现执行函数", t.decl.Name)
	}
	content, err := t.fn(ctx, args)
	if err != nil {
		return nil, err
	}
	return &schema.ToolResult{Content: content}, nil
}
