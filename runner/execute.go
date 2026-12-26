package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/approval"
	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/plugin"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/session"
	"github.com/why19970628/agent-sdk-go/tool"
)

type emitter struct {
	ctx       context.Context
	ch        chan<- *event.Event
	runID     string
	sessionID string
}

func (e *emitter) prepare(ev *event.Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	if ev.RunID == "" {
		ev.RunID = e.runID
	}
	if ev.SessionID == "" {
		ev.SessionID = e.sessionID
	}
}

func (e *emitter) send(ev *event.Event) bool {
	e.prepare(ev)
	select {
	case e.ch <- ev:
		return true
	case <-e.ctx.Done():
		return false
	}
}

// sendFinal 在上下文已取消时仍尽量把终态事件交给消费端。
func (e *emitter) sendFinal(ev *event.Event) bool {
	e.prepare(ev)
	select {
	case e.ch <- ev:
		return true
	default:
	}
	select {
	case e.ch <- ev:
		return true
	case <-time.After(200 * time.Millisecond):
		return false
	}
}

func (r *Runner) execRun(parentCtx context.Context, runID string, req RunRequest, ch chan<- *event.Event) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(parentCtx, r.cfg.RunTimeout)
	defer cancel()

	emit := &emitter{ctx: ctx, ch: ch, runID: runID, sessionID: req.SessionID}
	appName := r.cfg.AppName
	key := session.Key{AppName: appName, UserID: req.UserID, SessionID: req.SessionID}
	metadata := cloneMetadata(req.Metadata)
	info := &plugin.RunInfo{RunID: runID, AppName: appName, SessionID: req.SessionID, UserID: req.UserID, AgentName: r.agent.Name(), Metadata: metadata}

	emit.send(&event.Event{Type: event.TypeRunStarted, Author: r.agent.Name()})

	a := &loopArgs{emit: emit, runID: runID, key: key, start: start, metadata: metadata}
	if err := r.beforeRun(ctx, info); err != nil {
		r.finishLoop(ctx, a, loopResult{}, err, start, info, false)
		return
	}
	sess, err := r.sessions.GetOrCreate(ctx, key)
	if err != nil {
		r.finishLoop(ctx, a, loopResult{}, err, start, info, false)
		return
	}
	r.initRunState(a, sess)
	if err := r.prepareSkillsForRun(ctx, a, req.SkillLoads); err != nil {
		r.finishLoop(ctx, a, loopResult{}, err, start, info, false)
		return
	}
	history := sess.Messages()
	a.historyLen = len(history)
	a.messages = append(append([]schema.Message(nil), history...), schema.UserMessage(req.Query))

	res, loopErr := r.loop(ctx, a, nil)
	r.finishLoop(ctx, a, res, loopErr, start, info, false)
}

func (r *Runner) execResume(parentCtx context.Context, snap *approval.RunSnapshot, decisions map[string]approval.ResumeDecision, ch chan<- *event.Event) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(parentCtx, r.cfg.RunTimeout)
	defer cancel()

	appName := r.cfg.AppName
	if snap.AppName != "" {
		appName = snap.AppName
	}
	key := session.Key{AppName: appName, UserID: snap.UserID, SessionID: snap.SessionID}
	emit := &emitter{ctx: ctx, ch: ch, runID: snap.RunID, sessionID: snap.SessionID}
	metadata := cloneMetadata(snap.Metadata)
	info := &plugin.RunInfo{RunID: snap.RunID, AppName: appName, SessionID: snap.SessionID, UserID: snap.UserID, AgentName: r.agent.Name(), Metadata: metadata}

	emit.send(&event.Event{Type: event.TypeRunResumed, Step: snap.Step, Author: r.agent.Name()})

	a := &loopArgs{
		emit:         emit,
		runID:        snap.RunID,
		key:          key,
		step:         snap.Step,
		historyLen:   snap.HistoryLen,
		messages:     append([]schema.Message(nil), snap.Messages...),
		start:        start,
		preDecisions: decisions,
		metadata:     metadata,
	}
	if err := r.beforeRun(ctx, info); err != nil {
		r.finishLoop(ctx, a, loopResult{}, err, start, info, true)
		return
	}
	sess, err := r.sessions.GetOrCreate(ctx, key)
	if err != nil {
		r.finishLoop(ctx, a, loopResult{}, err, start, info, true)
		return
	}
	r.initRunState(a, sess)
	r.capLoadedSkills(a)
	res, loopErr := r.loop(ctx, a, append([]schema.ToolCall(nil), snap.Pending...))
	r.finishLoop(ctx, a, res, loopErr, start, info, true)
}

