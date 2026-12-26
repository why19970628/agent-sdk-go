package model_test

import (
	"context"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/contextengine"
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
)

type captureModel struct {
	name string
	reqs []model.Request
}

func (c *captureModel) ModelName() string { return c.name }

func (c *captureModel) Generate(_ context.Context, req model.Request) (model.Response, error) {
	c.reqs = append(c.reqs, req)
	return model.Response{Message: schema.AssistantMessage("ok")}, nil
}

func (c *captureModel) Stream(_ context.Context, req model.Request) (model.StreamReader, error) {
	c.reqs = append(c.reqs, req)
	return nil, nil
}

type charCounter struct{}

func (charCounter) Count(text string) int { return len([]rune(text)) }

func TestTokenTailoredTrimsAndClamps(t *testing.T) {
	inner := &captureModel{name: "gpt-4o"}
	var before, after int
	tailored := model.NewTokenTailored(inner, model.TokenTailorConfig{
		MaxInputTokens: 20,
		Counter:        charCounter{},
		OnTailored: func(b, a int) {
			before, after = b, a
		},
	})
	maxTokens := 999999
	req := model.Request{
		Messages: []schema.Message{
			schema.SystemMessage("sys"),
			{Role: schema.RoleUser, Content: strings.Repeat("a", 20)},
			{Role: schema.RoleAssistant, Content: "old"},
			{Role: schema.RoleUser, Content: "latest"},
		},
		MaxTokens: &maxTokens,
	}
	if _, err := tailored.Generate(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(inner.reqs) != 1 {
		t.Fatalf("requests = %d", len(inner.reqs))
	}
	got := inner.reqs[0]
	if len(got.Messages) >= len(req.Messages) {
		t.Fatalf("messages not trimmed: %+v", got.Messages)
	}
	if got.Messages[0].Role != schema.RoleSystem || got.Messages[0].Content != "sys" {
		t.Fatalf("system not preserved: %+v", got.Messages)
	}
	last := got.Messages[len(got.Messages)-1]
	if last.Role != schema.RoleUser || last.Content != "latest" {
		t.Fatalf("latest message not preserved: %+v", got.Messages)
	}
	if got.MaxTokens == nil || *got.MaxTokens != model.ResolveMaxOutputTokens("gpt-4o") {
		t.Fatalf("max tokens = %v", got.MaxTokens)
	}
	if before != 4 || after != len(got.Messages) {
		t.Fatalf("OnTailored = %d -> %d", before, after)
	}

	// Stream 也应走同一套裁剪与钳制
	if _, err := tailored.Stream(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(inner.reqs) != 2 || len(inner.reqs[1].Messages) != after {
		t.Fatalf("stream request not tailored: %+v", inner.reqs)
	}
}

func TestTrimMessagesSkipsLeadingTool(t *testing.T) {
	msgs := []schema.Message{
		{Role: schema.RoleUser, Content: strings.Repeat("a", 30)},
		{Role: schema.RoleAssistant, ToolCalls: []schema.ToolCall{{ID: "c1", Name: "f", Arguments: "{}"}}},
		{Role: schema.RoleTool, ToolCallID: "c1", Content: "tool result"},
		{Role: schema.RoleAssistant, Content: "answer"},
	}
	trimmed := contextengine.TrimMessages(msgs, 10, charCounter{})
	if len(trimmed) == 0 || trimmed[0].Role == schema.RoleTool {
		t.Fatalf("leading tool not skipped: %+v", trimmed)
	}
	if trimmed[len(trimmed)-1].Content != "answer" {
		t.Fatalf("latest not kept: %+v", trimmed)
	}
}
