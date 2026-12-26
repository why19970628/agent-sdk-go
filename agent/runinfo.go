package agent

import "context"

// RunInfo 是运行时注入 context 的身份与运行元信息。
// 工具、模型钩子、策略实现都应从这里读取 uid/session/run 信息，而不是从模型参数读取。
type RunInfo struct {
	RunID      string
	AppName    string
	SessionID  string
	UserID     string
	Step       int
	ToolCallID string
	// Metadata 承载业务自定义上下文（如租户、角色、渠道），由 RunRequest 透传并在恢复时保留。
	Metadata map[string]string
}

type runInfoKey struct{}

// WithRunInfo 把运行信息写入 context。
func WithRunInfo(ctx context.Context, info RunInfo) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, runInfoKey{}, info)
}

// RunInfoFromContext 读取运行信息。
func RunInfoFromContext(ctx context.Context) (RunInfo, bool) {
	if ctx == nil {
		return RunInfo{}, false
	}
	info, ok := ctx.Value(runInfoKey{}).(RunInfo)
	return info, ok
}
