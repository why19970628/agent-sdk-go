package provider_test

import (
	"context"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/model/anthropic"
	"github.com/why19970628/agent-sdk-go/model/ollama"
	"github.com/why19970628/agent-sdk-go/model/provider"
	"github.com/why19970628/agent-sdk-go/schema"
)

type fakeModel struct {
	name string
	reqs []model.Request
}

func (f *fakeModel) Generate(_ context.Context, req model.Request) (model.Response, error) {
	f.reqs = append(f.reqs, req)
	return model.Response{Message: schema.AssistantMessage("ok")}, nil
}

func (f *fakeModel) Stream(context.Context, model.Request) (model.StreamReader, error) {
	return nil, nil
}

func TestBuiltinProviders(t *testing.T) {
	openaiModel, err := provider.Model("openai", "gpt-x", provider.WithAPIKey("k"), provider.WithBaseURL("http://example.com/v1"))
	if err != nil {
		t.Fatal(err)
	}
	oa, ok := openaiModel.(*model.OpenAIModel)
	if !ok || oa.ModelName() != "gpt-x" {
		t.Fatalf("openai model = %T", openaiModel)
	}

	anthropicModel, err := provider.Model("anthropic", "claude-x",
		provider.WithAPIKey("k"),
		provider.WithBaseURL("http://example.com"),
		provider.WithVersion("2023-06-01"),
		provider.WithMaxTokens(1024),
	)
	if err != nil {
		t.Fatal(err)
	}
	ac, ok := anthropicModel.(*anthropic.Client)
	if !ok || ac.ModelName() != "claude-x" {
		t.Fatalf("anthropic model = %T", anthropicModel)
	}

	ollamaModel, err := provider.Model("ollama", "qwen3",
		provider.WithBaseURL("http://127.0.0.1:11434"),
		provider.WithOllamaOptions(map[string]any{"temperature": 0.1}),
		provider.WithKeepAlive("5m"),
	)
	if err != nil {
		t.Fatal(err)
	}
	oc, ok := ollamaModel.(*ollama.Client)
	if !ok || oc.ModelName() != "qwen3" {
		t.Fatalf("ollama model = %T", ollamaModel)
	}

	withRetry, err := provider.Model("openai", "gpt-x",
		provider.WithAPIKey("k"),
		provider.WithBaseURL("http://example.com/v1"),
		provider.WithRetry(model.RetryConfig{MaxAttempts: 2}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := withRetry.(*model.RetryModel); !ok {
		t.Fatalf("retry model = %T", withRetry)
	}

	if _, err := provider.Model("unknown", "x"); err == nil || !strings.Contains(err.Error(), "未知模型供应商") {
		t.Fatalf("unknown provider err = %v", err)
	}
}

func TestRegisterCustomProvider(t *testing.T) {
	fake := &fakeModel{name: "custom"}
	provider.Register("custom-test", func(opts *provider.Options) (model.ChatModel, error) {
		if opts.ModelName != "custom-model" || opts.BaseURL != "http://custom" || opts.Headers["X-Tenant"] != "t1" {
			t.Errorf("opts = %+v", opts)
		}
		return fake, nil
	})
	if _, ok := provider.Get("CUSTOM-TEST"); !ok {
		t.Fatal("custom provider not found case-insensitively")
	}
	m, err := provider.Model("custom-test", "custom-model",
		provider.WithBaseURL("http://custom"),
		provider.WithHeaders(map[string]string{"X-Tenant": "t1"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Generate(context.Background(), model.Request{}); err != nil {
		t.Fatal(err)
	}
	if len(fake.reqs) != 1 {
		t.Fatalf("fake requests = %d", len(fake.reqs))
	}
}