func (r *Runner) finishLoop(ctx context.Context, a *loopArgs, res loopResult, loopErr error, start time.Time, info *plugin.RunInfo, deleteSnapshot bool) {
	if err := r.persistState(ctx, a); err != nil && loopErr == nil {
		loopErr = err
	}
	if loopErr != nil {
		outcome := event.OutcomeFailed
		if errors.Is(loopErr, ErrCancelled) {
			outcome = event.OutcomeCancelled
		}
		fillRunInfo(info, a, res, string(outcome), start)
		r.emitFailed(a.emit, a.step, outcome, loopErr)
		r.afterRun(ctx, info, loopErr)
		if deleteSnapshot {
			_ = r.snapshots.Delete(ctx, a.runID)
		}
		return
	}
	if res.suspended {
		fillRunInfo(info, a, res, "suspended", start)
		r.afterRun(ctx, info, nil)
		return
	}
	draft := a.messages[a.historyLen:]
	if err := r.commitSession(ctx, a.key, a.runID, draft); err != nil {
		r.emitFailed(a.emit, a.step, event.OutcomeFailed, err)
		r.afterRun(ctx, info, err)
		if deleteSnapshot {
			_ = r.snapshots.Delete(ctx, a.runID)
		}
		return
	}
	if r.memories != nil {
		if sess, err := r.sessions.Get(ctx, a.key); err == nil {
			_ = r.memories.EnqueueAutoExtract(ctx, sess)
		}
	}
	a.emit.sendFinal(&event.Event{
		Type:    event.TypeRunCompleted,
		Step:    a.step,
		Author:  r.agent.Name(),
		Outcome: res.outcome,
		Result: &event.RunResult{
			RunID:      a.runID,
			Answer:     res.answer,
			Steps:      a.step,
			ToolCalls:  res.toolCalls,
			Outcome:    res.outcome,
			Usage:      res.usage,
			DurationMS: time.Since(start).Milliseconds(),
		},
	})
	fillRunInfo(info, a, res, string(res.outcome), start)
	r.afterRun(ctx, info, nil)
	if deleteSnapshot {
		_ = r.snapshots.Delete(ctx, a.runID)
	}
}

func fillRunInfo(info *plugin.RunInfo, a *loopArgs, res loopResult, outcome string, start time.Time) {
	if info == nil {
		return
	}
	info.Outcome = outcome
	info.Steps = a.step
	info.ToolCalls = res.toolCalls
	info.Usage = res.usage
	info.Duration = time.Since(start)
}

func (r *Runner) emitFailed(emit *emitter, step int, outcome event.Outcome, err error) {
	emit.sendFinal(&event.Event{
		Type:    event.TypeRunFailed,
		Step:    step,
		Author:  r.agent.Name(),
		Outcome: outcome,
		Error:   err.Error(),
	})
}

func (r *Runner) commitSession(ctx context.Context, key session.Key, runID string, draft []schema.Message) error {
	if len(draft) == 0 {
		return nil
	}
	now := time.Now()
	events := make([]*event.Event, 0, len(draft))
	for i := range draft {
		msg := draft[i]
		if len(msg.ToolCalls) > 0 {
			msg.ToolCalls = append([]schema.ToolCall(nil), msg.ToolCalls...)
		}
		events = append(events, &event.Event{
			Type:      event.TypeMessage,
			RunID:     runID,
			SessionID: key.SessionID,
			Author:    r.agent.Name(),
			Timestamp: now,
			Message:   &msg,
		})
	}
	return r.sessions.Append(ctx, key, events...)
}

