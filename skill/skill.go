// Package skill 定义技能库抽象、本地文件系统实现与 load_skill 工具。
package skill

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const maxSkillBytes = 128 * 1024

// Meta 是技能元数据，会注入到 system prompt。
type Meta struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Doc 是技能的辅助文档。
type Doc struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Skill 是完整技能内容，包含 SKILL.md 正文与可选文档。
type Skill struct {
	Meta
	Content string
	Docs    []Doc
}

// Repository 是技能库接口。
type Repository interface {
	List(ctx context.Context) ([]Meta, error)
	Get(ctx context.Context, name string) (*Skill, error)
}

var (
	// ErrNotFound 表示技能不存在。
	ErrNotFound = errors.New("skill: not found")
	// ErrDocNotFound 表示技能文档不存在。
	ErrDocNotFound = errors.New("skill: doc not found")
)

// FSRepository 从目录加载 <dir>/<name>/SKILL.md。
type FSRepository struct {
	skills map[string]*Skill
	metas  []Meta
}

// NewFSRepository 加载并校验技能目录。
func NewFSRepository(dir string) (*FSRepository, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &FSRepository{skills: map[string]*Skill{}}, nil
		}
		return nil, fmt.Errorf("skill: 读取目录失败: %w", err)
	}
	repo := &FSRepository{skills: make(map[string]*Skill)}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		name := entry.Name()
		skillDir := filepath.Join(dir, name)
		file := filepath.Join(skillDir, "SKILL.md")
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("skill: 读取 %s 失败: %w", name, err)
		}
		if len(data) > maxSkillBytes {
			return nil, fmt.Errorf("skill: 技能文件过大: %s", name)
		}
		meta, content, err := parseSkillFile(string(data))
		if err != nil {
			return nil, fmt.Errorf("skill: 解析 %s 失败: %w", name, err)
		}
		if meta.Name != name {
			return nil, fmt.Errorf("skill: 技能名称与目录不一致: %s", name)
		}
		if strings.TrimSpace(meta.Description) == "" || strings.TrimSpace(content) == "" {
			return nil, fmt.Errorf("skill: 技能元数据不完整: %s", name)
		}
		if _, exists := repo.skills[name]; exists {
			return nil, fmt.Errorf("skill: 技能重名: %s", name)
		}
		docs, err := loadSkillDocs(skillDir)
		if err != nil {
			return nil, fmt.Errorf("skill: 加载技能 %s 文档失败: %w", name, err)
		}
		repo.skills[name] = &Skill{Meta: meta, Content: strings.TrimSpace(content), Docs: docs}
		repo.metas = append(repo.metas, meta)
	}
	sort.Slice(repo.metas, func(i, j int) bool { return repo.metas[i].Name < repo.metas[j].Name })
	return repo, nil
}

func parseSkillFile(text string) (Meta, string, error) {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return Meta{}, "", errors.New("缺少 YAML front matter")
	}
	rest := strings.TrimPrefix(normalized, "---\n")
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return Meta{}, "", errors.New("front matter 未闭合")
	}
	front := rest[:idx]
	content := rest[idx+4:]
	content = strings.TrimPrefix(content, "\n")
	var meta Meta
	for _, line := range strings.Split(front, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch strings.TrimSpace(key) {
		case "name":
			meta.Name = value
		case "description":
			meta.Description = value
		}
	}
	if meta.Name == "" || meta.Description == "" {
		return Meta{}, "", errors.New("front matter 缺少 name 或 description")
	}
	return meta, content, nil
}

// List 返回所有技能元数据。
func (r *FSRepository) List(_ context.Context) ([]Meta, error) {
	out := make([]Meta, len(r.metas))
	copy(out, r.metas)
	return out, nil
}

// Get 按名称读取技能内容，拒绝路径穿越。
func (r *FSRepository) Get(_ context.Context, name string) (*Skill, error) {
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "..") {
		return nil, fmt.Errorf("skill: 非法技能名: %q", name)
	}
	skill, ok := r.skills[name]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *skill
	if len(skill.Docs) > 0 {
		cp.Docs = append([]Doc(nil), skill.Docs...)
	}
	return &cp, nil
}

func loadSkillDocs(skillDir string) ([]Doc, error) {
	var docs []Doc
	err := filepath.WalkDir(skillDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == skillDir {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(skillDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "SKILL.md" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxSkillBytes {
			return fmt.Errorf("文档过大: %s", rel)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		docs = append(docs, Doc{Path: rel, Content: string(data)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].Path < docs[j].Path })
	return docs, nil
}
