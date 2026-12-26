package model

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

	"github.com/why19970628/agent-sdk-go/schema"
)

const defaultBaseURL = "https://api.openai.com/v1"

// OpenAIConfig 配置 OpenAI 兼容的 Chat Completions 客户端。
type OpenAIConfig struct {
	BaseURL    string
	APIKey     string
	Model      string
	HTTPClient *http.Client
	Headers    map[string]string
}

// OpenAIModel 是 OpenAI 兼容协议的模型客户端实现。
type OpenAIModel struct {
	baseURL string
	apiKey  string
	model   string
	client  *http.Client
	headers map[string]string
}

// NewOpenAI 创建 OpenAI 兼容模型客户端。
func NewOpenAI(cfg OpenAIConfig) *OpenAIModel {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	return &OpenAIModel{
		baseURL: baseURL,
		apiKey:  cfg.APIKey,
		model:   cfg.Model,
		client:  client,
		headers: cfg.Headers,
	}
}

// ModelName 返回默认模型名。
func (m *OpenAIModel) ModelName() string { return m.model }

type oaFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
}

type oaToolCall struct {
	ID       string     `json:"id,omitempty"`
	Type     string     `json:"type,omitempty"`
	Function oaFunction `json:"function"`
}

type oaMessage struct {
	Role       string       `json:"role"`
	Content    string       `json:"content"`
	ToolCalls  []oaToolCall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
	Name       string       `json:"name,omitempty"`
	Reasoning  string       `json:"reasoning_content,omitempty"`
}

type oaToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type oaTool struct {
	Type     string         `json:"type"`
	Function oaToolFunction `json:"function"`
}

type oaRequest struct {
	Model       string      `json:"model"`
	Messages    []oaMessage `json:"messages"`
	Tools       []oaTool    `json:"tools,omitempty"`
	Stream      bool        `json:"stream,omitempty"`
	Temperature *float64    `json:"temperature,omitempty"`
	MaxTokens   *int        `json:"max_tokens,omitempty"`
}

type oaUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails struct {
		CachedTokens        int `json:"cached_tokens"`
		CacheCreationTokens int `json:"cache_creation_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func (u *oaUsage) toSchema() *schema.Usage {
	if u == nil {
		return nil
	}
	return &schema.Usage{
		PromptTokens:        u.PromptTokens,
		CompletionTokens:    u.CompletionTokens,
		TotalTokens:         u.TotalTokens,
		CachedTokens:        u.PromptTokensDetails.CachedTokens,
		CacheCreationTokens: u.PromptTokensDetails.CacheCreationTokens,
		ReasoningTokens:     u.CompletionTokensDetails.ReasoningTokens,
	}
}

type oaToolCallDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaDelta struct {
	Content          string            `json:"content"`
	ReasoningContent string            `json:"reasoning_content"`
	Reasoning        string            `json:"reasoning"`
	Thinking         string            `json:"thinking"`
	ToolCalls        []oaToolCallDelta `json:"tool_calls"`
}

type oaChoice struct {
	Index        int            `json:"index"`
	Message      *oaFullMessage `json:"message"`
	Delta        *oaDelta       `json:"delta"`
	FinishReason string         `json:"finish_reason"`
}

type oaFullMessage struct {
	Role             string       `json:"role"`
	Content          string       `json:"content"`
	ReasoningContent string       `json:"reasoning_content"`
	Reasoning        string       `json:"reasoning"`
	Thinking         string       `json:"thinking"`
	ToolCalls        []oaToolCall `json:"tool_calls"`
}

type oaError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

type oaResponse struct {
	Choices []oaChoice `json:"choices"`
	Usage   *oaUsage   `json:"usage"`
	Error   *oaError   `json:"error"`
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func toOAMessages(messages []schema.Message) []oaMessage {
	out := make([]oaMessage, 0, len(messages))
	for _, msg := range messages {
		om := oaMessage{
			Role:       string(msg.Role),
			Content:    msg.Content,
			ToolCallID: msg.ToolCallID,
			Name:       msg.Name,
		}
		for _, tc := range msg.ToolCalls {
			om.ToolCalls = append(om.ToolCalls, oaToolCall{
				ID:   tc.ID,
				Type: "function",
				Function: oaFunction{
					Name:      tc.Name,
					Arguments: tc.Arguments,
				},
			})
		}
		out = append(out, om)
	}
	return out
}

func toOATools(specs []schema.ToolSpec) []oaTool {
	if len(specs) == 0 {
		return nil
	}
	out := make([]oaTool, 0, len(specs))
	for _, spec := range specs {
		params := spec.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out = append(out, oaTool{
			Type: "function",
			Function: oaToolFunction{
				Name:        spec.Name,
				Description: spec.Description,
				Parameters:  params,
			},
		})
	}
	return out
}

func (m *OpenAIModel) buildRequest(ctx context.Context, req Request, stream bool) (*http.Request, error) {
	modelName := req.Model
	if modelName == "" {
		modelName = m.model
	}
	body := oaRequest{
		Model:       modelName,
		Messages:    toOAMessages(req.Messages),
		Tools:       toOATools(req.Tools),
		Stream:      stream,
		Temperature: req.Temperature,
		MaxTokens:   ClampMaxTokens(modelName, req.MaxTokens),
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("model: 序列化请求失败: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, m.baseURL+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("model: 创建请求失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if m.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+m.apiKey)
	}
	for k, v := range m.headers {
		httpReq.Header.Set(k, v)
	}
	return httpReq, nil
}

func readErrorBody(resp *http.Response) string {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	text := strings.TrimSpace(string(data))
	if text == "" {
		return resp.Status
	}
	return fmt.Sprintf("%s: %s", resp.Status, text)
}

// Generate 执行一次非流式模型调用。
func (m *OpenAIModel) Generate(ctx context.Context, req Request) (Response, error) {
	httpReq, err := m.buildRequest(ctx, req, false)
	if err != nil {
		return Response{}, err
	}
	resp, err := m.client.Do(httpReq)
	if err != nil {
		return Response{}, fmt.Errorf("model: 请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Response{}, newHTTPAPIError(resp.StatusCode, readErrorBody(resp))
	}
	var oaResp oaResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8*1024*1024)).Decode(&oaResp); err != nil {
		return Response{}, fmt.Errorf("model: 解析响应失败: %w", err)
	}
	if oaResp.Error != nil {
		return Response{}, newBodyAPIError(oaResp.Error.Message, oaResp.Error.Type)
	}
	if len(oaResp.Choices) == 0 || oaResp.Choices[0].Message == nil {
		return Response{}, errors.New("model: 响应缺少 choices")
	}
	choice := oaResp.Choices[0]
	full := choice.Message
	msg := schema.Message{
		Role:             schema.RoleAssistant,
		Content:          full.Content,
		ReasoningContent: firstNonEmpty(full.ReasoningContent, full.Reasoning, full.Thinking),
	}
	for _, tc := range full.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, schema.ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: tc.Function.Arguments,
		})
	}
	out := Response{Message: msg, FinishReason: choice.FinishReason}
	if u := oaResp.Usage.toSchema(); u != nil {
		out.Usage = *u
	}
	return out, nil
}

// Stream 执行一次流式模型调用。
func (m *OpenAIModel) Stream(ctx context.Context, req Request) (StreamReader, error) {
	httpReq, err := m.buildRequest(ctx, req, true)
	if err != nil {
		return nil, err
	}
	resp, err := m.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("model: 请求失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, newHTTPAPIError(resp.StatusCode, readErrorBody(resp))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	return &openAIStream{ctx: ctx, body: resp.Body, scanner: scanner}, nil
}

type openAIStream struct {
	ctx     context.Context
	body    io.ReadCloser
	scanner *bufio.Scanner
	closed  bool
}

func (s *openAIStream) Recv() (*Chunk, error) {
	for {
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		if !s.scanner.Scan() {
			if err := s.scanner.Err(); err != nil {
				return nil, err
			}
			return nil, io.EOF
		}
		line := strings.TrimSpace(s.scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			return nil, io.EOF
		}
		var oaResp oaResponse
		if err := json.Unmarshal([]byte(data), &oaResp); err != nil {
			return nil, fmt.Errorf("model: 解析流式响应失败: %w", err)
		}
		if oaResp.Error != nil {
			return nil, newBodyAPIError(oaResp.Error.Message, oaResp.Error.Type)
		}
		chunk := &Chunk{Usage: oaResp.Usage.toSchema()}
		if len(oaResp.Choices) > 0 {
			choice := oaResp.Choices[0]
			chunk.FinishReason = choice.FinishReason
			if choice.Delta != nil {
				d := choice.Delta
				chunk.Content = d.Content
				chunk.ReasoningContent = firstNonEmpty(d.ReasoningContent, d.Reasoning, d.Thinking)
				for _, tc := range d.ToolCalls {
					chunk.ToolCalls = append(chunk.ToolCalls, ToolCallDelta{
						Index:     tc.Index,
						ID:        tc.ID,
						Name:      tc.Function.Name,
						Arguments: tc.Function.Arguments,
					})
				}
			}
		}
		if chunk.Content == "" && chunk.ReasoningContent == "" && len(chunk.ToolCalls) == 0 && chunk.FinishReason == "" && chunk.Usage == nil {
			continue
		}
		return chunk, nil
	}
}

func (s *openAIStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.body.Close()
}