func hookRunContext(ctx context.Context, info *plugin.RunInfo) context.Context {
	if info == nil {
		return ctx
	}
	return agent.WithRunInfo(ctx, agent.RunInfo{
		RunID:     info.RunID,
		AppName:   info.AppName,
		SessionID: info.SessionID,
		UserID:    info.UserID,
		Metadata:  info.Metadata,
	})
}

// runHook 执行单个钩子并把 panic 转为 error，避免业务钩子异常拖垮整个运行。
func runHook(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("插件钩子 panic: %v", r)
		}
	}()
	return fn()
}

func (r *Runner) beforeRun(ctx context.Context, info *plugin.RunInfo) error {
	ctx = hookRunContext(ctx, info)
	for _, h := range r.hooks {
		if h.BeforeRun == nil {
			continue
		}
		hook := h
		if err := runHook(func() error { return hook.BeforeRun(ctx, info) }); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) afterRun(ctx context.Context, info *plugin.RunInfo, err error) {
	ctx = hookRunContext(ctx, info)
	for _, h := range r.hooks {
		if h.AfterRun == nil {
			continue
		}
		hook := h
		_ = runHook(func() error {
			hook.AfterRun(ctx, info, err)
			return nil
		})
	}
}

func (r *Runner) beforeModel(ctx context.Context, a *loopArgs, req *model.Request) error {
	info := &plugin.ModelInfo{RunID: a.runID, Step: a.step, Request: req}
	for _, h := range r.hooks {
		if h.BeforeModel == nil {
			continue
		}
		hook := h
		if err := runHook(func() error { return hook.BeforeModel(ctx, info) }); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) afterModel(ctx context.Context, a *loopArgs, req *model.Request, resp *model.Response, err error, duration, ttft time.Duration) {
	info := &plugin.ModelInfo{
		RunID:            a.runID,
		Step:             a.step,
		Request:          req,
		Duration:         duration,
		TimeToFirstToken: ttft,
	}
	for _, h := range r.hooks {
		if h.AfterModel == nil {
			continue
		}
		hook := h
		_ = runHook(func() error {
			hook.AfterModel(ctx, info, resp, err)
			return nil
		})
	}
}

func (r *Runner) beforeTool(ctx context.Context, a *loopArgs, tc schema.ToolCall, decl *tool.Declaration) (*plugin.BeforeToolResult, error) {
	info := &plugin.ToolInfo{RunID: a.runID, Step: a.step, Call: tc, Declaration: decl}
	for _, h := range r.hooks {
		if h.BeforeTool == nil {
			continue
		}
		hook := h
		var res *plugin.BeforeToolResult
		err := runHook(func() error {
			var hookErr error
			res, hookErr = hook.BeforeTool(ctx, info)
			return hookErr
		})
		if err != nil {
			return nil, err
		}
		if res != nil && (res.CustomResult != nil || res.ModifiedArguments != "") {
			return res, nil
		}
	}
	return nil, nil
}

func (r *Runner) afterTool(ctx context.Context, a *loopArgs, tc schema.ToolCall, decl *tool.Declaration, res *schema.ToolResult, execErr error, duration time.Duration) *schema.ToolResult {
	info := &plugin.ToolInfo{RunID: a.runID, Step: a.step, Call: tc, Declaration: decl, Duration: duration}
	for _, h := range r.hooks {
		if h.AfterTool == nil {
			continue
		}
		hook := h
		var out *plugin.AfterToolResult
		err := runHook(func() error {
			var hookErr error
			out, hookErr = hook.AfterTool(ctx, info, res, execErr)
			return hookErr
		})
		if err != nil {
			if res == nil {
				res = &schema.ToolResult{}
			}
			res.IsError = true
			res.Content = "工具后置钩子错误: " + err.Error()
			continue
		}
		if out != nil && out.OverrideResult != nil {
			res = out.OverrideResult
		}
	}
	return res
}
