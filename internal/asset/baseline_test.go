package asset

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// baselineFixture 是一份四项齐备的基线身份（V-25.P1）。
func baselineFixture() BaselineIdentity {
	return BaselineIdentity{
		StrategyID:    "st_momentum",
		VersionHash:   strings.Repeat("a", 64),
		ArtifactHash:  strings.Repeat("b", 64),
		ParamPack:     Ref{ID: "pp_default", Hash: strings.Repeat("c", 64)},
		DataSnapshot:  Ref{ID: "snap_2026_11", Hash: strings.Repeat("d", 64)},
		EngineVersion: "core 2.0.0",
		EstablishedAt: time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC),
	}
}

// TestBaselineIdentity 是 E-V25-1 的本仓入口：四项齐备才成立、同内容同 hash、
// 任一项变化即换身份，且只认「同一策略版本 + 同一 artifact」的线上状态。
func TestBaselineIdentity(t *testing.T) {
	t.Run("four legs are mandatory", func(t *testing.T) {
		base := baselineFixture()
		if err := base.Validate(); err != nil {
			t.Fatalf("valid baseline rejected: %v", err)
		}

		cases := map[string]func(*BaselineIdentity){
			"strategy id":   func(b *BaselineIdentity) { b.StrategyID = " " },
			"version hash":  func(b *BaselineIdentity) { b.VersionHash = "not-a-hash" },
			"artifact hash": func(b *BaselineIdentity) { b.ArtifactHash = "XYZ" },
			"param pack id": func(b *BaselineIdentity) { b.ParamPack.ID = "" },
			"param hash":    func(b *BaselineIdentity) { b.ParamPack.Hash = "" },
			"snapshot id":   func(b *BaselineIdentity) { b.DataSnapshot.ID = "" },
			"snapshot hash": func(b *BaselineIdentity) { b.DataSnapshot.Hash = "upstream" },
			"engine":        func(b *BaselineIdentity) { b.EngineVersion = "  " },
		}
		for name, mutate := range cases {
			candidate := baselineFixture()
			mutate(&candidate)
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidBaseline) {
				t.Fatalf("%s: Validate = %v, want ErrInvalidBaseline", name, err)
			}
			if _, err := candidate.IdentityHash(); !errors.Is(err, ErrInvalidBaseline) {
				t.Fatalf("%s: IdentityHash = %v, want the same fail-closed error", name, err)
			}
		}
	})

	t.Run("builtin baseline has no artifact", func(t *testing.T) {
		base := baselineFixture()
		base.ArtifactHash = ""
		if err := base.Validate(); err != nil {
			t.Fatalf("builtin baseline (empty artifact hash) rejected: %v", err)
		}
		if !base.MatchesActive(base.VersionHash, "") {
			t.Fatal("builtin baseline must match an active pointer with an empty artifact hash")
		}
	})

	t.Run("identity hash is content addressed", func(t *testing.T) {
		base := baselineFixture()
		h1, err := base.IdentityHash()
		if err != nil {
			t.Fatal(err)
		}
		if !isLowerHex64(h1) {
			t.Fatalf("identity hash %q is not 64 lowercase hex", h1)
		}
		again, _ := base.IdentityHash()
		if again != h1 {
			t.Fatalf("same identity produced %s and %s", h1, again)
		}

		// EstablishedAt 是元数据，不进 hash（同内容不同登记时刻仍是同一身份）。
		moved := baselineFixture()
		moved.EstablishedAt = moved.EstablishedAt.Add(48 * time.Hour)
		if h, _ := moved.IdentityHash(); h != h1 {
			t.Fatalf("EstablishedAt leaked into the identity hash: %s != %s", h, h1)
		}

		// 任一项变化都必须换身份 —— 逐项改，逐项不等。
		mutations := map[string]func(*BaselineIdentity){
			"strategy id":   func(b *BaselineIdentity) { b.StrategyID = "st_other" },
			"version hash":  func(b *BaselineIdentity) { b.VersionHash = strings.Repeat("e", 64) },
			"artifact hash": func(b *BaselineIdentity) { b.ArtifactHash = strings.Repeat("f", 64) },
			"param pack":    func(b *BaselineIdentity) { b.ParamPack.Hash = strings.Repeat("1", 64) },
			"snapshot":      func(b *BaselineIdentity) { b.DataSnapshot.ID = "snap_2026_12" },
			"engine":        func(b *BaselineIdentity) { b.EngineVersion = "core 2.0.1" },
		}
		for name, mutate := range mutations {
			candidate := baselineFixture()
			mutate(&candidate)
			h, err := candidate.IdentityHash()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if h == h1 {
				t.Fatalf("%s: identity hash unchanged after mutation (%s)", name, h)
			}
		}
	})

	t.Run("matches active only on the same version and artifact", func(t *testing.T) {
		base := baselineFixture()
		if !base.MatchesActive(base.VersionHash, base.ArtifactHash) {
			t.Fatal("baseline must match its own active pointer")
		}
		if base.MatchesActive(strings.Repeat("9", 64), base.ArtifactHash) {
			t.Fatal("a different active version must not match")
		}
		if base.MatchesActive(base.VersionHash, strings.Repeat("9", 64)) {
			t.Fatal("a different active artifact must not match")
		}
	})
}
