package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	contractlifecycle "github.com/ruoxizhnya/tellurion-contracts/lifecycle"
	"github.com/ruoxizhnya/tellurion-kit/auth"

	"tellurion-strategy/internal/asset"
	"tellurion-strategy/internal/lifecycle"
)

const testLifecycleDefinition = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// newLifecycleServer 装配一个带生命周期账的服务（内存资产 + 内存迁移账）。
func newLifecycleServer(t *testing.T, opts ...Option) (*httptest.Server, *auth.TokenService) {
	t.Helper()
	svc, err := asset.New(asset.Options{Store: asset.NewMemory()})
	if err != nil {
		t.Fatalf("asset.New: %v", err)
	}
	store := lifecycle.NewMemory()
	ledger, err := lifecycle.NewService(store)
	if err != nil {
		t.Fatalf("lifecycle.NewService: %v", err)
	}
	tokens := auth.NewTokenService(auth.Config{JWTSecret: []byte("lifecycle-test-secret")})
	all := append([]Option{
		WithAuthorizer(NewAuthorizer(tokens)),
		WithLifecycle(ledger),
	}, opts...)
	api, err := New(svc, all...)
	if err != nil {
		t.Fatalf("httpapi.New: %v", err)
	}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)
	return srv, tokens
}

// unsignedTransition 构造一条契约形状合法、指纹已算好的迁移（HTTP 腿用）。
func unsignedTransition(t *testing.T, id string, from, to contractlifecycle.State, decidedAt string) map[string]any {
	t.Helper()
	tr := contractlifecycle.Transition{
		TransitionID:   id,
		DefinitionHash: testLifecycleDefinition,
		From:           from,
		To:             to,
		Reason:         "读面 / 写面的 HTTP 腿",
		EvidenceRefs:   []string{"report://monitor/" + id},
		Actor:          "alice",
		Approver:       "bob",
		DecidedAt:      decidedAt,
	}
	hash, err := tr.ComputeHash()
	if err != nil {
		t.Fatalf("ComputeHash: %v", err)
	}
	tr.TransitionHash = hash
	raw, err := json.Marshal(tr)
	if err != nil {
		t.Fatalf("marshal transition: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal transition: %v", err)
	}
	return out
}

func lifecyclePath() string {
	return "/api/strategy-lifecycle/" + testLifecycleDefinition
}

// TestLifecycleReadFaceIsPublic：读面公开（端口隔离），空账时按隐式 active 回答。
func TestLifecycleReadFaceIsPublic(t *testing.T) {
	srv, _ := newLifecycleServer(t)
	resp := call(t, srv, http.MethodGet, lifecyclePath(), nil, nil)
	wantStatus(t, resp, http.StatusOK)
	body := decodeObject(t, resp.Body)
	if body["state"] != string(contractlifecycle.StateActive) {
		t.Fatalf("state = %v, want active (bootstrap)", body["state"])
	}
	if body["derived_from"] != lifecycle.DerivedFromBootstrap {
		t.Fatalf("derived_from = %v, want %q", body["derived_from"], lifecycle.DerivedFromBootstrap)
	}
	history, ok := body["history"].([]any)
	if !ok || len(history) != 0 {
		t.Fatalf("history = %v, want an empty array (not null)", body["history"])
	}
}

// TestLifecycleAppendRequiresAuth：无 secret（第 2 态）写面 503 auth_unavailable，
// 与既有写端点同口径；读面不受影响。
func TestLifecycleAppendRequiresAuth(t *testing.T) {
	svc, err := asset.New(asset.Options{Store: asset.NewMemory()})
	if err != nil {
		t.Fatalf("asset.New: %v", err)
	}
	ledger, err := lifecycle.NewService(lifecycle.NewMemory())
	if err != nil {
		t.Fatalf("lifecycle.NewService: %v", err)
	}
	api, err := New(svc,
		WithAuthorizer(NewAuthorizer(auth.NewTokenService(auth.Config{}))),
		WithLifecycle(ledger))
	if err != nil {
		t.Fatalf("httpapi.New: %v", err)
	}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)

	body := unsignedTransition(t, strings.Repeat("1", 32), contractlifecycle.StateActive, contractlifecycle.StateWatch, "2026-12-08T10:00:00Z")
	wantErrorCode(t, call(t, srv, http.MethodPost, lifecyclePath()+"/transitions", body, nil),
		http.StatusServiceUnavailable, "auth_unavailable")
	wantStatus(t, call(t, srv, http.MethodGet, lifecyclePath(), nil, nil), http.StatusOK)
}

