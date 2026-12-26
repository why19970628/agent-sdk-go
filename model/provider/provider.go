// Package provider 提供统一的模型供应商构造注册表，按供应商名称创建 ChatModel。
package provider

import (
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/model/anthropic"
	"github.com/why19970628/agent-sdk-go/model/ollama"
)

// Provider 根据统一配置构造 ChatModel。
type Provider func(opts *Options) (model.ChatModel, error)

// Options 是创建模型实例的通用配置，未使用的字段由具体供应商忽略。
type Options struct {
	ProviderName string
	ModelName    string
	APIKey       string
	BaseURL      string
	Version      string
	MaxTokens    int
	HTTPClient   *http.Client
	Headers      map[string]string
	// Ollama 专用参数。
	OllamaOptions map[string]any
	KeepAlive     string
	// Retry 可选；非 nil 时为模型包装自动重试。
	Retry *model.RetryConfig
}

// Option 配置 Options。
type Option func(*Options)

// WithAPIKey 设置 API Key。
func WithAPIKey(key string) Option {
	return func(o *Options) { o.APIKey = key }
}

// WithBaseURL 设置服务地址。
func WithBaseURL(baseURL string) Option {
	return func(o *Options) { o.BaseURL = baseURL }
}

// WithVersion 设置协议版本（如 Anthropic anthropic-version）。
func WithVersion(version string) Option {
	return func(o *Options) { o.Version = version }
}

// WithMaxTokens 设置默认最大输出 token 数。
func WithMaxTokens(max int) Option {
	return func(o *Options) { o.MaxTokens = max }
}

// WithHTTPClient 设置自定义 HTTP 客户端。
func WithHTTPClient(client *http.Client) Option {
	return func(o *Options) { o.HTTPClient = client }
}

// WithHeaders 设置附加请求头。
func WithHeaders(headers map[string]string) Option {
	return func(o *Options) {
		if len(headers) == 0 {
			return
		}
		if o.Headers == nil {
			o.Headers = make(map[string]string, len(headers))
		}
		for k, v := range headers {
			o.Headers[k] = v
		}
	}
}

// WithOllamaOptions 设置 Ollama 模型参数（temperature、top_p、num_ctx 等）。
func WithOllamaOptions(options map[string]any) Option {
	return func(o *Options) { o.OllamaOptions = options }
}

// WithKeepAlive 设置 Ollama 模型驻留时间。
func WithKeepAlive(keepAlive string) Option {
	return func(o *Options) { o.KeepAlive = keepAlive }
}

// WithRetry 为创建的模型包装自动重试；传零值配置使用默认重试参数。
func WithRetry(cfg model.RetryConfig) Option {
	return func(o *Options) {
		c := cfg
		o.Retry = &c
	}
}

var (
	providersMu sync.RWMutex
	providers   = make(map[string]Provider)
)

// Register 注册模型供应商；已存在的同名供应商会被覆盖。
func Register(name string, p Provider) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" || p == nil {
		return
	}
	providersMu.Lock()
	defer providersMu.Unlock()
	providers[key] = p
}

// Get 按名称获取供应商构造器。
func Get(name string) (Provider, bool) {
	providersMu.RLock()
	defer providersMu.RUnlock()
	p, ok := providers[strings.ToLower(strings.TrimSpace(name))]
	return p, ok
}

// Model 按供应商名称与模型名创建模型实例。
func Model(providerName, modelName string, options ...Option) (model.ChatModel, error) {
	name := strings.ToLower(strings.TrimSpace(providerName))
	opts := &Options{ProviderName: name, ModelName: strings.TrimSpace(modelName)}
	for _, opt := range options {
		if opt != nil {
			opt(opts)
		}
	}
	p, ok := Get(name)
	if !ok {
		return nil, fmt.Errorf("provider: 未知模型供应商 %q", providerName)
	}
	chatModel, err := p(opts)
	if err != nil {
		return nil, err
	}
	if opts.Retry != nil {
		return model.NewRetrying(chatModel, *opts.Retry), nil
	}
	return chatModel, nil
}

func init() {
	Register("openai", func(opts *Options) (model.ChatModel, error) {
		return model.NewOpenAI(model.OpenAIConfig{
			BaseURL:    opts.BaseURL,
			APIKey:     opts.APIKey,
			Model:      opts.ModelName,
			HTTPClient: opts.HTTPClient,
			Headers:    opts.Headers,
		}), nil
	})
	Register("openai-compatible", func(opts *Options) (model.ChatModel, error) {
		return model.NewOpenAI(model.OpenAIConfig{
			BaseURL:    opts.BaseURL,
			APIKey:     opts.APIKey,
			Model:      opts.ModelName,
			HTTPClient: opts.HTTPClient,
			Headers:    opts.Headers,
		}), nil
	})
	Register("anthropic", func(opts *Options) (model.ChatModel, error) {
		return anthropic.New(anthropic.Config{
			BaseURL:    opts.BaseURL,
			APIKey:     opts.APIKey,
			Model:      opts.ModelName,
			Version:    opts.Version,
			MaxTokens:  opts.MaxTokens,
			HTTPClient: opts.HTTPClient,
			Headers:    opts.Headers,
		}), nil
	})
	Register("ollama", func(opts *Options) (model.ChatModel, error) {
		return ollama.New(ollama.Config{
			BaseURL:    opts.BaseURL,
			Model:      opts.ModelName,
			HTTPClient: opts.HTTPClient,
			Headers:    opts.Headers,
			Options:    opts.OllamaOptions,
			KeepAlive:  opts.KeepAlive,
		}), nil
	})
}
