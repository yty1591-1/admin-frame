package rest

import (
	"context"
	"crypto/x509"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/pkg/pagination"
)

func toSecretView(s domain.Secret, algorithm string) secretResponse {
	return secretResponse{
		ID: formatID(s.ID), Env: s.Env, Namespace: s.Namespace, Name: s.Name,
		Description: s.Description, Owner: s.Owner, Status: string(s.Status),
		ActiveVersion: s.ActiveVersion, Version: s.Version, Fingerprint: s.Fingerprint,
		RotateIntervalDays: s.RotateIntervalDays, DualVersion: s.DualVersion,
		Algorithm: algorithm, LastRotatedAt: formatTimePtr(s.LastRotatedAt),
		ExpiresAt: formatTimePtr(s.ExpiresAt),
		CreatedBy: s.CreatedBy, UpdatedBy: s.UpdatedBy,
		CreatedAt: formatTime(s.CreatedAt), UpdatedAt: formatTime(s.UpdatedAt),
	}
}

func (h *Handler) secretAlgorithm(namespace, name string) string {
	if h.specs == nil {
		return domain.SecretAlgorithmRandomBytes
	}
	keySpec, ok := h.specs.Lookup(namespace, name)
	if !ok {
		return domain.SecretAlgorithmRandomBytes
	}
	return domain.DisplayAlgorithm(keySpec.SecretRule)
}

// ListSecrets 处理 GET /config/v1/secrets。
func (h *Handler) ListSecrets(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	window, err := listWindow(r, h.pageCfg)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	query := r.URL.Query()
	env := strings.TrimSpace(query.Get("env"))
	namespace := strings.TrimSpace(query.Get("namespace"))
	if window.All && (!domain.ValidEnv(env) || !domain.ValidNamespace(namespace)) {
		apiresp.FromError(w, apperr.BadRequest("invalid env or namespace"), traceID)
		return
	}
	items, total, err := h.secrets.List(r.Context(),
		env, namespace,
		domain.SecretStatus(strings.TrimSpace(query.Get("status"))),
		window.Limit, window.Offset)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	page, pageSize, err := applyListAll(window.All, total, window.Page, window.PageSize)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	views := make([]secretResponse, 0, len(items))
	for _, item := range items {
		views = append(views, toSecretView(item, h.secretAlgorithm(item.Namespace, item.Name)))
	}
	apiresp.OK(w, secretListResponse{
		Items: views, Total: total, Page: page, PageSize: pageSize,
	}, traceID)
}

// CreateSecret 处理 POST /config/v1/secrets。
func (h *Handler) CreateSecret(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	a, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body createSecretRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	var secret domain.Secret
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		var cerr error
		secret, cerr = h.secrets.CreateSecret(ctx, app.CreateSecretInput{
			Env: body.Env, Namespace: body.Namespace, Name: body.Name,
			Description: body.Description, Owner: body.Owner, Plaintext: body.Plaintext,
			DualVersion: body.DualVersion, RotateIntervalDays: body.RotateIntervalDays,
			ExpiresAt: body.ExpiresAt, Actor: a,
		})
		return cerr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toSecretView(secret, h.secretAlgorithm(secret.Namespace, secret.Name)), traceID)
}

// GetSecret 处理 GET /config/v1/secrets/{id}。
func (h *Handler) GetSecret(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	secret, err := h.secrets.Get(r.Context(), id)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toSecretView(secret, h.secretAlgorithm(secret.Namespace, secret.Name)), traceID)
}

// RotateSecret 处理 POST .../rotate。
func (h *Handler) RotateSecret(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	a, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	body, err := readRotateRequest(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var secret domain.Secret
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		var cerr error
		secret, cerr = h.secrets.RotateSecret(ctx, app.RotateSecretInput{
			ID: id, Source: body.Source, Plaintext: body.Plaintext,
			Reason: body.Reason, FileName: body.FileName, Actor: a,
		})
		return cerr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toSecretView(secret, h.secretAlgorithm(secret.Namespace, secret.Name)), traceID)
}

const rotateBodyLimit = 128 << 10

func readRotateRequest(r *http.Request) (rotateRequest, error) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		media = ""
	}
	if media == "multipart/form-data" {
		return readRotateFile(r)
	}
	var body rotateJSONRequest
	if err := decodeJSON(r, &body); err != nil {
		return rotateRequest{}, apperr.BadRequest(err.Error())
	}
	if strings.TrimSpace(body.Source) == "" {
		return rotateRequest{}, apperr.BadRequest("source is required")
	}
	if strings.EqualFold(strings.TrimSpace(body.Source), "file") {
		return rotateRequest{}, apperr.BadRequest("source=file requires multipart/form-data")
	}
	return rotateRequest{Source: body.Source, Plaintext: body.Plaintext, Reason: body.Reason}, nil
}

