package httpapi

import (
	"net/http"
	"testing"
)

// TestPromoteShadowGateHTTP 走完整 HTTP 面：替换线上基线必须携带影子对照，
// 放行后审计行落 baseline_identity_hash + shadow_report_ref（I-V25.P6）。
func TestPromoteShadowGateHTTP(t *testing.T) {
	compiler := &fakeCompiler{
		id:      "tinygo-test",
		bytes:   wasmWithImports("env.get_bar2"),
		imports: []string{"env.get_bar2"},
	}
	srv, _, tokens, audit := newAuthServer(t, compiler)
	headers := bearer(serviceToken(t, tokens))
	headers["X-Actor"] = "alice"

	id := createWasm(t, srv, headers, "on_bar/2", "market")
	promote := func(version string, body map[string]any) response {
		t.Helper()
		return call(t, srv, http.MethodPost, "/api/strategies/"+id+"/versions/"+version+"/promote", body, headers)
	}
	register := func(version string, wasm []byte, imports []string) string {
		t.Helper()
		resp := call(t, srv, http.MethodPost, "/internal/strategies/"+id+"/artifacts",
			registerBody(id, version, wasm, imports, "tc"), headers)
		wantStatus(t, resp, http.StatusCreated)
		hash, _ := decodeObject(t, resp.Body)["artifact_hash"].(string)
		wantStatus(t, call(t, srv, http.MethodPost,
			"/api/strategies/"+id+"/versions/"+version+"/validate", nil, headers), http.StatusOK)
		return hash
	}

	// 基线：第一个版本不带对照（建立基线）。
	v1 := putSource(t, srv, headers, id, "package strategy v1")
	a1 := register(v1, wasmWithImports("env.get_bar2"), []string{"env.get_bar2"})
	wantStatus(t, promote(v1, nil), http.StatusOK)

	// 替换：不带 shadow ⇒ 409 shadow_evidence_missing，且不写审计行。
	const reportRef = "reports/v2/E-V25-2/delta/st-http"
	v2 := putSource(t, srv, headers, id, "package strategy v2")
	a2 := register(v2, wasmWithImports("env.get_bar2", "env.emit_target2"),
		[]string{"env.emit_target2", "env.get_bar2"})
	wantErrorCode(t, promote(v2, nil), http.StatusConflict, "shadow_evidence_missing")
	if got := len(audit.Events()); got != 1 {
		t.Fatalf("audit rows after rejected replacement = %d, want 1 (only the baseline)", got)
	}

	identity := func(version, artifact string) map[string]any {
		return map[string]any{
			"strategy_id":   id,
			"version_hash":  version,
			"artifact_hash": artifact,
			"param_pack": map[string]any{
				"id": "pp_default", "hash": "1111111111111111111111111111111111111111111111111111111111111111",
			},
			"data_snapshot": map[string]any{
				"id": "snap_2026_11", "hash": "2222222222222222222222222222222222222222222222222222222222222222",
			},
			"engine_version": "core 2.0.0",
		}
	}
	body := map[string]any{
		"shadow": map[string]any{
			"report_ref": reportRef,
			"basis":      "out_of_sample",
			"baseline":   identity(v1, a1),
			"candidate":  identity(v2, a2),
			"metrics": []map[string]any{
				{"metric_id": "sharpe_net", "metric_caliber_id": "cal_sharpe_net_v1",
					"value": 0.42, "ci_low": 0.05, "ci_high": 0.79, "met": true},
			},
		},
	}
	wantStatus(t, promote(v2, body), http.StatusOK)

	events := audit.Events()
	if len(events) != 2 {
		t.Fatalf("audit rows = %d, want 2", len(events))
	}
	if events[1].BaselineIdentityHash == "" || events[1].ShadowReportRef != reportRef {
		t.Fatalf("audit shadow refs = %+v, want baseline hash + %q", events[1], reportRef)
	}

	// 读面同口径回两列（谁/何时/结论之外，还要答「凭哪份对照上的线」）。
	resp := call(t, srv, http.MethodGet, "/api/strategies/"+id+"/promotions", nil, nil)
	wantStatus(t, resp, http.StatusOK)
	rows := decodeList(t, resp.Body)
	if len(rows) != 2 {
		t.Fatalf("audit read rows = %d, want 2 (body: %s)", len(rows), resp.Body)
	}
	if got, _ := rows[0]["shadow_report_ref"].(string); got != reportRef {
		t.Fatalf("audit read shadow_report_ref = %q, want %q", got, reportRef)
	}
	if got, _ := rows[0]["baseline_identity_hash"].(string); got != events[1].BaselineIdentityHash {
		t.Fatalf("audit read baseline_identity_hash = %q, want %q", got, events[1].BaselineIdentityHash)
	}
}
