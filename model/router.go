package model

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Router 按请求中的 Model 名称把调用分发到不同的 ChatModel 实现，用于接入多个模型或供应商。
// Agent 通过 GenerationConfig.Model 指定路由名；空名称使用默认路由。
type Router struct {
	routes       map[string]ChatModel
	defaultRoute string
}

// NewRouter 创建模型路由器。
func NewRouter(defaultModel string, routes map[string]ChatModel) (*Router, error) {
	r := &Router{routes: make(map[string]ChatModel), defaultRoute: strings.TrimSpace(defaultModel)}
	for name, m := range routes {
		key := strings.TrimSpace(name)
		if key == "" || m == nil {
			continue
		}
		r.routes[key] = m
	}
	if len(r.routes) == 0 {
		return nil, errors.New("model: router 至少需要一个模型路由")
	}
	if r.defaultRoute == "" {
		if len(r.routes) == 1 {
			for name := range r.routes {
				r.defaultRoute = name
			}
		} else {
			return nil, errors.New("model: router 多路由时必须指定默认模型")
		}
	}
	if _, ok := r.routes[r.defaultRoute]; !ok {
		return nil, fmt.Errorf("model: 默认模型路由 %q 不存在", r.defaultRoute)
	}
	return r, nil
}

// Register 新增或替换模型路由。
func (r *Router) Register(name string, m ChatModel) error {
	key := strings.TrimSpace(name)
	if key == "" {
		return errors.New("model: 路由名不能为空")
	}
	if m == nil {
		return errors.New("model: 路由模型不能为空")
	}
	if r.routes == nil {
		r.routes = make(map[string]ChatModel)
	}
	r.routes[key] = m
	if r.defaultRoute == "" {
		r.defaultRoute = key
	}
	return nil
}

// Models 返回排序后的可用路由名。
func (r *Router) Models() []string {
	out := make([]string, 0, len(r.routes))
	for name := range r.routes {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// DefaultModel 返回默认路由名。
func (r *Router) DefaultModel() string { return r.defaultRoute }

func (r *Router) resolve(name string) (ChatModel, error) {
	key := strings.TrimSpace(name)
	if key == "" {
		key = r.defaultRoute
	}
	route, ok := r.routes[key]
	if !ok {
		return nil, fmt.Errorf("model: 未知模型路由 %q，可用路由: %s", name, strings.Join(r.Models(), ", "))
	}
	return route, nil
}

// prepareRequest 在路由目标是具体供应商客户端时使用其配置的模型名，
// 避免把路由别名发送给上游。
func prepareRoutedRequest(route ChatModel, req Request) Request {
	if named, ok := route.(interface{ ModelName() string }); ok {
		if modelName := strings.TrimSpace(named.ModelName()); modelName != "" {
			req.Model = modelName
		}
	}
	return req
}

// Generate 按路由名分发非流式调用。
func (r *Router) Generate(ctx context.Context, req Request) (Response, error) {
	route, err := r.resolve(req.Model)
	if err != nil {
		return Response{}, err
	}
	return route.Generate(ctx, prepareRoutedRequest(route, req))
}

// Stream 按路由名分发流式调用。
func (r *Router) Stream(ctx context.Context, req Request) (StreamReader, error) {
	route, err := r.resolve(req.Model)
	if err != nil {
		return nil, err
	}
	return route.Stream(ctx, prepareRoutedRequest(route, req))
}
