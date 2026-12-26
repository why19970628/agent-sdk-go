package telemetry

import (
	"context"
	"strings"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/plugin"
	"github.com/why19970628/agent-sdk-go/schema"
)

// PluginOption 配置监控插件。
type PluginOption func(*Plugin)

// WithPluginName 设置插件名称。
func WithPluginName(name string) PluginOption {
	return func(p *Plugin) {
		if strings.TrimSpace(name) != "" {
			p.name = strings.TrimSpace(name)
		}
	}
}

// Plugin 将 Runner 生命周期钩子转换为 Recorder 监控记录。
type Plugin struct {
	name     string
	recorder Recorder
}

var _ plugin.Plugin = (*Plugin)(nil)
var _ plugin.Closer = (*Plugin)(nil)

// NewPlugin 创建监控插件；recorder 为 nil 时使用 NoopRecorder。
func NewPlugin(recorder Recorder, opts ...PluginOption) *Plugin {
	if recorder == nil {
		recorder = NoopRecorder{}
	}
	p := &Plugin{name: "telemetry", recorder: recorder}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Name 实现 plugin.Plugin。
func (p *Plugin) Name() string {
	if p == nil || p.name == "" {
		return "telemetry"
	}
	return p.name
}

// Register 实现 plugin.Plugin。
func (p *Plugin) Register(r *plugin.Registry) {
	if p == nil || p.recorder == nil || r == nil {
		return
	}
	r.AfterRun(func(ctx context.Context, info *plugin.RunInfo, err error) {
		if info == nil {
			return
		}
		record := RunRecord{
			RunID:     info.RunID,
			AppName:   info.AppName,
			SessionID: info.SessionID,
			UserID:    info.UserID,
			AgentName: info.AgentName,
			Outcome:   info.Outcome,
			Steps:     info.Steps,
			ToolCalls: info.ToolCalls,
			Duration:  info.Duration,
			Usage:     info.Usage,
			Err:       err,
		}
		if len(info.Metadata) > 0 {
			record.Metadata = make(map[string]string, len(info.Metadata))
			for k, v := range info.Metadata {
				record.Metadata[k] = v
			}
		}
		p.recorder.RecordRun(ctx, record)
	})
	r.AfterModel(func(ctx context.Context, info *plugin.ModelInfo, resp *model.Response, err error) {
		if info == nil {
			return
		}
		record := ModelRecord{
			RunID:            info.RunID,
			Step:             info.Step,
			Duration:         info.Duration,
			TimeToFirstToken: info.TimeToFirstToken,
			Err:              err,
		}
		if info.Request != nil {
			record.Model = info.Request.Model
		}
		if resp != nil {
			record.Usage = resp.Usage
			record.ToolCalls = len(resp.Message.ToolCalls)
		}
		p.recorder.RecordModel(ctx, record)
	})
	r.AfterTool(func(ctx context.Context, info *plugin.ToolInfo, res *schema.ToolResult, execErr error) (*plugin.AfterToolResult, error) {
		if info == nil {
			return nil, nil
		}
		record := ToolRecord{
			RunID:    info.RunID,
			Step:     info.Step,
			CallID:   info.Call.ID,
			ToolName: info.Call.Name,
			Duration: info.Duration,
			Err:      execErr,
		}
		if info.Declaration != nil {
			record.Risk = string(info.Declaration.Risk)
		}
		if res != nil && res.IsError {
			record.IsError = true
		}
		if execErr != nil {
			record.IsError = true
		}
		p.recorder.RecordTool(ctx, record)
		return nil, nil
	})
}

// Close 实现 plugin.Closer；若 recorder 支持 Closer 则一并关闭。
func (p *Plugin) Close(ctx context.Context) error {
	if p == nil || p.recorder == nil {
		return nil
	}
	if closer, ok := p.recorder.(Closer); ok {
		return closer.Close(ctx)
	}
	return nil
}
