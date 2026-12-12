package rest_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/configcenter/transport/rest"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
	"github.com/admin-frame/admin-frame/pkg/pagination"
)

// seqIDs 是测试用确定性 ID 生成器。
type seqIDs struct {
	mu   sync.Mutex
	next int64
}

func (s *seqIDs) Next() (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return s.next, nil
}

func (s *seqIDs) NextString() (string, error) {
	next, err := s.Next()
	return strconv.FormatInt(next, 10), err
}

// quietEmitter 丢弃审计事件；审计语义由 app 层用例覆盖。
type quietEmitter struct{}

func (quietEmitter) Emit(context.Context, audit.Event) error { return nil }


// jsonSnowflakeID 从 JSON 解码后的 id 字段解析十进制雪花字符串。
func jsonSnowflakeID(t *testing.T, raw any) int64 {
	t.Helper()
	s, ok := raw.(string)
	if !ok {
		t.Fatalf("id type = %T, want string", raw)
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		t.Fatalf("invalid id %q: %v", s, err)
	}
	return id
}

// fixture 持有 Handler 与底层仓储，便于直接播种敏感项。
type fixture struct {
	handler *rest.Handler
	repos   *memory.Repositories
	ids     *seqIDs
}

// newFixture 构造内存仓储 + 两个键声明的 Handler。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	repos := memory.New()
	registry := spec.NewRegistry()
	registry.MustRegister(
		domain.KeySpec{
			Namespace: "platform", Key: "http.timeout", ValueType: domain.ValueTypeDuration,
			Default: json.RawMessage(`"10s"`), Description: "HTTP 超时", Owner: "team-platform", Reloadable: true,
		},
		domain.KeySpec{
			Namespace: "platform", Key: "log.level", ValueType: domain.ValueTypeString,
			Default: json.RawMessage(`"info"`), Description: "日志级别", Owner: "team-platform",
		},
	)
	ids := &seqIDs{next: 100}
	itemService, err := app.NewItemService(repos.Items, registry, quietEmitter{}, ids,
		app.Options{Service: "admin-api"})
	if err != nil {
		t.Fatalf("NewItemService() error = %v", err)
	}
	releaseService, err := app.NewReleaseService(repos.Items, repos.Releases, repos.Pointers,
		quietEmitter{}, ids, app.Options{Service: "admin-api"})
	if err != nil {
		t.Fatalf("NewReleaseService() error = %v", err)
	}
	handler, err := rest.NewHandler(rest.HandlerConfig{
		Items:      itemService,
		Releases:   releaseService,
		Specs:      registry,
		PageLimits: pagination.Config{DefaultPageSize: 20, MaxPageSize: 100},
	})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	return &fixture{handler: handler, repos: repos, ids: ids}
}

// adminRequestAs 构造带 A 端 Principal 的请求。
func adminRequestAs(subject, method, target, body string) *http.Request {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	principal := auth.Principal{Channel: "admin", SubjectID: subject}
	return request.WithContext(auth.WithPrincipal(request.Context(), principal))
}

type envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func decodeEnvelope(t *testing.T, recorder *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &env); err != nil {
		t.Fatalf("response is not valid JSON: %v (body=%s)", err, recorder.Body.String())
	}
	return env
}

// createItem 走 HTTP 创建配置键并返回 item 响应。
func (f *fixture) createItem(t *testing.T, subject, body string) map[string]any {
	t.Helper()
	request := adminRequestAs(subject, http.MethodPost, "/config/v1/items", body)
	recorder := httptest.NewRecorder()
	f.handler.CreateItem(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create item status = %d (body=%s)", recorder.Code, recorder.Body.String())
	}
	env := decodeEnvelope(t, recorder)
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode item: %v", err)
	}
	return data
}

