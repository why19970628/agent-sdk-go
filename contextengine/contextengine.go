// Package contextengine 提供上下文构建与可组合的压缩策略。
package contextengine

import (
	"context"
	"strings"

	"github.com/why19970628/agent-sdk-go/schema"
)

// TokenCounter 统计一段文本的 token 数，默认使用近似估算器。
type TokenCounter interface {
	Count(text string) int
}

// HeuristicCounter 是简单的近似计数器：
// ASCII 字符约 4 个 token 折算 1 个，非 ASCII 字符（如中文）按 1 字 1 token 估算。
type HeuristicCounter struct{}

// Count 估算 token 数。
func (HeuristicCounter) Count(text string) int {
	if text == "" {
		return 0
	}
	ascii, other := 0, 0
	for _, r := range text {
		if r < 128 {
			ascii++
		} else {
			other++
		}
	}
	tokens := ascii/4 + other
	if ascii%4 != 0 && other == 0 {
		tokens++
	}
	if tokens == 0 {
		tokens = 1
	}
	return tokens
}

// State 是策略执行期间的上下文状态。
type State struct {
	SystemPrompt string
	Summary      string
	Messages     []schema.Message
	WindowTokens int
	Counter      TokenCounter
}

// EstimatedTokens 估算当前上下文总 token 数（含 system prompt 与摘要）。
func (s *State) EstimatedTokens() int {
	if s == nil {
		return 0
	}
	counter := s.counter()
	return counter.Count(s.SystemPrompt) + counter.Count(s.Summary) + s.tokensFor(s.Messages)
}

// MessageTokens 估算消息列表本身的 token 数（不含 system prompt 与摘要）。
func (s *State) MessageTokens() int {
	if s == nil {
		return 0
	}
	return s.tokensFor(s.Messages)
}

func (s *State) counter() TokenCounter {
	if s.Counter != nil {
		return s.Counter
	}
	return HeuristicCounter{}
}

func (s *State) tokensFor(messages []schema.Message) int {
	counter := s.counter()
	total := 0
	for _, msg := range messages {
		total += counter.Count(msg.Content)
		total += counter.Count(msg.ReasoningContent)
		total += counter.Count(msg.ToolCallID)
		total += counter.Count(msg.Name)
		for _, tc := range msg.ToolCalls {
			total += counter.Count(tc.Name) + counter.Count(tc.Arguments)
		}
	}
	return total
}

// Policy 是上下文策略。ShouldApply 与 Apply 均为显式判定，便于单独测试。
type Policy interface {
	Name() string
	ShouldApply(ctx context.Context, st *State) bool
	Apply(ctx context.Context, st *State) error
}

// PolicyEvent 记录策略执行状态，用于 runner 发出 context.policy 事件。
type PolicyEvent struct {
	Name    string
	Running bool
	Err     error
}

// Engine 组合多个上下文策略。
type Engine struct {
	WindowTokens int
	Counter      TokenCounter
	Policies     []Policy
}

// NewEngine 创建上下文引擎。
func NewEngine(policies ...Policy) *Engine {
	return &Engine{Policies: policies, Counter: HeuristicCounter{}}
}

// Build 对历史消息依次执行策略，并在前面拼装 system prompt 与摘要。
func (e *Engine) Build(ctx context.Context, systemPrompt string, history []schema.Message, onEvent func(PolicyEvent)) ([]schema.Message, error) {
	if e == nil {
		return append([]schema.Message(nil), history...), nil
	}
	counter := e.Counter
	if counter == nil {
		counter = HeuristicCounter{}
	}
	st := &State{
		SystemPrompt: systemPrompt,
		Messages:     append([]schema.Message(nil), history...),
		WindowTokens: e.WindowTokens,
		Counter:      counter,
	}
	for _, p := range e.Policies {
		if p == nil || !p.ShouldApply(ctx, st) {
			continue
		}
		if onEvent != nil {
			onEvent(PolicyEvent{Name: p.Name(), Running: true})
		}
		err := p.Apply(ctx, st)
		if onEvent != nil {
			onEvent(PolicyEvent{Name: p.Name(), Running: false, Err: err})
		}
		if err != nil {
			return nil, err
		}
	}
	out := make([]schema.Message, 0, len(st.Messages)+2)
	if strings.TrimSpace(systemPrompt) != "" {
		out = append(out, schema.SystemMessage(systemPrompt))
	}
	if strings.TrimSpace(st.Summary) != "" {
		out = append(out, schema.SystemMessage("对话历史摘要：\n"+st.Summary))
	}
	out = append(out, st.Messages...)
	return out, nil
}
