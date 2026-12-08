// Package model 是模型制品 / 校准 / 回退策略 / 服务配置的**账本与生命周期复用**
// （V3 M4 T2，设计 `tellurion-docs:docs/design/v3-0-m4-implementation-design.md`
// §5 / §7 / §8.1 / §10 T2）。
//
// 边界（ADR-053 / D-2 / D-4）：
//
//   - **形状不在本包**：五个纯形状（`ModelArtifactRef` / `CalibrationRecord` /
//     `ServingConfig` / `ModelEvaluation` / `FallbackPolicy`）与它们的 `Validate` /
//     canonical 全住 contracts `model`；本包只做 `Validate` 调用与持久化，不自造第二份词表。
//   - **状态机不在本包**：再训练 / 回退 / 退役**复用** `strategy.lifecycle_transitions`
//     的八态（`internal/lifecycle`，边表唯一真相在 contracts `lifecycle`）。主体键沿用
//     `definition_hash`；`artifact_hash` / `calibration_hash` 只写进迁移行的
//     `evidence_refs` 坐标（本包提供 `ArtifactCoordinate`），**不新增主键列、不建第二张状态表**。
//   - **append-only**：制品 / 校准 / 回退策略 / 服务配置只追加。本包不提供任何改写 / 移除
//     路径（守卫测试用反射与源码扫描钉住），重复身份由主键拒绝。
//   - **不做训练 / 不做推理 / 不做评估**：制品字节与权重按坐标存放（`weights_ref` /
//     `code_ref` / `train_data_ref` 由调用方给），预注册与计数归 orchestration，
//     扣费后增量与漂移报告归 analytics，确定性基线与推理宿主归 core。
//
// 未知枚举 / 未知字段一律 fail-closed：形状校验一律走 contracts `model.Validate`
// （族类五值 / 校准三值 / 回退动作闭集 / hash 复算）。
package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	contractlifecycle "github.com/ruoxizhnya/tellurion-contracts/lifecycle"
	contractmodel "github.com/ruoxizhnya/tellurion-contracts/model"

	"tellurion-strategy/internal/asset"
	"tellurion-strategy/internal/lifecycle"
)

// ArtifactRefScheme 是模型制品在迁移行 `evidence_refs` 里的坐标 scheme。
const ArtifactRefScheme = "model-artifact"

// ArtifactCoordinate 返回制品在迁移行 `evidence_refs` 里的坐标
// （`model-artifact://<definition_hash>/<artifact_hash>`）。
//
// 设计 §4.0 第 1 条：模型生命周期复用 `strategy.lifecycle_transitions`，主体键是
// `definition_hash`；制品身份只能以**坐标**形式进迁移行，不得升成主键列。
func ArtifactCoordinate(definitionHash, artifactHash string) string {
	return ArtifactRefScheme + "://" + definitionHash + "/" + artifactHash
}

