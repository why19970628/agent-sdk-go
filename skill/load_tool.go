package skill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/tool"
)

// LoadToolOption 配置 load_skill 工具。
type LoadToolOption func(*loadToolOptions)

type loadToolOptions struct {
	agentName   string
	materialize bool
}

// WithAgentName 设置技能状态作用域的 Agent 名称。
func WithAgentName(agentName string) LoadToolOption {
	return func(o *loadToolOptions) { o.agentName = strings.TrimSpace(agentName) }
}

// WithMaterializeInToolResult 控制是否直接在当前工具结果中返回技能正文与文档；
// 关闭时工具只返回加载确认，正文在后续请求中注入 system prompt。
func WithMaterializeInToolResult(enable bool) LoadToolOption {
	return func(o *loadToolOptions) { o.materialize = enable }
}

// LoadTool 按需加载技能并声明会话状态变更。
type LoadTool struct {
	repo Repository
	opts loadToolOptions
}

var _ tool.InvokableTool = (*LoadTool)(nil)
var _ tool.StateDeltaProvider = (*LoadTool)(nil)

// NewLoadTool 创建按需加载技能的工具。
func NewLoadTool(repo Repository, opts ...LoadToolOption) tool.Tool {
	options := loadToolOptions{}
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	return &LoadTool{repo: repo, opts: options}
}

// Declaration 返回 load_skill 工具声明。
func (t *LoadTool) Declaration() *tool.Declaration {
	return &tool.Declaration{
		Name:        "load_skill",
		Description: "加载技能完整说明与所选文档。优先先加载 SKILL.md，再按需加载必要文档，避免一次加载过多。",
		InputSchema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "name": {"type": "string", "description": "技能名称"},
    "docs": {"type": "array", "items": {"type": "string"}, "description": "可选，要加载的文档路径，尽量少选"},
    "include_all_docs": {"type": "boolean", "description": "可选，是否加载全部文档（谨慎使用）"}
  },
  "required": ["name"]
}`),
		Risk: tool.RiskLow,
	}
}

type loadSkillArgs struct {
	Name           string   `json:"name"`
	Skill          string   `json:"skill"`
	Docs           []string `json:"docs"`
	IncludeAllDocs bool     `json:"include_all_docs"`
}

func parseLoadArgs(args json.RawMessage) (loadSkillArgs, error) {
	var in loadSkillArgs
	if len(args) == 0 {
		return in, nil
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return loadSkillArgs{}, fmt.Errorf("skill: 参数解析失败: %w", err)
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Skill = strings.TrimSpace(in.Skill)
	return in, nil
}

func (a loadSkillArgs) skillName() string {
	if a.Name != "" {
		return a.Name
	}
	return a.Skill
}

// Invoke 校验技能与文档并返回加载结果。
func (t *LoadTool) Invoke(ctx context.Context, args json.RawMessage) (*schema.ToolResult, error) {
	in, err := parseLoadArgs(args)
	if err != nil {
		return nil, err
	}
	name := in.skillName()
	if name == "" {
		return nil, errors.New("skill: name 不能为空")
	}
	if t.repo == nil {
		return nil, errors.New("skill: 未配置技能库")
	}
	sk, err := t.repo.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	docs, docNames, err := SelectDocs(sk, in.Docs, in.IncludeAllDocs)
	if err != nil {
		return nil, err
	}
	if t.opts.materialize {
		return &schema.ToolResult{Content: FormatLoaded(sk, docs)}, nil
	}
	content := "loaded: " + sk.Name
	if len(docNames) > 0 {
		content += "\nDocs loaded: " + strings.Join(docNames, ", ")
	}
	return &schema.ToolResult{Content: content}, nil
}

// StateDelta 标记技能已加载并保存文档选择。
func (t *LoadTool) StateDelta(ctx context.Context, args json.RawMessage, result *schema.ToolResult) *tool.StateDelta {
	if result != nil && result.IsError {
		return nil
	}
	in, err := parseLoadArgs(args)
	if err != nil {
		return nil
	}
	name := in.skillName()
	if name == "" || t.repo == nil {
		return nil
	}
	sk, err := t.repo.Get(ctx, name)
	if err != nil {
		return nil
	}
	_, docNames, err := SelectDocs(sk, in.Docs, in.IncludeAllDocs)
	if err != nil {
		return nil
	}
	delta := &tool.StateDelta{Set: map[string]any{
		LoadedKey(t.opts.agentName, sk.Name): time.Now().UTC().Format(time.RFC3339Nano),
	}}
	if len(docNames) > 0 {
		delta.Set[DocsKey(t.opts.agentName, sk.Name)] = docNames
	} else {
		delta.Delete = append(delta.Delete, DocsKey(t.opts.agentName, sk.Name))
	}
	return delta
}
