package httpapi

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ruoxizhnya/tellurion-kit/auth"
	"github.com/stretchr/testify/require"

	"tellurion-strategy/internal/asset"
	"tellurion-strategy/internal/registry"
)

// newRegistryServer 在带鉴权的资产服务上装配 V3 M2 T4 的登记读面（内存存储），
// 返回 (server, service token)。
func newRegistryServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	assets, err := asset.New(asset.Options{Store: asset.NewMemory()})
	require.NoError(t, err)
	reg, err := registry.NewService(registry.NewMemory(), assets)
	require.NoError(t, err)

	tokens := auth.NewTokenService(auth.Config{JWTSecret: []byte("t4-test-secret")})
	api, err := New(assets,
		WithAuthorizer(NewAuthorizer(tokens)),
		WithPromotionLog(asset.NewMemoryPromotionLog()),
		WithDefinitionRegistry(reg),
	)
	require.NoError(t, err)
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)
	return srv, serviceToken(t, tokens)
}

// 64 位小写 hex 夹具（与 internal/definition 的 golden 输入同值）。
const (
	regHexConfig    = "c1b2c3d4e5f60718c1b2c3d4e5f60718c1b2c3d4e5f60718c1b2c3d4e5f60718"
	regHexProtocol  = "d1b2c3d4e5f60718d1b2c3d4e5f60718d1b2c3d4e5f60718d1b2c3d4e5f60718"
	regHexUniverse  = "e1b2c3d4e5f60718e1b2c3d4e5f60718e1b2c3d4e5f60718e1b2c3d4e5f60718"
	regHexLabel     = "f1b2c3d4e5f60718f1b2c3d4e5f60718f1b2c3d4e5f60718f1b2c3d4e5f60718"
	regHexPortfolio = "0112233445566778011223344556677801122334455667780112233445566778"
)

// registerBody 是登记请求的合法载荷（坐标字段严格解码）。
func registerDefinitionBody(versionHash string) map[string]any {
	return map[string]any{
		"version":      "v1",
		"version_hash": versionHash,
		"protocol_ref": map[string]any{"protocol_id": "proto-mom", "version": "v1", "content_hash": regHexProtocol},
		"universe_ref": map[string]any{"id": "universe_cn", "version": "v1", "content_hash": regHexUniverse},
		"label_ref":    map[string]any{"id": "label_ret_5d", "version": "v1", "content_hash": regHexLabel},
		"signal_refs": []map[string]any{
			{"factor_id": "alpha_1d", "version": "v2"},
			{"factor_id": "vol_20d", "version": "v1"},
		},
		"portfolio_ref":   map[string]any{"policy_id": "equal_v1", "version": "v1", "content_hash": regHexPortfolio},
		"risk_policy_ref": nil,
		"execution_ref":   "next_open",
		"cost_model_ref":  "fees/ashare@v1",
		"config_hash":     regHexConfig,
	}
}

// freezeBody 是冻结请求的合法载荷（不含 freeze_id / set_hash）。
func freezeBody(definitionHash, artifactHash, versionHash string) map[string]any {
	return map[string]any{
		"definition_hash": definitionHash,
		"artifact_hash":   artifactHash,
		"version_hash":    versionHash,
		"protocol_ref":    "orchestration.research/protocol/m2-t4/v1",
		"evidence_id":     strings.Repeat("b", 32),
		"evidence_hash":   strings.Repeat("a", 64),
		"review_refs":     []string{"report://analytics/m2/investment#1", "report://analytics/m2/technical#1"},
		"approved_by":     "dave.approver",
		"approved_at":     "2026-12-07T12:00:00Z",
	}
}

// setupRegistered 建一个 wasm 策略（带 artifact）并登记聚合，返回
// (strategy_id, version_hash, definition_hash, artifact_hash)。
func setupRegistered(t *testing.T, srv *httptest.Server, h map[string]string) (string, string, string, string) {
	t.Helper()
	id := createWasm(t, srv, h, "on_bar/2", "market")
	version := putSource(t, srv, h, id, "package strategy")

	wasm := wasmWithImports("env.get_bar")
	registered := call(t, srv, http.MethodPost, "/internal/strategies/"+id+"/artifacts", map[string]any{
		"strategy_id":        id,
		"version_hash":       version,
		"artifact_hash":      asset.ArtifactHash(wasm),
		"carrier":            "wasm",
		"abi_version":        "on_bar/2",
		"toolchain":          "test-toolchain",
		"size_bytes":         len(wasm),
		"memory_limit_bytes": asset.MaxMemoryLimitBytes,
		"imports":            []string{"env.get_bar"},
		"bytes_base64":       base64.StdEncoding.EncodeToString(wasm),
	}, h)
	require.Equal(t, http.StatusCreated, registered.Status, registered.Body)

	resp := call(t, srv, http.MethodPost, "/api/strategies/"+id+"/definitions", registerDefinitionBody(version),
		h)
	require.Equal(t, http.StatusCreated, resp.Status, resp.Body)
	body := decodeObject(t, resp.Body)
	definitionHash, _ := body["definition_hash"].(string)
	require.Len(t, definitionHash, 64)
	def := body["definition"].(map[string]any)
	artifactHash, _ := def["code_artifact_hash"].(string)
	return id, version, definitionHash, artifactHash
}

