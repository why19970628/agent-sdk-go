package skill_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/skill"
)

func writeSkill(t *testing.T, root, name, meta, content string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	text := "---\n" + meta + "\n---\n\n" + content
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFSRepositoryAndLoadTool(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "dtc-lookup", "name: dtc-lookup\ndescription: 故障码查询流程", "先调用 lookup_dtc，再结合召回。")
	writeSkill(t, dir, "repair-report", "name: repair-report\ndescription: 诊断报告模板", "报告需包含结论、依据、安全提示。")

	repo, err := skill.NewFSRepository(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	metas, err := repo.List(ctx)
	if err != nil || len(metas) != 2 {
		t.Fatalf("metas = %+v, err=%v", metas, err)
	}
	overview := skill.FormatOverview(metas)
	if !strings.Contains(overview, "dtc-lookup") || !strings.Contains(overview, "repair-report") {
		t.Fatalf("overview = %q", overview)
	}

	s, err := repo.Get(ctx, "dtc-lookup")
	if err != nil || !strings.Contains(s.Content, "lookup_dtc") {
		t.Fatalf("skill = %+v, err=%v", s, err)
	}
	if _, err := repo.Get(ctx, "../dtc-lookup"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := repo.Get(ctx, "unknown"); err == nil {
		t.Fatal("expected not found")
	}

	loadTool := skill.NewLoadTool(repo)
	inv := loadTool.(interface {
		Invoke(context.Context, json.RawMessage) (*schema.ToolResult, error)
	})
	res, err := inv.Invoke(ctx, json.RawMessage(`{"name":"repair-report"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "loaded: repair-report" {
		t.Fatalf("loaded content = %q", res.Content)
	}

	materialized := skill.NewLoadTool(repo, skill.WithMaterializeInToolResult(true))
	inv = materialized.(interface {
		Invoke(context.Context, json.RawMessage) (*schema.ToolResult, error)
	})
	res, err = inv.Invoke(ctx, json.RawMessage(`{"name":"repair-report"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "安全提示") || !strings.Contains(res.Content, "[Loaded] repair-report") {
		t.Fatalf("materialized content = %q", res.Content)
	}
}

func TestFSRepositoryDocsAndOverviewOptions(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", "name: alpha\ndescription: 通用报告模板", "alpha body")
	writeSkill(t, dir, "brake-check", "name: brake-check\ndescription: 刹车故障排查流程", "brake body")
	docDir := filepath.Join(dir, "brake-check", "references")
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docDir, "safety.md"), []byte("安全注意内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo, err := skill.NewFSRepository(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sk, err := repo.Get(ctx, "brake-check")
	if err != nil {
		t.Fatal(err)
	}
	if len(sk.Docs) != 1 || sk.Docs[0].Path != "references/safety.md" {
		t.Fatalf("docs = %+v", sk.Docs)
	}
	docs, names, err := skill.SelectDocs(sk, []string{"references/safety.md"}, false)
	if err != nil || len(docs) != 1 || len(names) != 1 || !strings.Contains(docs[0].Content, "安全注意") {
		t.Fatalf("select docs = %+v %v err=%v", docs, names, err)
	}
	if _, _, err := skill.SelectDocs(sk, []string{"missing.md"}, false); err == nil {
		t.Fatal("expected missing doc error")
	}
	loaded := skill.FormatLoaded(sk, docs)
	if !strings.Contains(loaded, "[Loaded] brake-check") || !strings.Contains(loaded, "references/safety.md") {
		t.Fatalf("loaded = %q", loaded)
	}

	metas, _ := repo.List(ctx)
	overview := skill.BuildOverview(metas, skill.OverviewOptions{Query: "刹车故障怎么排查"})
	if !strings.Contains(overview, "最相关的技能：`brake-check`") {
		t.Fatalf("expected recommendation in overview: %q", overview)
	}
	foundFirst := false
	for _, line := range strings.Split(overview, "\n") {
		if strings.HasPrefix(line, "- ") {
			foundFirst = strings.HasPrefix(line, "- brake-check:")
			break
		}
	}
	if !foundFirst {
		t.Fatalf("expected brake-check first in overview: %q", overview)
	}
	capped := skill.BuildOverview(metas, skill.OverviewOptions{Max: 1})
	if !strings.Contains(capped, "其余技能（仅名称") || !strings.Contains(capped, "alpha") || !strings.Contains(capped, "brake-check") {
		t.Fatalf("capped overview = %q", capped)
	}
}

func TestFSRepositoryValidation(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "bad-name", "name: other\ndescription: 描述", "content")
	if _, err := skill.NewFSRepository(dir); err == nil {
		t.Fatal("expected name mismatch error")
	}

	dir2 := t.TempDir()
	writeSkill(t, dir2, "no-desc", "name: no-desc", "content")
	if _, err := skill.NewFSRepository(dir2); err == nil {
		t.Fatal("expected missing description error")
	}

	// 不存在的目录返回空仓库。
	empty, err := skill.NewFSRepository(filepath.Join(t.TempDir(), "not-exist"))
	if err != nil {
		t.Fatal(err)
	}
	if metas, _ := empty.List(context.Background()); len(metas) != 0 {
		t.Fatalf("expected empty repo, got %+v", metas)
	}
}
