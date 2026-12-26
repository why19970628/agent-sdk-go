package skill

import (
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	// StateKeyLoadedPrefix 是已加载技能标记的状态键前缀。
	StateKeyLoadedPrefix = "skill.loaded/"
	// StateKeyDocsPrefix 是技能文档选择的状态键前缀。
	StateKeyDocsPrefix = "skill.docs/"
	stateScopeDelim    = "/"
)

// LoadMode 控制已加载技能正文在上下文中的保留时长。
type LoadMode string

const (
	// LoadModeOnce 只在下一次模型请求注入，随后从会话状态移除。
	LoadModeOnce LoadMode = "once"
	// LoadModeTurn 在本次运行（invocation）内有效，下一次运行开始时清除。
	LoadModeTurn LoadMode = "turn"
	// LoadModeSession 跨运行保留，直到主动清除或会话过期。
	LoadModeSession LoadMode = "session"
	// DefaultLoadMode 默认按运行周期保留。
	DefaultLoadMode = LoadModeTurn
)

// NormalizeLoadMode 归一化加载模式，未知值回退为默认 turn。
func NormalizeLoadMode(mode string) LoadMode {
	switch LoadMode(strings.ToLower(strings.TrimSpace(mode))) {
	case LoadModeOnce:
		return LoadModeOnce
	case LoadModeTurn:
		return LoadModeTurn
	case LoadModeSession:
		return LoadModeSession
	default:
		return DefaultLoadMode
	}
}

func escapeScopeSegment(value string) string {
	if strings.Contains(value, stateScopeDelim) {
		return url.PathEscape(value)
	}
	return value
}

// LoadedKey 返回指定 Agent 下某技能的已加载标记键。
func LoadedKey(agentName, skillName string) string {
	skillName = strings.TrimSpace(skillName)
	if strings.TrimSpace(agentName) == "" {
		return StateKeyLoadedPrefix + skillName
	}
	return StateKeyLoadedPrefix + escapeScopeSegment(strings.TrimSpace(agentName)) + stateScopeDelim + skillName
}

// DocsKey 返回指定 Agent 下某技能的文档选择键。
func DocsKey(agentName, skillName string) string {
	skillName = strings.TrimSpace(skillName)
	if strings.TrimSpace(agentName) == "" {
		return StateKeyDocsPrefix + skillName
	}
	return StateKeyDocsPrefix + escapeScopeSegment(strings.TrimSpace(agentName)) + stateScopeDelim + skillName
}

// LoadedPrefix 返回指定 Agent 的已加载标记键前缀。
func LoadedPrefix(agentName string) string {
	if strings.TrimSpace(agentName) == "" {
		return StateKeyLoadedPrefix
	}
	return StateKeyLoadedPrefix + escapeScopeSegment(strings.TrimSpace(agentName)) + stateScopeDelim
}

// DocsPrefix 返回指定 Agent 的文档选择键前缀。
func DocsPrefix(agentName string) string {
	if strings.TrimSpace(agentName) == "" {
		return StateKeyDocsPrefix
	}
	return StateKeyDocsPrefix + escapeScopeSegment(strings.TrimSpace(agentName)) + stateScopeDelim
}

// LoadedEntry 描述一个已加载技能及其最近加载时间。
type LoadedEntry struct {
	Name     string
	LoadedAt time.Time
}

// ReadLoadedState 从会话状态读取已加载技能，按最近加载时间倒序排列。
func ReadLoadedState(state map[string]json.RawMessage, agentName string) []LoadedEntry {
	if len(state) == 0 {
		return nil
	}
	prefix := LoadedPrefix(agentName)
	out := make([]LoadedEntry, 0)
	for key, raw := range state {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		name := strings.TrimPrefix(key, prefix)
		if name == "" {
			continue
		}
		var at time.Time
		var str string
		if json.Unmarshal(raw, &str) == nil {
			if parsed, err := time.Parse(time.RFC3339Nano, str); err == nil {
				at = parsed
			}
		}
		out = append(out, LoadedEntry{Name: name, LoadedAt: at})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LoadedAt.Equal(out[j].LoadedAt) {
			return out[i].LoadedAt.After(out[j].LoadedAt)
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ReadDocsState 从会话状态读取某技能已选择的文档名。
func ReadDocsState(state map[string]json.RawMessage, agentName, skillName string) []string {
	if len(state) == 0 {
		return nil
	}
	raw, ok := state[DocsKey(agentName, skillName)]
	if !ok || len(raw) == 0 {
		return nil
	}
	var docs []string
	if err := json.Unmarshal(raw, &docs); err != nil {
		return nil
	}
	return docs
}

// LoadRequest 声明在运行开始前预加载的技能。
type LoadRequest struct {
	Name           string
	Docs           []string
	IncludeAllDocs bool
}
