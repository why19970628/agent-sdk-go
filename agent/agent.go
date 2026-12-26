// Package agent 定义 Agent 配置抽象与 LLM Agent 实现。
package agent

import (
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/tool"
)

// Agent 描述一个可运行的 Agent。v0.1 由 Runner 驱动 ReAct 循环。
type Agent interface {
	Name() string
	Instruction() string
	Model() model.ChatModel
	Tools() []tool.Tool
}

// LLMAgent 是基于 ChatModel 与工具集的 Agent 实现。
type LLMAgent struct {
	name        string
	instruction string
	model       model.ChatModel
	tools       []tool.Tool
	genCfg      model.GenerationConfig
}

// Option 配置 LLMAgent。
type Option func(*LLMAgent)

// NewLLMAgent 创建 LLM Agent。
func NewLLMAgent(name string, opts ...Option) *LLMAgent {
	a := &LLMAgent{name: name}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a
}

// WithModel 设置模型客户端。
func WithModel(m model.ChatModel) Option {
	return func(a *LLMAgent) { a.model = m }
}

// WithInstruction 设置系统指令。
func WithInstruction(instruction string) Option {
	return func(a *LLMAgent) { a.instruction = instruction }
}

// WithTools 设置工具列表。
func WithTools(tools ...tool.Tool) Option {
	return func(a *LLMAgent) { a.tools = append(a.tools, tools...) }
}

// WithModelName 设置请求中使用的模型名（覆盖客户端默认模型）。
func WithModelName(name string) Option {
	return func(a *LLMAgent) { a.genCfg.Model = name }
}

// WithTemperature 设置采样温度。
func WithTemperature(t float64) Option {
	return func(a *LLMAgent) { a.genCfg.Temperature = &t }
}

// WithMaxTokens 设置最大输出 token 数。
func WithMaxTokens(n int) Option {
	return func(a *LLMAgent) { a.genCfg.MaxTokens = &n }
}

// WithGenerationConfig 设置完整生成参数。
func WithGenerationConfig(cfg model.GenerationConfig) Option {
	return func(a *LLMAgent) { a.genCfg = cfg }
}

// GenerationConfig 返回生成参数，供 Runner 填充模型请求。
func (a *LLMAgent) GenerationConfig() model.GenerationConfig {
	return a.genCfg
}

// Name 实现 Agent。
func (a *LLMAgent) Name() string { return a.name }

// Instruction 实现 Agent。
func (a *LLMAgent) Instruction() string { return a.instruction }

// Model 实现 Agent。
func (a *LLMAgent) Model() model.ChatModel { return a.model }

// Tools 实现 Agent。
func (a *LLMAgent) Tools() []tool.Tool {
	return append([]tool.Tool(nil), a.tools...)
}
