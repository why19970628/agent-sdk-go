package model

import (
	"strings"
	"sync"
)

// 默认 token 预算参数，与常见模型协议的上下文开销和输出预留对齐。
const (
	DefaultProtocolOverheadTokens = 512
	DefaultReserveOutputTokens    = 2048
	DefaultInputTokensFloor       = 1024
	DefaultSafetyMarginRatio      = 0.10
	DefaultMaxInputTokensRatio    = 1.0
	DefaultContextWindow          = 128000
)

var (
	modelLimitsMu         sync.RWMutex
	modelContextWindows   = map[string]int{}
	modelMaxOutputTokens  = map[string]int{}
	modelLimitInitialized bool
)

func init() {
	registerBuiltinLimits()
}

func registerBuiltinLimits() {
	modelLimitsMu.Lock()
	defer modelLimitsMu.Unlock()
	if modelLimitInitialized {
		return
	}
	modelLimitInitialized = true
	contextWindows := map[string]int{
		// OpenAI
		"gpt-3.5-turbo": 16385,
		"gpt-4":         8192,
		"gpt-4-turbo":   128000,
		"gpt-4o":        128000,
		"gpt-4o-mini":   128000,
		"gpt-4.1":       1047576,
		"gpt-4.1-mini":  1047576,
		"gpt-4.1-nano":  1047576,
		"o1":            200000,
		"o1-mini":       128000,
		"o3":            200000,
		"o3-mini":       200000,
		"o4-mini":       200000,
		// Anthropic
		"claude-3-haiku":    200000,
		"claude-3-sonnet":   200000,
		"claude-3-opus":     200000,
		"claude-3-5-sonnet": 200000,
		"claude-3-5-haiku":  200000,
		"claude-3-7-sonnet": 200000,
		"claude-sonnet-4":   200000,
		"claude-opus-4":     200000,
		"claude-sonnet-4-5": 200000,
		"claude-opus-4-5":   200000,
		"claude-haiku-4-5":  200000,
		// Gemini
		"gemini-1.5-pro":        2097152,
		"gemini-1.5-flash":      1048576,
		"gemini-2.0-flash":      1048576,
		"gemini-2.5-pro":        1048576,
		"gemini-2.5-flash":      1048576,
		"gemini-2.5-flash-lite": 1048576,
		// DeepSeek
		"deepseek-chat":     131072,
		"deepseek-reasoner": 131072,
		// Qwen / 开源模型
		"qwen2.5":       32768,
		"qwen2.5-coder": 32768,
		"qwen3":         40960,
		"llama3.1":      131072,
		"llama3.2":      131072,
	}
	for name, window := range contextWindows {
		modelContextWindows[name] = window
	}
	maxOutputs := map[string]int{
		// OpenAI
		"gpt-3.5-turbo": 4096,
		"gpt-4":         4096,
		"gpt-4-turbo":   4096,
		"gpt-4o":        16384,
		"gpt-4o-mini":   16384,
		"gpt-4.1":       32768,
		"gpt-4.1-mini":  32768,
		"gpt-4.1-nano":  32768,
		"o1":            100000,
		"o1-mini":       65536,
		"o3":            100000,
		"o3-mini":       100000,
		"o4-mini":       100000,
		// Anthropic
		"claude-3-haiku":    4096,
		"claude-3-sonnet":   4096,
		"claude-3-opus":     4096,
		"claude-3-5-sonnet": 8192,
		"claude-3-5-haiku":  8192,
		"claude-3-7-sonnet": 64000,
		"claude-sonnet-4":   64000,
		"claude-opus-4":     64000,
		"claude-sonnet-4-5": 64000,
		"claude-opus-4-5":   64000,
		"claude-haiku-4-5":  64000,
		// Gemini
		"gemini-1.5-pro":        8192,
		"gemini-1.5-flash":      8192,
		"gemini-2.0-flash":      8192,
		"gemini-2.5-pro":        65536,
		"gemini-2.5-flash":      65536,
		"gemini-2.5-flash-lite": 65536,
		// DeepSeek
		"deepseek-chat":     8192,
		"deepseek-reasoner": 65536,
	}
	for name, limit := range maxOutputs {
		modelMaxOutputTokens[name] = limit
	}
}