// seedSensitiveItem 直接写仓储播种敏感项及其版本 1（管理面禁止写敏感明文）。
func (f *fixture) seedSensitiveItem(t *testing.T) (itemID, versionID int64) {
	t.Helper()
	now := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	itemID, err := f.ids.Next()
	if err != nil {
		t.Fatalf("Next() error = %v", err)
	}
	versionID, err = f.ids.Next()
	if err != nil {
		t.Fatalf("Next() error = %v", err)
	}
	item := domain.Item{
		ID: itemID, Env: domain.EnvProd, Namespace: "platform", Key: "smtp.password",
		ValueType: domain.ValueTypeString, Description: "SMTP 密码", Owner: "team-platform",
		Status: domain.ItemStatusActive, CurrentVersion: 1, Version: 1, Sensitive: true,
		CreatedBy: "system", UpdatedBy: "system", CreatedAt: now, UpdatedAt: now,
	}
	if err := f.repos.Items.Create(context.Background(), item); err != nil {
		t.Fatalf("seed item: %v", err)
	}
	raw, _ := json.Marshal("p@ssw0rd")
	version := domain.ItemVersion{
		ID: versionID, ItemID: itemID, Version: 1,
		ValueJSON: raw, ValueHash: domain.HashValueJSON(raw),
		ChangeSummary: "fixture", CreatedBy: "system", CreatedAt: now,
	}
	if err := f.repos.Items.AppendVersion(context.Background(), version); err != nil {
		t.Fatalf("seed version: %v", err)
	}
	return itemID, versionID
}

func TestTransitionItemStateMachine(t *testing.T) {
	f := newFixture(t)
	item := f.createItem(t, "u1", `{"env":"prod","namespace":"platform","key":"log.level","value":"info","owner":"team-platform"}`)
	itemID := jsonSnowflakeID(t, item["id"])
	version := int64(item["version"].(float64))

	transition := func(to string, expected int64) map[string]any {
		t.Helper()
		body := `{"to":"` + to + `","expected_version":` + strconv.FormatInt(expected, 10)
		if to == "archived" {
			body += `,"reason":"不再使用"`
		}
		body += `}`
		request := adminRequestAs("u1", http.MethodPost,
			"/config/v1/items/"+strconv.FormatInt(itemID, 10)+"/transition", body)
		request.SetPathValue("id", strconv.FormatInt(itemID, 10))
		recorder := httptest.NewRecorder()
		f.handler.TransitionItem(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("transition to %s status=%d body=%s", to, recorder.Code, recorder.Body.String())
		}
		env := decodeEnvelope(t, recorder)
		var data map[string]any
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return data
	}

	active := transition("active", version)
	if active["status"] != "active" {
		t.Fatalf("want active, got %v", active["status"])
	}
	deprecated := transition("deprecated", int64(active["version"].(float64)))
	if deprecated["status"] != "deprecated" {
		t.Fatalf("want deprecated, got %v", deprecated["status"])
	}
	archived := transition("archived", int64(deprecated["version"].(float64)))
	if archived["status"] != "archived" {
		t.Fatalf("want archived, got %v", archived["status"])
	}

	// archived 为终态，再迁应 409。
	body := `{"to":"active","expected_version":` + strconv.FormatInt(int64(archived["version"].(float64)), 10) + `}`
	request := adminRequestAs("u1", http.MethodPost,
		"/config/v1/items/"+strconv.FormatInt(itemID, 10)+"/transition", body)
	request.SetPathValue("id", strconv.FormatInt(itemID, 10))
	recorder := httptest.NewRecorder()
	f.handler.TransitionItem(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("archived→active want 409, got %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestCreateItemAndAppendValue(t *testing.T) {
	f := newFixture(t)

	item := f.createItem(t, "u1", `{"env":"prod","namespace":"platform","key":"http.timeout","value":"10s","owner":"team-platform"}`)
	if item["status"] != "draft" || item["current_version"] != float64(1) {
		t.Fatalf("unexpected item = %v", item)
	}
	if item["value"] != "10s" || item["value_hash"] == "" {
		t.Fatalf("detail must expose value for non-sensitive item: %v", item)
	}
	itemID := jsonSnowflakeID(t, item["id"])

	request := adminRequestAs("u1", http.MethodPut, "/config/v1/items/"+strconv.FormatInt(itemID, 10),
		`{"value":"20s","change_summary":"raise timeout","expected_version":1}`)
	request.SetPathValue("id", strconv.FormatInt(itemID, 10))
	recorder := httptest.NewRecorder()
	f.handler.UpdateValue(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("update value status = %d (body=%s)", recorder.Code, recorder.Body.String())
	}
	env := decodeEnvelope(t, recorder)
	var updated map[string]any
	if err := json.Unmarshal(env.Data, &updated); err != nil {
		t.Fatalf("decode updated item: %v", err)
	}
	if updated["current_version"] != float64(2) || updated["value"] != "20s" {
		t.Fatalf("unexpected updated item = %v", updated)
	}

	// 版本列表与单版本均可读。
	versions := adminRequestAs("u1", http.MethodGet, "/config/v1/items/1/versions", "")
	versions.SetPathValue("id", strconv.FormatInt(itemID, 10))
	versionsRecorder := httptest.NewRecorder()
	f.handler.ListVersions(versionsRecorder, versions)
	if versionsRecorder.Code != http.StatusOK {
		t.Fatalf("list versions status = %d", versionsRecorder.Code)
	}
	var versionList struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, versionsRecorder).Data, &versionList); err != nil {
		t.Fatalf("decode versions: %v", err)
	}
	if len(versionList.Items) != 2 ||
		versionList.Items[0]["value"] != "10s" || versionList.Items[1]["value"] != "20s" {
		t.Fatalf("version list must return non-sensitive values: %+v", versionList.Items)
	}
}

