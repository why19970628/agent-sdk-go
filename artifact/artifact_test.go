package artifact_test

import (
	"context"
	"errors"
	"testing"

	"github.com/why19970628/agent-sdk-go/artifact"
)

func TestMemoryArtifactService(t *testing.T) {
	ctx := context.Background()
	svc := artifact.NewMemoryService()
	info := artifact.SessionInfo{AppName: "app", UserID: "u1", SessionID: "s1"}

	v0, err := svc.Save(ctx, info, "report.md", []byte("v0"), "text/markdown")
	if err != nil || v0 != 0 {
		t.Fatalf("v0 = %d, err=%v", v0, err)
	}
	v1, err := svc.Save(ctx, info, "report.md", []byte("v1"), "text/markdown")
	if err != nil || v1 != 1 {
		t.Fatalf("v1 = %d, err=%v", v1, err)
	}

	latest, err := svc.Load(ctx, info, "report.md", nil)
	if err != nil || string(latest.Data) != "v1" || latest.Version != 1 {
		t.Fatalf("latest = %+v, err=%v", latest, err)
	}
	zero := 0
	first, err := svc.Load(ctx, info, "report.md", &zero)
	if err != nil || string(first.Data) != "v0" {
		t.Fatalf("first = %+v, err=%v", first, err)
	}
	missing := 5
	if _, err := svc.Load(ctx, info, "report.md", &missing); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}

	versions, _ := svc.ListVersions(ctx, info, "report.md")
	if len(versions) != 2 || versions[0] != 0 || versions[1] != 1 {
		t.Fatalf("versions = %+v", versions)
	}
	keys, _ := svc.ListKeys(ctx, info)
	if len(keys) != 1 || keys[0] != "report.md" {
		t.Fatalf("keys = %+v", keys)
	}
	if err := svc.Delete(ctx, info, "report.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Load(ctx, info, "report.md", nil); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatal("artifact should be deleted")
	}
}
