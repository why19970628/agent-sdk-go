// Package anthropic 提供 Anthropic Messages API 的 ChatModel 实现，支持文本、推理内容、工具调用与流式输出。
package anthropic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/schema"
)

const (
	defaultBaseURL   = "https://api.anthropic.com"
	defaultVersion   = "2023-06-01"
	defaultMaxTokens = 4096
)

// Config 配置 Anthropic 模型客户端。
type Config struct {
	BaseURL    string
	APIKey     string
	Model      string
	Version    string
	MaxTokens  int
	HTTPClient *http.Client
	Headers    map[string]string
}

// Client 是 Anthropic Messages API 客户端。
type Client struct {
	baseURL   string
	apiKey    string
	model     string
	version   string
	maxTokens int
	client    *http.Client
	headers   map[string]string
}

var _ model.ChatModel = (*Client)(nil)

// New 创建 Anthropic 客户端。
func New(cfg Config) *Client {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	version := strings.TrimSpace(cfg.Version)
	if version == "" {
		version = defaultVersion
	}
	maxTokens := cfg.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	return &Client{
		baseURL:   baseURL,
		apiKey:    cfg.APIKey,
		model:     cfg.Model,
		version:   version,
		maxTokens: maxTokens,
		client:    client,
		headers:   cfg.Headers,
	}
}

// ModelName 返回默认模型名。
func (c *Client) ModelName() string { return c.model }

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

type apiMessage struct {
	Role    string         `json:"role"`
	Content []contentBlock `json:"content"`
}

type apiTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type apiRequest struct {
	Model       string       `json:"model"`
	MaxTokens   int          `json:"max_tokens"`
	System      string       `json:"system,omitempty"`
	Messages    []apiMessage `json:"messages"`
	Tools       []apiTool    `json:"tools,omitempty"`
	Stream      bool         `json:"stream,omitempty"`
	Temperature *float64     `json:"temperature,omitempty"`
}

func buildMessages(msgs []schema.Message) (string, []apiMessage) {
	var systems []string
	out := make([]apiMessage, 0, len(msgs))
	add := func(role string, blocks ...contentBlock) {
		if len(blocks) == 0 {
			return
		}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, blocks...)
			return
		}
		out = append(out, apiMessage{Role: role, Content: blocks})
	}
	for _, msg := range msgs {
		switch msg.Role {
		case schema.RoleSystem:
			if text := strings.TrimSpace(msg.Content); text != "" {
				systems = append(systems, text)
			}
		case schema.RoleUser:
			if msg.Content != "" {
				add("user", contentBlock{Type: "text", Text: msg.Content})
			}
		case schema.RoleAssistant:
			blocks := make([]contentBlock, 0, 1+len(msg.ToolCalls))
			if msg.Content != "" {
				blocks = append(blocks, contentBlock{Type: "text", Text: msg.Content})
			}
			for _, call := range msg.ToolCalls {
				input := json.RawMessage(call.Arguments)
				if len(input) == 0 || !json.Valid(input) {
					input = json.RawMessage(`{}`)
				}
				blocks = append(blocks, contentBlock{
					Type:  "tool_use",
					ID:    call.ID,
					Name:  call.Name,
					Input: input,
				})
			}
			add("assistant", blocks...)
		case schema.RoleTool:
			add("user", contentBlock{
				Type:      "tool_result",
				ToolUseID: msg.ToolCallID,
				Content:   msg.Content,
			})
		}
	}
	return strings.Join(systems, "\n\n"), out
}

func (c *Client) buildRequest(req model.Request, stream bool) apiRequest {
	name := strings.TrimSpace(req.Model)
	if name == "" {
		name = c.model
	}
	maxTokens := c.maxTokens
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		maxTokens = *req.MaxTokens
	}
	if name != "" {
		if clamped := model.ClampMaxTokens(name, &maxTokens); clamped != nil && *clamped > 0 {
			maxTokens = *clamped
		}
	}
	system, messages := buildMessages(req.Messages)
	tools := make([]apiTool, 0, len(req.Tools))
	for _, t := range req.Tools {
		input := json.RawMessage(t.Parameters)
		if len(input) == 0 || !json.Valid(input) {
			input = json.RawMessage(`{"type":"object"}`)
		}
		tools = append(tools, apiTool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: input,
		})
	}
	return apiRequest{
		Model:       name,
		MaxTokens:   maxTokens,
		System:      system,
		Messages:    messages,
		Tools:       tools,
		Stream:      stream,
		Temperature: req.Temperature,
	}
}