// TestHTTP_DefinitionRegisterAndRead 登记（201）→ 幂等（200）→ 读面复算（200）
// → 缺参 400 → 未登记 404。
func TestHTTP_DefinitionRegisterAndRead(t *testing.T) {
	srv, token := newRegistryServer(t)
	h := map[string]string{"Authorization": "Bearer " + token}
	id, version, definitionHash, _ := setupRegistered(t, srv, h)

	// 同 hash 同载荷重登记 ⇒ 幂等 200。
	resp := call(t, srv, http.MethodPost, "/api/strategies/"+id+"/definitions", registerDefinitionBody(version), h)
	require.Equal(t, http.StatusOK, resp.Status, resp.Body)
	require.Equal(t, definitionHash, decodeObject(t, resp.Body)["definition_hash"])

	// 未知字段严格解码 ⇒ 400。
	bad := registerDefinitionBody(version)
	bad["sneaky"] = true
	wantErrorCode(t, call(t, srv, http.MethodPost, "/api/strategies/"+id+"/definitions", bad, h),
		http.StatusBadRequest, "invalid_request")

	// 读面：复算相等。
	resp = call(t, srv, http.MethodGet, "/api/strategy-definitions/"+id+"?definition_hash="+definitionHash, nil, nil)
	require.Equal(t, http.StatusOK, resp.Status, resp.Body)
	def := decodeObject(t, resp.Body)
	require.Equal(t, definitionHash, def["definition_hash"])

	// 缺 definition_hash ⇒ 400；未登记 ⇒ 404。
	wantErrorCode(t, call(t, srv, http.MethodGet, "/api/strategy-definitions/"+id, nil, nil),
		http.StatusBadRequest, "invalid_request")
	wantErrorCode(t, call(t, srv, http.MethodGet, "/api/strategy-definitions/"+id+"?definition_hash="+strings.Repeat("9", 64), nil, nil),
		http.StatusNotFound, "definition_not_found")
}

// TestHTTP_FreezeUnfreezeLifecycle 冻结 201 → 重复 409 already_frozen → 解冻缺
// 审计 400 → 解冻 200 → frozen-state 回 null active；再冻结 OK。
func TestHTTP_FreezeUnfreezeLifecycle(t *testing.T) {
	srv, token := newRegistryServer(t)
	h := map[string]string{"Authorization": "Bearer " + token}
	id, version, definitionHash, artifactHash := setupRegistered(t, srv, h)

	resp := call(t, srv, http.MethodPost, "/api/strategy-definitions/"+id+"/freeze",
		freezeBody(definitionHash, artifactHash, version), h)
	require.Equal(t, http.StatusCreated, resp.Status, resp.Body)
	body := decodeObject(t, resp.Body)
	require.Len(t, body["freeze_id"], 32)
	require.Len(t, body["set_hash"], 64)

	// 重复冻结 ⇒ already_frozen。
	wantErrorCode(t, call(t, srv, http.MethodPost, "/api/strategy-definitions/"+id+"/freeze",
		freezeBody(definitionHash, artifactHash, version), h), http.StatusConflict, "already_frozen")

	// 指向未登记定义 ⇒ definition_not_registered。
	unregistered := freezeBody(strings.Repeat("9", 64), artifactHash, version)
	wantErrorCode(t, call(t, srv, http.MethodPost, "/api/strategy-definitions/"+id+"/freeze", unregistered, h),
		http.StatusConflict, "definition_not_registered")

	// 解冻缺审计 ⇒ unfreeze_audit_missing。
	for _, partial := range []map[string]any{
		{"actor": "alice", "reason": "换协议"},
		{"reason": "换协议", "ref": "ticket://ops/1"},
		{"actor": "alice", "ref": "ticket://ops/1"},
	} {
		wantErrorCode(t, call(t, srv, http.MethodPost, "/api/strategy-definitions/"+id+"/unfreeze", partial, h),
			http.StatusBadRequest, "unfreeze_audit_missing")
	}

	// 解冻成功（200）后再解冻 ⇒ not_frozen。
	resp = call(t, srv, http.MethodPost, "/api/strategy-definitions/"+id+"/unfreeze",
		map[string]any{"actor": "alice", "reason": "换协议", "ref": "ticket://ops/42"}, h)
	require.Equal(t, http.StatusOK, resp.Status, resp.Body)
	wantErrorCode(t, call(t, srv, http.MethodPost, "/api/strategy-definitions/"+id+"/unfreeze",
		map[string]any{"actor": "alice", "reason": "again", "ref": "ticket://ops/43"}, h),
		http.StatusConflict, "not_frozen")

	// frozen-state：active 回 null（不是缺键），history 保留旧冻结节。
	resp = call(t, srv, http.MethodGet, "/api/strategy-definitions/"+id+"/frozen-state", nil, nil)
	require.Equal(t, http.StatusOK, resp.Status, resp.Body)
	state := decodeObject(t, resp.Body)
	require.Nil(t, state["active"])
	history, ok := state["history"].([]any)
	require.True(t, ok, "history 必须是数组（不是 null）")
	require.Len(t, history, 1)

	// 解冻后可再冻结（换批准时刻 ⇒ 新身份）。
	next := freezeBody(definitionHash, artifactHash, version)
	next["approved_at"] = "2026-12-07T13:00:00Z"
	resp = call(t, srv, http.MethodPost, "/api/strategy-definitions/"+id+"/freeze", next, h)
	require.Equal(t, http.StatusCreated, resp.Status, resp.Body)
}

