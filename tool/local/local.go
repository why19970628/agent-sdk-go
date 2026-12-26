// Package local 提供可选的本地文件与命令执行工具。
//
// 这些工具默认不在 SDK 中启用，由业务按需注册并结合审批策略使用。
// read 为低风险；write / edit / bash 为高风险，生产环境请配合人工确认
// 与隔离沙箱执行器（BashExecutor）使用。
package local

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/tool"
)

const (
	defaultMaxReadBytes   = 1 << 20   // 1MB
	defaultMaxOutputBytes = 128 << 10 // 128KB
	defaultExecTimeout    = 30 * time.Second
)

// BashExecutor 抽象命令执行环境。业务可注入 Docker/远程沙箱实现。
type BashExecutor interface {
	Exec(ctx context.Context, workspace, command string) (string, error)
}

// LocalExecutor 直接在宿主机上用 bash 执行命令，仅适合可信环境与开发调试。
type LocalExecutor struct {
	Timeout time.Duration
}

// Exec 实现 BashExecutor。
func (e LocalExecutor) Exec(ctx context.Context, workspace, command string) (string, error) {
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = defaultExecTimeout
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "bash", "-lc", command)
	cmd.Dir = workspace
	out, err := cmd.CombinedOutput()
	if err != nil {
		if tctx.Err() != nil {
			return string(out), fmt.Errorf("命令执行超时或被取消: %w", tctx.Err())
		}
		return string(out), fmt.Errorf("命令执行失败: %w\n%s", err, string(out))
	}
	return string(out), nil
}

// Options 配置本地工具。
type Options struct {
	Workspace      string
	MaxReadBytes   int
	MaxOutputBytes int
	Executor       BashExecutor
}

type localTools struct {
	workspace      string
	maxReadBytes   int
	maxOutputBytes int
	executor       BashExecutor
}

// NewTools 创建 read / write / edit / bash 四个本地工具。
func NewTools(opts Options) ([]tool.Tool, error) {
	if strings.TrimSpace(opts.Workspace) == "" {
		return nil, errors.New("local: workspace 不能为空")
	}
	abs, err := filepath.Abs(opts.Workspace)
	if err != nil {
		return nil, fmt.Errorf("local: 解析 workspace 失败: %w", err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("local: 创建 workspace 失败: %w", err)
	}
	// 统一解析 workspace 真实路径，避免 macOS /var -> /private/var 导致越界误判。
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	if opts.MaxReadBytes <= 0 {
		opts.MaxReadBytes = defaultMaxReadBytes
	}
	if opts.MaxOutputBytes <= 0 {
		opts.MaxOutputBytes = defaultMaxOutputBytes
	}
	if opts.Executor == nil {
		opts.Executor = LocalExecutor{}
	}
	lt := &localTools{
		workspace:      abs,
		maxReadBytes:   opts.MaxReadBytes,
		maxOutputBytes: opts.MaxOutputBytes,
		executor:       opts.Executor,
	}
	return []tool.Tool{
		lt.readTool(),
		lt.writeTool(),
		lt.editTool(),
		lt.bashTool(),
	}, nil
}

func (lt *localTools) resolvePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", errors.New("path 不能为空")
	}
	var abs string
	if filepath.IsAbs(p) {
		abs = filepath.Clean(p)
	} else {
		abs = filepath.Join(lt.workspace, p)
	}
	if !within(lt.workspace, abs) {
		return "", fmt.Errorf("路径越界: %s", p)
	}
	// 对已存在的路径校验符号链接真实目标，防止通过软链逃逸工作区。
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		if !within(lt.workspace, resolved) {
			return "", fmt.Errorf("路径越界(symlink): %s", p)
		}
		return resolved, nil
	}
	if parentResolved, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		if !within(lt.workspace, parentResolved) {
			return "", fmt.Errorf("路径越界(parent): %s", p)
		}
	}
	return abs, nil
}

func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func truncateBytes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max] + "\n...[truncated]"
}

type readArgs struct {
	Path string `json:"path"`
}

