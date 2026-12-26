// Package memory 定义长期记忆抽象与内存实现。
package memory

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/why19970628/agent-sdk-go/session"
)

// Key 标识一个用户范围。
type Key struct {
	AppName string
	UserID  string
}

// Item 是一条记忆。
type Item struct {
	ID        string    `json:"id"`
	Content   string    `json:"content"`
	Topics    []string  `json:"topics,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Service 是长期记忆服务接口。业务可用 MySQL/Redis 实现。
type Service interface {
	Add(ctx context.Context, key Key, content string, topics ...string) error
	Search(ctx context.Context, key Key, query string, topK int) ([]Item, error)
	Preload(ctx context.Context, key Key, topK int) ([]Item, error)
	Clear(ctx context.Context, key Key) error
	// EnqueueAutoExtract 在会话结束后触发异步记忆抽取，默认实现可以为空操作。
	EnqueueAutoExtract(ctx context.Context, sess *session.Session) error
	Close() error
}

// MemoryService 是内存版记忆服务。
type MemoryService struct {
	mu     sync.Mutex
	items  map[string][]Item
	nextID int
}

// NewMemoryService 创建内存记忆服务。
func NewMemoryService() *MemoryService {
	return &MemoryService{items: make(map[string][]Item)}
}

func keyString(key Key) string {
	return key.AppName + "\x00" + key.UserID
}

// Add 添加一条记忆。
func (s *MemoryService) Add(_ context.Context, key Key, content string, topics ...string) error {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	k := keyString(key)
	s.items[k] = append(s.items[k], Item{
		ID:        fmt.Sprintf("mem-%d", s.nextID),
		Content:   content,
		Topics:    append([]string(nil), topics...),
		UpdatedAt: time.Now(),
	})
	return nil
}

// Search 按关键词做朴素的子串检索。
func (s *MemoryService) Search(_ context.Context, key Key, query string, topK int) ([]Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := s.items[keyString(key)]
	q := strings.ToLower(strings.TrimSpace(query))
	matched := make([]Item, 0)
	for _, item := range items {
		if q == "" || strings.Contains(strings.ToLower(item.Content), q) {
			matched = append(matched, item)
		}
	}
	// 返回最近的记忆。
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].UpdatedAt.After(matched[j].UpdatedAt) })
	if topK > 0 && len(matched) > topK {
		matched = matched[:topK]
	}
	return matched, nil
}

// Preload 返回最近的若干条记忆。
func (s *MemoryService) Preload(_ context.Context, key Key, topK int) ([]Item, error) {
	if topK <= 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items := append([]Item(nil), s.items[keyString(key)]...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].UpdatedAt.After(items[j].UpdatedAt) })
	if len(items) > topK {
		items = items[:topK]
	}
	return items, nil
}

// Clear 清空用户记忆。
func (s *MemoryService) Clear(_ context.Context, key Key) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, keyString(key))
	return nil
}

// EnqueueAutoExtract 内存实现无异步抽取。
func (s *MemoryService) EnqueueAutoExtract(_ context.Context, _ *session.Session) error {
	return nil
}

// Close 释放资源。
func (s *MemoryService) Close() error { return nil }