func readRotateFile(r *http.Request) (rotateRequest, error) {
	r.Body = http.MaxBytesReader(nil, r.Body, rotateBodyLimit)
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		return rotateRequest{}, apperr.BadRequest("invalid multipart body")
	}
	reader := multipart.NewReader(r.Body, params["boundary"])
	var source, reason, payload, fileName string
	sawFile := false
	for {
		part, nextErr := reader.NextPart()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return rotateRequest{}, apperr.BadRequest("invalid multipart body")
		}
		data, readErr := io.ReadAll(io.LimitReader(part, 64<<10+1))
		_ = part.Close()
		if readErr != nil {
			return rotateRequest{}, apperr.BadRequest("invalid multipart body")
		}
		switch part.FormName() {
		case "source":
			source = string(data)
		case "reason":
			reason = string(data)
		case "file":
			if len(data) > 64<<10 {
				return rotateRequest{}, apperr.BadRequest("credential file exceeds 64KB")
			}
			payload = string(data)
			fileName = sanitizeUploadName(part.FileName())
			sawFile = true
		}
	}
	if !sawFile {
		return rotateRequest{}, apperr.BadRequest("file is required")
	}
	return rotateRequest{Source: source, Plaintext: payload, Reason: reason, FileName: fileName}, nil
}

func sanitizeUploadName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if name == "." || name == "" {
		return ""
	}
	if utf8.RuneCountInString(name) > 128 {
		runes := []rune(name)
		return string(runes[:128])
	}
	return name
}

// RevokeSecret 处理 POST .../revoke。
func (h *Handler) RevokeSecret(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	a, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body revokeSecretRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	var secret domain.Secret
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		var cerr error
		secret, cerr = h.secrets.RevokeSecret(ctx, id, body.Reason, a)
		return cerr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toSecretView(secret, h.secretAlgorithm(secret.Namespace, secret.Name)), traceID)
}

// ListSecretVersions 处理 GET .../versions。
func (h *Handler) ListSecretVersions(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	page, err := pagination.ParseWith(r, h.pageCfg)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	items, total, err := h.secrets.ListVersions(r.Context(), id, page.Limit(), page.Offset())
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	views := make([]secretVersionResponse, 0, len(items))
	for _, item := range items {
		views = append(views, secretVersionResponse{
			Version: item.Version, Fingerprint: item.ValueHash, Status: string(item.Status),
			Algorithm: item.Algorithm, CreatedBy: item.CreatedBy, CreatedAt: formatTime(item.CreatedAt),
			RevokedAt: formatTimePtr(item.RevokedAt),
		})
	}
	apiresp.OK(w, secretVersionListResponse{Items: views, Total: total, Page: page.Page, PageSize: page.PageSize}, traceID)
}

// ActivateSecretVersion 处理 POST .../versions/{version}/activate。
func (h *Handler) ActivateSecretVersion(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	a, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	version, err := parsePositive(r.PathValue("version"), "version")
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body activateSecretVersionRequest
	if err := decodeOptionalJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	var secret domain.Secret
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		var cerr error
		secret, cerr = h.secrets.ActivateVersion(ctx, app.ActivateVersionInput{
			SecretID: id, Version: version,
			BreakGlass: body.BreakGlass, BreakGlassReason: body.BreakGlassReason, Actor: a,
		})
		return cerr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toSecretView(secret, h.secretAlgorithm(secret.Namespace, secret.Name)), traceID)
}

func toSecretGrantView(g domain.SecretGrant) secretGrantResponse {
	return secretGrantResponse{
		ID: formatID(g.ID), Env: g.Env, Namespace: g.Namespace, ServiceIdentity: g.ServiceIdentity,
		Permission: g.Permission, ExpiresAt: formatTimePtr(g.ExpiresAt),
		CreatedBy: g.CreatedBy, CreatedAt: formatTime(g.CreatedAt),
	}
}

// ListSecretGrants 处理 GET .../grants。
func (h *Handler) ListSecretGrants(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	items, err := h.secrets.ListGrants(r.Context(), id)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	views := make([]secretGrantResponse, 0, len(items))
	for _, item := range items {
		views = append(views, toSecretGrantView(item))
	}
	apiresp.OK(w, secretGrantListResponse{Items: views, Total: len(views)}, traceID)
}