// 哨兵族：每条 wire code 都有自己的哨兵（与 internal/lifecycle 同纪律）。
var (
	// ErrArtifactInvalid 是制品形状（含族类闭集与 hash 复算）不合法。
	ErrArtifactInvalid = errors.New("model: artifact does not satisfy the contract")
	// ErrCalibrationInvalid 是校准记录形状不合法。
	ErrCalibrationInvalid = errors.New("model: calibration does not satisfy the contract")
	// ErrServingInvalid 是服务配置形状不合法。
	ErrServingInvalid = errors.New("model: serving config does not satisfy the contract")
	// ErrFallbackPolicyInvalid 是回退策略形状不合法。
	ErrFallbackPolicyInvalid = errors.New("model: fallback policy does not satisfy the contract")

	// ErrDuplicateArtifact 是同一 `(definition_hash, artifact_hash)` 或同一 `artifact_id` 重登。
	ErrDuplicateArtifact = errors.New("model: artifact is already recorded")
	// ErrDuplicateCalibration 是同一 `calibration_id` 重登。
	ErrDuplicateCalibration = errors.New("model: calibration is already recorded")
	// ErrDuplicateFallbackPolicy 是同一 `policy_id` 重登。
	ErrDuplicateFallbackPolicy = errors.New("model: fallback policy is already recorded")
	// ErrDuplicateServing 是同一 `serving_id` 重登。
	ErrDuplicateServing = errors.New("model: serving config is already recorded")

	// ErrArtifactUnknown 是被引用的制品没有登记（校准 / 服务配置 / 回退 / 退役都要它存在）。
	ErrArtifactUnknown = errors.New("model: referenced artifact is not recorded")
	// ErrCalibrationUnknown 是被引用的校准记录没有登记。
	ErrCalibrationUnknown = errors.New("model: referenced calibration is not recorded")
	// ErrFallbackPolicyUnknown 是被引用的回退策略没有登记。
	ErrFallbackPolicyUnknown = errors.New("model: referenced fallback policy is not recorded")
	// ErrFallbackPolicyMismatch 是服务配置坐标里的 policy 身份与实际登记行对不上。
	ErrFallbackPolicyMismatch = errors.New("model: fallback_policy_ref does not match the recorded policy")

	// ErrIllegalEdge 是回退 / 退役要走的那条边不在 contracts 冻结的边表里（跳级一律拒）。
	ErrIllegalEdge = errors.New("model: lifecycle edge is not allowed")
	// ErrRollbackTargetMissing 是回退没有给 `rollback_to`（没有回退锚就不是回退）。
	ErrRollbackTargetMissing = errors.New("model: rollback requires rollback_to")
	// ErrEvidenceCoordinateMissing 是迁移行的 `evidence_refs` 没带上制品坐标。
	ErrEvidenceCoordinateMissing = errors.New("model: transition evidence_refs is missing the artifact coordinate")
	// ErrNotSuperseding 是再训练的迁移目标态不是 `superseded`。
	ErrNotSuperseding = errors.New("model: retrain must supersede the previous definition")
	// ErrRetrainSameDefinition 是再训练把新制品挂在被取代的同一定义身份下。
	ErrRetrainSameDefinition = errors.New("model: retrain must bind the new artifact to a new definition_hash")
	// ErrNotRetiring 是退役的迁移目标态不是 `retired`。
	ErrNotRetiring = errors.New("model: retire must target the retired state")

	// ErrInvalidIdentity 是身份字段不是「定长小写 hex」。
	ErrInvalidIdentity = errors.New("model: identity field must be lowercase hex of the fixed length")
	// ErrInvalidDefinitionHash 是 definition_hash 不是 64 位小写 hex。
	ErrInvalidDefinitionHash = fmt.Errorf("%w: definition_hash must be 64 lowercase hex characters", ErrInvalidIdentity)
	// ErrInvalidArtifactHash 是 artifact_hash 不是 64 位小写 hex。
	ErrInvalidArtifactHash = fmt.Errorf("%w: artifact_hash must be 64 lowercase hex characters", ErrInvalidIdentity)
)

// Store 是四本账的读写端口。**刻意没有 Update / Delete**：append-only 语义在接口形状上
// 就是不可违反的（守卫测试用反射钉住方法名）。
type Store interface {
	// InsertArtifact 追加一份制品；同一身份 / 同一 artifact_id 已存在即拒。
	InsertArtifact(ctx context.Context, ref contractmodel.ModelArtifactRef) error
	// Artifact 按 `(definition_hash, artifact_hash)` 读回一行；ok=false = 未登记。
	Artifact(ctx context.Context, definitionHash, artifactHash string) (contractmodel.ModelArtifactRef, bool, error)
	// Artifacts 升序返回该定义的全部制品（不删不滤：被取代的版本永久可读）。
	Artifacts(ctx context.Context, definitionHash string) ([]contractmodel.ModelArtifactRef, error)
	// ArtifactExists 报告 `artifact_hash` 是否被任何定义登记过。
	ArtifactExists(ctx context.Context, artifactHash string) (bool, error)

	// InsertCalibration 追加一条校准记录。
	InsertCalibration(ctx context.Context, rec contractmodel.CalibrationRecord) error
	// Calibrations 升序返回指向该制品的全部校准记录。
	Calibrations(ctx context.Context, artifactHash string) ([]contractmodel.CalibrationRecord, error)
	// CalibrationExists 报告 `calibration_id` 是否已登记。
	CalibrationExists(ctx context.Context, calibrationID string) (bool, error)

	// InsertFallbackPolicy 追加一份回退策略。
	InsertFallbackPolicy(ctx context.Context, policy contractmodel.FallbackPolicy) error
	// FallbackPolicy 按 `policy_id` 读回一份回退策略；ok=false = 未登记。
	FallbackPolicy(ctx context.Context, policyID string) (contractmodel.FallbackPolicy, bool, error)

	// InsertServing 追加一份服务配置。
	InsertServing(ctx context.Context, cfg contractmodel.ServingConfig) error
	// Servings 升序返回该制品的全部服务配置（历史配置永久可读）。
	Servings(ctx context.Context, artifactHash string) ([]contractmodel.ServingConfig, error)
}