func TestCreateItemRejectsUndeclaredKey(t *testing.T) {
	f := newFixture(t)
	request := adminRequestAs("u1", http.MethodPost, "/config/v1/items",
		`{"env":"prod","namespace":"billing","key":"billing.cycle","value":"monthly"}`)
	recorder := httptest.NewRecorder()
	f.handler.CreateItem(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("undeclared key status = %d (body=%s)", recorder.Code, recorder.Body.String())
	}
	if code := decodeEnvelope(t, recorder).Code; code != 40000 {
		t.Fatalf("undeclared key code = %d, want 40000", code)
	}
}

func TestPaginationRejectsOversizedPage(t *testing.T) {
	f := newFixture(t)
	request := adminRequestAs("u1", http.MethodGet,
		"/config/v1/items?env=prod&namespace=platform&page=1&page_size=101", "")
	recorder := httptest.NewRecorder()
	f.handler.ListItems(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("page_size=101 status = %d (body=%s)", recorder.Code, recorder.Body.String())
	}
}

func TestListItemsKeywordValueAndAll(t *testing.T) {
	f := newFixture(t)
	f.createItem(t, "u1", `{"env":"prod","namespace":"platform","key":"log.level","value":"info","owner":"team-platform"}`)
	f.seedSensitiveItem(t)

	plain := adminRequestAs("u1", http.MethodGet,
		"/config/v1/items?env=prod&namespace=platform&keyword=LEVEL", "")
	plainRecorder := httptest.NewRecorder()
	f.handler.ListItems(plainRecorder, plain)
	if plainRecorder.Code != http.StatusOK {
		t.Fatalf("keyword status = %d body=%s", plainRecorder.Code, plainRecorder.Body.String())
	}
	var plainData struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, plainRecorder).Data, &plainData); err != nil {
		t.Fatalf("decode keyword list: %v", err)
	}
	if plainData.Total != 1 || plainData.Items[0]["key"] != "log.level" {
		t.Fatalf("keyword list = %+v", plainData)
	}
	if _, exists := plainData.Items[0]["value"]; exists {
		t.Fatal("list must omit value unless include_value=true")
	}

	withValue := adminRequestAs("u1", http.MethodGet,
		"/config/v1/items?env=prod&namespace=platform&keyword=log.level&include_value=true", "")
	valueRecorder := httptest.NewRecorder()
	f.handler.ListItems(valueRecorder, withValue)
	if valueRecorder.Code != http.StatusOK {
		t.Fatalf("include_value status = %d body=%s", valueRecorder.Code, valueRecorder.Body.String())
	}
	var valueData struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, valueRecorder).Data, &valueData); err != nil {
		t.Fatalf("decode include_value list: %v", err)
	}
	if valueData.Items[0]["value"] != "info" || valueData.Items[0]["value_hash"] == "" {
		t.Fatalf("include_value item = %+v", valueData.Items[0])
	}

	sensitive := adminRequestAs("u1", http.MethodGet,
		"/config/v1/items?env=prod&namespace=platform&keyword=password&include_value=true", "")
	sensitiveRecorder := httptest.NewRecorder()
	f.handler.ListItems(sensitiveRecorder, sensitive)
	if sensitiveRecorder.Code != http.StatusOK {
		t.Fatalf("sensitive list status = %d body=%s", sensitiveRecorder.Code, sensitiveRecorder.Body.String())
	}
	var sensitiveData struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, sensitiveRecorder).Data, &sensitiveData); err != nil {
		t.Fatalf("decode sensitive list: %v", err)
	}
	if len(sensitiveData.Items) != 1 {
		t.Fatalf("sensitive keyword list = %+v", sensitiveData.Items)
	}
	if _, exists := sensitiveData.Items[0]["value"]; exists {
		t.Fatalf("sensitive list must not expose value: %+v", sensitiveData.Items[0])
	}
	if _, exists := sensitiveData.Items[0]["value_hash"]; exists {
		t.Fatalf("sensitive list must not expose value_hash: %+v", sensitiveData.Items[0])
	}

	tooLong := adminRequestAs("u1", http.MethodGet,
		"/config/v1/items?env=prod&namespace=platform&keyword="+strings.Repeat("k", 65), "")
	longRecorder := httptest.NewRecorder()
	f.handler.ListItems(longRecorder, tooLong)
	if longRecorder.Code != http.StatusBadRequest {
		t.Fatalf("long keyword status = %d", longRecorder.Code)
	}

	all := adminRequestAs("u1", http.MethodGet,
		"/config/v1/items?env=prod&namespace=platform&all=true&page_size=101", "")
	allRecorder := httptest.NewRecorder()
	f.handler.ListItems(allRecorder, all)
	if allRecorder.Code != http.StatusOK {
		t.Fatalf("all=true status = %d body=%s", allRecorder.Code, allRecorder.Body.String())
	}
	var allData struct {
		Total    int `json:"total"`
		Page     int `json:"page"`
		PageSize int `json:"page_size"`
		Items    []map[string]any
	}
	if err := json.Unmarshal(decodeEnvelope(t, allRecorder).Data, &allData); err != nil {
		t.Fatalf("decode all list: %v", err)
	}
	if allData.Total != 2 || allData.Page != 1 || allData.PageSize != 2 || len(allData.Items) != 2 {
		t.Fatalf("all=true page = %+v", allData)
	}
}

