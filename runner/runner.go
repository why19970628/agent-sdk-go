// Package runner 提供 Agent 运行时：ReAct 循环、事件流、会话与审批恢复。
package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/approval"
	"github.com/why19970628/agent-sdk-go/artifact"
	"github.com/why19970628/agent-sdk-go/contextengine"
	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/memory"
	"github.com/why19970628/agent-sdk-go/planner"
	"github.com/why19970628/agent-sdk-go/plugin"
	"github.com/why19970628/agent-sdk-go/session"
	"github.com/why19970628/agent-sdk-go/skill"
	"github.com/why19970628/agent-sdk-go/tool"
)

var (
	// ErrCancelled 表示运行被 Cancel 或外部取消。
	ErrCancelled = errors.New("runner: run cancelled")
	// ErrInvalidRequest 表示请求参数不合法。
	ErrInvalidRequest = errors.New("runner: invalid request")
	// ErrRunActive 表示同一 run_id 已存在运行中的任务。
	ErrRunActive = errors.New("runner: run already active")
	// ErrSessionChanged 表示挂起期间会话历史发生变化，无法安全恢复。
	ErrSessionChanged = errors.New("runner: session history changed since suspension")
)

const (
	defaultMaxSteps          = 6
	defaultToolTimeout       = 60 * time.Second
	defaultRunTimeout        = 120 * time.Second
	defaultModelTimeout      = 60 * time.Second
	defaultMaxToolResultSize = 8000
	defaultMaxToolArgsBytes  = 16 * 1024
	defaultSnapshotTTL       = 24 * time.Hour
	defaultPreloadMemory     = 10
)

// Config 是 Runner 的运行预算与默认行为配置。
type Config struct {
	AppName            string
	MaxSteps           int
	ToolTimeout        time.Duration
	RunTimeout         time.Duration
	ModelTimeout       time.Duration
	MaxToolResultBytes int
	MaxToolArgsBytes   int
	SnapshotTTL        time.Duration
	PreloadMemory      int
	// FinalizationInstruction 非空时，达到最大推理轮次后追加一次不传工具的收尾调用，
	// 要求模型基于已有信息给出最终回答。
	FinalizationInstruction string
}

// WithDefaults 填充未设置的默认值。
func (c Config) WithDefaults() Config {
	if c.MaxSteps <= 0 {
		c.MaxSteps = defaultMaxSteps
	}
	if c.ToolTimeout <= 0 {
		c.ToolTimeout = defaultToolTimeout
	}
	if c.RunTimeout <= 0 {
		c.RunTimeout = defaultRunTimeout
	}
	if c.ModelTimeout <= 0 {
		c.ModelTimeout = defaultModelTimeout
	}
	if c.MaxToolResultBytes <= 0 {
		c.MaxToolResultBytes = defaultMaxToolResultSize
	}
	if c.MaxToolArgsBytes <= 0 {
		c.MaxToolArgsBytes = defaultMaxToolArgsBytes
	}
	if c.SnapshotTTL <= 0 {
		c.SnapshotTTL = defaultSnapshotTTL
	}
	if c.PreloadMemory == 0 {
		c.PreloadMemory = defaultPreloadMemory
	} else if c.PreloadMemory < 0 {
		c.PreloadMemory = 0
	}
	return c
}

// RunRequest 是一次运行的输入。
type RunRequest struct {
	RunID     string
	SessionID string
	UserID    string
	Query     string
	// Metadata 是业务自定义上下文，会注入工具/策略/钩子的运行信息并随挂起快照保存。
	Metadata map[string]string
	// SkillLoads 声明本次运行开始前预加载的技能，需要同时通过 WithSkills 配置技能库。
	SkillLoads []skill.LoadRequest
}

type skillRunOptions struct {
	loadMode            skill.LoadMode
	maxLoaded           int
	maxOverview         int
	loadedInToolResults bool
}

type activeRun struct {
	cancel context.CancelCauseFunc
}

