package skill

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// OverviewOptions 控制技能索引的渲染方式。
type OverviewOptions struct {
	// Max 是带描述展示的最大技能数；<=0 表示不限制。
	Max int
	// Query 用于按当前请求相关性排序并给出最相关技能提示。
	Query string
}

// FormatOverview 生成注入 system prompt 的技能索引。
func FormatOverview(metas []Meta) string {
	return BuildOverview(metas, OverviewOptions{})
}

// BuildOverview 按请求相关性排序并渲染技能索引，超出上限的只保留名称。
func BuildOverview(metas []Meta, opts OverviewOptions) string {
	if len(metas) == 0 {
		return ""
	}
	items := append([]Meta(nil), metas...)
	tokens := queryTokens(opts.Query)
	scores := make(map[string]int, len(items))
	for _, m := range items {
		scores[m.Name] = overviewScore(m, tokens)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if scores[items[i].Name] != scores[items[j].Name] {
			return scores[items[i].Name] > scores[items[j].Name]
		}
		return items[i].Name < items[j].Name
	})
	rendered, truncated := items, []Meta(nil)
	if opts.Max > 0 && len(items) > opts.Max {
		rendered, truncated = items[:opts.Max], items[opts.Max:]
	}

	var b strings.Builder
	if len(truncated) > 0 {
		fmt.Fprintf(&b, "可用技能（展示 %d/%d 个，其余仅列名称；命中时调用 load_skill 加载完整说明）：\n", len(rendered), len(items))
	} else {
		b.WriteString("可用技能（以下仅名称与描述，作为路由参考；命中时调用 load_skill 加载完整说明，不要凭描述猜测细节）：\n")
	}
	if len(tokens) > 0 && scores[items[0].Name] > 0 {
		fmt.Fprintf(&b, "根据当前请求最相关的技能：`%s`。若匹配任务类型，先调用 load_skill 加载后再执行领域工具。\n", items[0].Name)
	}
	for _, m := range rendered {
		fmt.Fprintf(&b, "- %s: %s\n", m.Name, m.Description)
	}
	if len(truncated) > 0 {
		names := make([]string, len(truncated))
		for i, m := range truncated {
			names[i] = m.Name
		}
		fmt.Fprintf(&b, "其余技能（仅名称，可按需加载）：%s\n", strings.Join(names, ", "))
	}
	return b.String()
}

// LoadedMarker 是已加载技能在提示词 / 工具结果中的块标记。
func LoadedMarker(name string) string {
	return "[Loaded] " + name
}

// FormatLoaded 渲染已加载技能正文与所选文档。
func FormatLoaded(s *Skill, docs []Doc) string {
	if s == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(LoadedMarker(s.Name))
	b.WriteString("\n")
	b.WriteString(s.Content)
	b.WriteString("\n")
	b.WriteString("Docs loaded: ")
	if len(docs) == 0 {
		b.WriteString("none\n")
		return b.String()
	}
	names := make([]string, len(docs))
	for i, d := range docs {
		names[i] = d.Path
	}
	b.WriteString(strings.Join(names, ", "))
	b.WriteString("\n")
	for _, d := range docs {
		b.WriteString("\n--- Doc: ")
		b.WriteString(d.Path)
		b.WriteString(" ---\n")
		b.WriteString(d.Content)
		b.WriteString("\n")
	}
	return b.String()
}

// SelectDocs 按名称选择技能文档；includeAll 为 true 时返回全部文档。
func SelectDocs(s *Skill, names []string, includeAll bool) ([]Doc, []string, error) {
	if s == nil {
		return nil, nil, nil
	}
	if includeAll {
		docs := append([]Doc(nil), s.Docs...)
		paths := make([]string, len(docs))
		for i, d := range docs {
			paths[i] = d.Path
		}
		return docs, paths, nil
	}
	if len(names) == 0 {
		return nil, nil, nil
	}
	byPath := make(map[string]Doc, len(s.Docs))
	for _, d := range s.Docs {
		byPath[d.Path] = d
	}
	docs := make([]Doc, 0, len(names))
	paths := make([]string, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, raw := range names {
		p := strings.TrimSpace(filepath.ToSlash(raw))
		p = strings.TrimPrefix(p, "./")
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		d, ok := byPath[p]
		if !ok {
			return nil, nil, fmt.Errorf("%w: %s (技能 %s)", ErrDocNotFound, p, s.Name)
		}
		seen[p] = struct{}{}
		docs = append(docs, d)
		paths = append(paths, p)
	}
	return docs, paths, nil
}

var overviewStopwords = map[string]struct{}{
	"the": {}, "and": {}, "for": {}, "with": {}, "from": {}, "into": {},
	"this": {}, "that": {}, "your": {}, "you": {}, "how": {}, "what": {},
	"please": {}, "can": {}, "help": {}, "use": {}, "using": {},
}

func overviewScore(meta Meta, tokens []string) int {
	if len(tokens) == 0 {
		return 0
	}
	name := strings.ToLower(meta.Name)
	text := strings.ToLower(meta.Name + " " + meta.Description)
	score := 0
	for _, token := range tokens {
		if strings.Contains(text, token) {
			score++
			if strings.Contains(name, token) {
				score++
			}
		}
	}
	return score
}

func queryTokens(query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	seen := make(map[string]struct{})
	out := make([]string, 0)
	add := func(token string) {
		if token == "" {
			return
		}
		if _, ok := overviewStopwords[token]; ok {
			return
		}
		if _, ok := seen[token]; ok {
			return
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	var word strings.Builder
	flushWord := func() {
		if word.Len() >= 2 {
			add(word.String())
		}
		word.Reset()
	}
	var cjk []rune
	flushCJK := func() {
		switch {
		case len(cjk) >= 2:
			for i := 0; i+1 < len(cjk); i++ {
				add(string(cjk[i : i+2]))
			}
		case len(cjk) == 1:
			add(string(cjk[0]))
		}
		cjk = cjk[:0]
	}
	for _, r := range q {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-':
			flushCJK()
			word.WriteRune(r)
		case unicode.Is(unicode.Han, r):
			flushWord()
			cjk = append(cjk, r)
		default:
			flushWord()
			flushCJK()
		}
	}
	flushWord()
	flushCJK()
	return out
}
