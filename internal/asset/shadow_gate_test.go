package asset

import (
	"context"
	"errors"
	"strings"
	"testing"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
)

// ─── 影子门禁（I-V25.P6）的测试脚手架 ─────────────────────────────

const (
	shadowParamPackHash = "1111111111111111111111111111111111111111111111111111111111111111"
	shadowSnapshotHash  = "2222222222222222222222222222222222222222222222222222222222222222"
)

// identityFor 造一条四项齐备的基线/候选身份。
func identityFor(strategyID, versionHash, artifactHash string) BaselineIdentity {
	return BaselineIdentity{
		StrategyID:    strategyID,
		VersionHash:   versionHash,
		ArtifactHash:  artifactHash,
		ParamPack:     Ref{ID: "pp_default", Hash: shadowParamPackHash},
		DataSnapshot:  Ref{ID: "snap_2026_11", Hash: shadowSnapshotHash},
		EngineVersion: "core 2.0.0",
	}
}

// healthyMetrics 是「预注册指标全部已判达标」的最小集合（阈值归 analytics 预注册，
// 本仓只判 Met 标记 —— 测试不自造阈值）。
func healthyMetrics() []ShadowMetric {
	return []ShadowMetric{
		{MetricID: "sharpe_net", CaliberID: "cal_sharpe_net_v1", Value: 0.42, CILow: 0.05, CIHigh: 0.79, Met: true},
		{MetricID: "max_drawdown", CaliberID: "cal_maxdd_v1", Value: 0.03, CILow: 0.01, CIHigh: 0.06, Met: true},
	}
}

// comparison 造一份样本外、指标全达标、基线与候选都指向给定版本的对照凭证。
func comparison(strategyID, baselineVersion, baselineArtifact, candidateVersion, candidateArtifact string) *ShadowComparison {
	return &ShadowComparison{
		ReportRef: "reports/v2/E-V25-2/delta/st_momentum-2026-12-01",
		Basis:     ShadowBasisOutOfSample,
		Baseline:  identityFor(strategyID, baselineVersion, baselineArtifact),
		Candidate: identityFor(strategyID, candidateVersion, candidateArtifact),
		Metrics:   healthyMetrics(),
	}
}

// validatedWasmVersion 造一个「源码 + artifact 已 validate」的候选版本，返回版本与 artifact hash。
func validatedWasmVersion(t *testing.T, svc *Service, defID, source string) (Version, string) {
	t.Helper()
	ctx := context.Background()
	v := mustPutSource(t, svc, defID, source)
	// 同一策略下 artifact 主键是 (strategy_id, artifact_hash)：不同版本必须给不同
	// 字节，否则第二个版本会撞上第一行的内容寻址主键。
	raw := wasmWithImports("env.get_bar2")
	if strings.Contains(source, "v2") {
		raw = wasmWithImports("env.get_bar2", "env.emit_target2")
	}
	hash := ArtifactHash(raw)
	if _, err := svc.RegisterArtifact(ctx, Artifact{
		StrategyID: defID, VersionHash: v.VersionHash, ArtifactHash: hash,
		Carrier: CarrierWASM, ABIVersion: "on_bar/2", Toolchain: "tc",
		SizeBytes: int64(len(raw)), MemoryLimitBytes: 64 << 20, Status: StatusBuilt,
		Storage: StorageInline, Bytes: raw,
	}); err != nil {
		t.Fatalf("RegisterArtifact: %v", err)
	}
	if _, err := svc.ValidateVersion(ctx, defID, v.VersionHash, ""); err != nil {
		t.Fatalf("ValidateVersion: %v", err)
	}
	return v, hash
}

// baselinePromoted 建一条线上基线（无对照 = 建立基线），返回版本与 artifact hash。
func baselinePromoted(t *testing.T, svc *Service, defID, source string) (Version, string) {
	t.Helper()
	v, hash := validatedWasmVersion(t, svc, defID, source)
	if _, err := svc.Promote(context.Background(), defID, v.VersionHash, "", nil); err != nil {
		t.Fatalf("establish baseline: %v", err)
	}
	return v, hash
}