// CreateSecretGrant 处理 POST .../grants。
func (h *Handler) CreateSecretGrant(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	a, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body createSecretGrantRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	var grant domain.SecretGrant
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		var cerr error
		grant, cerr = h.secrets.CreateGrant(ctx, app.CreateGrantInput{
			SecretID: id, ServiceIdentity: body.ServiceIdentity, ExpiresAt: body.ExpiresAt,
			Reason: body.Reason, Actor: a,
		})
		return cerr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toSecretGrantView(grant), traceID)
}

// RevokeSecretGrant 处理 POST .../grants/{grant_id}/revoke。
func (h *Handler) RevokeSecretGrant(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	a, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	grantID, err := parsePositive(r.PathValue("grant_id"), "grant_id")
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body revokeSecretGrantRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	var grant domain.SecretGrant
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		var cerr error
		grant, cerr = h.secrets.RevokeGrant(ctx, app.RevokeGrantInput{
			SecretID: id, GrantID: grantID, Reason: body.Reason, Actor: a,
		})
		return cerr
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toSecretGrantView(grant), traceID)
}

// ListSecretAccesses 处理 GET .../accesses。
func (h *Handler) ListSecretAccesses(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	page, err := pagination.ParseWith(r, h.pageCfg)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	items, total, err := h.secrets.ListAccesses(r.Context(), id, page.Limit(), page.Offset())
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	views := make([]secretAccessView, 0, len(items))
	for _, item := range items {
		views = append(views, secretAccessView{
			OccurredAt: formatTime(item.OccurredAt), ServiceIdentity: item.ServiceIdentity,
			SecretName: item.SecretName, SecretVersion: item.SecretVersion,
			Result: item.Result, TraceID: item.TraceID,
		})
	}
	apiresp.OK(w, secretAccessListResponse{Items: views, Total: total, Page: page.Page, PageSize: page.PageSize}, traceID)
}

// ResolveSecrets 处理 POST /internal/v1/configs/secrets/resolve。
func (h *Handler) ResolveSecrets(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	identity, err := resolveServiceIdentity(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body resolveSecretsRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	// 与配置 pull 同一套 namespace allowlist（按部署 env 判严）。
	if err := authorizeNamespace(h.deployEnv, identity, body.Namespace); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	items, err := h.secrets.Resolve(r.Context(), app.ResolveInput{
		Env: body.Env, Namespace: body.Namespace, Names: body.Names,
		ServiceIdentity: identity, TraceID: traceID,
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	views := make([]resolvedSecretView, 0, len(items))
	for _, item := range items {
		row := resolvedSecretView{
			Name: item.Name, Version: item.Version, Value: item.Value,
			LeaseExpiresAt: formatTime(item.LeaseExpiresAt),
			GraceVersion:   item.GraceVersion,
		}
		if item.GraceVersion != nil {
			grace := item.GraceValue
			row.GraceValue = &grace
		}
		views = append(views, row)
	}
	apiresp.OK(w, resolvedSecretListResponse{Items: views}, traceID)
}

// resolveServiceIdentity 按 Q11：优先证书 SAN；mTLS=require 时禁止裸 header。
func resolveServiceIdentity(r *http.Request) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("CONFIG_API_MTLS")))
	if mode == "" {
		mode = "off"
	}
	headerID := strings.TrimSpace(r.Header.Get("X-Service-Identity"))
	certID := ""
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		certID = identityFromCertificate(r.TLS.PeerCertificates[0])
	}
	switch mode {
	case "require":
		if certID == "" {
			return "", apperr.Forbidden("client certificate required")
		}
		return certID, nil
	case "optional":
		if certID != "" {
			return certID, nil
		}
		if headerID == "" {
			return "", apperr.Forbidden("service identity required")
		}
		return headerID, nil
	default: // off：本机 / 演练允许 header
		if headerID != "" {
			return headerID, nil
		}
		if certID != "" {
			return certID, nil
		}
		return "", apperr.Forbidden("service identity required")
	}
}

func identityFromCertificate(cert *x509.Certificate) string {
	if cert == nil {
		return ""
	}
	for _, uri := range cert.URIs {
		if uri != nil && uri.String() != "" {
			return uri.String()
		}
	}
	for _, dns := range cert.DNSNames {
		if strings.TrimSpace(dns) != "" {
			return dns
		}
	}
	return strings.TrimSpace(cert.Subject.CommonName)
}
