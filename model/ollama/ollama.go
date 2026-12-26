// Package ollama 提供 Ollama 原生 /api/chat 协议的 ChatModel 实现，支持流式输出、thinking 与工具调用。
package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
)

const (
	defaultBaseURL = "http://localhost:11434"
	hostEnv        = "OLLAMA_HOST"
)

// Config 配置 Ollama 模型客户端。
type Config struct {
	// BaseURL 是 Ollama 服务地址，默认读取 OLLAMA_HOST 或 http://localhost:11434。
	BaseURL    string
	Model      string
	HTTPClient *http.Client
	Headers    map[string]string
	// Options 是透传给 Ollama options 的模型参数，例如 temperature、top_p、num_ctx。
	Options map[string]any
	// KeepAlive 控制模型驻留时间，例如 "5m"。
	KeepAlive string
}

// Client 是 Ollama 原生协议客户端。
type Client struct {
	baseURL   string
	model     string
	client    *http.Client
	headers   map[string]string
	options   map[string]any
	keepAlive string
}

var _ model.ChatModel = (*Client)(nil)

// New 创建 Ollama 客户端。
func New(cfg Config) *Client {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = strings.TrimRight(strings.TrimSpace(os.Getenv(hostEnv)), "/")
	}
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	opts := make(map[string]any, len(cfg.Options))
	for k, v := range cfg.Options {
		opts[k] = v
	}
	return &Client{
		baseURL:   baseURL,
		model:     cfg.Model,
		client:    client,
		headers:   cfg.Headers,
		options:   opts,
		keepAlive: strings.TrimSpace(cfg.KeepAlive),
	}
}

// ModelName 返回默认模型名。
func (c *Client) ModelName() string { return c.model }

type apiToolCall struct {
	Function apiToolFunction `json:"function"`
}

type apiToolFunction struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type apiMessage struct {
	Role      string        `json:"role"`
	Content   string        `json:"content,omitempty"`
	ToolCalls []apiToolCall `json:"tool_calls,omitempty"`
	ToolName  string        `json:"tool_name,omitempty"`
}

type apiTool struct {
	Type     string     `json:"type"`
	Function apiToolDef `json:"function"`
}

type apiToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type apiRequest struct {
	Model     string         `json:"model"`
	Messages  []apiMessage   `json:"messages"`
	Tools     []apiTool      `json:"tools,omitempty"`
	Stream    bool           `json:"stream"`
	Options   map[string]any `json:"options,omitempty"`
	KeepAlive string         `json:"keep_alive,omitempty"`
}

func buildMessages(msgs []schema.Message) []apiMessage {
	out := make([]apiMessage, 0, len(msgs))
	toolNames := make(map[string]string)
	for _, msg := range msgs {
		switch msg.Role {
		case schema.RoleSystem, schema.RoleUser:
			out = append(out, apiMessage{Role: string(msg.Role), Content: msg.Content})
		case schema.RoleAssistant:
			item := apiMessage{Role: string(schema.RoleAssistant), Content: msg.Content}
			for _, call := range msg.ToolCalls {
				if call.ID != "" {
					toolNames[call.ID] = call.Name
				}
				args := json.RawMessage(strings.TrimSpace(call.Arguments))
				if len(args) == 0 || !json.Valid(args) {
					args = json.RawMessage(`{}`)
				}
				item.ToolCalls = append(item.ToolCalls, apiToolCall{
					Function: apiToolFunction{Name: call.Name, Arguments: args},
				})
			}
			out = append(out, item)
		case schema.RoleTool:
			name := msg.Name
			if name == "" {
				name = toolNames[msg.ToolCallID]
			}
			out = append(out, apiMessage{Role: string(schema.RoleTool), Content: msg.Content, ToolName: name})
		}
	}
	return out
}

func (c *Client) buildRequest(req model.Request, stream bool) apiRequest {
	name := strings.TrimSpace(req.Model)
	if name == "" {
		name = c.model
	}
	tools := make([]apiTool, 0, len(req.Tools))
	for _, t := range req.Tools {
		params := json.RawMessage(t.Parameters)
		if len(params) == 0 || !json.Valid(params) {
			params = json.RawMessage(`{"type":"object"}`)
		}
		tools = append(tools, apiTool{
			Type: "function",
			Function: apiToolDef{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  params,
			},
		})
	}
	var options map[string]any
	if len(c.options) > 0 {
		options = c.options
	}
	return apiRequest{
		Model:     name,
		Messages:  buildMessages(req.Messages),
		Tools:     tools,
		Stream:    stream,
		Options:   options,
		KeepAlive: c.keepAlive,
	}
}

func (c *Client) do(ctx context.Context, body apiRequest) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("ollama: 请求序列化失败: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/chat", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range c.headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return nil, model.NewAPIError(resp.StatusCode, strings.TrimSpace(string(payload)))
	}
	return resp, nil
}

