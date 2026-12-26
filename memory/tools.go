package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/tool"
)

func userKeyFromContext(ctx context.Context, appName string) (Key, error) {
	info, ok := agent.RunInfoFromContext(ctx)
	if !ok || info.UserID == "" {
		return Key{}, errors.New("memory: 上下文中缺少用户身份")
	}
	if appName == "" {
		appName = info.AppName
	}
	return Key{AppName: appName, UserID: info.UserID}, nil
}

type searchArgs struct {
	Query string `json:"query"`
	TopK  int    `json:"top_k,omitempty"`
}

type saveArgs struct {
	Content string   `json:"content"`
	Topics  []string `json:"topics,omitempty"`
}

// NewSearchTool 创建按用户身份检索长期记忆的工具，身份来自 context 中的 agent.RunInfo。
func NewSearchTool(svc Service, appName string) tool.Tool {
	return tool.NewFuncTool(
		"memory_search",
		"检索当前用户的长期记忆。",
		[]schema.ParamSpec{
			{Name: "query", Type: "string", Description: "检索关键词", Required: true},
			{Name: "top_k", Type: "integer", Description: "返回条数，默认 5"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			key, err := userKeyFromContext(ctx, appName)
			if err != nil {
				return "", err
			}
			var in searchArgs
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("memory_search: 参数解析失败: %w", err)
			}
			topK := in.TopK
			if topK <= 0 {
				topK = 5
			}
			items, err := svc.Search(ctx, key, in.Query, topK)
			if err != nil {
				return "", err
			}
			if len(items) == 0 {
				return "未找到相关记忆。", nil
			}
			lines := make([]string, 0, len(items))
			for _, item := range items {
				lines = append(lines, "- "+item.Content)
			}
			return strings.Join(lines, "\n"), nil
		},
	)
}

// NewSaveTool 创建保存当前用户长期记忆的工具，身份来自 context 中的 agent.RunInfo。
func NewSaveTool(svc Service, appName string) tool.Tool {
	return tool.NewFuncTool(
		"memory_save",
		"保存一条当前用户的长期记忆（偏好、车况等稳定事实）。",
		[]schema.ParamSpec{
			{Name: "content", Type: "string", Description: "记忆内容", Required: true},
			{Name: "topics", Type: "array", Description: "主题标签列表"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			key, err := userKeyFromContext(ctx, appName)
			if err != nil {
				return "", err
			}
			var in saveArgs
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("memory_save: 参数解析失败: %w", err)
			}
			if strings.TrimSpace(in.Content) == "" {
				return "", errors.New("memory_save: content 不能为空")
			}
			if err := svc.Add(ctx, key, in.Content, in.Topics...); err != nil {
				return "", err
			}
			return "已保存记忆。", nil
		},
	).WithRisk(tool.RiskLow)
}

// NewTools 返回 memory_search 与 memory_save 两个工具。
func NewTools(svc Service, appName string) []tool.Tool {
	if svc == nil {
		return nil
	}
	return []tool.Tool{NewSearchTool(svc, appName), NewSaveTool(svc, appName)}
}
