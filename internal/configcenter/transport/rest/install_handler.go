package rest

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// InstallHandler 处理 config-api 首次安装 API（ADR-0017）。
type InstallHandler struct {
	install   *app.InstallService
	deployEnv string
	withinTx  func(context.Context, func(context.Context) error) error
}

// InstallHandlerConfig 是 InstallHandler 装配参数。
type InstallHandlerConfig struct {
	Install   *app.InstallService
	DeployEnv string
	// WithinTx 可选；提供时 begin/apply/complete 在事务内执行。
	WithinTx func(context.Context, func(context.Context) error) error
}

// NewInstallHandler 构造安装 Handler。
func NewInstallHandler(cfg InstallHandlerConfig) (*InstallHandler, error) {
	if cfg.Install == nil {
		return nil, apperr.Internal("install handler requires install service", nil)
	}
	withinTx := cfg.WithinTx
	if withinTx == nil {
		withinTx = func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
	}
	return &InstallHandler{
		install: cfg.Install, deployEnv: strings.TrimSpace(cfg.DeployEnv), withinTx: withinTx,
	}, nil
}

// Status 处理 GET /internal/v1/install/status。
func (h *InstallHandler) Status(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	state, err := h.install.Status(r.Context(), h.deployEnv)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	gaps, err := h.install.Gaps(r.Context(), h.deployEnv)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	if gaps == nil {
		gaps = make([]app.RequiredGap, 0)
	}
	apiresp.OK(w, installStatusResponse{
		installStateResponse: installStateDTO(state),
		Gaps:                 gaps,
		BlockingCount:        len(gaps),
	}, traceID)
}

// Schema 处理 GET /internal/v1/install/schema。
//
// 返回向导渲染所需的字段清单与缺失必填键；与写路径一样要求 setup token，
// 因为 schema 会暴露键名、默认值与校验规则。
func (h *InstallHandler) Schema(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if err := h.install.RequireSetupToken(r.Header.Get(app.SetupTokenHeader())); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	schema, err := h.install.Schema(r.Context(), h.deployEnv)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, schema, traceID)
}

// Begin 处理 POST /internal/v1/install/begin。
func (h *InstallHandler) Begin(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if err := h.install.RequireSetupToken(r.Header.Get(app.SetupTokenHeader())); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body beginInstallRequest
	_ = json.NewDecoder(r.Body).Decode(&body)
	var state domain.InstallState
	err := h.withinTx(r.Context(), func(ctx context.Context) error {
		var beginErr error
		state, beginErr = h.install.Begin(ctx, app.BeginInput{
			Env: h.deployEnv, Owner: body.Owner, Reason: body.Reason,
			DeclaredKeys: body.DeclaredKeys, Actor: setupActor(traceID),
		})
		return beginErr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, installStateDTO(state), traceID)
}

// Apply 处理 POST /internal/v1/install/apply。
func (h *InstallHandler) Apply(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if err := h.install.RequireSetupToken(r.Header.Get(app.SetupTokenHeader())); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body applyInstallRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && r.ContentLength != 0 {
		apiresp.FromError(w, apperr.BadRequest("invalid apply body"), traceID)
		return
	}
	overrides := make(map[string]string, len(body.Overrides))
	for key, value := range body.Overrides {
		overrides[key] = value
	}
	for _, group := range body.Values {
		for key, value := range group {
			overrides[key] = value
		}
	}
	var result app.ApplyResult
	err := h.withinTx(r.Context(), func(ctx context.Context) error {
		var applyErr error
		result, applyErr = h.install.Apply(ctx, app.ApplyInput{
			Env: h.deployEnv, Owner: body.Owner, Overrides: overrides,
			Actor: setupActor(traceID),
		})
		return applyErr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	remaining := result.RemainingGaps
	if remaining == nil {
		remaining = make([]app.RequiredGap, 0)
	}
	apiresp.OK(w, applyInstallResponse{
		Namespaces:    result.Namespaces,
		ItemCount:     result.ItemCount,
		RemainingGaps: remaining,
		State:         installStateDTO(result.State),
	}, traceID)
}

// Import 处理 POST /internal/v1/install/import。
//
// 解析 YAML/JSON 配置文件，按当前部署环境校验取值；默认 dry-run。
// apply=true 时要求持有 installing 租约，并把通过项写入快照。
func (h *InstallHandler) Import(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if err := h.install.RequireSetupToken(r.Header.Get(app.SetupTokenHeader())); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body importInstallRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid import body"), traceID)
		return
	}
	if strings.TrimSpace(body.Content) == "" {
		apiresp.FromError(w, apperr.BadRequest("content is required"), traceID)
		return
	}
	var result app.ImportResult
	err := h.withinTx(r.Context(), func(ctx context.Context) error {
		var importErr error
		result, importErr = h.install.Import(ctx, app.ImportInput{
			Env: h.deployEnv, Owner: body.Owner, Content: []byte(body.Content),
			Apply: body.Apply, Actor: setupActor(traceID),
		})
		return importErr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, result, traceID)
}

// Complete 处理 POST /internal/v1/install/complete。
func (h *InstallHandler) Complete(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if err := h.install.RequireSetupToken(r.Header.Get(app.SetupTokenHeader())); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body completeInstallRequest
	_ = json.NewDecoder(r.Body).Decode(&body)
	var state domain.InstallState
	err := h.withinTx(r.Context(), func(ctx context.Context) error {
		var completeErr error
		state, completeErr = h.install.Complete(ctx, app.CompleteInput{
			Env: h.deployEnv, Owner: body.Owner, Actor: setupActor(traceID),
		})
		return completeErr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, installStateDTO(state), traceID)
}

func setupActor(traceID string) app.Actor {
	return app.Actor{
		SubjectID: "system:setup-token",
		ActorType: "system",
		Channel:   "admin",
		TraceID:   traceID,
	}
}

func installStateDTO(state domain.InstallState) installStateResponse {
	mode := string(state.Mode)
	if mode == "" {
		mode = app.InstallModeFirstInstall
	}
	if state.Status == domain.InstallReady {
		// ready 之后向导语义固定为「重配置」：既能修阻塞键，也允许只读预览。
		mode = app.InstallModeRepair
	}
	repairKeys := state.RepairKeys
	if repairKeys == nil {
		repairKeys = []string{}
	}
	out := installStateResponse{
		Env:        state.Env,
		Mode:       mode,
		Status:     string(state.Status),
		Owner:      state.Owner,
		Version:    state.Version,
		LastError:  state.LastError,
		UpdatedAt:  state.UpdatedAt.UTC().Format(time.RFC3339Nano),
		RepairKeys: repairKeys,
	}
	if state.LeaseUntil != nil {
		formatted := state.LeaseUntil.UTC().Format(time.RFC3339Nano)
		out.LeaseUntil = &formatted
	}
	if state.CompletedAt != nil {
		formatted := state.CompletedAt.UTC().Format(time.RFC3339Nano)
		out.CompletedAt = &formatted
	}
	return out
}