func TestSensitiveItemNeverReturnsValue(t *testing.T) {
	f := newFixture(t)
	itemID, _ := f.seedSensitiveItem(t)
	itemPath := strconv.FormatInt(itemID, 10)

	detail := adminRequestAs("u1", http.MethodGet, "/config/v1/items/"+itemPath, "")
	detail.SetPathValue("id", itemPath)
	detailRecorder := httptest.NewRecorder()
	f.handler.GetItem(detailRecorder, detail)
	if detailRecorder.Code != http.StatusOK {
		t.Fatalf("sensitive detail status = %d", detailRecorder.Code)
	}
	var item map[string]any
	if err := json.Unmarshal(decodeEnvelope(t, detailRecorder).Data, &item); err != nil {
		t.Fatalf("decode sensitive item: %v", err)
	}
	if _, exists := item["value"]; exists {
		t.Fatalf("sensitive item must not expose value: %v", item)
	}
	if item["value_hash"] == "" {
		t.Fatalf("sensitive item must expose value_hash: %v", item)
	}

	list := adminRequestAs("u1", http.MethodGet, "/config/v1/items/"+itemPath+"/versions", "")
	list.SetPathValue("id", itemPath)
	listRecorder := httptest.NewRecorder()
	f.handler.ListVersions(listRecorder, list)
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("sensitive versions status = %d", listRecorder.Code)
	}
	var listData struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, listRecorder).Data, &listData); err != nil {
		t.Fatalf("decode sensitive versions: %v", err)
	}
	if len(listData.Items) != 1 {
		t.Fatalf("sensitive versions count = %d", len(listData.Items))
	}
	if _, exists := listData.Items[0]["value"]; exists {
		t.Fatalf("sensitive version must not expose value: %v", listData.Items[0])
	}

	single := adminRequestAs("u1", http.MethodGet, "/config/v1/items/"+itemPath+"/versions/1", "")
	single.SetPathValue("id", itemPath)
	single.SetPathValue("version", "1")
	singleRecorder := httptest.NewRecorder()
	f.handler.GetVersion(singleRecorder, single)
	if singleRecorder.Code != http.StatusOK {
		t.Fatalf("sensitive version status = %d", singleRecorder.Code)
	}
	var version map[string]any
	if err := json.Unmarshal(decodeEnvelope(t, singleRecorder).Data, &version); err != nil {
		t.Fatalf("decode sensitive version: %v", err)
	}
	if _, exists := version["value"]; exists {
		t.Fatalf("sensitive version must not expose value: %v", version)
	}
}