// Transitioner 是生命周期迁移的唯一写入口（生产实现是 `internal/lifecycle.Service`：
// 契约 `Validate` + 历史性校验 + 读面派生，本包不复制那套判据）。
type Transitioner interface {
	// Current 返回该定义当前态与派生来源（无迁移行时为隐式 active）。
	Current(ctx context.Context, definitionHash string) (lifecycle.State, string, error)
	// Append 追加一次迁移（边表 / 当前态 / rollback_to 历史 / 冻结点由实现裁决）。
	Append(ctx context.Context, t lifecycle.Transition) error
}

// Service 是模型账本服务：契约校验 + 引用自洽校验 + 生命周期复用。
type Service struct {
	store       Store
	transitions Transitioner
}

// NewService 装配服务。store 或 transitions 为空即装配错误（不得静默退回「无存储」/
// 「无生命周期」，那会让再训练 / 回退 / 退役退化成只写一张表）。
func NewService(store Store, transitions Transitioner) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: model store is required", asset.ErrInvalidParameter)
	}
	if transitions == nil {
		return nil, fmt.Errorf("%w: lifecycle transitioner is required", asset.ErrInvalidParameter)
	}
	return &Service{store: store, transitions: transitions}, nil
}

// RegisterArtifact 追加一份模型制品。
//
// 制品身份由内容派生（contracts `Validate` 复算 `artifact_hash`）：改字节不换 hash 会
// 在这里被拒。同一 `(definition_hash, artifact_hash)` 重登 ⇒ `ErrDuplicateArtifact`
// （append-only：不覆盖历史行）。
func (s *Service) RegisterArtifact(ctx context.Context, ref contractmodel.ModelArtifactRef) error {
	if err := ref.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrArtifactInvalid, err)
	}
	return s.store.InsertArtifact(ctx, ref)
}

// Artifact 按 `(definition_hash, artifact_hash)` 读回制品；读面复算身份（存储损坏即拒）。
func (s *Service) Artifact(ctx context.Context, definitionHash, artifactHash string) (contractmodel.ModelArtifactRef, error) {
	if err := validateDefinitionHash(definitionHash); err != nil {
		return contractmodel.ModelArtifactRef{}, err
	}
	if err := validateHex("artifact_hash", artifactHash, 64); err != nil {
		return contractmodel.ModelArtifactRef{}, err
	}
	ref, ok, err := s.store.Artifact(ctx, definitionHash, artifactHash)
	if err != nil {
		return contractmodel.ModelArtifactRef{}, err
	}
	if !ok {
		return contractmodel.ModelArtifactRef{}, fmt.Errorf("%w: %s/%s", ErrArtifactUnknown, definitionHash, artifactHash)
	}
	if err := ref.Validate(); err != nil {
		return contractmodel.ModelArtifactRef{}, fmt.Errorf("%w: stored row %s: %v", ErrArtifactInvalid, artifactHash, err)
	}
	return ref, nil
}

