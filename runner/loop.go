package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/approval"
	"github.com/why19970628/agent-sdk-go/contextengine"
	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/session"
	"github.com/why19970628/agent-sdk-go/tool"
)

const alwaysAllowStateKey = "approval.always_allow"

type loopArgs struct {
	emit          *emitter
	runID         string
	key           session.Key
	step          int
	historyLen    int
	messages      []schema.Message
	start         time.Time
	preDecisions  map[string]approval.ResumeDecision
	metadata      map[string]string
	state         map[string]json.RawMessage
	stateSet      map[string]json.RawMessage
	stateDel      map[string]struct{}
	lastSkillLoad time.Time
}

func (a *loopArgs) runInfo(step int, toolCallID string) agent.RunInfo {
	return agent.RunInfo{
		RunID:      a.runID,
		AppName:    a.key.AppName,
		SessionID:  a.key.SessionID,
		UserID:     a.key.UserID,
		Step:       step,
		ToolCallID: toolCallID,
		Metadata:   a.metadata,
	}
}

func cloneMetadata(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

type loopResult struct {
	answer    string
	toolCalls int
	usage     schema.Usage
	outcome   event.Outcome
	suspended bool
}

func contextError(ctx context.Context) error {
	cause := context.Cause(ctx)
	if cause == nil {
		cause = ctx.Err()
	}
	if cause == nil {
		return ErrCancelled
	}
	if errors.Is(cause, ErrCancelled) {
		return ErrCancelled
	}
	return cause
}

func (r *Runner) loop(ctx context.Context, a *loopArgs, initialPending []schema.ToolCall) (loopResult, error) {
	res := loopResult{outcome: event.OutcomeCompleted}
	pending := initialPending
	for {
		if err := ctx.Err(); err != nil {
			return res, contextError(ctx)
		}
		if len(pending) > 0 {
			suspended, err := r.processPending(ctx, a, &res, pending)
			if err != nil {
				return res, err
			}
			if suspended {
				res.suspended = true
				return res, nil
			}
			pending = nil
		}
		if a.step >= r.cfg.MaxSteps {
			res.outcome = event.OutcomeMaxSteps
			if strings.TrimSpace(r.cfg.FinalizationInstruction) != "" {
				resp, err := r.callModel(ctx, a, &res, true)
				if err != nil {
					if ctx.Err() != nil {
						return res, contextError(ctx)
					}
					return res, err
				}
				assistant := resp.Message
				if assistant.Role == "" {
					assistant.Role = schema.RoleAssistant
				}
				a.messages = append(a.messages, assistant)
				res.answer = assistant.Content
			}
			return res, nil
		}
		a.step++
		resp, err := r.callModel(ctx, a, &res, false)
		if err != nil {
			if ctx.Err() != nil {
				return res, contextError(ctx)
			}
			return res, err
		}
		assistant := resp.Message
		if assistant.Role == "" {
			assistant.Role = schema.RoleAssistant
		}
		a.messages = append(a.messages, assistant)
		if len(assistant.ToolCalls) == 0 {
			res.answer = assistant.Content
			return res, nil
		}
		pending = append([]schema.ToolCall(nil), assistant.ToolCalls...)
	}
}

func (r *Runner) processPending(ctx context.Context, a *loopArgs, res *loopResult, pending []schema.ToolCall) (bool, error) {
	for i := 0; i < len(pending); i++ {
		if err := ctx.Err(); err != nil {
			return false, contextError(ctx)
		}
		tc := pending[i]
		t, ok := r.registry.Get(tc.Name)
		if !ok {
			result := &schema.ToolResult{Content: fmt.Sprintf("tool not found: %s", tc.Name), IsError: true}
			emitToolFinished(a.emit, a.step, tc, 0, result)
			a.messages = append(a.messages, schema.ToolMessage(tc.ID, result.Content))
			continue
		}
		decl := t.Declaration()
		invokable, ok := t.(tool.InvokableTool)
		if !ok {
			result := &schema.ToolResult{Content: fmt.Sprintf("tool not invokable: %s", tc.Name), IsError: true}
			emitToolFinished(a.emit, a.step, tc, 0, result)
			a.messages = append(a.messages, schema.ToolMessage(tc.ID, result.Content))
			continue
		}
		// 修复模型返回的常见参数格式问题（代码围栏、夹杂说明文字、空参数）。
		tc.Arguments = repairToolArguments(tc.Arguments)

		toolCtx := agent.WithRunInfo(ctx, a.runInfo(a.step, tc.ID))
		a.emit.send(&event.Event{
			Type:       event.TypeToolStarted,
			Step:       a.step,
			ToolCallID: tc.ID,
			ToolName:   tc.Name,
			Arguments:  tc.Arguments,
		})

		preset, hasPreset := approval.ResumeDecision{}, false
		if a.preDecisions != nil {
			if d, exists := a.preDecisions[tc.ID]; exists {
				preset, hasPreset = d, true
				delete(a.preDecisions, tc.ID)
			}
		}
		if hasPreset {
			switch preset.Action {
			case approval.ActionReject:
				result := &schema.ToolResult{Content: "用户拒绝执行该工具调用。", IsError: true}
				emitToolFinished(a.emit, a.step, tc, 0, result)
				a.messages = append(a.messages, schema.ToolMessage(tc.ID, result.Content))
				continue
			case approval.ActionAlwaysAllow:
				if err := r.addAlwaysAllow(ctx, a.key, tc.Name); err != nil {
					return false, err
				}
			case approval.ActionAllow:
				// 继续执行
			default:
				return false, fmt.Errorf("runner: 未知审批动作 %q", preset.Action)
			}
			// 审批针对的是挂起前经过钩子改写与校验的参数，这里不再重复执行 BeforeTool。
			invokeStart := time.Now()
			result, execErr := r.invokeTool(toolCtx, invokable, tc)
			invokeDuration := time.Since(invokeStart)
			if err := ctx.Err(); err != nil {
				return false, contextError(ctx)
			}
			result = r.finalizeToolResult(toolCtx, a, tc, decl, result, execErr, invokeDuration)
			r.applyToolStateDelta(toolCtx, a, t, tc, result)
			emitToolFinished(a.emit, a.step, tc, invokeDuration, result)
			res.toolCalls++
			a.messages = append(a.messages, schema.ToolMessage(tc.ID, result.Content))
			continue
		}

		// 顺序很重要：先执行 BeforeTool 钩子（可改写参数或直接短路），
		// 再让审批策略基于最终参数做判定，确保人工确认的正是实际执行的参数。
		preRes, err := r.beforeTool(toolCtx, a, tc, decl)
		if err != nil {
			return false, err
		}
		if preRes != nil && preRes.ModifiedArguments != "" {
			tc.Arguments = preRes.ModifiedArguments
		}
		if r.cfg.MaxToolArgsBytes > 0 && len(tc.Arguments) > r.cfg.MaxToolArgsBytes {
			result := &schema.ToolResult{
				Content: fmt.Sprintf("工具参数过长(%d bytes)，上限 %d", len(tc.Arguments), r.cfg.MaxToolArgsBytes),
				IsError: true,
			}
			result = r.finalizeToolResult(toolCtx, a, tc, decl, result, nil, 0)
			emitToolFinished(a.emit, a.step, tc, 0, result)
			a.messages = append(a.messages, schema.ToolMessage(tc.ID, result.Content))
			continue
		}
		if preRes != nil && preRes.CustomResult != nil {
			result := r.finalizeToolResult(toolCtx, a, tc, decl, preRes.CustomResult, nil, 0)
			emitToolFinished(a.emit, a.step, tc, 0, result)
			res.toolCalls++
			a.messages = append(a.messages, schema.ToolMessage(tc.ID, result.Content))
			continue
		}

		decision, err := r.decideTool(toolCtx, a, tc, decl)
		if err != nil {
			return false, err
		}
		switch decision {
		case approval.DecisionDeny:
			result := &schema.ToolResult{Content: fmt.Sprintf("工具调用被策略拒绝: %s", tc.Name), IsError: true}
			emitToolFinished(a.emit, a.step, tc, 0, result)
			a.messages = append(a.messages, schema.ToolMessage(tc.ID, result.Content))
			continue
		case approval.DecisionRequireApproval:
			pending[i] = tc
			if err := r.suspendForApproval(ctx, a, pending[i:], tc, decl); err != nil {
				return false, err
			}
			return true, nil
		}

		start := time.Now()
		result, execErr := r.invokeTool(toolCtx, invokable, tc)
		duration := time.Since(start)
		if err := ctx.Err(); err != nil {
			return false, contextError(ctx)
		}
		result = r.finalizeToolResult(toolCtx, a, tc, decl, result, execErr, duration)
		r.applyToolStateDelta(toolCtx, a, t, tc, result)
		emitToolFinished(a.emit, a.step, tc, duration, result)
		res.toolCalls++
		a.messages = append(a.messages, schema.ToolMessage(tc.ID, result.Content))
	}
	return false, nil
}

// applyToolStateDelta 应用工具声明的会话状态变更（如 load_skill 标记加载状态）。
func (r *Runner) applyToolStateDelta(ctx context.Context, a *loopArgs, t tool.Tool, tc schema.ToolCall, result *schema.ToolResult) {
	if result == nil || result.IsError {
		return
	}
	provider, ok := t.(tool.StateDeltaProvider)
	if !ok {
		return
	}
	delta := provider.StateDelta(ctx, json.RawMessage(tc.Arguments), result)
	if delta == nil {
		return
	}
	for _, key := range delta.Delete {
		r.deleteStateKey(a, key)
	}
	for key, value := range delta.Set {
		r.setStateKey(a, key, value)
	}
	r.capLoadedSkills(a)
}

func (r *Runner) finalizeToolResult(ctx context.Context, a *loopArgs, tc schema.ToolCall, decl *tool.Declaration, result *schema.ToolResult, execErr error, duration time.Duration) *schema.ToolResult {
	if execErr != nil {
		result = &schema.ToolResult{Content: "工具执行失败: " + execErr.Error(), IsError: true}
	}
	if result == nil {
		result = &schema.ToolResult{}
	}
	result = r.afterTool(ctx, a, tc, decl, result, execErr, duration)
	if result == nil {
		result = &schema.ToolResult{}
	}
	result.Content = truncateString(result.Content, r.cfg.MaxToolResultBytes)
	return result
}

func emitToolFinished(emit *emitter, step int, tc schema.ToolCall, duration time.Duration, result *schema.ToolResult) {
	errStr := ""
	if result != nil && result.IsError {
		errStr = result.Content
	}
	emit.send(&event.Event{
		Type:       event.TypeToolFinished,
		Step:       step,
		ToolCallID: tc.ID,
		ToolName:   tc.Name,
		ToolResult: result,
		DurationMS: duration.Milliseconds(),
		Error:      errStr,
	})
}

func (r *Runner) suspendForApproval(ctx context.Context, a *loopArgs, remaining []schema.ToolCall, tc schema.ToolCall, decl *tool.Declaration) error {
	now := time.Now()
	snap := &approval.RunSnapshot{
		RunID:      a.runID,
		AppName:    r.cfg.AppName,
		SessionID:  a.key.SessionID,
		UserID:     a.key.UserID,
		Step:       a.step,
		HistoryLen: a.historyLen,
		Messages:   append([]schema.Message(nil), a.messages...),
		Pending:    append([]schema.ToolCall(nil), remaining...),
		Targets: []approval.Target{{
			CallID:    tc.ID,
			ToolName:  tc.Name,
			Arguments: json.RawMessage(tc.Arguments),
			Risk:      string(decl.Risk),
		}},
		Metadata:  cloneMetadata(a.metadata),
		CreatedAt: now,
		ExpireAt:  now.Add(r.cfg.SnapshotTTL),
	}
	if err := r.snapshots.Save(ctx, snap, r.cfg.SnapshotTTL); err != nil {
		return err
	}
	payload := event.ApprovalPayload{
		RunID:     a.runID,
		CallID:    tc.ID,
		Tool:      tc.Name,
		Arguments: tc.Arguments,
		Risk:      string(decl.Risk),
	}
	a.emit.send(&event.Event{
		Type:     event.TypeApprovalRequired,
		Step:     a.step,
		Approval: &payload,
	})
	a.emit.send(&event.Event{
		Type: event.TypeRunSuspended,
		Step: a.step,
		Suspended: &event.SuspendedPayload{
			RunID:   a.runID,
			Reason:  "tool_approval",
			Targets: []event.ApprovalPayload{payload},
		},
	})
	return nil
}

func (r *Runner) decideTool(ctx context.Context, a *loopArgs, tc schema.ToolCall, decl *tool.Declaration) (approval.Decision, error) {
	req := approval.Request{
		RunID:           a.runID,
		SessionID:       a.key.SessionID,
		UserID:          a.key.UserID,
		CallID:          tc.ID,
		ToolName:        tc.Name,
		Arguments:       json.RawMessage(tc.Arguments),
		Risk:            string(decl.Risk),
		SessionApproved: r.isAlwaysAllowed(ctx, a.key, tc.Name),
		Metadata:        cloneMetadata(a.metadata),
	}
	return r.policy.Decide(ctx, req)
}

func (r *Runner) isAlwaysAllowed(ctx context.Context, key session.Key, toolName string) bool {
	if r.sessions == nil {
		return false
	}
	sess, err := r.sessions.Get(ctx, key)
	if err != nil {
		return false
	}
	var names []string
	if !sess.GetState(alwaysAllowStateKey, &names) {
		return false
	}
	for _, name := range names {
		if name == toolName {
			return true
		}
	}
	return false
}

func (r *Runner) addAlwaysAllow(ctx context.Context, key session.Key, toolName string) error {
	sess, err := r.sessions.GetOrCreate(ctx, key)
	if err != nil {
		return err
	}
	var names []string
	_ = sess.GetState(alwaysAllowStateKey, &names)
	for _, name := range names {
		if name == toolName {
			return nil
		}
	}
	names = append(names, toolName)
	if err := sess.SetState(alwaysAllowStateKey, names); err != nil {
		return err
	}
	return r.sessions.Save(ctx, sess)
}

func (r *Runner) invokeTool(ctx context.Context, invokable tool.InvokableTool, tc schema.ToolCall) (res *schema.ToolResult, err error) {
	tctx, cancel := context.WithTimeout(ctx, r.cfg.ToolTimeout)
	defer cancel()
	args := json.RawMessage(strings.TrimSpace(tc.Arguments))
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	defer func() {
		if rec := recover(); rec != nil {
			res = &schema.ToolResult{Content: fmt.Sprintf("工具执行 panic: %v", rec), IsError: true}
			err = nil
		}
	}()
	return invokable.Invoke(tctx, args)
}

func truncateString(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	b := []byte(s)[:max]
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b) + "\n...[truncated]"
}

