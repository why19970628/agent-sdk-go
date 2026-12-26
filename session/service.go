package session

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/why19970628/agent-sdk-go/event"
)

// Service 是会话存储接口。业务可用 MySQL/Redis 实现。
type Service interface {
	Get(ctx context.Context, key Key) (*Session, error)
	GetOrCreate(ctx context.Context, key Key) (*Session, error)
	Append(ctx context.Context, key Key, events ...*event.Event) error
	Save(ctx context.Context, sess *Session) error
	List(ctx context.Context, appName, userID string) ([]*Session, error)
	Delete(ctx context.Context, key Key) error
}

// ErrNotFound 表示会话不存在。
var ErrNotFound = errors.New("session: not found")

// MemoryService 是内存版会话服务，适合测试与单进程使用。
type MemoryService struct {
	mu    sync.Mutex
	items map[string]*Session
}

// NewMemoryService 创建内存会话服务。
func NewMemoryService() *MemoryService {
	return &MemoryService{items: make(map[string]*Session)}
}

func sessionKey(key Key) string {
	return key.AppName + "\x00" + key.UserID + "\x00" + key.SessionID
}

func cloneEvent(ev *event.Event) *event.Event {
	if ev == nil {
		return nil
	}
	data, err := json.Marshal(ev)
	if err != nil {
		cp := *ev
		return &cp
	}
	var out event.Event
	if err := json.Unmarshal(data, &out); err != nil {
		cp := *ev
		return &cp
	}
	return &out
}

// Get 读取会话。
func (s *MemoryService) Get(_ context.Context, key Key) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.items[sessionKey(key)]
	if !ok {
		return nil, ErrNotFound
	}
	return sess.Clone(), nil
}

// GetOrCreate 读取或创建会话。
func (s *MemoryService) GetOrCreate(_ context.Context, key Key) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := sessionKey(key)
	sess, ok := s.items[k]
	if !ok {
		sess = New(key)
		s.items[k] = sess
	}
	return sess.Clone(), nil
}

// Append 追加事件，事件会被深拷贝后保存。
func (s *MemoryService) Append(_ context.Context, key Key, events ...*event.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := sessionKey(key)
	sess, ok := s.items[k]
	if !ok {
		sess = New(key)
		s.items[k] = sess
	}
	for _, ev := range events {
		if ev == nil {
			continue
		}
		sess.Events = append(sess.Events, cloneEvent(ev))
	}
	sess.UpdatedAt = time.Now()
	return nil
}

// Save 保存整个会话。
func (s *MemoryService) Save(_ context.Context, sess *Session) error {
	if sess == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := sessionKey(Key{AppName: sess.AppName, UserID: sess.UserID, SessionID: sess.ID})
	sess.UpdatedAt = time.Now()
	s.items[k] = sess.Clone()
	return nil
}

// List 按 appName/userID 过滤返回会话列表。
func (s *MemoryService) List(_ context.Context, appName, userID string) ([]*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Session, 0)
	for _, sess := range s.items {
		if appName != "" && sess.AppName != appName {
			continue
		}
		if userID != "" && sess.UserID != userID {
			continue
		}
		out = append(out, sess.Clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// Delete 删除会话。
func (s *MemoryService) Delete(_ context.Context, key Key) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, sessionKey(key))
	return nil
}