// Artifacts 升序返回该定义的全部制品（终态 / 被取代后仍全量可读）。
func (s *Service) Artifacts(ctx context.Context, definitionHash string) ([]contractmodel.ModelArtifactRef, error) {
	if err := validateDefinitionHash(definitionHash); err != nil {
		return nil, err
	}
	rows, err := s.store.Artifacts(ctx, definitionHash)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return []contractmodel.ModelArtifactRef{}, nil
	}
	return rows, nil
}

// RegisterCalibration 追加一条校准记录（被校准制品必须已登记）。
func (s *Service) RegisterCalibration(ctx context.Context, rec contractmodel.CalibrationRecord) error {
	if err := rec.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrCalibrationInvalid, err)
	}
	exists, err := s.store.ArtifactExists(ctx, rec.ArtifactHash)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%w: calibration %s references artifact %s", ErrArtifactUnknown, rec.CalibrationID, rec.ArtifactHash)
	}
	return s.store.InsertCalibration(ctx, rec)
}

// Calibrations 升序返回指向该制品的全部校准记录。
func (s *Service) Calibrations(ctx context.Context, artifactHash string) ([]contractmodel.CalibrationRecord, error) {
	if err := validateHex("artifact_hash", artifactHash, 64); err != nil {
		return nil, err
	}
	rows, err := s.store.Calibrations(ctx, artifactHash)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return []contractmodel.CalibrationRecord{}, nil
	}
	for i, rec := range rows {
		if err := rec.Validate(); err != nil {
			return nil, fmt.Errorf("%w: stored row %s: %v", ErrCalibrationInvalid, rows[i].CalibrationID, err)
		}
	}
	return rows, nil
}

// RegisterFallbackPolicy 追加一份回退策略（三个触发点的闭集由契约判）。
func (s *Service) RegisterFallbackPolicy(ctx context.Context, policy contractmodel.FallbackPolicy) error {
	if err := policy.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrFallbackPolicyInvalid, err)
	}
	return s.store.InsertFallbackPolicy(ctx, policy)
}

// FallbackPolicy 按 `policy_id` 读回回退策略。
func (s *Service) FallbackPolicy(ctx context.Context, policyID string) (contractmodel.FallbackPolicy, error) {
	if err := validateHex("policy_id", policyID, 32); err != nil {
		return contractmodel.FallbackPolicy{}, err
	}
	policy, ok, err := s.store.FallbackPolicy(ctx, policyID)
	if err != nil {
		return contractmodel.FallbackPolicy{}, err
	}
	if !ok {
		return contractmodel.FallbackPolicy{}, fmt.Errorf("%w: %s", ErrFallbackPolicyUnknown, policyID)
	}
	if err := policy.Validate(); err != nil {
		return contractmodel.FallbackPolicy{}, fmt.Errorf("%w: stored row %s: %v", ErrFallbackPolicyInvalid, policyID, err)
	}
	return policy, nil
}

// RegisterServing 追加一份服务配置：制品 / 校准必须已登记，回退策略坐标必须与
// 已登记策略逐字对齐（`policy_id` + `content_hash` 都要对）。
func (s *Service) RegisterServing(ctx context.Context, cfg contractmodel.ServingConfig) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrServingInvalid, err)
	}
	artifactExists, err := s.store.ArtifactExists(ctx, cfg.ArtifactHash)
	if err != nil {
		return err
	}
	if !artifactExists {
		return fmt.Errorf("%w: serving %s references artifact %s", ErrArtifactUnknown, cfg.ServingID, cfg.ArtifactHash)
	}
	calibrationExists, err := s.store.CalibrationExists(ctx, cfg.CalibrationID)
	if err != nil {
		return err
	}
	if !calibrationExists {
		return fmt.Errorf("%w: serving %s references calibration %s", ErrCalibrationUnknown, cfg.ServingID, cfg.CalibrationID)
	}
	if err := s.checkFallbackPolicyRef(ctx, cfg); err != nil {
		return err
	}
	return s.store.InsertServing(ctx, cfg)
}

