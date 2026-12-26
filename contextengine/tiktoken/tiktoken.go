// Package tiktoken 提供基于 tiktoken-go/tokenizer 的 token 计数器，实现 contextengine.TokenCounter。
// 作为可选扩展包按需引入，核心包保持零第三方依赖。
package tiktoken

import (
	"fmt"

	"github.com/tiktoken-go/tokenizer"
	"github.com/why19970628/agent-sdk-go/contextengine"
	"github.com/why19970628/agent-sdk-go/schema"
)

// Counter 是基于 tiktoken 的 token 计数器。
type Counter struct {
	encoding tokenizer.Codec
}

// New 按模型名创建计数器；不支持的模型回退到 cl100k_base。
func New(modelName string) (*Counter, error) {
	enc, err := tokenizer.ForModel(tokenizer.Model(modelName))
	if err != nil {
		// 未知模型回退到 cl100k_base，保证广泛兼容。
		enc, err = tokenizer.Get(tokenizer.Cl100kBase)
		if err != nil {
			return nil, fmt.Errorf("failed to get fallback tokenizer: %w", err)
		}
	}
	return &Counter{encoding: enc}, nil
}

// Count 实现 contextengine.TokenCounter，统计一段文本的 token 数。
// 编码失败时回退到近似估算，保证计数场景不中断。
func (c *Counter) Count(text string) int {
	if c == nil || text == "" {
		return 0
	}
	toks, _, err := c.encoding.Encode(text)
	if err != nil {
		return contextengine.HeuristicCounter{}.Count(text)
	}
	return len(toks)
}

// CountTokens 统计单条消息的 token 数：正文、推理内容、名称、工具调用 ID 与工具调用各字段。
func (c *Counter) CountTokens(message schema.Message) (int, error) {
	if c == nil {
		return 0, fmt.Errorf("counter is nil")
	}
	fields := []struct {
		label string
		text  string
	}{
		{"content", message.Content},
		{"reasoning", message.ReasoningContent},
		{"name", message.Name},
		{"tool call ID", message.ToolCallID},
	}
	total := 0
	for _, field := range fields {
		n, err := c.countText(field.text)
		if err != nil {
			return 0, fmt.Errorf("encode %s failed: %w", field.label, err)
		}
		total += n
	}
	for _, tc := range message.ToolCalls {
		n, err := c.countToolCallTokens(tc)
		if err != nil {
			return 0, fmt.Errorf("encode tool call failed: %w", err)
		}
		total += n
	}
	return total, nil
}

// CountTokensRange 统计 messages[start:end] 的 token 数。
func (c *Counter) CountTokensRange(messages []schema.Message, start, end int) (int, error) {
	if start < 0 || end > len(messages) || start >= end {
		return 0, fmt.Errorf("invalid range: start=%d, end=%d, len=%d", start, end, len(messages))
	}
	total := 0
	for i := start; i < end; i++ {
		n, err := c.CountTokens(messages[i])
		if err != nil {
			return 0, fmt.Errorf("count tokens for message %d failed: %w", i, err)
		}
		total += n
	}
	return total, nil
}

func (c *Counter) countText(text string) (int, error) {
	if text == "" {
		return 0, nil
	}
	toks, _, err := c.encoding.Encode(text)
	if err != nil {
		return 0, err
	}
	return len(toks), nil
}

func (c *Counter) countToolCallTokens(tc schema.ToolCall) (int, error) {
	fields := []struct {
		label string
		text  string
	}{
		{"tool call ID", tc.ID},
		{"function name", tc.Name},
		{"function arguments", tc.Arguments},
	}
	total := 0
	for _, field := range fields {
		n, err := c.countText(field.text)
		if err != nil {
			return 0, fmt.Errorf("encode %s failed: %w", field.label, err)
		}
		total += n
	}
	return total, nil
}

var _ contextengine.TokenCounter = (*Counter)(nil)
