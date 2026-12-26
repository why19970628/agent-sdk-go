package model_test

import (
	"context"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
)

type namedStubModel struct {
	modelName string
	reply     string
	requests  []model.Request
}

func (s *namedStubModel) ModelName() string { return s.modelName }

func (s *namedStubModel) Generate(_ context.Context, req model.Request) (model.Response, error) {
	s.requests = append(s.requests, req)
	return model.Response{Message: schema.AssistantMessage(s.reply)}, nil
}

func (s *namedStubModel) Stream(_ context.Context, req model.Request) (model.StreamReader, error) {
	s.requests = append(s.requests, req)
	return &stubStream{content: s.reply}, nil
}

func TestRouterDispatchByModelName(t *testing.T) {
	ctx := context.Background()
	fast := &namedStubModel{modelName: "fast-model", reply: "fast-reply"}
	quality := &namedStubModel{modelName: "quality-model", reply: "quality-reply"}
	router, err := model.NewRouter("fast", map[string]model.ChatModel{
		"fast":    fast,
		"quality": quality,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := router.Models(); strings.Join(got, ",") != "fast,quality" {
		t.Fatalf("models = %v", got)
	}
	if router.DefaultModel() != "fast" {
		t.Fatalf("default = %q", router.DefaultModel())
	}

	resp, err := router.Generate(ctx, model.Request{Model: "quality", Messages: []schema.Message{schema.UserMessage("q")}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != "quality-reply" {
		t.Fatalf("reply = %q", resp.Message.Content)
	}
	if len(quality.requests) != 1 || quality.requests[0].Model != "quality-model" {
		t.Fatalf("quality requests = %+v", quality.requests)
	}

	// 空模型名走默认路由。
	resp, err = router.Generate(ctx, model.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != "fast-reply" || len(fast.requests) != 1 || fast.requests[0].Model != "fast-model" {
		t.Fatalf("default route requests = %+v reply=%q", fast.requests, resp.Message.Content)
	}

	stream, err := router.Stream(ctx, model.Request{Model: "quality"})
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if chunk.Content != "quality-reply" || len(quality.requests) != 2 {
		t.Fatalf("stream chunk = %+v", chunk)
	}

	if _, err := router.Generate(ctx, model.Request{Model: "unknown"}); err == nil || !strings.Contains(err.Error(), "未知模型路由") {
		t.Fatalf("unknown route err = %v", err)
	}
	if err := router.Register("", fast); err == nil {
		t.Fatal("expected empty name error")
	}
	if err := router.Register("quality", nil); err == nil {
		t.Fatal("expected nil model error")
	}
	if err := router.Register("cheap", fast); err != nil || len(router.Models()) != 3 {
		t.Fatalf("register err=%v models=%v", err, router.Models())
	}
}

func TestNewRouterValidation(t *testing.T) {
	fast := &namedStubModel{modelName: "fast"}
	if _, err := model.NewRouter("", nil); err == nil {
		t.Fatal("expected error for empty routes")
	}
	if r, err := model.NewRouter("", map[string]model.ChatModel{"only": fast}); err != nil || r.DefaultModel() != "only" {
		t.Fatalf("single route router=%v err=%v", r, err)
	}
	if _, err := model.NewRouter("", map[string]model.ChatModel{"a": fast, "b": fast}); err == nil {
		t.Fatal("expected error for missing default with multi routes")
	}
	if _, err := model.NewRouter("missing", map[string]model.ChatModel{"a": fast}); err == nil {
		t.Fatal("expected error for unknown default")
	}
}