// TestLifecycleAppendOverHTTP：service token 下写入 201，读面立刻反映新态。
func TestLifecycleAppendOverHTTP(t *testing.T) {
	srv, tokens := newLifecycleServer(t)
	headers := bearer(serviceToken(t, tokens))
	id := strings.Repeat("1", 32)
	body := unsignedTransition(t, id, contractlifecycle.StateActive, contractlifecycle.StateWatch, "2026-12-08T10:00:00Z")

	wantStatus(t, call(t, srv, http.MethodPost, lifecyclePath()+"/transitions", body, headers), http.StatusCreated)

	resp := call(t, srv, http.MethodGet, lifecyclePath(), nil, nil)
	wantStatus(t, resp, http.StatusOK)
	view := decodeObject(t, resp.Body)
	if view["state"] != string(contractlifecycle.StateWatch) {
		t.Fatalf("state = %v, want watch", view["state"])
	}
	if view["derived_from"] != lifecycle.DerivedFromTransitionPrefix+id {
		t.Fatalf("derived_from = %v, want transition:<id>", view["derived_from"])
	}
	history, _ := view["history"].([]any)
	if len(history) != 1 {
		t.Fatalf("history length = %d, want 1", len(history))
	}
}

// TestLifecycleAppendRejectsBadRequests：严格解码 / 路径与 body 不一致 / 非法边。
func TestLifecycleAppendRejectsBadRequests(t *testing.T) {
	srv, tokens := newLifecycleServer(t)
	headers := bearer(serviceToken(t, tokens))
	path := lifecyclePath() + "/transitions"

	t.Run("未知字段", func(t *testing.T) {
		body := unsignedTransition(t, strings.Repeat("2", 32), contractlifecycle.StateActive, contractlifecycle.StateWatch, "2026-12-08T10:00:00Z")
		body["to_state"] = "watch" // 契约没有这个字段：不得静默忽略
		wantErrorCode(t, call(t, srv, http.MethodPost, path, body, headers),
			http.StatusBadRequest, "invalid_request")
	})

	t.Run("definition_hash 与路径不一致", func(t *testing.T) {
		body := unsignedTransition(t, strings.Repeat("3", 32), contractlifecycle.StateActive, contractlifecycle.StateWatch, "2026-12-08T10:00:00Z")
		body["definition_hash"] = strings.Repeat("b", 64)
		wantErrorCode(t, call(t, srv, http.MethodPost, path, body, headers),
			http.StatusBadRequest, "invalid_request")
	})

	t.Run("跳级", func(t *testing.T) {
		body := unsignedTransition(t, strings.Repeat("4", 32), contractlifecycle.StateActive, contractlifecycle.StateReduced, "2026-12-08T10:00:00Z")
		wantErrorCode(t, call(t, srv, http.MethodPost, path, body, headers),
			http.StatusBadRequest, "invalid_request")
	})
}

// TestLifecycleAppendRejectsDuplicateAndStaleState：重放同一 id ⇒ 409 重复；
// 同一条边换 id 重放 ⇒ 409 当前态不符。
func TestLifecycleAppendRejectsDuplicateAndStaleState(t *testing.T) {
	srv, tokens := newLifecycleServer(t)
	headers := bearer(serviceToken(t, tokens))
	path := lifecyclePath() + "/transitions"
	id := strings.Repeat("5", 32)
	body := unsignedTransition(t, id, contractlifecycle.StateActive, contractlifecycle.StateWatch, "2026-12-08T10:00:00Z")

	wantStatus(t, call(t, srv, http.MethodPost, path, body, headers), http.StatusCreated)
	wantErrorCode(t, call(t, srv, http.MethodPost, path, body, headers),
		http.StatusConflict, "lifecycle_transition_duplicate")

	stale := unsignedTransition(t, strings.Repeat("6", 32), contractlifecycle.StateActive, contractlifecycle.StateWatch, "2026-12-08T10:00:01Z")
	wantErrorCode(t, call(t, srv, http.MethodPost, path, stale, headers),
		http.StatusConflict, "lifecycle_state_mismatch")
}

// TestLifecycleReadFaceUnavailableWhenUnwired：没装配账本时读面 503（读不到 ≠ 空账）。
func TestLifecycleReadFaceUnavailableWhenUnwired(t *testing.T) {
	svc, err := asset.New(asset.Options{Store: asset.NewMemory()})
	if err != nil {
		t.Fatalf("asset.New: %v", err)
	}
	api, err := New(svc)
	if err != nil {
		t.Fatalf("httpapi.New: %v", err)
	}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)
	wantErrorCode(t, call(t, srv, http.MethodGet, lifecyclePath(), nil, nil),
		http.StatusServiceUnavailable, "lifecycle_unavailable")
}
