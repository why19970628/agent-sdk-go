package runner_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/approval"
	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/modelmock"
	"github.com/why19970628/agent-sdk-go/runner"
	"github.com/why19970628/agent-sdk-go/tool"
)

func TestMetadataPropagatesThroughPolicyToolAndResume(t *testing.T) {
	ctx := context.Background()
	meta := map[string]string{"tenant": "t1", "role": "technician"}

	var policyReq approval.Request
	var policyCtxInfo agent.RunInfo
	calls := 0
	var toolInfo agent.RunInfo

	write := tool.NewFuncTool("write", "write", nil, func(ctx context.Context, _ json.RawMessage) (string, error) {
		calls++
		toolInfo, _ = agent.RunInfoFromContext(ctx)
		return "ok", nil
	}).WithRisk(tool.RiskHigh)

	policy := approval.PolicyFunc(func(ctx context.Context, req approval.Request) (approval.Decision, error) {
		policyReq = req
		policyCtxInfo, _ = agent.RunInfoFromContext(ctx)
		if req.Risk == "high" && !req.SessionApproved {
			return approval.DecisionRequireApproval, nil
		}
		return approval.DecisionAllow, nil
	})
	mock := modelmock.New(
		toolCallStep("c1", "write", `{}`),
		answerStep("done"),
	)
	ag := agent.NewLLMAgent("a", agent.WithModel(mock), agent.WithTools(write))
	r, err := runner.New(
		runner.WithAgent(ag),
		runner.WithApprovalPolicy(policy),
		runner.WithConfig(runner.Config{AppName: "app"}),
	)
	if err != nil {
		t.Fatal(err)
	}

	ch, err := r.Run(ctx, runner.RunRequest{
		RunID:     "r-meta",
		SessionID: "s1",
		UserID:    "u1",
		Query:     "q",
		Metadata:  meta,
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if findEvent(events, event.TypeRunSuspended) == nil {
		t.Fatalf("expected suspension: %v", eventTypes(events))
	}
	if policyReq.Metadata["tenant"] != "t1" || policyReq.Metadata["role"] != "technician" {
		t.Fatalf("policy request metadata = %+v", policyReq.Metadata)
	}
	if policyCtxInfo.RunID != "r-meta" || policyCtxInfo.ToolCallID != "c1" ||
		policyCtxInfo.Metadata["tenant"] != "t1" {
		t.Fatalf("policy context run info = %+v", policyCtxInfo)
	}

	// 恢复后工具仍能拿到挂起时保存的元信息与身份。
	ch, err = r.Resume(ctx, approval.ResumeRequest{
		RunID:     "r-meta",
		Decisions: []approval.ResumeDecision{{CallID: "c1", Action: approval.ActionAllow}},
	})
	if err != nil {
		t.Fatal(err)
	}
	events = collect(t, ch)
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("resume not completed: %v", eventTypes(events))
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if toolInfo.RunID != "r-meta" || toolInfo.ToolCallID != "c1" ||
		toolInfo.UserID != "u1" || toolInfo.Metadata["tenant"] != "t1" {
		t.Fatalf("tool run info = %+v", toolInfo)
	}
}
