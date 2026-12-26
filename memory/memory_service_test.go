package memory_test

import (
	"context"
	"testing"

	"github.com/why19970628/agent-sdk-go/memory"
)

func TestMemoryService(t *testing.T) {
	ctx := context.Background()
	svc := memory.NewMemoryService()
	key := memory.Key{AppName: "app", UserID: "u1"}

	if err := svc.Add(ctx, key, "车主偏好：优先使用原厂配件", "parts"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Add(ctx, key, "车辆为比亚迪秦PLUS 2024款", "vehicle"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Add(ctx, key, "   ", "empty"); err != nil {
		t.Fatal(err)
	}

	preload, err := svc.Preload(ctx, key, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(preload) != 1 {
		t.Fatalf("preload len = %d, want 1", len(preload))
	}
	all, _ := svc.Preload(ctx, key, 10)
	if len(all) != 2 {
		t.Fatalf("all memories = %d, want 2", len(all))
	}
	found, err := svc.Search(ctx, key, "原厂", 5)
	if err != nil || len(found) != 1 {
		t.Fatalf("search = %+v, err=%v", found, err)
	}
	if err := svc.Clear(ctx, key); err != nil {
		t.Fatal(err)
	}
	if all, _ := svc.Preload(ctx, key, 10); len(all) != 0 {
		t.Fatalf("memories not cleared: %+v", all)
	}
	if err := svc.EnqueueAutoExtract(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}
}