func (c *Client) do(ctx context.Context, body apiRequest) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("anthropic: 请求序列化失败: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/messages", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", c.apiKey)
	httpReq.Header.Set("anthropic-version", c.version)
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

type apiUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

func (u apiUsage) toSchema() schema.Usage {
	prompt := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
	return schema.Usage{
		PromptTokens:        prompt,
		CompletionTokens:    u.OutputTokens,
		TotalTokens:         prompt + u.OutputTokens,
		CachedTokens:        u.CacheReadInputTokens,
		CacheCreationTokens: u.CacheCreationInputTokens,
	}
}

type apiErrorBody struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (e *apiErrorBody) toAPIError() error {
	if e == nil || (e.Message == "" && e.Type == "") {
		return nil
	}
	msg := e.Message
	if msg == "" {
		msg = e.Type
	}
	return &model.APIError{
		Message:   msg,
		Retryable: e.Type == "overloaded_error" || e.Type == "rate_limit_error",
	}
}

type apiResponseBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
}

type apiResponse struct {
	ID         string             `json:"id"`
	Model      string             `json:"model"`
	Role       string             `json:"role"`
	Content    []apiResponseBlock `json:"content"`
	StopReason string             `json:"stop_reason"`
	Usage      apiUsage           `json:"usage"`
	Error      *apiErrorBody      `json:"error"`
}

func mapStopReason(reason string) string {
	switch reason {
	case "end_turn", "stop_sequence":
		return "stop"
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	default:
		return reason
	}
}

func (r apiResponse) toModelResponse() model.Response {
	msg := schema.Message{Role: schema.RoleAssistant}
	var content, reasoning strings.Builder
	for _, block := range r.Content {
		switch block.Type {
		case "text":
			content.WriteString(block.Text)
		case "thinking":
			reasoning.WriteString(block.Thinking)
		case "tool_use":
			args := strings.TrimSpace(string(block.Input))
			if args == "" {
				args = "{}"
			}
			msg.ToolCalls = append(msg.ToolCalls, schema.ToolCall{
				ID:        block.ID,
				Name:      block.Name,
				Arguments: args,
			})
		}
	}
	msg.Content = content.String()
	msg.ReasoningContent = reasoning.String()
	return model.Response{
		Message:      msg,
		FinishReason: mapStopReason(r.StopReason),
		Usage:        r.Usage.toSchema(),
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
		return model.Response{}, fmt.Errorf("anthropic: 解析响应失败: %w", err)
	}
	if apiErr := out.Error.toAPIError(); apiErr != nil {
		return model.Response{}, apiErr
	}
	return out.toModelResponse(), nil
}

// Stream 实现 model.ChatModel。
func (c *Client) Stream(ctx context.Context, req model.Request) (model.StreamReader, error) {
	resp, err := c.do(ctx, c.buildRequest(req, true))
	if err != nil {
		return nil, err
	}
	return &stream{
		body:        resp.Body,
		reader:      bufio.NewReader(resp.Body),
		toolOrdinal: make(map[int]int),
	}, nil
}

type streamEvent struct {
	Type         string            `json:"type"`
	Index        int               `json:"index"`
	Message      *apiResponse      `json:"message"`
	ContentBlock *apiResponseBlock `json:"content_block"`
	Delta        *streamEventDelta `json:"delta"`
	Usage        *apiUsage         `json:"usage"`
	Error        *apiErrorBody     `json:"error"`
}

type streamEventDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Thinking    string `json:"thinking"`
	PartialJSON string `json:"partial_json"`
	StopReason  string `json:"stop_reason"`
}

type stream struct {
	body        io.ReadCloser
	reader      *bufio.Reader
	closed      bool
	finished    bool
	toolOrdinal map[int]int
	nextOrdinal int

	inputTokens   int
	cacheRead     int
	cacheCreation int
	outputTokens  int
	stopReason    string
}

