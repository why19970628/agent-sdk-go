package telemetry

import (
	"context"
	"sync"
	"time"
)

// RunStats 聚合运行级指标。
type RunStats struct {
	Total          int
	Completed      int
	MaxSteps       int
	Failed         int
	Cancelled      int
	Suspended      int
	TotalDuration  time.Duration
	TotalSteps     int
	TotalToolCalls int
	InputTokens    int64
	OutputTokens   int64
	TotalTokens    int64
}

// AvgDuration 返回平均运行耗时。
func (s RunStats) AvgDuration() time.Duration {
	if s.Total == 0 {
		return 0
	}
	return s.TotalDuration / time.Duration(s.Total)
}

// ModelStats 聚合模型调用指标。
type ModelStats struct {
	Calls         int
	Errors        int
	TotalDuration time.Duration
	TotalTTFT     time.Duration
	TTFTCount     int
	InputTokens   int64
	OutputTokens  int64
	TotalTokens   int64
}

// AvgDuration 返回平均模型调用耗时。
func (s ModelStats) AvgDuration() time.Duration {
	if s.Calls == 0 {
		return 0
	}
	return s.TotalDuration / time.Duration(s.Calls)
}

// AvgTTFT 返回平均首 token 耗时。
func (s ModelStats) AvgTTFT() time.Duration {
	if s.TTFTCount == 0 {
		return 0
	}
	return s.TotalTTFT / time.Duration(s.TTFTCount)
}

// ToolStats 聚合工具调用指标。
type ToolStats struct {
	Calls         int
	Errors        int
	TotalDuration time.Duration
}

// AvgDuration 返回平均工具调用耗时。
func (s ToolStats) AvgDuration() time.Duration {
	if s.Calls == 0 {
		return 0
	}
	return s.TotalDuration / time.Duration(s.Calls)
}

// Snapshot 是某一时刻的内存指标快照。
type Snapshot struct {
	Runs      RunStats
	Models    ModelStats
	Tools     map[string]ToolStats
	ToolTotal ToolStats
}

// InMemoryRecorder 线程安全地聚合监控指标，适合测试、单机观测与自定义导出。
type InMemoryRecorder struct {
	mu   sync.Mutex
	snap Snapshot
}

// NewInMemoryRecorder 创建内存监控记录器。
func NewInMemoryRecorder() *InMemoryRecorder {
	return &InMemoryRecorder{snap: Snapshot{Tools: make(map[string]ToolStats)}}
}

// RecordRun 实现 Recorder。
func (r *InMemoryRecorder) RecordRun(_ context.Context, record RunRecord) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := &r.snap.Runs
	s.Total++
	switch record.Outcome {
	case "completed":
		s.Completed++
	case "max_steps":
		s.MaxSteps++
	case "cancelled":
		s.Cancelled++
	case "suspended":
		s.Suspended++
	default:
		if record.Err != nil {
			s.Failed++
		}
	}
	s.TotalDuration += record.Duration
	s.TotalSteps += record.Steps
	s.TotalToolCalls += record.ToolCalls
	s.InputTokens += int64(record.Usage.PromptTokens)
	s.OutputTokens += int64(record.Usage.CompletionTokens)
	s.TotalTokens += int64(record.Usage.TotalTokens)
}

// RecordModel 实现 Recorder。
func (r *InMemoryRecorder) RecordModel(_ context.Context, record ModelRecord) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := &r.snap.Models
	s.Calls++
	if record.Err != nil {
		s.Errors++
	}
	s.TotalDuration += record.Duration
	if record.TimeToFirstToken > 0 {
		s.TotalTTFT += record.TimeToFirstToken
		s.TTFTCount++
	}
	s.InputTokens += int64(record.Usage.PromptTokens)
	s.OutputTokens += int64(record.Usage.CompletionTokens)
	s.TotalTokens += int64(record.Usage.TotalTokens)
}

// RecordTool 实现 Recorder。
func (r *InMemoryRecorder) RecordTool(_ context.Context, record ToolRecord) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.snap.Tools == nil {
		r.snap.Tools = make(map[string]ToolStats)
	}
	name := record.ToolName
	if name == "" {
		name = "unknown"
	}
	t := r.snap.Tools[name]
	t.Calls++
	if record.IsError || record.Err != nil {
		t.Errors++
	}
	t.TotalDuration += record.Duration
	r.snap.Tools[name] = t

	total := &r.snap.ToolTotal
	total.Calls++
	if record.IsError || record.Err != nil {
		total.Errors++
	}
	total.TotalDuration += record.Duration
}

// Snapshot 返回当前指标深拷贝。
func (r *InMemoryRecorder) Snapshot() Snapshot {
	if r == nil {
		return Snapshot{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.snap
	out.Tools = make(map[string]ToolStats, len(r.snap.Tools))
	for k, v := range r.snap.Tools {
		out.Tools[k] = v
	}
	return out
}

// Reset 清空已聚合指标。
func (r *InMemoryRecorder) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap = Snapshot{Tools: make(map[string]ToolStats)}
}
