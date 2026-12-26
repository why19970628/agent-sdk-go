// Package artifact 定义版本化产物存储接口与内存实现。
package artifact

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// SessionInfo 标识产物所属会话。
type SessionInfo struct {
	AppName   string
	UserID    string
	SessionID string
}

func (s SessionInfo) key() string {
	return s.AppName + "\x00" + s.UserID + "\x00" + s.SessionID
}

// Artifact 是一个带版本的产物文件。
type Artifact struct {
	Filename  string
	Version   int
	MimeType  string
	Data      []byte
	CreatedAt time.Time
}

// Service 是产物服务接口。
type Service interface {
	Save(ctx context.Context, info SessionInfo, filename string, data []byte, mimeType string) (int, error)
	Load(ctx context.Context, info SessionInfo, filename string, version *int) (*Artifact, error)
	ListKeys(ctx context.Context, info SessionInfo) ([]string, error)
	ListVersions(ctx context.Context, info SessionInfo, filename string) ([]int, error)
	Delete(ctx context.Context, info SessionInfo, filename string) error
}

// ErrNotFound 表示产物不存在。
var ErrNotFound = errors.New("artifact: not found")

// MemoryService 是内存版产物服务。
type MemoryService struct {
	mu    sync.Mutex
	items map[string]map[string][]*Artifact
}

// NewMemoryService 创建内存产物服务。
func NewMemoryService() *MemoryService {
	return &MemoryService{items: make(map[string]map[string][]*Artifact)}
}

// Save 保存一个新版本，首个版本号为 0。
func (s *MemoryService) Save(_ context.Context, info SessionInfo, filename string, data []byte, mimeType string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sk := info.key()
	if s.items[sk] == nil {
		s.items[sk] = make(map[string][]*Artifact)
	}
	versions := s.items[sk][filename]
	version := len(versions)
	s.items[sk][filename] = append(versions, &Artifact{
		Filename:  filename,
		Version:   version,
		MimeType:  mimeType,
		Data:      append([]byte(nil), data...),
		CreatedAt: time.Now(),
	})
	return version, nil
}

// Load 读取指定版本或最新版本。
func (s *MemoryService) Load(_ context.Context, info SessionInfo, filename string, version *int) (*Artifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := s.items[info.key()][filename]
	if len(versions) == 0 {
		return nil, ErrNotFound
	}
	idx := len(versions) - 1
	if version != nil {
		idx = *version
	}
	if idx < 0 || idx >= len(versions) {
		return nil, ErrNotFound
	}
	item := versions[idx]
	cp := *item
	cp.Data = append([]byte(nil), item.Data...)
	return &cp, nil
}

// ListKeys 返回所有文件名。
func (s *MemoryService) ListKeys(_ context.Context, info SessionInfo) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files := s.items[info.key()]
	keys := make([]string, 0, len(files))
	for name := range files {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	return keys, nil
}

// ListVersions 返回某个文件的所有版本。
func (s *MemoryService) ListVersions(_ context.Context, info SessionInfo, filename string) ([]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := s.items[info.key()][filename]
	out := make([]int, 0, len(versions))
	for _, v := range versions {
		out = append(out, v.Version)
	}
	return out, nil
}

// Delete 删除某个文件的全部版本。
func (s *MemoryService) Delete(_ context.Context, info SessionInfo, filename string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items[info.key()], filename)
	return nil
}
