package configboot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/pkg/health"
)

// InstallPendingJWTSecret 仅供控制台面在非 prod 且 JWT 尚未就绪时的占位校验密钥。
const InstallPendingJWTSecret = "install-pending-process-jwt-secret-32b"

// PingConfigAPIReady 探测 config-api /readyz；非 2xx 视为未就绪。
func PingConfigAPIReady(ctx context.Context, baseURL string, httpClient *http.Client) error {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return fmt.Errorf("configboot: empty config-api url")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/readyz", http.NoBody) //nolint:gosec // G704: baseURL 来自受控环境变量 CONFIG_API_URL。
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req) //nolint:gosec // G704: 同上。
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("configboot: config-api readyz http %d: %s",
			resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// BuildSpecDefaultValues 从 key spec 默认值构造 Values（测试与诊断用）。
func BuildSpecDefaultValues() (map[string]json.RawMessage, error) {
	registry, err := spec.Platform()
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage)
	for _, ns := range registry.Namespaces() {
		for _, keySpec := range registry.List(ns) {
			if keySpec.Sensitive || len(keySpec.Default) == 0 {
				continue
			}
			out[keySpec.Key] = append(json.RawMessage(nil), keySpec.Default...)
		}
	}
	return out, nil
}

// RegisterInstallReadyCheck 注册业务进程 /readyz 对 config-api 就绪的依赖检查。
//
// 名称沿用历史注册键 config_install，避免破坏现有探针消费方；语义改为探测 /readyz。
func RegisterInstallReadyCheck(h *health.Handler, baseURL string, httpClient *http.Client) {
	if h == nil {
		return
	}
	var (
		mu       sync.Mutex
		cachedOK bool
		cachedAt time.Time
		cachedEr error
	)
	h.Register("config_install", func() error {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(cachedAt) < 5*time.Second {
			if cachedOK {
				return nil
			}
			if cachedEr != nil {
				return cachedEr
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err := PingConfigAPIReady(ctx, baseURL, httpClient)
		cachedAt = time.Now()
		if err != nil {
			cachedOK = false
			cachedEr = apperr.New(apperr.CodeInstallRequired,
				"config-api not ready; check config console and deploy vars", err)
			return cachedEr
		}
		cachedOK = true
		cachedEr = nil
		return nil
	})
}