// checkFallbackPolicyRef 校验坐标指向的回退策略真实存在且 hash 一致。
//
// 形状层（`model-fallback://<policy_id>/<content_hash>`）由契约判；这里补的是
// **存在性 + 同一性**：坐标里的 hash 必须等于已登记策略的内容指纹，否则等于引用
// 了另一份策略（「回退策略被换掉但服务配置没变」这种漂移必须能被拒）。
func (s *Service) checkFallbackPolicyRef(ctx context.Context, cfg contractmodel.ServingConfig) error {
	rest := strings.TrimPrefix(cfg.FallbackPolicyRef, "model-fallback://")
	policyID, hash, ok := strings.Cut(rest, "/")
	if !ok {
		return fmt.Errorf("%w: %q", ErrServingInvalid, cfg.FallbackPolicyRef)
	}
	policy, found, err := s.store.FallbackPolicy(ctx, policyID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: serving %s references policy %s", ErrFallbackPolicyUnknown, cfg.ServingID, policyID)
	}
	if policy.ContentHash != hash {
		return fmt.Errorf("%w: ref hash %s but policy %s records %s",
			ErrFallbackPolicyMismatch, hash, policyID, policy.ContentHash)
	}
	return nil
}

// Servings 升序返回该制品的全部服务配置（历史配置永久可读）。
func (s *Service) Servings(ctx context.Context, artifactHash string) ([]contractmodel.ServingConfig, error) {
	if err := validateHex("artifact_hash", artifactHash, 64); err != nil {
		return nil, err
	}
	rows, err := s.store.Servings(ctx, artifactHash)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return []contractmodel.ServingConfig{}, nil
	}
	for _, cfg := range rows {
		if err := cfg.Validate(); err != nil {
			return nil, fmt.Errorf("%w: stored row %s: %v", ErrServingInvalid, cfg.ServingID, err)
		}
	}
	return rows, nil
}

// RetrainRequest 是一次再训练登记（设计 §8.1「再训练 = 新 artifact 版本 + 合法迁移边」）。
//
// 旧定义的迁移目标态必须是 `superseded`；新制品绑定**新的** `definition_hash`（被取代的
// 定义是终态，新版本只能从新定义身份的隐式 `active` 起）。
type RetrainRequest struct {
	// PreviousArtifactHash 是被取代的旧制品（必须已登记在 `Transition.DefinitionHash` 下）。
	PreviousArtifactHash string
	// Next 是新制品引用（必须已登记；其 `definition_hash` 是新的定义身份）。
	Next contractmodel.ModelArtifactRef
	// Transition 是对旧定义的取代迁移（`To` 必须是 `superseded`）。
	Transition lifecycle.Transition
}

// Retrain 登记一次再训练：校验两个制品都在账上、坐标写进迁移行，然后走合法迁移边。
//
// 顺序：目标态 → 新定义身份 → 旧 / 新制品存在 → 证据坐标 → 生命周期 `Append`
// （边表、当前态、`freeze_id` 归属由 `internal/lifecycle` 裁决）。
func (s *Service) Retrain(ctx context.Context, req RetrainRequest) error {
	tr := req.Transition
	if tr.To != lifecycle.StateSuperseded {
		return fmt.Errorf("%w: retrain targets %q", ErrNotSuperseding, tr.To)
	}
	if req.Next.DefinitionHash == tr.DefinitionHash {
		return fmt.Errorf("%w: both artifacts are bound to %s", ErrRetrainSameDefinition, tr.DefinitionHash)
	}
	if req.PreviousArtifactHash == req.Next.ArtifactHash {
		return fmt.Errorf("%w: previous and next artifact are the same", ErrRetrainSameDefinition)
	}
	if err := s.requireArtifact(ctx, tr.DefinitionHash, req.PreviousArtifactHash); err != nil {
		return err
	}
	if err := s.requireArtifact(ctx, req.Next.DefinitionHash, req.Next.ArtifactHash); err != nil {
		return err
	}
	if err := requireCoordinates(tr, ArtifactCoordinate(tr.DefinitionHash, req.PreviousArtifactHash),
		ArtifactCoordinate(req.Next.DefinitionHash, req.Next.ArtifactHash)); err != nil {
		return err
	}
	return s.transitions.Append(ctx, tr)
}

