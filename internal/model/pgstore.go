package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	contractmodel "github.com/ruoxizhnya/tellurion-contracts/model"

	"tellurion-strategy/internal/asset"
)

// PG 是 Store 的 PostgreSQL 实现，复用 asset.PG 的同一连接池（同一库、同一迁移机制：
// DDL 由 `asset.PG.Migrate` 统一执行，见 internal/asset/ddl.go）。
//
// 四张表都归本仓 `strategy` schema，且都是**只追加**：本类型只有 INSERT 与 SELECT，
// 没有改写 / 移除路径（守卫测试扫源码钉住）。重复身份由主键拒绝，映射成本包哨兵。
//
// 生命周期**不在这四张表里**：再训练 / 回退 / 退役复用
// `strategy.lifecycle_transitions`（`internal/lifecycle.PG`），制品身份只以
// `evidence_refs` 坐标进迁移行。
type PG struct {
	pool *pgxpool.Pool
}

// NewPG 复用 asset.PG 的连接池（不建第二连接、不建第二本账）。
func NewPG(pool *pgxpool.Pool) (*PG, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: model postgres pool is required", asset.ErrInvalidParameter)
	}
	return &PG{pool: pool}, nil
}

const artifactColumns = `trim(definition_hash), trim(artifact_hash), trim(artifact_id), model_family,
	code_ref, weights_ref, format, train_data_ref, trained_at, extension`

// InsertArtifact 追加一份制品；主键 / `artifact_id` 冲突映射成 `ErrDuplicateArtifact`。
func (p *PG) InsertArtifact(ctx context.Context, ref contractmodel.ModelArtifactRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	extension, err := marshalExtension(ref.Extension)
	if err != nil {
		return fmt.Errorf("%w: extension: %v", ErrArtifactInvalid, err)
	}
	_, err = p.pool.Exec(ctx, `
		INSERT INTO strategy.model_artifacts (
			definition_hash, artifact_hash, artifact_id, model_family,
			code_ref, weights_ref, format, train_data_ref, trained_at, extension)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb)`,
		ref.DefinitionHash, ref.ArtifactHash, ref.ArtifactID, string(ref.ModelFamily),
		ref.CodeRef, ref.WeightsRef, ref.Format, ref.TrainDataRef, ref.TrainedAt, extension)
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: %s/%s", ErrDuplicateArtifact, ref.DefinitionHash, ref.ArtifactHash)
	}
	return err
}

// Artifact 按 `(definition_hash, artifact_hash)` 读回一行。
func (p *PG) Artifact(ctx context.Context, definitionHash, artifactHash string) (contractmodel.ModelArtifactRef, bool, error) {
	if err := ctx.Err(); err != nil {
		return contractmodel.ModelArtifactRef{}, false, err
	}
	row := p.pool.QueryRow(ctx, `
		SELECT `+artifactColumns+`
		  FROM strategy.model_artifacts
		 WHERE trim(definition_hash) = $1 AND trim(artifact_hash) = $2`, definitionHash, artifactHash)
	ref, err := scanArtifact(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return contractmodel.ModelArtifactRef{}, false, nil
	}
	if err != nil {
		return contractmodel.ModelArtifactRef{}, false, err
	}
	return ref, true, nil
}

// Artifacts 按 `artifact_hash` 升序返回该定义的全部制品。
func (p *PG) Artifacts(ctx context.Context, definitionHash string) ([]contractmodel.ModelArtifactRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `
		SELECT `+artifactColumns+`
		  FROM strategy.model_artifacts
		 WHERE trim(definition_hash) = $1
		 ORDER BY trim(artifact_hash)`, definitionHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []contractmodel.ModelArtifactRef
	for rows.Next() {
		ref, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// ArtifactExists 报告 `artifact_hash` 是否被任何定义登记过。
func (p *PG) ArtifactExists(ctx context.Context, artifactHash string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var exists bool
	err := p.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM strategy.model_artifacts WHERE trim(artifact_hash) = $1)`,
		artifactHash).Scan(&exists)
	return exists, err
}

const calibrationColumns = `trim(calibration_id), trim(artifact_hash), method, params, trim(calibration_hash)`

// InsertCalibration 追加一条校准记录。
func (p *PG) InsertCalibration(ctx context.Context, rec contractmodel.CalibrationRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	params, err := marshalExtension(rec.Params)
	if err != nil {
		return fmt.Errorf("%w: params: %v", ErrCalibrationInvalid, err)
	}
	_, err = p.pool.Exec(ctx, `
		INSERT INTO strategy.model_calibrations (calibration_id, artifact_hash, method, params, calibration_hash)
		VALUES ($1,$2,$3,$4::jsonb,$5)`,
		rec.CalibrationID, rec.ArtifactHash, string(rec.Method), params, rec.CalibrationHash)
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: %s", ErrDuplicateCalibration, rec.CalibrationID)
	}
	return err
}

// Calibrations 按 `calibration_id` 升序返回指向该制品的校准记录。
func (p *PG) Calibrations(ctx context.Context, artifactHash string) ([]contractmodel.CalibrationRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `
		SELECT `+calibrationColumns+`
		  FROM strategy.model_calibrations
		 WHERE trim(artifact_hash) = $1
		 ORDER BY trim(calibration_id)`, artifactHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []contractmodel.CalibrationRecord
	for rows.Next() {
		rec, err := scanCalibration(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// CalibrationExists 报告 `calibration_id` 是否已登记。
func (p *PG) CalibrationExists(ctx context.Context, calibrationID string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var exists bool
	err := p.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM strategy.model_calibrations WHERE trim(calibration_id) = $1)`,
		calibrationID).Scan(&exists)
	return exists, err
}

