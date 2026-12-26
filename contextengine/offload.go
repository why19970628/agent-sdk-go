package contextengine

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/tool"
)

// MemoryOffloadStore 是内存版超长内容存储。
type MemoryOffloadStore struct {
	mu     sync.Mutex
	items  map[string]string
	nextID int
}

// NewMemoryOffloadStore 创建内存版卸载存储。
func NewMemoryOffloadStore() *MemoryOffloadStore {
	return &MemoryOffloadStore{items: make(map[string]string)}
}

// Save 保存内容并返回 key。
func (s *MemoryOffloadStore) Save(_ context.Context, content string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	key := fmt.Sprintf("offload-%d", s.nextID)
	s.items[key] = content
	return key, nil
}

// Load 按 Unicode 字符分页读取。
func (s *MemoryOffloadStore) Load(_ context.Context, key string, offset, limit int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	content, ok := s.items[key]
	if !ok {
		return "", fmt.Errorf("offload: key 不存在: %s", key)
	}
	runes := []rune(content)
	if offset < 0 {
		offset = 0
	}
	if offset >= len(runes) {
		return "", nil
	}
	if limit <= 0 {
		limit = 2000
	}
	end := offset + limit
	if end > len(runes) {
		end = len(runes)
	}
	return string(runes[offset:end]), nil
}

type loadStorageArgs struct {
	Key    string `json:"key"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// NewLoadStorageTool 创建分页读取卸载内容的工具。
func NewLoadStorageTool(store OffloadStore) tool.Tool {
	return tool.NewFuncTool(
		"load_storage",
		"按 key 分页读取之前被卸载的工具结果内容。",
		[]schema.ParamSpec{
			{Name: "key", Type: "string", Description: "卸载内容 key", Required: true},
			{Name: "offset", Type: "integer", Description: "起始字符偏移，默认 0"},
			{Name: "limit", Type: "integer", Description: "读取字符数，默认 2000"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			var in loadStorageArgs
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("load_storage: 参数解析失败: %w", err)
			}
			return store.Load(ctx, in.Key, in.Offset, in.Limit)
		},
	)
}