// RegisterContextWindow 注册或覆盖模型上下文窗口大小（单位 token）。
func RegisterContextWindow(modelName string, tokens int) {
	name := normalizeModelName(modelName)
	if name == "" || tokens <= 0 {
		return
	}
	modelLimitsMu.Lock()
	defer modelLimitsMu.Unlock()
	modelContextWindows[name] = tokens
}

// RegisterMaxOutputTokens 注册或覆盖模型最大输出 token 数。
func RegisterMaxOutputTokens(modelName string, tokens int) {
	name := normalizeModelName(modelName)
	if name == "" || tokens <= 0 {
		return
	}
	modelLimitsMu.Lock()
	defer modelLimitsMu.Unlock()
	modelMaxOutputTokens[name] = tokens
}

func normalizeModelName(modelName string) string {
	return strings.ToLower(strings.TrimSpace(modelName))
}

var providerPrefixes = []string{
	"openai/", "azure/", "azure-openai/", "anthropic/", "google/", "gemini/",
	"deepseek/", "ollama/", "openrouter/", "qwen/", "dashscope/", "bedrock/",
	"anthropic.", "openai:", "azure:", "ollama:",
}

func stripProviderPrefix(name string) string {
	for _, prefix := range providerPrefixes {
		if strings.HasPrefix(name, prefix) {
			return strings.TrimPrefix(name, prefix)
		}
	}
	return name
}

func isModelPrefixMatch(name, key string) bool {
	if !strings.HasPrefix(name, key) || len(name) == len(key) {
		return false
	}
	switch name[len(key)] {
	case '-', ':', '@', '.', '_':
		return true
	default:
		return false
	}
}

func lookupModelLimit(table map[string]int, modelName string) (int, bool) {
	name := normalizeModelName(modelName)
	if name == "" {
		return 0, false
	}
	candidates := []string{name}
	if stripped := stripProviderPrefix(name); stripped != name && stripped != "" {
		candidates = append(candidates, stripped)
	}
	for _, candidate := range candidates {
		if value, ok := table[candidate]; ok {
			return value, true
		}
	}
	// 支持带版本/日期的模型名，如 gpt-4o-2024-08-06 命中 gpt-4o。
	bestKey := ""
	bestValue := 0
	for key, value := range table {
		for _, candidate := range candidates {
			if isModelPrefixMatch(candidate, key) && len(key) > len(bestKey) {
				bestKey = key
				bestValue = value
			}
		}
	}
	if bestKey != "" {
		return bestValue, true
	}
	return 0, false
}

// LookupContextWindow 查询模型上下文窗口；未收录时返回 false。
func LookupContextWindow(modelName string) (int, bool) {
	modelLimitsMu.RLock()
	defer modelLimitsMu.RUnlock()
	return lookupModelLimit(modelContextWindows, modelName)
}

// ResolveContextWindow 返回模型上下文窗口，未知模型使用 DefaultContextWindow。
func ResolveContextWindow(modelName string) int {
	if window, ok := LookupContextWindow(modelName); ok {
		return window
	}
	return DefaultContextWindow
}

// LookupMaxOutputTokens 查询模型最大输出 token 数；未收录时返回 false。
func LookupMaxOutputTokens(modelName string) (int, bool) {
	modelLimitsMu.RLock()
	defer modelLimitsMu.RUnlock()
	return lookupModelLimit(modelMaxOutputTokens, modelName)
}

// ResolveMaxOutputTokens 返回模型最大输出 token 数；未知模型返回 0（表示不限制）。
func ResolveMaxOutputTokens(modelName string) int {
	if limit, ok := LookupMaxOutputTokens(modelName); ok {
		return limit
	}
	return 0
}

