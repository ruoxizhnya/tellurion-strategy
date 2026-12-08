package model

import (
	"context"
	"sort"
	"sync"

	contractmodel "github.com/ruoxizhnya/tellurion-contracts/model"
)

// Memory 是 Store 的内存实现（并发安全、出入深拷贝）。语义与 PG 逐条对齐：
// 同身份重登即拒、读面按身份升序、历史只增不减。
type Memory struct {
	mu           sync.RWMutex
	artifacts    map[artifactKey]contractmodel.ModelArtifactRef
	calibrations map[string]contractmodel.CalibrationRecord // by calibration_id
	policies     map[string]contractmodel.FallbackPolicy    // by policy_id
	servings     map[string]contractmodel.ServingConfig     // by serving_id
}

// artifactKey 是制品的业务主键（与服务端 DDL 的 `(definition_hash, artifact_hash)` 同构）。
type artifactKey struct {
	definitionHash string
	artifactHash   string
}

// NewMemory 返回空存储。
func NewMemory() *Memory {
	return &Memory{
		artifacts:    make(map[artifactKey]contractmodel.ModelArtifactRef),
		calibrations: make(map[string]contractmodel.CalibrationRecord),
		policies:     make(map[string]contractmodel.FallbackPolicy),
		servings:     make(map[string]contractmodel.ServingConfig),
	}
}

// InsertArtifact 追加一份制品；同一主键或同一 `artifact_id` 已存在即拒。
func (m *Memory) InsertArtifact(_ context.Context, ref contractmodel.ModelArtifactRef) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := artifactKey{definitionHash: ref.DefinitionHash, artifactHash: ref.ArtifactHash}
	if _, ok := m.artifacts[key]; ok {
		return ErrDuplicateArtifact
	}
	for _, existing := range m.artifacts {
		if existing.ArtifactID == ref.ArtifactID {
			return ErrDuplicateArtifact
		}
	}
	m.artifacts[key] = cloneArtifact(ref)
	return nil
}

// Artifact 按 `(definition_hash, artifact_hash)` 读回一行。
func (m *Memory) Artifact(_ context.Context, definitionHash, artifactHash string) (contractmodel.ModelArtifactRef, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ref, ok := m.artifacts[artifactKey{definitionHash: definitionHash, artifactHash: artifactHash}]
	if !ok {
		return contractmodel.ModelArtifactRef{}, false, nil
	}
	return cloneArtifact(ref), true, nil
}

// Artifacts 按 `artifact_hash` 升序返回该定义的全部制品。
func (m *Memory) Artifacts(_ context.Context, definitionHash string) ([]contractmodel.ModelArtifactRef, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]contractmodel.ModelArtifactRef, 0, len(m.artifacts))
	for key, ref := range m.artifacts {
		if key.definitionHash == definitionHash {
			out = append(out, cloneArtifact(ref))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ArtifactHash < out[j].ArtifactHash })
	return out, nil
}

// ArtifactExists 报告 `artifact_hash` 是否被任何定义登记过。
func (m *Memory) ArtifactExists(_ context.Context, artifactHash string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for key := range m.artifacts {
		if key.artifactHash == artifactHash {
			return true, nil
		}
	}
	return false, nil
}

// InsertCalibration 追加一条校准记录；同一 `calibration_id` 已存在即拒。
func (m *Memory) InsertCalibration(_ context.Context, rec contractmodel.CalibrationRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.calibrations[rec.CalibrationID]; ok {
		return ErrDuplicateCalibration
	}
	m.calibrations[rec.CalibrationID] = cloneCalibration(rec)
	return nil
}

// Calibrations 按 `calibration_id` 升序返回指向该制品的校准记录。
func (m *Memory) Calibrations(_ context.Context, artifactHash string) ([]contractmodel.CalibrationRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]contractmodel.CalibrationRecord, 0, len(m.calibrations))
	for _, rec := range m.calibrations {
		if rec.ArtifactHash == artifactHash {
			out = append(out, cloneCalibration(rec))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CalibrationID < out[j].CalibrationID })
	return out, nil
}

// CalibrationExists 报告 `calibration_id` 是否已登记。
func (m *Memory) CalibrationExists(_ context.Context, calibrationID string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.calibrations[calibrationID]
	return ok, nil
}

// InsertFallbackPolicy 追加一份回退策略；同一 `policy_id` 已存在即拒。
func (m *Memory) InsertFallbackPolicy(_ context.Context, policy contractmodel.FallbackPolicy) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.policies[policy.PolicyID]; ok {
		return ErrDuplicateFallbackPolicy
	}
	m.policies[policy.PolicyID] = policy
	return nil
}

// FallbackPolicy 按 `policy_id` 读回一份回退策略。
func (m *Memory) FallbackPolicy(_ context.Context, policyID string) (contractmodel.FallbackPolicy, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	policy, ok := m.policies[policyID]
	return policy, ok, nil
}

// InsertServing 追加一份服务配置；同一 `serving_id` 已存在即拒。
func (m *Memory) InsertServing(_ context.Context, cfg contractmodel.ServingConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.servings[cfg.ServingID]; ok {
		return ErrDuplicateServing
	}
	m.servings[cfg.ServingID] = cfg
	return nil
}

// Servings 按 `serving_id` 升序返回该制品的服务配置。
func (m *Memory) Servings(_ context.Context, artifactHash string) ([]contractmodel.ServingConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]contractmodel.ServingConfig, 0, len(m.servings))
	for _, cfg := range m.servings {
		if cfg.ArtifactHash == artifactHash {
			out = append(out, cfg)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ServingID < out[j].ServingID })
	return out, nil
}

// cloneArtifact 深拷贝制品（`Extension` 是映射，必须复制）。
func cloneArtifact(ref contractmodel.ModelArtifactRef) contractmodel.ModelArtifactRef {
	cp := ref
	cp.Extension = cloneExtension(ref.Extension)
	return cp
}

// cloneCalibration 深拷贝校准记录（`Params` 是映射，必须复制）。
func cloneCalibration(rec contractmodel.CalibrationRecord) contractmodel.CalibrationRecord {
	cp := rec
	cp.Params = cloneExtension(rec.Params)
	return cp
}

func cloneExtension(ext contractmodel.Extension) contractmodel.Extension {
	if ext == nil {
		return nil
	}
	cp := make(contractmodel.Extension, len(ext))
	for key, value := range ext {
		cp[key] = value
	}
	return cp
}