// Runner 驱动 Agent 运行并管理会话、审批、记忆等能力。
type Runner struct {
	cfg       Config
	agent     agent.Agent
	sessions  session.Service
	memories  memory.Service
	artifacts artifact.Service
	policy    approval.Policy
	snapshots approval.SnapshotStore
	ctxEngine *contextengine.Engine
	skills    skill.Repository
	skillOpts skillRunOptions
	planner   planner.Planner
	hooks     []plugin.Hooks
	plugins   []plugin.Plugin
	toolSets  []tool.ToolSet
	registry  *tool.Registry

	mu     sync.Mutex
	active map[string]*activeRun
	wg     sync.WaitGroup
}

// Option 配置 Runner。
type Option func(*Runner)

// WithConfig 设置运行配置。
func WithConfig(cfg Config) Option {
	return func(r *Runner) { r.cfg = cfg }
}

// WithAgent 设置要运行的 Agent。
func WithAgent(a agent.Agent) Option {
	return func(r *Runner) { r.agent = a }
}

// WithSessionService 设置会话存储。
func WithSessionService(s session.Service) Option {
	return func(r *Runner) {
		if s != nil {
			r.sessions = s
		}
	}
}

// WithMemoryService 设置长期记忆服务。
func WithMemoryService(m memory.Service) Option {
	return func(r *Runner) { r.memories = m }
}

// WithArtifactService 设置产物服务，供工具按需使用。
func WithArtifactService(a artifact.Service) Option {
	return func(r *Runner) { r.artifacts = a }
}

// WithApprovalPolicy 设置工具审批策略。
func WithApprovalPolicy(p approval.Policy) Option {
	return func(r *Runner) {
		if p != nil {
			r.policy = p
		}
	}
}

// WithSnapshotStore 设置挂起运行快照存储。
func WithSnapshotStore(s approval.SnapshotStore) Option {
	return func(r *Runner) {
		if s != nil {
			r.snapshots = s
		}
	}
}

// WithContextEngine 设置上下文引擎。
func WithContextEngine(e *contextengine.Engine) Option {
	return func(r *Runner) { r.ctxEngine = e }
}

// WithSkills 设置技能库，自动注入技能索引并注册 load_skill 工具。
func WithSkills(repo skill.Repository) Option {
	return func(r *Runner) { r.skills = repo }
}

// WithSkillLoadMode 设置已加载技能正文的保留时长：once / turn（默认）/ session。
func WithSkillLoadMode(mode string) Option {
	return func(r *Runner) { r.skillOpts.loadMode = skill.NormalizeLoadMode(mode) }
}

// WithMaxLoadedSkills 设置同时保留的已加载技能数量上限；<=0 表示不限制。
func WithMaxLoadedSkills(max int) Option {
	return func(r *Runner) { r.skillOpts.maxLoaded = max }
}

// WithMaxOverviewSkills 设置技能索引中带描述展示的最大数量；超出后仅列出名称。
func WithMaxOverviewSkills(max int) Option {
	return func(r *Runner) { r.skillOpts.maxOverview = max }
}

// WithSkillsLoadedContentInToolResults 开启后技能正文直接材料化到 load_skill 工具结果中，
// 保持 system prompt 稳定以利于缓存；历史中缺失对应工具结果时回退为 system 消息。
func WithSkillsLoadedContentInToolResults(enable bool) Option {
	return func(r *Runner) { r.skillOpts.loadedInToolResults = enable }
}

// WithHooks 追加生命周期钩子。
func WithHooks(h plugin.Hooks) Option {
	return func(r *Runner) { r.hooks = append(r.hooks, h) }
}

// WithPreloadMemory 设置每轮预加载的记忆条数；传负数表示关闭预加载。
func WithPreloadMemory(topK int) Option {
	return func(r *Runner) { r.cfg.PreloadMemory = topK }
}