// RollbackRequest 是一次回退（设计 §8.1「回退走合法边，不得 suspended → active 跳级」）。
type RollbackRequest struct {
	// TargetArtifactHash 是回退到的历史制品（必须已登记在该定义下）。
	TargetArtifactHash string
	// Transition 是本次回退的迁移行（`RollbackTo` 必填，且必须是历史非终态）。
	Transition lifecycle.Transition
}

// Rollback 回退到历史制品：锚、目标制品、证据坐标、边表四项齐备才落迁移行。
func (s *Service) Rollback(ctx context.Context, req RollbackRequest) error {
	tr := req.Transition
	if strings.TrimSpace(tr.RollbackTo) == "" {
		return fmt.Errorf("%w: rollback %s → %s", ErrRollbackTargetMissing, tr.From, tr.To)
	}
	if err := s.requireArtifact(ctx, tr.DefinitionHash, req.TargetArtifactHash); err != nil {
		return err
	}
	if !contractlifecycle.IsAllowedTransition(tr.From, tr.To) {
		return fmt.Errorf("%w: %s → %s（回退也必须走八态边表，跳级一律拒）", ErrIllegalEdge, tr.From, tr.To)
	}
	if err := requireCoordinates(tr, ArtifactCoordinate(tr.DefinitionHash, req.TargetArtifactHash)); err != nil {
		return err
	}
	return s.transitions.Append(ctx, tr)
}

// RetireRequest 是一次退役（终态 `retired`，证据带本定义制品坐标）。
type RetireRequest struct {
	// ArtifactHash 是被退役定义的制品（必须已登记在该定义下）。
	ArtifactHash string
	// Transition 是本次退役的迁移行（`To` 必须是 `retired`，`freeze_id` 由契约要求）。
	Transition lifecycle.Transition
}

// Retire 退役一个定义：目标态必须是 `retired`，且迁移行带得回本定义的制品坐标。
func (s *Service) Retire(ctx context.Context, req RetireRequest) error {
	tr := req.Transition
	if tr.To != lifecycle.StateRetired {
		return fmt.Errorf("%w: retire targets %q", ErrNotRetiring, tr.To)
	}
	if err := s.requireArtifact(ctx, tr.DefinitionHash, req.ArtifactHash); err != nil {
		return err
	}
	if err := requireCoordinates(tr, ArtifactCoordinate(tr.DefinitionHash, req.ArtifactHash)); err != nil {
		return err
	}
	return s.transitions.Append(ctx, tr)
}

// requireArtifact 断言「该定义下这份制品已登记」。
func (s *Service) requireArtifact(ctx context.Context, definitionHash, artifactHash string) error {
	if err := validateDefinitionHash(definitionHash); err != nil {
		return err
	}
	if err := validateHex("artifact_hash", artifactHash, 64); err != nil {
		return err
	}
	_, ok, err := s.store.Artifact(ctx, definitionHash, artifactHash)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: %s/%s", ErrArtifactUnknown, definitionHash, artifactHash)
	}
	return nil
}

// requireCoordinates 断言迁移行的 `evidence_refs` 带齐给定坐标（制品身份只以坐标入账）。
func requireCoordinates(tr lifecycle.Transition, want ...string) error {
	for _, coordinate := range want {
		found := false
		for _, ref := range tr.EvidenceRefs {
			if strings.TrimSpace(ref) == coordinate {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%w: %s", ErrEvidenceCoordinateMissing, coordinate)
		}
	}
	return nil
}

// validateDefinitionHash 校验 definition_hash 形状（64 位小写 hex；空串即拒）。
func validateDefinitionHash(definitionHash string) error {
	if err := validateHex("definition_hash", definitionHash, 64); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidDefinitionHash, err)
	}
	return nil
}

// validateHex 校验「小写 hex + 定长」的身份字段。
func validateHex(field, value string, length int) error {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) != length {
		return fmt.Errorf("%w: %s got %q", ErrInvalidIdentity, field, value)
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return fmt.Errorf("%w: %s got %q", ErrInvalidIdentity, field, value)
	}
	return nil
}
