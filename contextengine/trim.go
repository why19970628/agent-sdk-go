package contextengine

import "github.com/why19970628/agent-sdk-go/schema"

// CountMessages 估算消息列表的 token 数；counter 为空时使用 HeuristicCounter。
func CountMessages(messages []schema.Message, counter TokenCounter) int {
	if counter == nil {
		counter = HeuristicCounter{}
	}
	total := 0
	for i := range messages {
		total += countMessage(&messages[i], counter)
	}
	return total
}

func countMessage(msg *schema.Message, counter TokenCounter) int {
	if msg == nil {
		return 0
	}
	total := counter.Count(msg.Content)
	total += counter.Count(msg.ReasoningContent)
	total += counter.Count(msg.ToolCallID)
	total += counter.Count(msg.Name)
	for _, tc := range msg.ToolCalls {
		total += counter.Count(tc.Name) + counter.Count(tc.Arguments)
	}
	return total
}

// TrimMessages 将消息裁剪到 maxTokens 预算内：
//   - 优先保留 system 消息与最近消息；
//   - 裁剪后跳过开头的孤立 tool 消息，避免破坏 tool_call / tool 配对；
//   - 至少保留一条非 system 消息；若结果为空则回退原消息，避免误清空。
//
// maxTokens <= 0 表示不限制。
func TrimMessages(messages []schema.Message, maxTokens int, counter TokenCounter) []schema.Message {
	if len(messages) == 0 {
		return nil
	}
	if counter == nil {
		counter = HeuristicCounter{}
	}
	original := append([]schema.Message(nil), messages...)
	if maxTokens <= 0 || CountMessages(original, counter) <= maxTokens {
		return original
	}

	var system []schema.Message
	rest := make([]schema.Message, 0, len(messages))
	for _, msg := range messages {
		if msg.Role == schema.RoleSystem {
			system = append(system, msg)
		} else {
			rest = append(rest, msg)
		}
	}
	sysTokens := CountMessages(system, counter)
	budget := maxTokens - sysTokens
	if budget < 0 {
		budget = 0
	}
	if len(rest) == 0 {
		return original
	}

	counts := make([]int, len(rest))
	total := 0
	for i := range rest {
		counts[i] = countMessage(&rest[i], counter)
		total += counts[i]
	}
	start := 0
	for start < len(rest)-1 && total > budget {
		total -= counts[start]
		start++
		for start < len(rest)-1 && rest[start].Role == schema.RoleTool {
			total -= counts[start]
			start++
		}
	}
	kept := rest[start:]
	out := make([]schema.Message, 0, len(system)+len(kept))
	out = append(out, system...)
	out = append(out, kept...)
	if len(out) == 0 {
		return original
	}
	return out
}