// WithPlanner 设置规划器。
func WithPlanner(p planner.Planner) Option {
	return func(r *Runner) { r.planner = p }
}

// WithPlugin 注册具名插件。
func WithPlugin(p plugin.Plugin) Option {
	return func(r *Runner) {
		if p != nil {
			r.plugins = append(r.plugins, p)
		}
	}
}

// WithToolSets 注册静态工具集。
func WithToolSets(sets ...tool.ToolSet) Option {
	return func(r *Runner) {
		for _, set := range sets {
			if set != nil {
				r.toolSets = append(r.toolSets, set)
			}
		}
	}
}

// New 创建 Runner。
func New(opts ...Option) (*Runner, error) {
	r := &Runner{
		cfg:       Config{}.WithDefaults(),
		policy:    approval.DefaultPolicy{},
		snapshots: approval.NewMemorySnapshotStore(),
		sessions:  session.NewMemoryService(),
		registry:  tool.NewRegistry(),
		active:    make(map[string]*activeRun),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	r.cfg = r.cfg.WithDefaults()
	if r.skillOpts.loadMode == "" {
		r.skillOpts.loadMode = skill.DefaultLoadMode
	}
	if r.agent == nil || r.agent.Model() == nil {
		return nil, errors.New("runner: 必须通过 WithAgent 设置带模型的 Agent")
	}
	if r.policy == nil {
		r.policy = approval.DefaultPolicy{}
	}
	if r.ctxEngine == nil {
		r.ctxEngine = contextengine.NewEngine()
	}
	if err := r.registry.Register(r.agent.Tools()...); err != nil {
		return nil, err
	}
	if r.skills != nil {
		tool := skill.NewLoadTool(r.skills,
			skill.WithAgentName(r.agent.Name()),
			skill.WithMaterializeInToolResult(r.skillOpts.loadedInToolResults),
		)
		if err := r.registry.Register(tool); err != nil {
			return nil, err
		}
	}
	for _, set := range r.toolSets {
		if err := r.registry.RegisterSet(context.Background(), set); err != nil {
			return nil, err
		}
	}
	for _, p := range r.plugins {
		reg := plugin.NewRegistry()
		p.Register(reg)
		r.hooks = append(r.hooks, reg.Hooks()...)
	}
	return r, nil
}

// Registry 返回工具注册表，便于业务查询已注册工具。
func (r *Runner) Registry() *tool.Registry { return r.registry }

// Run 启动一次新的运行，返回事件流。调用方需消费事件直到 channel 关闭。
func (r *Runner) Run(ctx context.Context, req RunRequest) (<-chan *event.Event, error) {
	if strings.TrimSpace(req.SessionID) == "" {
		return nil, fmt.Errorf("%w: session_id 不能为空", ErrInvalidRequest)
	}
	if strings.TrimSpace(req.Query) == "" {
		return nil, fmt.Errorf("%w: query 不能为空", ErrInvalidRequest)
	}
	runID := strings.TrimSpace(req.RunID)
	if runID == "" {
		runID = newID("run")
	}
	runCtx, cancel := context.WithCancelCause(ctx)
	if err := r.registerActive(runID, cancel); err != nil {
		cancel(nil)
		return nil, err
	}
	ch := make(chan *event.Event, 32)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer close(ch)
		defer r.unregisterActive(runID)
		defer cancel(nil)
		r.execRun(runCtx, runID, req, ch)
	}()
	return ch, nil
}

