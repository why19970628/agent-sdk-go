package runner_test

import (
	"context"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/modelmock"
	"github.com/why19970628/agent-sdk-go/plugin"
	"github.com/why19970628/agent-sdk-go/runner"
	"github.com/why19970628/agent-sdk-go/schema"
)

func TestBeforeRunHookPanicReturnsFailedEvent(t *testing.T) {
	model := modelmock.New(modelmock.Step{Response: model.Response{
		Message: schema.AssistantMessage("ok"),
	}})
	ag := agent.NewLLMAgent("assistant", agent.WithModel(model))
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app"}),
		runner.WithAgent(ag),
		runner.WithHooks(plugin.Hooks{
			BeforeRun: func(context.Context, *plugin.RunInfo) error {
				panic("boom")
			},
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	events, err := r.Run(context.Background(), runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	var failed *event.Event
	for ev := range events {
		if ev.Type == event.TypeRunFailed {
			failed = ev
		}
	}
	if failed == nil {
		t.Fatal("没有收到 run.failed 事件")
	}
	if !strings.Contains(failed.Error, "boom") {
		t.Fatalf("error = %q", failed.Error)
	}
}