func TestReleaseLifecycle(t *testing.T) {
	f := newFixture(t)
	item := f.createItem(t, "u1", `{"env":"prod","namespace":"platform","key":"log.level","value":"info","owner":"team-platform"}`)
	itemID := jsonSnowflakeID(t, item["id"])
	itemPath := strconv.FormatInt(itemID, 10)

	// 创建 draft 发布单。
	createRelease := func(version int64, name string) int64 {
		body, err := json.Marshal(map[string]any{
			"env": "prod", "namespace": "platform", "name": name, "strategy": "all",
			"entries": []map[string]any{{"item_id": strconv.FormatInt(itemID, 10), "item_version": version}},
		})
		if err != nil {
			t.Fatalf("marshal release body: %v", err)
		}
		request := adminRequestAs("u1", http.MethodPost, "/config/v1/releases", string(body))
		recorder := httptest.NewRecorder()
		f.handler.CreateRelease(recorder, request)
		if recorder.Code != http.StatusCreated {
			t.Fatalf("create release status = %d (body=%s)", recorder.Code, recorder.Body.String())
		}
		var data map[string]any
		if err := json.Unmarshal(decodeEnvelope(t, recorder).Data, &data); err != nil {
			t.Fatalf("decode release: %v", err)
		}
		return jsonSnowflakeID(t, data["id"])
	}
	publish := func(releaseID int64) {
		request := adminRequestAs("u3", http.MethodPost, "/config/v1/releases/1/publish", `{}`)
		request.SetPathValue("id", strconv.FormatInt(releaseID, 10))
		recorder := httptest.NewRecorder()
		f.handler.PublishRelease(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("publish release status = %d (body=%s)", recorder.Code, recorder.Body.String())
		}
	}

	releaseA := createRelease(1, "first release")
	publish(releaseA)

	// 追加值后创建第二个发布单并生效。
	updateRequest := adminRequestAs("u1", http.MethodPut, "/config/v1/items/"+itemPath,
		`{"value":"debug","change_summary":"debug","expected_version":1}`)
	updateRequest.SetPathValue("id", itemPath)
	updateRecorder := httptest.NewRecorder()
	f.handler.UpdateValue(updateRecorder, updateRequest)
	if updateRecorder.Code != http.StatusOK {
		t.Fatalf("update value status = %d (body=%s)", updateRecorder.Code, updateRecorder.Body.String())
	}
	releaseB := createRelease(2, "second release")
	publish(releaseB)

	// 回滚到 A：服务端按目标快照生成新 Release 并生效。
	rollbackRequest := adminRequestAs("u3", http.MethodPost, "/config/v1/releases/1/rollback",
		`{"reason":"rollback to first"}`)
	rollbackRequest.SetPathValue("id", strconv.FormatInt(releaseA, 10))
	rollbackRecorder := httptest.NewRecorder()
	f.handler.RollbackRelease(rollbackRecorder, rollbackRequest)
	if rollbackRecorder.Code != http.StatusOK {
		t.Fatalf("rollback status = %d (body=%s)", rollbackRecorder.Code, rollbackRecorder.Body.String())
	}
	var rollbackRelease map[string]any
	if err := json.Unmarshal(decodeEnvelope(t, rollbackRecorder).Data, &rollbackRelease); err != nil {
		t.Fatalf("decode rollback release: %v", err)
	}
	if rollbackRelease["status"] != "active" {
		t.Fatalf("rollback release status = %v", rollbackRelease["status"])
	}

	// 详情返回 items，不再包含 reviews。
	detail := adminRequestAs("u1", http.MethodGet, "/config/v1/releases/1", "")
	detail.SetPathValue("id", strconv.FormatInt(releaseA, 10))
	detailRecorder := httptest.NewRecorder()
	f.handler.GetRelease(detailRecorder, detail)
	if detailRecorder.Code != http.StatusOK {
		t.Fatalf("release detail status = %d", detailRecorder.Code)
	}
	var detailData map[string]any
	if err := json.Unmarshal(decodeEnvelope(t, detailRecorder).Data, &detailData); err != nil {
		t.Fatalf("decode release detail: %v", err)
	}
	if len(detailData["items"].([]any)) != 1 {
		t.Fatalf("release detail must include items: %v", detailData)
	}
	if _, ok := detailData["reviews"]; ok {
		t.Fatalf("release detail must not include reviews: %v", detailData)
	}
}

