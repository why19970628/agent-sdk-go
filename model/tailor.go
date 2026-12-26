package model

import (
	"context"
	"strings"

	"github.com/why19970628/agent-sdk-go/contextengine"
)

// TokenTailorConfig 配置模型请求的自动 token 裁剪与 max_tokens 钳制。
type TokenTailorConfig struct {
	// ContextWindow 显式指定上下文窗口；<=0 时按请求模型名解析（ResolveContextWindow）。
	ContextWindow int
	// MaxInputTokens 显式指定输入 token 预算；<=0 时根据 ContextWindow 自动计算。
	MaxInputTokens int
	// ProtocolOverheadTokens 协议开销预留，<=0 使用默认值 512。
	ProtocolOverheadTokens int
	// ReserveOutputTokens 输出预留 token 数，<=0 使用默认值 2048。
	ReserveOutputTokens int
	// InputTokensFloor 输入预算下限，<=0 使用默认值 1024。
	InputTokensFloor int
	// SafetyMarginRatio 安全余量比例 (0,1]，<=0 使用默认值 0.10。
	SafetyMarginRatio float64
	// MaxInputTokensRatio 窗口使用比例 (0,1]，<=0 使用默认值 1.0。
	MaxInputTokensRatio float64
	// Counter 可选 token 估算器，默认 HeuristicCounter。
	Counter contextengine.TokenCounter
	// OnTailored 可选回调：当消息被裁剪时收到裁剪前后的消息条数，便于观测。
	OnTailored func(before, after int)
}

type tokenTailoredModel struct {
	inner   ChatModel
	cfg     TokenTailorConfig
	counter contextengine.TokenCounter
}

// NewTokenTailored 为模型包装自动 token 裁剪与 max_tokens 钳制能力。
// 裁剪策略会保留 system 消息与最近消息，避免开头出现孤立 tool 消息。
func NewTokenTailored(inner ChatModel, cfg TokenTailorConfig) ChatModel {
	if inner == nil {
		return nil
	}
	counter := cfg.Counter
	if counter == nil {
		counter = contextengine.HeuristicCounter{}
	}
	return &tokenTailoredModel{inner: inner, cfg: cfg, counter: counter}
}

// ModelName 转发内部模型的默认模型名。
func (m *tokenTailoredModel) ModelName() string {
	if named, ok := m.inner.(interface{ ModelName() string }); ok {
		return named.ModelName()
	}
	return ""
}

func (m *tokenTailoredModel) effectiveModelName(req Request) string {
	if name := strings.TrimSpace(req.Model); name != "" {
		return name
	}
	return m.ModelName()
}

func (m *tokenTailoredModel) tailor(req Request) Request {
	modelName := m.effectiveModelName(req)
	req.MaxTokens = ClampMaxTokens(modelName, req.MaxTokens)

	budget := m.cfg.MaxInputTokens
	if budget <= 0 {
		window := m.cfg.ContextWindow
		if window <= 0 {
			window = ResolveContextWindow(modelName)
		}
		budget = CalculateMaxInputTokensWithParams(
			window,
			defaultInt(m.cfg.ProtocolOverheadTokens, DefaultProtocolOverheadTokens),
			defaultInt(m.cfg.ReserveOutputTokens, DefaultReserveOutputTokens),
			defaultInt(m.cfg.InputTokensFloor, DefaultInputTokensFloor),
			defaultFloat(m.cfg.SafetyMarginRatio, DefaultSafetyMarginRatio),
			defaultFloat(m.cfg.MaxInputTokensRatio, DefaultMaxInputTokensRatio),
		)
	}
	if budget <= 0 || len(req.Messages) == 0 {
		return req
	}
	before := len(req.Messages)
	req.Messages = contextengine.TrimMessages(req.Messages, budget, m.counter)
	if m.cfg.OnTailored != nil && len(req.Messages) != before {
		m.cfg.OnTailored(before, len(req.Messages))
	}
	return req
}

func defaultInt(value, fallback int) int {
	if value <= 0 {
		return fallback
	}
	return value
}

func defaultFloat(value, fallback float64) float64 {
	if value <= 0 {
		return fallback
	}
	return value
}

// Generate 实现 ChatModel。
func (m *tokenTailoredModel) Generate(ctx context.Context, req Request) (Response, error) {
	return m.inner.Generate(ctx, m.tailor(req))
}

// Stream 实现 ChatModel。
func (m *tokenTailoredModel) Stream(ctx context.Context, req Request) (StreamReader, error) {
	return m.inner.Stream(ctx, m.tailor(req))
}

var _ ChatModel = (*tokenTailoredModel)(nil)