// repairToolArguments 修复模型经常出现的参数格式问题：
// 空参数、Markdown 代码围栏包裹、JSON 前后夹杂说明文字。
func repairToolArguments(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "{}"
	}
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx >= 0 {
			s = s[idx+1:]
		} else {
			s = strings.TrimPrefix(s, "```")
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	if s == "" {
		return "{}"
	}
	if json.Valid([]byte(s)) {
		return s
	}
	if candidate, ok := extractFirstJSONObject(s); ok && json.Valid([]byte(candidate)) {
		return candidate
	}
	return s
}

func extractFirstJSONObject(s string) (string, bool) {
	start := strings.Index(s, "{")
	if start < 0 {
		return "", false
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start : i+1], true
			}
		}
	}
	return "", false
}

func (r *Runner) callModel(ctx context.Context, a *loopArgs, res *loopResult, finalizing bool) (model.Response, error) {
	runCtx := agent.WithRunInfo(ctx, a.runInfo(a.step, ""))
	sysPrompt, err := r.buildSystemPrompt(runCtx, a)
	if err != nil {
		return model.Response{}, err
	}
	tools := r.registry.Specs()
	if finalizing {
		sysPrompt = strings.TrimSpace(sysPrompt + "\n\n" + r.cfg.FinalizationInstruction)
		tools = nil
	} else if r.planner != nil {
		if inst := strings.TrimSpace(r.planner.BuildPlanningInstruction(runCtx, &model.Request{Tools: tools})); inst != "" {
			sysPrompt = strings.TrimSpace(sysPrompt + "\n\n" + inst)
		}
	}
	history := append([]schema.Message(nil), a.messages...)
	msgs, err := r.ctxEngine.Build(runCtx, sysPrompt, history, func(pe contextengine.PolicyEvent) {
		payload := &event.PolicyPayload{Policy: pe.Name, Running: pe.Running}
		if pe.Err != nil {
			payload.Error = pe.Err.Error()
		}
		a.emit.send(&event.Event{Type: event.TypeContextPolicy, Step: a.step, Policy: payload})
	})
	if err != nil {
		return model.Response{}, err
	}

	req := &model.Request{
		Messages: msgs,
		Tools:    tools,
	}
	if provider, ok := r.agent.(interface{ GenerationConfig() model.GenerationConfig }); ok {
		cfg := provider.GenerationConfig()
		req.Model = cfg.Model
		req.Temperature = cfg.Temperature
		req.MaxTokens = cfg.MaxTokens
	}
	if err := r.beforeModel(runCtx, a, req); err != nil {
		return model.Response{}, err
	}

	modelCtx, cancel := context.WithTimeout(runCtx, r.cfg.ModelTimeout)
	defer cancel()
	callStart := time.Now()
	stream, err := r.agent.Model().Stream(modelCtx, *req)
	if err != nil {
		r.afterModel(runCtx, a, req, nil, err, time.Since(callStart), 0)
		return model.Response{}, err
	}
	defer stream.Close()

	var content, reasoning strings.Builder
	type toolAcc struct {
		id, name string
		args     strings.Builder
	}
	accs := make(map[int]*toolAcc)
	indices := make([]int, 0)
	var finishReason string
	var usage schema.Usage
	var firstTokenAt time.Time

	for {
		chunk, recvErr := stream.Recv()
		if recvErr != nil {
			if errors.Is(recvErr, io.EOF) {
				break
			}
			if modelCtx.Err() != nil {
				recvErr = modelCtx.Err()
			}
			r.afterModel(runCtx, a, req, nil, recvErr, time.Since(callStart), ttftFrom(callStart, firstTokenAt))
			return model.Response{}, recvErr
		}
		if chunk == nil {
			continue
		}
		if firstTokenAt.IsZero() && (chunk.Content != "" || chunk.ReasoningContent != "" || len(chunk.ToolCalls) > 0) {
			firstTokenAt = time.Now()
		}
		if chunk.Content != "" {
			content.WriteString(chunk.Content)
			a.emit.send(&event.Event{Type: event.TypeMessageDelta, Step: a.step, Content: chunk.Content})
		}
		if chunk.ReasoningContent != "" {
			reasoning.WriteString(chunk.ReasoningContent)
			a.emit.send(&event.Event{Type: event.TypeReasoningDelta, Step: a.step, Reasoning: chunk.ReasoningContent})
		}
		if chunk.FinishReason != "" {
			finishReason = chunk.FinishReason
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		}
		for _, delta := range chunk.ToolCalls {
			acc, ok := accs[delta.Index]
			if !ok {
				acc = &toolAcc{}
				accs[delta.Index] = acc
				indices = append(indices, delta.Index)
			}
			if delta.ID != "" && acc.id == "" {
				acc.id = delta.ID
			}
			if delta.Name != "" && acc.name == "" {
				acc.name = delta.Name
			}
			if delta.Arguments != "" {
				acc.args.WriteString(delta.Arguments)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return model.Response{}, ctx.Err()
	}

	sort.Ints(indices)
	msg := schema.Message{
		Role:             schema.RoleAssistant,
		Content:          content.String(),
		ReasoningContent: reasoning.String(),
	}
	for _, idx := range indices {
		acc := accs[idx]
		if acc.id == "" && acc.name == "" {
			continue
		}
		callID := acc.id
		if callID == "" {
			callID = fmt.Sprintf("call_%d_%d", a.step, idx)
		}
		msg.ToolCalls = append(msg.ToolCalls, schema.ToolCall{
			ID:        callID,
			Name:      acc.name,
			Arguments: acc.args.String(),
		})
	}
	if finishReason == "" && len(msg.ToolCalls) > 0 {
		finishReason = "tool_calls"
	}
	resp := model.Response{Message: msg, FinishReason: finishReason, Usage: usage}
	if !finalizing && r.planner != nil {
		if processed := r.planner.ProcessPlanningResponse(runCtx, &resp); processed != nil {
			resp = *processed
		}
	}
	res.usage.Add(usage)
	r.afterModel(runCtx, a, req, &resp, nil, time.Since(callStart), ttftFrom(callStart, firstTokenAt))
	r.consumeLoadedSkillsOnce(a)
	return resp, nil
}

func ttftFrom(start, firstToken time.Time) time.Duration {
	if firstToken.IsZero() {
		return 0
	}
	return firstToken.Sub(start)
}