func (lt *localTools) readTool() tool.Tool {
	return tool.NewFuncTool(
		"read",
		"读取工作区内的文件内容。",
		[]schema.ParamSpec{{Name: "path", Type: "string", Description: "相对工作区的文件路径", Required: true}},
		func(_ context.Context, args json.RawMessage) (string, error) {
			var in readArgs
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("read: 参数解析失败: %w", err)
			}
			path, err := lt.resolvePath(in.Path)
			if err != nil {
				return "", err
			}
			info, err := os.Stat(path)
			if err != nil {
				return "", fmt.Errorf("read: %w", err)
			}
			if info.IsDir() {
				return "", fmt.Errorf("read: %s 是目录", in.Path)
			}
			if info.Size() > int64(lt.maxReadBytes) {
				return "", fmt.Errorf("read: 文件过大(%d bytes)，上限 %d", info.Size(), lt.maxReadBytes)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return "", fmt.Errorf("read: %w", err)
			}
			return string(data), nil
		},
	).WithRisk(tool.RiskLow)
}

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (lt *localTools) writeTool() tool.Tool {
	return tool.NewFuncTool(
		"write",
		"向工作区内写入文件（覆盖写入，自动创建父目录）。",
		[]schema.ParamSpec{
			{Name: "path", Type: "string", Description: "相对工作区的文件路径", Required: true},
			{Name: "content", Type: "string", Description: "文件内容", Required: true},
		},
		func(_ context.Context, args json.RawMessage) (string, error) {
			var in writeArgs
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("write: 参数解析失败: %w", err)
			}
			path, err := lt.resolvePath(in.Path)
			if err != nil {
				return "", err
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return "", fmt.Errorf("write: 创建目录失败: %w", err)
			}
			if err := os.WriteFile(path, []byte(in.Content), 0o644); err != nil {
				return "", fmt.Errorf("write: 写入失败: %w", err)
			}
			return fmt.Sprintf("已写入 %s (%d bytes)", in.Path, len(in.Content)), nil
		},
	).WithRisk(tool.RiskHigh)
}

type editArgs struct {
	Path string `json:"path"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

func (lt *localTools) editTool() tool.Tool {
	return tool.NewFuncTool(
		"edit",
		"在工作区文件内替换指定文本（替换首个匹配项）。",
		[]schema.ParamSpec{
			{Name: "path", Type: "string", Description: "相对工作区的文件路径", Required: true},
			{Name: "old", Type: "string", Description: "要被替换的原始文本", Required: true},
			{Name: "new", Type: "string", Description: "替换后的新文本", Required: true},
		},
		func(_ context.Context, args json.RawMessage) (string, error) {
			var in editArgs
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("edit: 参数解析失败: %w", err)
			}
			if in.Old == "" {
				return "", errors.New("edit: old 不能为空")
			}
			path, err := lt.resolvePath(in.Path)
			if err != nil {
				return "", err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return "", fmt.Errorf("edit: 读取失败: %w", err)
			}
			content := string(data)
			if !strings.Contains(content, in.Old) {
				return "", errors.New("edit: 未找到待替换文本")
			}
			updated := strings.Replace(content, in.Old, in.New, 1)
			if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
				return "", fmt.Errorf("edit: 写入失败: %w", err)
			}
			return fmt.Sprintf("已更新 %s", in.Path), nil
		},
	).WithRisk(tool.RiskHigh)
}

type bashArgs struct {
	Command string `json:"command"`
}

func (lt *localTools) bashTool() tool.Tool {
	return tool.NewFuncTool(
		"bash",
		"在工作区执行 shell 命令。",
		[]schema.ParamSpec{{Name: "command", Type: "string", Description: "要执行的 shell 命令", Required: true}},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			var in bashArgs
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("bash: 参数解析失败: %w", err)
			}
			if strings.TrimSpace(in.Command) == "" {
				return "", errors.New("bash: command 不能为空")
			}
			out, err := lt.executor.Exec(ctx, lt.workspace, in.Command)
			if err != nil {
				return "", err
			}
			return truncateBytes(out, lt.maxOutputBytes), nil
		},
	).WithRisk(tool.RiskHigh)
}