const policyColumns = `trim(policy_id), on_unavailable, on_drift, on_retrain_fail, trim(content_hash)`

// InsertFallbackPolicy 追加一份回退策略。
func (p *PG) InsertFallbackPolicy(ctx context.Context, policy contractmodel.FallbackPolicy) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := p.pool.Exec(ctx, `
		INSERT INTO strategy.model_fallback_policies (
			policy_id, on_unavailable, on_drift, on_retrain_fail, content_hash)
		VALUES ($1,$2,$3,$4,$5)`,
		policy.PolicyID, policy.OnUnavailable, policy.OnDrift, policy.OnRetrainFail, policy.ContentHash)
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: %s", ErrDuplicateFallbackPolicy, policy.PolicyID)
	}
	return err
}

// FallbackPolicy 按 `policy_id` 读回一份回退策略。
func (p *PG) FallbackPolicy(ctx context.Context, policyID string) (contractmodel.FallbackPolicy, bool, error) {
	if err := ctx.Err(); err != nil {
		return contractmodel.FallbackPolicy{}, false, err
	}
	row := p.pool.QueryRow(ctx, `
		SELECT `+policyColumns+`
		  FROM strategy.model_fallback_policies
		 WHERE trim(policy_id) = $1`, policyID)
	var policy contractmodel.FallbackPolicy
	err := row.Scan(&policy.PolicyID, &policy.OnUnavailable, &policy.OnDrift, &policy.OnRetrainFail, &policy.ContentHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return contractmodel.FallbackPolicy{}, false, nil
	}
	if err != nil {
		return contractmodel.FallbackPolicy{}, false, err
	}
	return policy, true, nil
}

const servingColumns = `trim(serving_id), trim(artifact_hash), trim(calibration_id), fallback_policy_ref, determinism_seed`

// InsertServing 追加一份服务配置。
func (p *PG) InsertServing(ctx context.Context, cfg contractmodel.ServingConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := p.pool.Exec(ctx, `
		INSERT INTO strategy.model_serving_configs (
			serving_id, artifact_hash, calibration_id, fallback_policy_ref, determinism_seed)
		VALUES ($1,$2,$3,$4,$5)`,
		cfg.ServingID, cfg.ArtifactHash, cfg.CalibrationID, cfg.FallbackPolicyRef, cfg.DeterminismSeed)
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: %s", ErrDuplicateServing, cfg.ServingID)
	}
	return err
}

// Servings 按 `serving_id` 升序返回该制品的服务配置。
func (p *PG) Servings(ctx context.Context, artifactHash string) ([]contractmodel.ServingConfig, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `
		SELECT `+servingColumns+`
		  FROM strategy.model_serving_configs
		 WHERE trim(artifact_hash) = $1
		 ORDER BY trim(serving_id)`, artifactHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []contractmodel.ServingConfig
	for rows.Next() {
		var cfg contractmodel.ServingConfig
		if err := rows.Scan(&cfg.ServingID, &cfg.ArtifactHash, &cfg.CalibrationID,
			&cfg.FallbackPolicyRef, &cfg.DeterminismSeed); err != nil {
			return nil, err
		}
		out = append(out, cfg)
	}
	return out, rows.Err()
}

// scanArtifact 读一行制品（`extension` JSONB → 字符串键值表）。
func scanArtifact(row pgx.Row) (contractmodel.ModelArtifactRef, error) {
	var (
		ref    contractmodel.ModelArtifactRef
		family string
		ext    []byte
	)
	err := row.Scan(&ref.DefinitionHash, &ref.ArtifactHash, &ref.ArtifactID, &family,
		&ref.CodeRef, &ref.WeightsRef, &ref.Format, &ref.TrainDataRef, &ref.TrainedAt, &ext)
	if err != nil {
		return contractmodel.ModelArtifactRef{}, err
	}
	ref.ModelFamily = contractmodel.Family(family)
	ref.Extension, err = unmarshalExtension(ext)
	if err != nil {
		return contractmodel.ModelArtifactRef{}, fmt.Errorf("model: artifact %s extension: %w", ref.ArtifactHash, err)
	}
	return ref, nil
}

// scanCalibration 读一行校准记录（`params` JSONB → 字符串键值表）。
func scanCalibration(row pgx.Row) (contractmodel.CalibrationRecord, error) {
	var (
		rec    contractmodel.CalibrationRecord
		method string
		params []byte
	)
	err := row.Scan(&rec.CalibrationID, &rec.ArtifactHash, &method, &params, &rec.CalibrationHash)
	if err != nil {
		return contractmodel.CalibrationRecord{}, err
	}
	rec.Method = contractmodel.CalibrationMethod(method)
	rec.Params, err = unmarshalExtension(params)
	if err != nil {
		return contractmodel.CalibrationRecord{}, fmt.Errorf("model: calibration %s params: %w", rec.CalibrationID, err)
	}
	return rec, nil
}

// marshalExtension 把扩展 / 参数表编码成 JSON（nil 写 `{}`：列非空、读回即空表）。
func marshalExtension(ext contractmodel.Extension) (string, error) {
	if ext == nil {
		return "{}", nil
	}
	encoded, err := json.Marshal(ext)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// unmarshalExtension 把 JSONB 读回扩展 / 参数表（空对象读成空表，不是 nil 语义的猜测）。
func unmarshalExtension(raw []byte) (contractmodel.Extension, error) {
	if len(raw) == 0 {
		return contractmodel.Extension{}, nil
	}
	out := make(contractmodel.Extension)
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// isUniqueViolation 识别主键 / 唯一索引冲突（23505）。
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