// ClampMaxTokens 清理并钳制最大输出 token 设置：
// 非正数视为未设置返回 nil；超过模型上限时截断到上限。
func ClampMaxTokens(modelName string, in *int) *int {
	if in == nil {
		return nil
	}
	value := *in
	if value <= 0 {
		return nil
	}
	if limit := ResolveMaxOutputTokens(modelName); limit > 0 && value > limit {
		value = limit
	}
	return &value
}

// CalculateMaxInputTokens 按默认预算参数计算模型可用输入 token 上限。
func CalculateMaxInputTokens(contextWindow int) int {
	return CalculateMaxInputTokensWithParams(contextWindow,
		DefaultProtocolOverheadTokens,
		DefaultReserveOutputTokens,
		DefaultInputTokensFloor,
		DefaultSafetyMarginRatio,
		DefaultMaxInputTokensRatio,
	)
}

// CalculateMaxInputTokensWithParams 按指定参数计算模型可用输入 token 上限。
func CalculateMaxInputTokensWithParams(
	contextWindow int,
	protocolOverheadTokens int,
	reserveOutputTokens int,
	inputTokensFloor int,
	safetyMarginRatio float64,
	maxInputTokensRatio float64,
) int {
	if contextWindow <= 0 {
		return 0
	}
	if protocolOverheadTokens < 0 {
		protocolOverheadTokens = 0
	}
	if reserveOutputTokens < 0 {
		reserveOutputTokens = 0
	}
	if inputTokensFloor < 0 {
		inputTokensFloor = 0
	}
	if safetyMarginRatio < 0 {
		safetyMarginRatio = 0
	}
	if safetyMarginRatio > 1 {
		safetyMarginRatio = 1
	}
	if maxInputTokensRatio < 0 {
		maxInputTokensRatio = 0
	}
	if maxInputTokensRatio > 1 {
		maxInputTokensRatio = 1
	}
	safetyMargin := int(float64(contextWindow) * safetyMarginRatio)
	calculated := contextWindow - reserveOutputTokens - protocolOverheadTokens - safetyMargin
	if calculated < 0 {
		calculated = 0
	}
	ratioLimit := int(float64(contextWindow) * maxInputTokensRatio)
	if calculated > ratioLimit {
		calculated = ratioLimit
	}
	if calculated < inputTokensFloor {
		return inputTokensFloor
	}
	return calculated
}

// CalculateMaxOutputTokens 根据上下文窗口与已使用 token 估算安全的最大输出 token 数。
func CalculateMaxOutputTokens(contextWindow, usedTokens int) int {
	return CalculateMaxOutputTokensWithParams(
		contextWindow,
		usedTokens,
		DefaultProtocolOverheadTokens,
		0,
		DefaultSafetyMarginRatio,
	)
}

// CalculateMaxOutputTokensWithParams 按指定参数计算安全的最大输出 token 数。
// outputTokensFloor > 0 时作为保底输出，但不会超过剩余窗口。
func CalculateMaxOutputTokensWithParams(
	contextWindow int,
	usedTokens int,
	protocolOverheadTokens int,
	outputTokensFloor int,
	safetyMarginRatio float64,
) int {
	if contextWindow <= 0 {
		return 0
	}
	if usedTokens < 0 {
		usedTokens = 0
	}
	if protocolOverheadTokens < 0 {
		protocolOverheadTokens = 0
	}
	if safetyMarginRatio < 0 {
		safetyMarginRatio = DefaultSafetyMarginRatio
	}
	if safetyMarginRatio > 1 {
		safetyMarginRatio = 1
	}
	remaining := contextWindow - usedTokens
	if remaining <= 0 {
		return 0
	}
	safetyMargin := int(float64(contextWindow) * safetyMarginRatio)
	maxOut := remaining - protocolOverheadTokens - safetyMargin
	if maxOut < 0 {
		maxOut = 0
	}
	if outputTokensFloor > 0 {
		floor := outputTokensFloor
		if floor > remaining {
			floor = remaining
		}
		if maxOut < floor {
			return floor
		}
	}
	return maxOut
}