// TestShadowGate_PG 在真库上验证两件只有 SQL 才能证明的事：
//  1. `promote` 把 `baseline_established` 置真（读回真库而不是内存投影）；
//  2. 审计行 `baseline_identity_hash` / `shadow_report_ref` 两列可写可读（CHAR 补空格需 trim）。
func TestShadowGate_PG(t *testing.T) {
	pg := openTestPG(t)
	ctx := context.Background()

	def := pgDefinition("st_shadow_pg")
	if err := pg.CreateDefinition(ctx, def); err != nil {
		t.Fatalf("CreateDefinition: %v", err)
	}
	versionHash := strings.Repeat("a", 64)
	if _, err := pg.SaveVersion(ctx, pgVersion(def.ID, versionHash, "package strategy")); err != nil {
		t.Fatalf("SaveVersion: %v", err)
	}
	raw := wasmWithImports("env.get_bar2")
	artifact := pgArtifact(def.ID, versionHash, "tc", raw)
	if _, err := pg.SaveArtifact(ctx, artifact); err != nil {
		t.Fatalf("SaveArtifact: %v", err)
	}
	if err := pg.UpdateStatus(ctx, def.ID, artifact.ArtifactHash, StatusBuilt, StatusValidated, "validated"); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	if err := pg.Promote(ctx, def.ID, versionHash, artifact.ArtifactHash, "promoted"); err != nil {
		t.Fatalf("Promote: %v", err)
	}
	stored, err := pg.GetDefinition(ctx, def.ID)
	if err != nil {
		t.Fatalf("GetDefinition: %v", err)
	}
	if !stored.BaselineEstablished || stored.ActiveVersionHash != versionHash {
		t.Fatalf("definition after promote = %+v, want active + baseline_established", stored)
	}

	identity := identityFor(def.ID, versionHash, artifact.ArtifactHash)
	identityHash, err := identity.IdentityHash()
	if err != nil {
		t.Fatalf("IdentityHash: %v", err)
	}
	const reportRef = "reports/v2/E-V25-2/delta/st-shadow-pg"
	if err := pg.RecordPromotion(ctx, PromotionEvent{
		StrategyID: def.ID, VersionHash: versionHash, ArtifactHash: artifact.ArtifactHash,
		Actor: "alice", Outcome: string(StatusPromoted),
		BaselineIdentityHash: identityHash, ShadowReportRef: reportRef,
	}); err != nil {
		t.Fatalf("RecordPromotion: %v", err)
	}
	rows, err := pg.ListPromotions(ctx, PromotionFilter{StrategyID: def.ID})
	if err != nil {
		t.Fatalf("ListPromotions: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("promotion rows = %d, want 1", len(rows))
	}
	if rows[0].BaselineIdentityHash != identityHash || rows[0].ShadowReportRef != reportRef {
		t.Fatalf("audit row = %+v, want identity hash %s + report %s", rows[0], identityHash, reportRef)
	}
}

func TestShadowGate(t *testing.T) {
	ctx := context.Background()

	t.Run("establishing a baseline needs no comparison", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		baselinePromoted(t, svc, def.ID, "src-v1")
		resolved, err := svc.Resolve(ctx, def.ID, "latest")
		if err != nil {
			t.Fatalf("resolve after establishment: %v", err)
		}
		if resolved.Status != StatusPromoted {
			t.Fatalf("resolve status = %s, want promoted", resolved.Status)
		}
	})

	t.Run("replacement without evidence is rejected", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		baselinePromoted(t, svc, def.ID, "src-v1")
		candidate, _ := validatedWasmVersion(t, svc, def.ID, "src-v2")
		if _, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", nil); !errors.Is(err, ErrShadowEvidenceMissing) {
			t.Fatalf("promote without evidence = %v, want ErrShadowEvidenceMissing", err)
		}
		resolved, _ := svc.Resolve(ctx, def.ID, "latest")
		if resolved.VersionHash == candidate.VersionHash {
			t.Fatal("a rejected replacement must not move the active pointer")
		}
	})

	t.Run("in-sample comparison is rejected", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		base, baseArtifact := baselinePromoted(t, svc, def.ID, "src-v1")
		candidate, candidateArtifact := validatedWasmVersion(t, svc, def.ID, "src-v2")
		evidence := comparison(def.ID, base.VersionHash, baseArtifact, candidate.VersionHash, candidateArtifact)
		evidence.Basis = ShadowBasisInSample
		if _, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", evidence); !errors.Is(err, ErrShadowInSample) {
			t.Fatalf("in-sample promote = %v, want ErrShadowInSample", err)
		}
	})

	t.Run("any unmet pre-registered metric is rejected", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		base, baseArtifact := baselinePromoted(t, svc, def.ID, "src-v1")
		candidate, candidateArtifact := validatedWasmVersion(t, svc, def.ID, "src-v2")
		evidence := comparison(def.ID, base.VersionHash, baseArtifact, candidate.VersionHash, candidateArtifact)
		evidence.Metrics[1].Met = false
		if _, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", evidence); !errors.Is(err, ErrShadowMetricsNotMet) {
			t.Fatalf("unmet metric promote = %v, want ErrShadowMetricsNotMet", err)
		}
	})

	t.Run("baseline must be the live one", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		base, baseArtifact := baselinePromoted(t, svc, def.ID, "src-v1")
		candidate, candidateArtifact := validatedWasmVersion(t, svc, def.ID, "src-v2")
		evidence := comparison(def.ID, base.VersionHash, baseArtifact, candidate.VersionHash, candidateArtifact)
		evidence.Baseline.VersionHash = strings.Repeat("7", 64) // 另一条基线
		if _, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", evidence); !errors.Is(err, ErrShadowBaselineMismatch) {
			t.Fatalf("stale baseline promote = %v, want ErrShadowBaselineMismatch", err)
		}
	})

	t.Run("candidate must be the promote target", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		base, baseArtifact := baselinePromoted(t, svc, def.ID, "src-v1")
		candidate, candidateArtifact := validatedWasmVersion(t, svc, def.ID, "src-v2")
		evidence := comparison(def.ID, base.VersionHash, baseArtifact, candidate.VersionHash, candidateArtifact)
		evidence.Candidate.ArtifactHash = strings.Repeat("8", 64) // 换字节的对照不能给本次目标背书
		if _, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", evidence); !errors.Is(err, ErrShadowCandidateMismatch) {
			t.Fatalf("mismatched candidate promote = %v, want ErrShadowCandidateMismatch", err)
		}
	})

	t.Run("evidence for another strategy is rejected", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		base, baseArtifact := baselinePromoted(t, svc, def.ID, "src-v1")
		candidate, candidateArtifact := validatedWasmVersion(t, svc, def.ID, "src-v2")
		evidence := comparison(def.ID, base.VersionHash, baseArtifact, candidate.VersionHash, candidateArtifact)
		evidence.Candidate.StrategyID = "st_other"
		if _, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", evidence); !errors.Is(err, ErrShadowCandidateMismatch) {
			t.Fatalf("cross-strategy candidate = %v, want ErrShadowCandidateMismatch", err)
		}
	})

	t.Run("invalid evidence shape is rejected", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		base, baseArtifact := baselinePromoted(t, svc, def.ID, "src-v1")
		candidate, candidateArtifact := validatedWasmVersion(t, svc, def.ID, "src-v2")

		mutations := map[string]func(*ShadowComparison){
			"empty report ref": func(c *ShadowComparison) { c.ReportRef = " " },
			"unknown basis":    func(c *ShadowComparison) { c.Basis = "walk_forward" },
			"no metrics":       func(c *ShadowComparison) { c.Metrics = nil },
			"missing caliber":  func(c *ShadowComparison) { c.Metrics[0].CaliberID = "" },
			"reversed ci":      func(c *ShadowComparison) { c.Metrics[0].CILow, c.Metrics[0].CIHigh = 2, 1 },
			"duplicate metric": func(c *ShadowComparison) { c.Metrics[1].MetricID = c.Metrics[0].MetricID },
			"missing snapshot": func(c *ShadowComparison) { c.Baseline.DataSnapshot = Ref{} },
		}
		for name, mutate := range mutations {
			evidence := comparison(def.ID, base.VersionHash, baseArtifact, candidate.VersionHash, candidateArtifact)
			mutate(evidence)
			_, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", evidence)
			if !errors.Is(err, ErrShadowEvidenceInvalid) && !errors.Is(err, ErrInvalidBaseline) {
				t.Fatalf("%s: promote = %v, want a shape rejection", name, err)
			}
		}
	})

	t.Run("valid out-of-sample evidence promotes", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		base, baseArtifact := baselinePromoted(t, svc, def.ID, "src-v1")
		candidate, candidateArtifact := validatedWasmVersion(t, svc, def.ID, "src-v2")
		evidence := comparison(def.ID, base.VersionHash, baseArtifact, candidate.VersionHash, candidateArtifact)
		promoted, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", evidence)
		if err != nil {
			t.Fatalf("promote with valid evidence: %v", err)
		}
		if promoted.ArtifactHash != candidateArtifact || promoted.Status != StatusPromoted {
			t.Fatalf("promoted = %+v, want %s promoted", promoted, candidateArtifact)
		}
		resolved, err := svc.Resolve(ctx, def.ID, "latest")
		if err != nil {
			t.Fatalf("resolve after replacement: %v", err)
		}
		if resolved.VersionHash != candidate.VersionHash {
			t.Fatalf("active version = %s, want %s", resolved.VersionHash, candidate.VersionHash)
		}
	})

	t.Run("evidence without a live baseline is rejected", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		candidate, candidateArtifact := validatedWasmVersion(t, svc, def.ID, "src-v1")
		evidence := comparison(def.ID, strings.Repeat("3", 64), strings.Repeat("4", 64), candidate.VersionHash, candidateArtifact)
		if _, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", evidence); !errors.Is(err, ErrShadowBaselineMissing) {
			t.Fatalf("evidence without baseline = %v, want ErrShadowBaselineMissing", err)
		}
	})

	// 用户裁决（2026-12-01）：免比较路径只许在「从未建立过基线」时成立。
	// 建过基线后 active 被清空（deprecate / 被改状态）再 promote，必须显式拒绝，
	// 不得静默当成「重建基线」放行。
	t.Run("a cleared active pointer after a baseline cannot re-establish silently", func(t *testing.T) {
		svc, _ := newHarness(t, nil)
		def := mustCreateWasm(t, svc, "on_bar/2", contracts.ScopeMarket)
		base, _ := baselinePromoted(t, svc, def.ID, "src-v1")
		if _, err := svc.Deprecate(ctx, def.ID, base.VersionHash, ""); err != nil {
			t.Fatalf("deprecate: %v", err)
		}
		stored, err := svc.store.GetDefinition(ctx, def.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.ActiveVersionHash != "" || !stored.BaselineEstablished {
			t.Fatalf("definition after deprecate = %+v, want empty active + baseline_established", stored)
		}
		candidate, _ := validatedWasmVersion(t, svc, def.ID, "src-v2")
		if _, err := svc.Promote(ctx, def.ID, candidate.VersionHash, "", nil); !errors.Is(err, ErrBaselineHistoryGap) {
			t.Fatalf("re-establish after deprecate = %v, want ErrBaselineHistoryGap", err)
		}
	})

	t.Run("builtin replacement is gated too", func(t *testing.T) {
		svc, store := newHarness(t, nil)
		if _, err := svc.RegisterBuiltins(ctx); err != nil {
			t.Fatalf("RegisterBuiltins: %v", err)
		}
		seeded, err := store.GetDefinition(ctx, "momentum")
		if err != nil {
			t.Fatal(err)
		}
		human, err := svc.PutSource(ctx, "momentum", "momentum@builtin (ops override)")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Promote(ctx, "momentum", human.VersionHash, "", nil); !errors.Is(err, ErrShadowEvidenceMissing) {
			t.Fatalf("builtin replacement without evidence = %v, want ErrShadowEvidenceMissing", err)
		}
		evidence := comparison("momentum", seeded.ActiveVersionHash, "", human.VersionHash, "")
		if _, err := svc.Promote(ctx, "momentum", human.VersionHash, "", evidence); err != nil {
			t.Fatalf("builtin replacement with evidence: %v", err)
		}
	})
}