func (s *stream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.body.Close()
}

// Recv 实现 model.StreamReader。
func (s *stream) Recv() (*model.Chunk, error) {
	for {
		if s.finished {
			return nil, io.EOF
		}
		line, readErr := s.reader.ReadString('\n')
		if readErr != nil && len(line) == 0 {
			if errors.Is(readErr, io.EOF) {
				return nil, io.EOF
			}
			return nil, readErr
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			chunk, finished, err := s.handleEvent([]byte(payload))
			if err != nil {
				return nil, err
			}
			if finished {
				s.finished = true
			}
			if chunk != nil {
				return chunk, nil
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

func (s *stream) handleEvent(data []byte) (*model.Chunk, bool, error) {
	if len(data) == 0 {
		return nil, false, nil
	}
	var ev streamEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		return nil, false, nil
	}
	switch ev.Type {
	case "message_start":
		if ev.Message != nil {
			s.inputTokens = ev.Message.Usage.InputTokens
			s.cacheRead = ev.Message.Usage.CacheReadInputTokens
			s.cacheCreation = ev.Message.Usage.CacheCreationInputTokens
		}
	case "content_block_start":
		if ev.ContentBlock == nil {
			return nil, false, nil
		}
		switch ev.ContentBlock.Type {
		case "tool_use":
			ordinal := s.nextOrdinal
			s.toolOrdinal[ev.Index] = ordinal
			s.nextOrdinal++
			return &model.Chunk{ToolCalls: []model.ToolCallDelta{{
				Index: ordinal,
				ID:    ev.ContentBlock.ID,
				Name:  ev.ContentBlock.Name,
			}}}, false, nil
		case "text":
			if ev.ContentBlock.Text != "" {
				return &model.Chunk{Content: ev.ContentBlock.Text}, false, nil
			}
		case "thinking":
			if ev.ContentBlock.Thinking != "" {
				return &model.Chunk{ReasoningContent: ev.ContentBlock.Thinking}, false, nil
			}
		}
	case "content_block_delta":
		if ev.Delta == nil {
			return nil, false, nil
		}
		switch ev.Delta.Type {
		case "text_delta":
			if ev.Delta.Text != "" {
				return &model.Chunk{Content: ev.Delta.Text}, false, nil
			}
		case "thinking_delta":
			if ev.Delta.Thinking != "" {
				return &model.Chunk{ReasoningContent: ev.Delta.Thinking}, false, nil
			}
		case "input_json_delta":
			ordinal, ok := s.toolOrdinal[ev.Index]
			if !ok {
				ordinal = 0
			}
			if ev.Delta.PartialJSON != "" {
				return &model.Chunk{ToolCalls: []model.ToolCallDelta{{
					Index:     ordinal,
					Arguments: ev.Delta.PartialJSON,
				}}}, false, nil
			}
		}
	case "message_delta":
		if ev.Delta != nil && ev.Delta.StopReason != "" {
			s.stopReason = ev.Delta.StopReason
		}
		if ev.Usage != nil {
			if ev.Usage.OutputTokens > 0 {
				s.outputTokens = ev.Usage.OutputTokens
			}
			if ev.Usage.InputTokens > 0 {
				s.inputTokens = ev.Usage.InputTokens
			}
			if ev.Usage.CacheReadInputTokens > 0 {
				s.cacheRead = ev.Usage.CacheReadInputTokens
			}
			if ev.Usage.CacheCreationInputTokens > 0 {
				s.cacheCreation = ev.Usage.CacheCreationInputTokens
			}
		}
	case "message_stop":
		usage := apiUsage{
			InputTokens:              s.inputTokens,
			OutputTokens:             s.outputTokens,
			CacheReadInputTokens:     s.cacheRead,
			CacheCreationInputTokens: s.cacheCreation,
		}.toSchema()
		return &model.Chunk{
			FinishReason: mapStopReason(s.stopReason),
			Usage:        &usage,
		}, true, nil
	case "error":
		if apiErr := ev.Error.toAPIError(); apiErr != nil {
			return nil, false, apiErr
		}
		return nil, false, &model.APIError{Message: "anthropic: 流式响应错误"}
	}
	return nil, false, nil
}
