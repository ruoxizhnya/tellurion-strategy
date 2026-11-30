package asset

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"strings"
	"time"
)

// BaselineIdentityDomain 是基线身份 hash 的域标签（I-V25.P1）。
//
// 域标签与编码**由本仓钉死**：跨仓（analytics 的 Δ 报告、orchestration 的
// 影子任务）只携带身份 hash，不要求他仓重算。若日后消费方必须自己重算，
// 按 contracts 收编流程迁走（迁移前不得在本仓之外复制一份编码）。
const BaselineIdentityDomain = "tellurion.strategy_baseline_identity.v1"

// Ref 是内容寻址的外部制品引用（参数包 / 数据快照）。
//
// **只存引用与 hash，不存内容**：参数包与数据快照各有自己的权威仓，
// 本仓复制内容就是第二本账。
type Ref struct {
	ID   string `json:"id"`
	Hash string `json:"hash"`
}

// BaselineIdentity 是影子对照的**基线身份**（V-25.P1）：
//
//	策略版本（version_hash + artifact_hash）+ 参数包 + 数据快照 + 引擎版本
//
// 四项齐备才成立；缺任一项 = 基线缺失，不得比较（V-25 的不变量）。
// 同一内容只对应一个 `IdentityHash()`，任一项变化即换身份，因此它是
// 「拿哪一条基线在做对照」的不可变坐标。
//
// 边界（硬约束，ADR-045 D1/D8）：
//   - 本仓只承载**策略制品**，**不得**往这里加因子字段（因子名/公式/因子版本/
//     因子生命周期）——因子账本的唯一权威在 core `pkg/mining`；
//   - 参数包只到这里为止：不建参数包生命周期、不做选包/保持/防抖（V2 触发才做），
//     `ParamPack` 只是引用 + hash，**不是**参数内容，也不是因子登记；
//   - 数据快照同理：本仓只认 (id, hash)，快照的内容与生成归 data 仓。
//
// `EstablishedAt` 是登记时刻的元数据，**不进 hash**（否则同一条基线因重登而换
// 身份）；身份由内容决定。
type BaselineIdentity struct {
	StrategyID    string    `json:"strategy_id"`
	VersionHash   string    `json:"version_hash"`
	ArtifactHash  string    `json:"artifact_hash"` // builtin 载体没有 artifact，允许为空
	ParamPack     Ref       `json:"param_pack"`
	DataSnapshot  Ref       `json:"data_snapshot"`
	EngineVersion string    `json:"engine_version"`
	EstablishedAt time.Time `json:"established_at"`
}

// Validate 校验四项齐备与 hash 形状（fail-closed：留空不等于「不用比较」）。
func (b BaselineIdentity) Validate() error {
	if strings.TrimSpace(b.StrategyID) == "" {
		return fmt.Errorf("%w: strategy_id is required", ErrInvalidBaseline)
	}
	if !isLowerHex64(b.VersionHash) {
		return fmt.Errorf("%w: version_hash %q is not 64 lowercase hex", ErrInvalidBaseline, b.VersionHash)
	}
	// builtin 没有 artifact，允许空；给了就必须是内容寻址的 64 位小写 hex。
	if b.ArtifactHash != "" && !isLowerHex64(b.ArtifactHash) {
		return fmt.Errorf("%w: artifact_hash %q is not 64 lowercase hex", ErrInvalidBaseline, b.ArtifactHash)
	}
	if strings.TrimSpace(b.ParamPack.ID) == "" {
		return fmt.Errorf("%w: param_pack.id is required", ErrInvalidBaseline)
	}
	if !isLowerHex64(b.ParamPack.Hash) {
		return fmt.Errorf("%w: param_pack.hash %q is not 64 lowercase hex", ErrInvalidBaseline, b.ParamPack.Hash)
	}
	if strings.TrimSpace(b.DataSnapshot.ID) == "" {
		return fmt.Errorf("%w: data_snapshot.id is required", ErrInvalidBaseline)
	}
	if !isLowerHex64(b.DataSnapshot.Hash) {
		return fmt.Errorf("%w: data_snapshot.hash %q is not 64 lowercase hex", ErrInvalidBaseline, b.DataSnapshot.Hash)
	}
	if strings.TrimSpace(b.EngineVersion) == "" {
		return fmt.Errorf("%w: engine_version is required", ErrInvalidBaseline)
	}
	return nil
}

// IdentityHash 是基线身份的内容寻址 hash（域标签 + 定长前缀编码，字段顺序固定）。
//
// 编码规则一改即所有历史身份失效：它是审计行 `baseline_identity_hash` 的取值，
// 只能升 v2 标签并走双标签过渡，不能就地改。
func (b BaselineIdentity) IdentityHash() (string, error) {
	if err := b.Validate(); err != nil {
		return "", err
	}
	h := sha256.New()
	writeCanonicalField(h, BaselineIdentityDomain)
	writeCanonicalField(h, strings.TrimSpace(b.StrategyID))
	writeCanonicalField(h, b.VersionHash)
	writeCanonicalField(h, b.ArtifactHash)
	writeCanonicalField(h, strings.TrimSpace(b.ParamPack.ID))
	writeCanonicalField(h, b.ParamPack.Hash)
	writeCanonicalField(h, strings.TrimSpace(b.DataSnapshot.ID))
	writeCanonicalField(h, b.DataSnapshot.Hash)
	writeCanonicalField(h, strings.TrimSpace(b.EngineVersion))
	return hex.EncodeToString(h.Sum(nil)), nil
}

// MatchesActive 报告这条基线是否就是线上生效的那一条。
//
// 只比 version_hash 与 artifact_hash：参数包/快照/引擎三项的内容本仓不持有
// （见类型注释），能自证的只有策略版本这一腿；另三项的真实性由 Δ 报告的
// 产出方与证据账本负责。
func (b BaselineIdentity) MatchesActive(versionHash, artifactHash string) bool {
	return b.VersionHash == versionHash && b.ArtifactHash == artifactHash
}

// writeCanonicalField 写一个「长度:内容」字段，避免拼接歧义（"ab"+"c" 与 "a"+"bc"）。
func writeCanonicalField(h hash.Hash, s string) {
	fmt.Fprintf(h, "%d:%s", len(s), s)
}