type apiResponseToolCall struct {
	Function apiToolFunction `json:"function"`
}

type apiResponseMessage struct {
	Role      string                `json:"role"`
	Content   string                `json:"content"`
	Thinking  string                `json:"thinking"`
	ToolCalls []apiResponseToolCall `json:"tool_calls"`
}

type apiResponse struct {
	Model           string             `json:"model"`
	Message         apiResponseMessage `json:"message"`
	Done            bool               `json:"done"`
	DoneReason      string             `json:"done_reason"`
	PromptEvalCount int                `json:"prompt_eval_count"`
	EvalCount       int                `json:"eval_count"`
	Error           string             `json:"error"`
}

func mapDoneReason(reason string, toolCalls int) string {
	if toolCalls > 0 {
		return "tool_calls"
	}
	switch reason {
	case "stop":
		return "stop"
	case "length":
		return "length"
	default:
		return reason
	}
}

func (r apiResponse) usage() schema.Usage {
	prompt := r.PromptEvalCount
	completion := r.EvalCount
	return schema.Usage{
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      prompt + completion,
	}
}

func (r apiResponse) toolCalls(startIndex int) []model.ToolCallDelta {
	out := make([]model.ToolCallDelta, 0, len(r.Message.ToolCalls))
	for i, call := range r.Message.ToolCalls {
		args := strings.TrimSpace(string(call.Function.Arguments))
		if args == "" {
			args = "{}"
		}
		index := startIndex + i
		out = append(out, model.ToolCallDelta{
			Index:     index,
			ID:        fmt.Sprintf("call_%d", index),
			Name:      call.Function.Name,
			Arguments: args,
		})
	}
	return out
}

func (r apiResponse) toModelResponse() model.Response {
	msg := schema.Message{
		Role:             schema.RoleAssistant,
		Content:          r.Message.Content,
		ReasoningContent: r.Message.Thinking,
	}
	for _, tc := range r.toolCalls(0) {
		msg.ToolCalls = append(msg.ToolCalls, schema.ToolCall{
			ID:        tc.ID,
			Name:      tc.Name,
			Arguments: tc.Arguments,
		})
	}
	return model.Response{
		Message:      msg,
		FinishReason: mapDoneReason(r.DoneReason, len(msg.ToolCalls)),
		Usage:        r.usage(),
	}
}

// Generate 实现 model.ChatModel。
func (c *Client) Generate(ctx context.Context, req model.Request) (model.Response, error) {
	resp, err := c.do(ctx, c.buildRequest(req, false))
	if err != nil {
		return model.Response{}, err
	}
	defer resp.Body.Close()
	var out apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return model.Response{}, fmt.Errorf("ollama: 解析响应失败: %w", err)
	}
	if out.Error != "" {
		return model.Response{}, &model.APIError{Message: out.Error}
	}
	return out.toModelResponse(), nil
}

// Stream 实现 model.ChatModel。
func (c *Client) Stream(ctx context.Context, req model.Request) (model.StreamReader, error) {
	resp, err := c.do(ctx, c.buildRequest(req, true))
	if err != nil {
		return nil, err
	}
	return &stream{body: resp.Body, reader: bufio.NewReader(resp.Body)}, nil
}

type stream struct {
	body     io.ReadCloser
	reader   *bufio.Reader
	closed   bool
	finished bool
	toolIdx  int
}

func (s *stream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.body.Close()
}

// Recv 实现 model.StreamReader，每次读取 NDJSON 中的一行并转换为 Chunk。
func (s *stream) Recv() (*model.Chunk, error) {
	for {
		if s.finished {
			return nil, io.EOF
		}
		line, readErr := s.reader.ReadBytes('\n')
		trimmed := strings.TrimSpace(string(line))
		if trimmed != "" {
			var resp apiResponse
			if err := json.Unmarshal([]byte(trimmed), &resp); err == nil {
				if resp.Error != "" {
					return nil, &model.APIError{Message: resp.Error}
				}
				chunk := &model.Chunk{
					Content:          resp.Message.Content,
					ReasoningContent: resp.Message.Thinking,
				}
				if len(resp.Message.ToolCalls) > 0 {
					chunk.ToolCalls = resp.toolCalls(s.toolIdx)
					s.toolIdx += len(resp.Message.ToolCalls)
				}
				if resp.Done {
					usage := resp.usage()
					chunk.FinishReason = mapDoneReason(resp.DoneReason, len(resp.Message.ToolCalls))
					if usage.TotalTokens > 0 {
						chunk.Usage = &usage
					}
					s.finished = true
				}
				if chunk.Content != "" || chunk.ReasoningContent != "" || len(chunk.ToolCalls) > 0 || resp.Done {
					return chunk, nil
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil, io.EOF
			}
			return nil, readErr
		}
	}
}
