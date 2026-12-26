package model_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
)

type stubChatModel struct {
	err     error
	content string
	calls   int
}

func (s *stubChatModel) Generate(_ context.Context, _ model.Request) (model.Response, error) {
	s.calls++
	if s.err != nil {
		return model.Response{}, s.err
	}
	return model.Response{Message: schema.AssistantMessage(s.content)}, nil
}

func (s *stubChatModel) Stream(_ context.Context, _ model.Request) (model.StreamReader, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return &stubStream{content: s.content}, nil
}

type stubStream struct {
	content string
	sent    bool
}

func (s *stubStream) Recv() (*model.Chunk, error) {
	if s.sent {
		return nil, errors.New("EOF")
	}
	s.sent = true
	return &model.Chunk{Content: s.content, FinishReason: "stop"}, nil
}

func (s *stubStream) Close() error { return nil }

func TestFallbackModelGenerate(t *testing.T) {
	primary := &stubChatModel{err: &model.APIError{StatusCode: 503, Message: "down", Retryable: true}}
	backup := &stubChatModel{content: "from-backup"}
	fb := model.NewFallback(primary, nil, backup)

	resp, err := fb.Generate(context.Background(), model.Request{Messages: []schema.Message{schema.UserMessage("q")}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != "from-backup" {
		t.Fatalf("content = %q", resp.Message.Content)
	}
	if primary.calls != 1 || backup.calls != 1 {
		t.Fatalf("calls primary=%d backup=%d", primary.calls, backup.calls)
	}
}

func TestFallbackModelStream(t *testing.T) {
	primary := &stubChatModel{err: errors.New("primary failed")}
	backup := &stubChatModel{content: "stream-backup"}
	fb := model.NewFallback(primary, backup)
	stream, err := fb.Stream(context.Background(), model.Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	chunk, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if chunk.Content != "stream-backup" {
		t.Fatalf("content = %q", chunk.Content)
	}
}

type errOnRecvModel struct {
	firstContent string
	recvErr      error
	calls        int
}

func (m *errOnRecvModel) Generate(context.Context, model.Request) (model.Response, error) {
	m.calls++
	return model.Response{}, m.recvErr
}

func (m *errOnRecvModel) Stream(context.Context, model.Request) (model.StreamReader, error) {
	m.calls++
	return &errOnRecvStream{content: m.firstContent, err: m.recvErr}, nil
}

type errOnRecvStream struct {
	content string
	sent    bool
	err     error
}

func (s *errOnRecvStream) Recv() (*model.Chunk, error) {
	if s.content != "" && !s.sent {
		s.sent = true
		return &model.Chunk{Content: s.content}, nil
	}
	return nil, s.err
}

func (s *errOnRecvStream) Close() error { return nil }

func TestFallbackModelStreamFailsOverBeforeFirstChunk(t *testing.T) {
	primary := &errOnRecvModel{recvErr: errors.New("stream broken")}
	backup := &stubChatModel{content: "backup-content"}
	fb := model.NewFallback(primary, backup)
	stream, err := fb.Stream(context.Background(), model.Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	chunk, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if chunk.Content != "backup-content" {
		t.Fatalf("content = %q", chunk.Content)
	}
	if primary.calls != 1 || backup.calls != 1 {
		t.Fatalf("calls primary=%d backup=%d", primary.calls, backup.calls)
	}
}

func TestFallbackModelStreamDoesNotSwitchAfterFirstChunk(t *testing.T) {
	primary := &errOnRecvModel{firstContent: "partial", recvErr: errors.New("mid-stream broken")}
	backup := &stubChatModel{content: "backup-content"}
	fb := model.NewFallback(primary, backup)
	stream, err := fb.Stream(context.Background(), model.Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	chunk, err := stream.Recv()
	if err != nil || chunk.Content != "partial" {
		t.Fatalf("first chunk=%+v err=%v", chunk, err)
	}
	if _, err := stream.Recv(); err == nil {
		t.Fatal("expected mid-stream error")
	}
	if backup.calls != 0 {
		t.Fatalf("backup should not be called after first chunk, calls=%d", backup.calls)
	}
}

func TestFallbackModelAllFail(t *testing.T) {
	first := &stubChatModel{err: errors.New("first-fail")}
	second := &stubChatModel{err: errors.New("second-fail")}
	fb := model.NewFallback(first, second)
	_, err := fb.Generate(context.Background(), model.Request{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "first-fail") || !strings.Contains(err.Error(), "second-fail") {
		t.Fatalf("joined error = %v", err)
	}
	empty := model.NewFallback(nil)
	if _, err := empty.Generate(context.Background(), model.Request{}); err == nil {
		t.Fatal("expected error for empty fallback")
	}
}