// TestHTTP_FrozenWriteGuards 冻结期写入拒：登记不同定义 409 / 同 hash 放行 /
// deprecate 冻结版本 409。
func TestHTTP_FrozenWriteGuards(t *testing.T) {
	srv, token := newRegistryServer(t)
	h := map[string]string{"Authorization": "Bearer " + token}
	id, version, definitionHash, artifactHash := setupRegistered(t, srv, h)

	resp := call(t, srv, http.MethodPost, "/api/strategy-definitions/"+id+"/freeze",
		freezeBody(definitionHash, artifactHash, version), h)
	require.Equal(t, http.StatusCreated, resp.Status, resp.Body)

	// 冻结期登记不同定义（换 config_hash ⇒ 换 hash）⇒ strategy_frozen。
	different := registerDefinitionBody(version)
	different["config_hash"] = strings.Repeat("2", 64)
	wantErrorCode(t, call(t, srv, http.MethodPost, "/api/strategies/"+id+"/definitions", different, h),
		http.StatusConflict, "strategy_frozen")

	// 同 hash 重登记幂等放行（200）。
	resp = call(t, srv, http.MethodPost, "/api/strategies/"+id+"/definitions", registerDefinitionBody(version), h)
	require.Equal(t, http.StatusOK, resp.Status, resp.Body)

	// 冻结期 deprecate 冻结版本 ⇒ strategy_frozen。
	wantErrorCode(t, call(t, srv, http.MethodPost, "/api/strategies/"+id+"/versions/"+version+"/deprecate", nil, h),
		http.StatusConflict, "strategy_frozen")

	// 解冻后 deprecate 恢复 V2 语义（这里版本未 promote，业务错误不再是 strategy_frozen）。
	resp = call(t, srv, http.MethodPost, "/api/strategy-definitions/"+id+"/unfreeze",
		map[string]any{"actor": "alice", "reason": "换协议", "ref": "ticket://ops/42"}, h)
	require.Equal(t, http.StatusOK, resp.Status, resp.Body)
	resp = call(t, srv, http.MethodPost, "/api/strategies/"+id+"/versions/"+version+"/deprecate", nil, h)
	require.Equal(t, http.StatusConflict, resp.Status)
	require.NotEqual(t, "strategy_frozen", decodeObject(t, resp.Body)["code"])
}

// TestHTTP_RegistryUnavailable 新端点在未装配 registry 时 503，不伪装成 404。
func TestHTTP_RegistryUnavailable(t *testing.T) {
	srv := newNoSecretServer(t, NewOpenAccessAuthorizer())
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/strategies/st_x/definitions"},
		{http.MethodGet, "/api/strategy-definitions/st_x"},
		{http.MethodGet, "/api/strategy-definitions/st_x/frozen-state"},
		{http.MethodPost, "/api/strategy-definitions/st_x/freeze"},
		{http.MethodPost, "/api/strategy-definitions/st_x/unfreeze"},
	} {
		wantErrorCode(t, call(t, srv, tc.method, tc.path, map[string]any{}, nil),
			http.StatusServiceUnavailable, "registry_unavailable")
	}
}

// TestHTTP_DefinitionRoutesAuthPosture 三条写端点在无 secret 进程上是 503
// auth_unavailable（而不是公开），两条读端点保持公开。
func TestHTTP_DefinitionRoutesAuthPosture(t *testing.T) {
	// 无 secret 的 token 服务 = 受保护路由 503 auth_unavailable（三态表第 1 态）。
	tokens := auth.NewTokenService(auth.Config{})
	srv := newNoSecretServer(t, NewAuthorizer(tokens))
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/strategies/st_x/definitions"},
		{http.MethodPost, "/api/strategy-definitions/st_x/freeze"},
		{http.MethodPost, "/api/strategy-definitions/st_x/unfreeze"},
	} {
		wantErrorCode(t, call(t, srv, tc.method, tc.path, map[string]any{}, nil),
			http.StatusServiceUnavailable, "auth_unavailable")
	}
	// 读端点公开（registry 未装配 ⇒ 503 registry_unavailable，请求进了 handler）。
	wantErrorCode(t, call(t, srv, http.MethodGet, "/api/strategy-definitions/st_x", nil, nil),
		http.StatusServiceUnavailable, "registry_unavailable")
}
