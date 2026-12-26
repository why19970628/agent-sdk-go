package local_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/tool"
	"github.com/why19970628/agent-sdk-go/tool/local"
)

type invokable interface {
	tool.Tool
	Invoke(ctx context.Context, args json.RawMessage) (*schema.ToolResult, error)
}

func findTool(t *testing.T, tools []tool.Tool, name string) invokable {
	t.Helper()
	for _, tl := range tools {
		if tl.Declaration().Name == name {
			inv, ok := tl.(invokable)
			if !ok {
				t.Fatalf("tool %s not invokable", name)
			}
			return inv
		}
	}
	t.Fatalf("tool %s not found", name)
	return nil
}

func TestLocalTools(t *testing.T) {
	workspace := t.TempDir()
	tools, err := local.NewTools(local.Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	write := findTool(t, tools, "write")
	read := findTool(t, tools, "read")
	edit := findTool(t, tools, "edit")
	bash := findTool(t, tools, "bash")

	if write.Declaration().Risk != tool.RiskHigh || bash.Declaration().Risk != tool.RiskHigh {
		t.Fatalf("write/bash should be high risk")
	}
	if read.Declaration().Risk != tool.RiskLow {
		t.Fatalf("read should be low risk")
	}

	res, err := write.Invoke(ctx, json.RawMessage(`{"path":"sub/a.txt","content":"hello world"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("write failed: %+v", res)
	}
	data, err := os.ReadFile(filepath.Join(workspace, "sub", "a.txt"))
	if err != nil || string(data) != "hello world" {
		t.Fatalf("file content = %q, err=%v", string(data), err)
	}

	res, err = read.Invoke(ctx, json.RawMessage(`{"path":"sub/a.txt"}`))
	if err != nil || res.Content != "hello world" {
		t.Fatalf("read = %+v, err=%v", res, err)
	}

	res, err = edit.Invoke(ctx, json.RawMessage(`{"path":"sub/a.txt","old":"world","new":"agent"}`))
	if err != nil || res.IsError {
		t.Fatalf("edit = %+v, err=%v", res, err)
	}
	res, _ = read.Invoke(ctx, json.RawMessage(`{"path":"sub/a.txt"}`))
	if res.Content != "hello agent" {
		t.Fatalf("after edit = %q", res.Content)
	}

	res, err = bash.Invoke(ctx, json.RawMessage(`{"command":"echo bash-ok"}`))
	if err != nil || !strings.Contains(res.Content, "bash-ok") {
		t.Fatalf("bash = %+v, err=%v", res, err)
	}

	// 路径越界必须拒绝。
	if _, err := read.Invoke(ctx, json.RawMessage(`{"path":"../outside.txt"}`)); err == nil {
		t.Fatal("expected path escape error for ../")
	}
	if _, err := write.Invoke(ctx, json.RawMessage(`{"path":"/etc/passwd","content":"x"}`)); err == nil {
		t.Fatal("expected path escape error for absolute path")
	}

	// 符号链接逃逸必须拒绝。
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(workspace, "link.txt")
	if err := os.Symlink(outsideFile, link); err != nil {
		t.Fatal(err)
	}
	if _, err := read.Invoke(ctx, json.RawMessage(`{"path":"link.txt"}`)); err == nil {
		t.Fatal("expected symlink escape error")
	}
}

func TestLocalToolsRequireWorkspace(t *testing.T) {
	if _, err := local.NewTools(local.Options{}); err == nil {
		t.Fatal("expected error for empty workspace")
	}
}
