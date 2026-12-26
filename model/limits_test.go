package model_test

import (
	"testing"

	"github.com/why19970628/agent-sdk-go/model"
)

func TestLookupAndResolveModelLimits(t *testing.T) {
	if got, ok := model.LookupContextWindow("gpt-4o"); !ok || got != 128000 {
		t.Fatalf("gpt-4o window = %d, %v", got, ok)
	}
	// 日期快照与供应商前缀应命中同一模型
	if got, ok := model.LookupContextWindow("gpt-4o-2024-08-06"); !ok || got != 128000 {
		t.Fatalf("gpt-4o snapshot window = %d, %v", got, ok)
	}
	if got, ok := model.LookupContextWindow("openai/gpt-4o"); !ok || got != 128000 {
		t.Fatalf("prefixed gpt-4o window = %d, %v", got, ok)
	}
	if got, ok := model.LookupMaxOutputTokens("claude-3-5-sonnet-20241022"); !ok || got != 8192 {
		t.Fatalf("claude output = %d, %v", got, ok)
	}
	if got, ok := model.LookupContextWindow("unknown-model"); ok || got != 0 {
		t.Fatalf("unknown window = %d, %v", got, ok)
	}
	if got := model.ResolveContextWindow("unknown-model"); got != model.DefaultContextWindow {
		t.Fatalf("default window = %d", got)
	}
	if got := model.ResolveMaxOutputTokens("unknown-model"); got != 0 {
		t.Fatalf("unknown output = %d", got)
	}
}

func TestRegisterModelLimitsAndClamp(t *testing.T) {
	model.RegisterContextWindow("my-model", 64000)
	model.RegisterMaxOutputTokens("my-model", 100)
	if got := model.ResolveContextWindow("my-model"); got != 64000 {
		t.Fatalf("custom window = %d", got)
	}
	if got := model.ResolveMaxOutputTokens("my-model"); got != 100 {
		t.Fatalf("custom output = %d", got)
	}
	if got := model.ClampMaxTokens("my-model", nil); got != nil {
		t.Fatalf("nil clamp = %v", *got)
	}
	zero := 0
	if got := model.ClampMaxTokens("my-model", &zero); got != nil {
		t.Fatalf("zero clamp = %v", *got)
	}
	tooLarge := 999
	if got := model.ClampMaxTokens("my-model", &tooLarge); got == nil || *got != 100 {
		t.Fatalf("tooLarge clamp = %v", got)
	}
	okValue := 50
	if got := model.ClampMaxTokens("my-model", &okValue); got == nil || *got != 50 {
		t.Fatalf("ok clamp = %v", got)
	}
}

func TestCalculateTokenBudgets(t *testing.T) {
	if got := model.CalculateMaxInputTokens(131072); got != 115405 {
		t.Fatalf("max input = %d", got)
	}
	if got := model.CalculateMaxInputTokensWithParams(1000, 0, 0, 0, 0, 0.5); got != 500 {
		t.Fatalf("ratio limited input = %d", got)
	}
	if got := model.CalculateMaxOutputTokens(128000, 100000); got != 14688 {
		t.Fatalf("max output = %d", got)
	}
	if got := model.CalculateMaxOutputTokens(128000, 200000); got != 0 {
		t.Fatalf("over context output = %d", got)
	}
	if got := model.CalculateMaxOutputTokensWithParams(1000, 900, 0, 4096, 0); got != 100 {
		t.Fatalf("floor capped output = %d", got)
	}
}
