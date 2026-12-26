package model

import "fmt"

// APIError 是模型服务返回的结构化错误，便于上层决定是否重试或切换模型。
type APIError struct {
	StatusCode int
	Body       string
	Message    string
	Retryable  bool
}

// Error 实现 error。
func (e *APIError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("model: 下游返回错误(status=%d): %s", e.StatusCode, e.Body)
	}
	if e.Message != "" {
		return "model: " + e.Message
	}
	return "model: unknown api error"
}

// NewAPIError 根据 HTTP 状态码构造结构化模型错误，429 与 5xx 标记为可重试。
func NewAPIError(status int, body string) *APIError {
	return &APIError{
		StatusCode: status,
		Body:       body,
		Retryable:  status == 429 || status >= 500,
	}
}

func newHTTPAPIError(status int, body string) *APIError {
	return NewAPIError(status, body)
}

func newBodyAPIError(message, errorType string) *APIError {
	return &APIError{
		Message:   message,
		Retryable: errorType == "server_error" || errorType == "rate_limit_error",
	}
}
