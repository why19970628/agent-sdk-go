package session_test

import (
	"context"
	"errors"
	"testing"

	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/session"
)

func TestMemorySessionService(t *testing.T) {
	ctx := context.Background()
	svc := session.NewMemoryService()
	key := session.Key{AppName: "app", UserID: "u1", SessionID: "s1"}

	if _, err := svc.Get(ctx, key); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	sess, err := svc.GetOrCreate(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if sess.ID != "s1" || sess.AppName != "app" || sess.UserID != "u1" {
		t.Fatalf("unexpected session: %+v", sess)
	}
	if err := sess.SetState("stage", "collecting"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Save(ctx, sess); err != nil {
		t.Fatal(err)
	}
	msg := schema.UserMessage("hello")
	if err := svc.Append(ctx, key, &event.Event{
		Type:    event.TypeMessage,
		Message: &msg,
	}); err != nil {
		t.Fatal(err)
	}

	got, err := svc.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	var stage string
	if !got.GetState("stage", &stage) || stage != "collecting" {
		t.Fatalf("state not persisted: %+v", got.State)
	}
	msgs := got.Messages()
	if len(msgs) != 1 || msgs[0].Content != "hello" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
	got.ID = "mutated"
	got2, _ := svc.Get(ctx, key)
	if got2.ID != "s1" {
		t.Fatal("Get should return isolated clone")
	}

	list, err := svc.List(ctx, "app", "u1")
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, err=%v", list, err)
	}
	if list2, _ := svc.List(ctx, "app", "other"); len(list2) != 0 {
		t.Fatal("user filter failed")
	}
	if err := svc.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, key); !errors.Is(err, session.ErrNotFound) {
		t.Fatal("session should be deleted")
	}
}