// Resume 恢复一次因等待人工确认而挂起的运行。
func (r *Runner) Resume(ctx context.Context, req approval.ResumeRequest) (<-chan *event.Event, error) {
	if strings.TrimSpace(req.RunID) == "" {
		return nil, fmt.Errorf("%w: run_id 不能为空", ErrInvalidRequest)
	}
	snap, err := r.snapshots.Load(ctx, req.RunID)
	if err != nil {
		return nil, err
	}
	if !snap.ExpireAt.IsZero() && time.Now().After(snap.ExpireAt) {
		_ = r.snapshots.Delete(ctx, req.RunID)
		return nil, approval.ErrSnapshotNotFound
	}
	if req.UserID != "" && req.UserID != snap.UserID {
		return nil, approval.ErrSnapshotMismatch
	}
	if req.SessionID != "" && req.SessionID != snap.SessionID {
		return nil, approval.ErrSnapshotMismatch
	}
	appName := r.cfg.AppName
	if snap.AppName != "" {
		appName = snap.AppName
	}
	sess, err := r.sessions.GetOrCreate(ctx, session.Key{AppName: appName, UserID: snap.UserID, SessionID: snap.SessionID})
	if err != nil {
		return nil, err
	}
	if len(sess.Messages()) != snap.HistoryLen {
		return nil, ErrSessionChanged
	}
	decisions := make(map[string]approval.ResumeDecision, len(req.Decisions))
	for _, d := range req.Decisions {
		if strings.TrimSpace(d.CallID) == "" {
			return nil, fmt.Errorf("%w: decision.call_id 不能为空", ErrInvalidRequest)
		}
		switch d.Action {
		case approval.ActionAllow, approval.ActionReject, approval.ActionAlwaysAllow:
		default:
			return nil, fmt.Errorf("%w: 未知审批动作 %q", ErrInvalidRequest, d.Action)
		}
		decisions[d.CallID] = d
	}
	for _, target := range snap.Targets {
		if _, ok := decisions[target.CallID]; !ok {
			return nil, fmt.Errorf("%w: 缺少 call_id=%s 的审批决定", ErrInvalidRequest, target.CallID)
		}
	}
	runCtx, cancel := context.WithCancelCause(ctx)
	if err := r.registerActive(req.RunID, cancel); err != nil {
		cancel(nil)
		return nil, err
	}
	ch := make(chan *event.Event, 32)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer close(ch)
		defer r.unregisterActive(req.RunID)
		defer cancel(nil)
		r.execResume(runCtx, snap, decisions, ch)
	}()
	return ch, nil
}

// Discard 丢弃一个挂起运行的快照（例如用户放弃审批或审批超时清理）。
func (r *Runner) Discard(ctx context.Context, runID string) error {
	if strings.TrimSpace(runID) == "" {
		return fmt.Errorf("%w: run_id 不能为空", ErrInvalidRequest)
	}
	r.mu.Lock()
	_, active := r.active[runID]
	r.mu.Unlock()
	if active {
		return fmt.Errorf("%w: %s", ErrRunActive, runID)
	}
	return r.snapshots.Delete(ctx, runID)
}

// Cancel 取消指定 run。返回 false 表示未找到活跃运行。
func (r *Runner) Cancel(runID string) bool {
	r.mu.Lock()
	active, ok := r.active[runID]
	r.mu.Unlock()
	if !ok {
		return false
	}
	active.cancel(ErrCancelled)
	return true
}

// Close 取消仍在进行的运行、等待其收尾，并关闭实现 Closer 的插件。
func (r *Runner) Close() error {
	r.mu.Lock()
	for _, active := range r.active {
		active.cancel(ErrCancelled)
	}
	r.mu.Unlock()
	var closeErr error
	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		closeErr = errors.New("runner: close timeout waiting for active runs")
	}
	for _, p := range r.plugins {
		closer, ok := p.(plugin.Closer)
		if !ok {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := closer.Close(ctx); err != nil && closeErr == nil {
			closeErr = err
		}
		cancel()
	}
	return closeErr
}

func (r *Runner) registerActive(runID string, cancel context.CancelCauseFunc) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.active[runID]; exists {
		return fmt.Errorf("%w: %s", ErrRunActive, runID)
	}
	r.active[runID] = &activeRun{cancel: cancel}
	return nil
}

func (r *Runner) unregisterActive(runID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active, runID)
}

func newID(prefix string) string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(buf)
}
