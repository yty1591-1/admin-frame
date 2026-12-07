package dependency

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Registry 是依赖注册表（进程级单例，装配期填充、运行期只读）。
type Registry struct {
	mu       sync.RWMutex
	callers  map[string]*caller
	observer Observer
}

// NewRegistry 构造空注册表。
func NewRegistry(obs Observer) *Registry {
	if obs == nil {
		obs = noopObserver{}
	}
	return &Registry{callers: make(map[string]*caller), observer: obs}
}

// Register 登记依赖；重名 / 参数非法返回错误（装配期即失败）。
func (r *Registry) Register(spec Spec) (Caller, error) {
	name, err := r.prepare(spec)
	if err != nil {
		return nil, err
	}
	spec.Name = name
	breaker, err := newBreaker(spec)
	if err != nil {
		return nil, err
	}
	c := &caller{spec: spec, breaker: breaker, obs: r.observer}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.callers[name]; exists {
		return nil, fmt.Errorf("dependency: %q already registered", name)
	}
	r.callers[name] = c
	return c, nil
}

// Get 按名取用已登记依赖；未登记返回 ErrUnknownDependency（调用方
// 不应吞掉——装配缺陷在首次调用即暴露）。
func (r *Registry) Get(name string) (Caller, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.callers[trimName(name)]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownDependency, name)
	}
	return c, nil
}

// Names 返回已登记依赖名（诊断 / 指标对账）。
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.callers))
	for name := range r.callers {
		out = append(out, name)
	}
	return out
}

// prepare 校验注册表与依赖名并归一化。
func (r *Registry) prepare(spec Spec) (string, error) {
	if r == nil {
		return "", errors.New("dependency: nil registry")
	}
	name := trimName(spec.Name)
	if name == "" {
		return "", errors.New("dependency: spec name is required")
	}
	return name, nil
}

func trimName(s string) string { return strings.TrimSpace(s) }