func TestListNamespacesAndItems(t *testing.T) {
	f := newFixture(t)
	f.createItem(t, "u1", `{"env":"prod","namespace":"platform","key":"log.level","value":"info","owner":"team-platform"}`)

	nsRequest := adminRequestAs("u1", http.MethodGet, "/config/v1/namespaces", "")
	nsRecorder := httptest.NewRecorder()
	f.handler.ListNamespaces(nsRecorder, nsRequest)
	if nsRecorder.Code != http.StatusOK {
		t.Fatalf("list namespaces status = %d (body=%s)", nsRecorder.Code, nsRecorder.Body.String())
	}
	keysRequest := adminRequestAs("u1", http.MethodGet, "/config/v1/namespaces/platform/keys", "")
	keysRecorder := httptest.NewRecorder()
	f.handler.ListDeclaredKeys(keysRecorder, keysRequest)
	if keysRecorder.Code != http.StatusOK {
		t.Fatalf("list declared keys status = %d (body=%s)", keysRecorder.Code, keysRecorder.Body.String())
	}
	var keysData struct {
		Items []struct {
			Key          string   `json:"key"`
			Group        string   `json:"group"`
			HotWhitelist bool     `json:"hot_whitelist"`
			ReloadMode   string   `json:"reload_mode"`
			RelatedKeys  []string `json:"related_keys"`
		} `json:"items"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, keysRecorder).Data, &keysData); err != nil {
		t.Fatalf("decode declared keys: %v", err)
	}
	hotByKey := map[string]bool{}
	groupByKey := map[string]string{}
	for _, item := range keysData.Items {
		hotByKey[item.Key] = item.HotWhitelist
		groupByKey[item.Key] = item.Group
		if item.RelatedKeys != nil {
			t.Fatalf("%s must omit related_keys when unset: %+v", item.Key, item.RelatedKeys)
		}
	}
	if groupByKey["log.level"] != "log" || groupByKey["http.timeout"] != "http" {
		t.Fatalf("default groups = %v", groupByKey)
	}
	if !hotByKey["log.level"] {
		t.Fatal("log.level must be on ADR-0015 hot whitelist")
	}
	if hotByKey["http.timeout"] {
		t.Fatal("http.timeout must not be on hot whitelist")
	}
	var nsData struct {
		Items []struct {
			Namespace string `json:"namespace"`
			Title     string `json:"title"`
			KeyCount  int    `json:"key_count"`
		} `json:"items"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, nsRecorder).Data, &nsData); err != nil {
		t.Fatalf("decode namespaces: %v", err)
	}
	if nsData.Total != len(nsData.Items) || nsData.Total == 0 {
		t.Fatalf("namespace total mismatch: total=%d items=%d", nsData.Total, len(nsData.Items))
	}
	var platformKeys int
	for _, entry := range nsData.Items {
		if entry.Namespace == "platform" {
			platformKeys = entry.KeyCount
			if entry.Title != "平台与基础设施" {
				t.Fatalf("platform title = %q", entry.Title)
			}
		}
	}
	if platformKeys != 2 {
		t.Fatalf("platform key_count = %d, want 2 (fixture registry)", platformKeys)
	}

	// 列表按 env / namespace / status 过滤，并回显分页参数。
	listRequest := adminRequestAs("u1", http.MethodGet,
		"/config/v1/items?env=prod&namespace=platform&status=draft&page=1&page_size=10", "")
	listRecorder := httptest.NewRecorder()
	f.handler.ListItems(listRecorder, listRequest)
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("list items status = %d (body=%s)", listRecorder.Code, listRecorder.Body.String())
	}
	var listData struct {
		Items    []map[string]any `json:"items"`
		Total    int              `json:"total"`
		Page     int              `json:"page"`
		PageSize int              `json:"page_size"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, listRecorder).Data, &listData); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if listData.Total != 1 || len(listData.Items) != 1 || listData.Page != 1 || listData.PageSize != 10 {
		t.Fatalf("item list mismatch: total=%d page=%d size=%d items=%+v",
			listData.Total, listData.Page, listData.PageSize, listData.Items)
	}
	// 列表只回显元数据；值必须走详情端点，避免批量泄漏。
	if _, exists := listData.Items[0]["value"]; exists {
		t.Fatalf("item list must not expose value: %+v", listData.Items[0])
	}

	// 无命中时 items 必须是空数组而不是 null，前端可直接渲染空态。
	emptyRequest := adminRequestAs("u1", http.MethodGet,
		"/config/v1/items?env=prod&namespace=platform&status=active", "")
	emptyRecorder := httptest.NewRecorder()
	f.handler.ListItems(emptyRecorder, emptyRequest)
	if emptyRecorder.Code != http.StatusOK {
		t.Fatalf("empty list status = %d", emptyRecorder.Code)
	}
	if !strings.Contains(emptyRecorder.Body.String(), `"items":[]`) {
		t.Fatalf("empty list must render []: %s", emptyRecorder.Body.String())
	}
}

func TestReleaseListAndInvalidRequests(t *testing.T) {
	f := newFixture(t)
	item := f.createItem(t, "u1", `{"env":"prod","namespace":"platform","key":"log.level","value":"info","owner":"team-platform"}`)
	itemID := jsonSnowflakeID(t, item["id"])

	releaseBody := `{"env":"prod","namespace":"platform","name":"list release","strategy":"all","entries":[{"item_id":"` +
		strconv.FormatInt(itemID, 10) + `","item_version":1}]}`
	createRequest := adminRequestAs("u1", http.MethodPost, "/config/v1/releases", releaseBody)
	createRecorder := httptest.NewRecorder()
	f.handler.CreateRelease(createRecorder, createRequest)
	if createRecorder.Code != http.StatusCreated {
		t.Fatalf("create release status = %d (body=%s)", createRecorder.Code, createRecorder.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(decodeEnvelope(t, createRecorder).Data, &created); err != nil {
		t.Fatalf("decode release: %v", err)
	}
	releaseID := jsonSnowflakeID(t, created["id"])

	listRequest := adminRequestAs("u1", http.MethodGet,
		"/config/v1/releases?env=prod&namespace=platform&status=draft&page=1&page_size=5", "")
	listRecorder := httptest.NewRecorder()
	f.handler.ListReleases(listRecorder, listRequest)
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("list releases status = %d (body=%s)", listRecorder.Code, listRecorder.Body.String())
	}
	var listData struct {
		Items    []map[string]any `json:"items"`
		Total    int              `json:"total"`
		Page     int              `json:"page"`
		PageSize int              `json:"page_size"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, listRecorder).Data, &listData); err != nil {
		t.Fatalf("decode releases: %v", err)
	}
	if listData.Total != 1 || len(listData.Items) != 1 || listData.Page != 1 || listData.PageSize != 5 {
		t.Fatalf("release list mismatch: total=%d page=%d size=%d items=%+v",
			listData.Total, listData.Page, listData.PageSize, listData.Items)
	}
	if listData.Items[0]["status"] != "draft" || jsonSnowflakeID(t, listData.Items[0]["id"]) != releaseID {
		t.Fatalf("release list item mismatch: %+v", listData.Items[0])
	}

	keywordRequest := adminRequestAs("u1", http.MethodGet,
		"/config/v1/releases?env=prod&namespace=platform&keyword=LIST&owner=u1", "")
	keywordRecorder := httptest.NewRecorder()
	f.handler.ListReleases(keywordRecorder, keywordRequest)
	if keywordRecorder.Code != http.StatusOK {
		t.Fatalf("keyword list status = %d (body=%s)", keywordRecorder.Code, keywordRecorder.Body.String())
	}

	cancelRequest := adminRequestAs("u1", http.MethodPost,
		"/config/v1/releases/"+strconv.FormatInt(releaseID, 10)+"/cancel",
		`{"reason":"需求变更"}`)
	cancelRequest.SetPathValue("id", strconv.FormatInt(releaseID, 10))
	cancelRecorder := httptest.NewRecorder()
	f.handler.CancelRelease(cancelRecorder, cancelRequest)
	if cancelRecorder.Code != http.StatusOK {
		t.Fatalf("cancel status = %d (body=%s)", cancelRecorder.Code, cancelRecorder.Body.String())
	}
	var cancelled map[string]any
	if err := json.Unmarshal(decodeEnvelope(t, cancelRecorder).Data, &cancelled); err != nil {
		t.Fatalf("decode cancelled: %v", err)
	}
	if cancelled["status"] != "cancelled" {
		t.Fatalf("cancelled status = %v", cancelled["status"])
	}

	// 非法与不存在的路径参数：400 与 404 必须区分，便于前端提示。
	cases := []struct {
		name   string
		id     string
		status int
	}{
		{name: "非数字 id", id: "abc", status: http.StatusBadRequest},
		{name: "零 id", id: "0", status: http.StatusBadRequest},
		{name: "不存在的 id", id: "999999", status: http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := adminRequestAs("u1", http.MethodGet, "/config/v1/releases/"+tc.id, "")
			request.SetPathValue("id", tc.id)
			recorder := httptest.NewRecorder()
			f.handler.GetRelease(recorder, request)
			if recorder.Code != tc.status {
				t.Fatalf("status = %d, want %d (body=%s)", recorder.Code, tc.status, recorder.Body.String())
			}
		})
	}

	// 空发布单必须 400：没有条目就没有快照语义。
	emptyEntries := adminRequestAs("u1", http.MethodPost, "/config/v1/releases",
		`{"env":"prod","namespace":"platform","name":"empty","strategy":"all","entries":[]}`)
	emptyRecorder := httptest.NewRecorder()
	f.handler.CreateRelease(emptyRecorder, emptyEntries)
	if emptyRecorder.Code != http.StatusBadRequest {
		t.Fatalf("empty entries status = %d (body=%s)", emptyRecorder.Code, emptyRecorder.Body.String())
	}

	// 陈旧 expected_version 必须 409，提示前端刷新后重试。
	staleRequest := adminRequestAs("u1", http.MethodPut, "/config/v1/items/1",
		`{"value":"debug","expected_version":99}`)
	staleRequest.SetPathValue("id", strconv.FormatInt(itemID, 10))
	staleRecorder := httptest.NewRecorder()
	f.handler.UpdateValue(staleRecorder, staleRequest)
	if staleRecorder.Code != http.StatusConflict {
		t.Fatalf("stale update status = %d (body=%s)", staleRecorder.Code, staleRecorder.Body.String())
	}

	// 不存在的版本号返回 404。
	missingVersion := adminRequestAs("u1", http.MethodGet, "/config/v1/items/1/versions/9", "")
	missingVersion.SetPathValue("id", strconv.FormatInt(itemID, 10))
	missingVersion.SetPathValue("version", "9")
	missingRecorder := httptest.NewRecorder()
	f.handler.GetVersion(missingRecorder, missingVersion)
	if missingRecorder.Code != http.StatusNotFound {
		t.Fatalf("missing version status = %d (body=%s)", missingRecorder.Code, missingRecorder.Body.String())
	}
}

// TestCreateReleaseRejectsGradualStrategy 守护 M1 契约：接口只接受全量发布。
func TestCreateReleaseRejectsGradualStrategy(t *testing.T) {
	f := newFixture(t)
	item := f.createItem(t, "u1", `{"env":"prod","namespace":"platform","key":"log.level","value":"info","owner":"team-platform"}`)
	itemID := jsonSnowflakeID(t, item["id"])

	body := `{"env":"prod","namespace":"platform","name":"灰度","strategy":"percentage",` +
		`"target_rule_json":"{\"percentage\":5000}","entries":[{"item_id":"` +
		strconv.FormatInt(itemID, 10) + `","item_version":1}]}`
	request := adminRequestAs("u1", http.MethodPost, "/config/v1/releases", body)
	recorder := httptest.NewRecorder()
	f.handler.CreateRelease(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("gradual strategy status = %d (body=%s)", recorder.Code, recorder.Body.String())
	}
	if code := decodeEnvelope(t, recorder).Code; code != 40000 {
		t.Fatalf("gradual strategy code = %d, want 40000", code)
	}
}
