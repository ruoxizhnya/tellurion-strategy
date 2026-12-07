// Package definition 装配 `contracts/strategy.StrategyDefinition` 并派生 `definition_hash`。
//
// 边界（ADR-053 D4 裁定，V3 M1 设计 §3.4）：
//   - contracts 只出**字节原语**（`canonical/`）与**纯形状**（`strategy/`），没有任何
//     派生方法；`definition_hash` 的**字段集合、域标签、派生时机**全部归本仓；
//   - 字节规则不在这里重写：字符串/对象/数组一律调 `canonical` 的原语，本包只持
//     「字段序」这一份（设计 §2 冻结），改字段序 = 换 hash 语义 = 必须改设计文档；
//   - 本包**不改义** `asset.Definition`，只读既有的 `asset.Version` / `asset.Artifact`
//     身份字段（`VersionHash` / `ArtifactHash`）。
//
// 身份链（M1 §5.1）里 `definition_hash` 是**策略身份**，不替代 `run_spec_hash`。
package definition

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/ruoxizhnya/tellurion-contracts/canonical"
	"github.com/ruoxizhnya/tellurion-contracts/research"
	contractsstrategy "github.com/ruoxizhnya/tellurion-contracts/strategy"

	"tellurion-strategy/internal/asset"
)

// DomainStrategyDefinition 是 `definition_hash` 的域标签（设计 §3.3）。
//
// 逐字节冻结：换标签 = 换 hash 语义，历史 definition_hash 全部失效；
// 要改只能升 `v2` 并走双标签过渡，不能就地改。
const DomainStrategyDefinition = "tellurion.strategy.definition/v1"

// VersionV1 是 M1 唯一接受的聚合版本（与 contracts `schemaVersionV1` 同值）。
const VersionV1 = "v1"

// hex64Len 是 64 位小写 hex（content / version / config / definition hash）的长度。
const hex64Len = 64

// 哨兵错误：fail-closed 的每一类缺口都有自己的哨兵，调用方用 `errors.Is` 判定。
var (
	// ErrDefinitionIdentityUnavailable：资产身份缺口——`asset.Version.VersionHash`
	// 为空（或 `strategy_id` 为空、Resolver 没有读面注入）。**不接受任何默认值**
	// （含 `exe-sha256:<sha>`）：身份来源由 core 提供，本仓只消费。
	ErrDefinitionIdentityUnavailable = errors.New("definition: 资产身份不可用")

	// ErrDefinitionConfigIdentityMissing：`config_hash` 为空。空串不是「无参数」
	// 的合法表示（无参数也必须是一个已算出的 hash）。
	ErrDefinitionConfigIdentityMissing = errors.New("definition: 参数包身份缺失")

	// ErrDefinitionArtifactMismatch：artifact 与版本身份不一致，或 `artifact_hash`
	// 不是 64 位小写 hex。
	ErrDefinitionArtifactMismatch = errors.New("definition: artifact 与版本身份不一致")

	// ErrDefinitionRefMissing：任一引用三元组缺字段，或 signal / 执行 / 成本 /
	// 风控引用缺值。形状判定复用 contracts 的 `Validate`，这里只做 wrap。
	ErrDefinitionRefMissing = errors.New("definition: 引用缺字段")

	// ErrDefinitionVersionUnsupported：`version` 不是 `v1`。
	ErrDefinitionVersionUnsupported = errors.New("definition: 聚合版本不受支持")

	// ErrDefinitionVersionMismatch：显式 pin 的 `version_hash` 与资产读回的值不一致
	// （Resolver 的读面），或资产版本行的 `strategy_id` 与装配输入不一致。
	// 禁止在这里退回「取最新版本」。
	ErrDefinitionVersionMismatch = errors.New("definition: 资产版本与显式 pin 不一致")

	// ErrDefinitionShapeInvalid：identity 已齐备、但取值形状非法（非 64 位小写 hex）。
	// 与身份缺口分开，避免「空串被当作可替换的默认值」与「写错格式」混成一条。
	ErrDefinitionShapeInvalid = errors.New("definition: 字段形状非法")
)

// Input 是装配输入：既有资产身份 + 各 policy / 坐标引用。
//
// 除 `AssetVersion` / `Artifact` 之外的全部字段都由装配方**显式给出**：
// 本包不查库、不解析「最新版本」、不用空串补齐。
type Input struct {
	// StrategyID 是稳定策略 ID（非空）。
	StrategyID string
	// Version 是聚合版本；M1 只能是 `v1`。
	Version string
	// AssetVersion 是既有资产版本，提供 `VersionHash`（身份）与 `Carrier`。
	AssetVersion asset.Version
	// Artifact 是既有 artifact；nil = builtin（无独立字节码）。
	Artifact *asset.Artifact
	// ProtocolRef 指向 M0 冻结的研究协议。
	ProtocolRef research.ProtocolRef
	// UniverseRef 指向 M0 UniverseSpec。
	UniverseRef research.SpecRef
	// LabelRef 指向 M0 LabelSpec。
	LabelRef research.SpecRef
	// SignalRefs 是信号引用（≥1；同一 factor_id 不得重复）。
	SignalRefs []contractsstrategy.SignalRef
	// PortfolioRef 指向组合策略三元组。
	PortfolioRef contractsstrategy.PolicyRef
	// RiskPolicyRef 是风控规则引用；nil = 未绑定（canonical 写 null）。
	RiskPolicyRef *string
	// ExecutionRef 是执行口径引用（如 next_open）。
	ExecutionRef string
	// CostModelRef 是版本化费用模型引用。
	CostModelRef string
	// ConfigHash 是参数包 hash（64 位小写 hex；空串即拒）。
	ConfigHash string
}

// Build 装配并封上 `definition_hash`。
//
// 任何身份缺口都是错误：不得以空串、默认值或「最新版本」补齐（设计 §5.1 不变量 3）。
func Build(in Input) (contractsstrategy.StrategyDefinition, error) {
	var zero contractsstrategy.StrategyDefinition

	if in.Version != VersionV1 {
		return zero, fmt.Errorf("%w: version=%q，M1 只接受 %q",
			ErrDefinitionVersionUnsupported, in.Version, VersionV1)
	}
	if strings.TrimSpace(in.StrategyID) == "" {
		return zero, fmt.Errorf("%w: strategy_id 为空（聚合身份缺口不得补默认值）",
			ErrDefinitionIdentityUnavailable)
	}

	// 资产身份缺口：version_hash 只能由 core 侧给出。
	if in.AssetVersion.VersionHash == "" {
		return zero, fmt.Errorf("%w: asset.Version.VersionHash 为空（只消费 core 给出的身份，"+
			"不填 git:/exe-sha256: 默认值）", ErrDefinitionIdentityUnavailable)
	}
	// 形状合法性：非 64 位小写 hex 说明读回的身份本身不可信。
	if !isLowerHex64(in.AssetVersion.VersionHash) {
		return zero, fmt.Errorf("%w: asset.Version.VersionHash=%q 不是 64 位小写 hex",
			ErrDefinitionShapeInvalid, in.AssetVersion.VersionHash)
	}
	// 资产版本行的 strategy_id 与装配输入不一致 ⇒ 拿错了版本（不猜、不覆盖）。
	if in.AssetVersion.StrategyID != "" && in.AssetVersion.StrategyID != in.StrategyID {
		return zero, fmt.Errorf("%w: asset.Version.StrategyID=%q，装配输入 strategy_id=%q",
			ErrDefinitionVersionMismatch, in.AssetVersion.StrategyID, in.StrategyID)
	}

	// 参数包身份：空串不是「无参数」的合法表示。
	if in.ConfigHash == "" {
		return zero, fmt.Errorf("%w: config_hash 为空（无参数也必须是一个算出来的 hash）",
			ErrDefinitionConfigIdentityMissing)
	}
	if !isLowerHex64(in.ConfigHash) {
		return zero, fmt.Errorf("%w: config_hash=%q 不是 64 位小写 hex",
			ErrDefinitionShapeInvalid, in.ConfigHash)
	}

	if err := checkArtifact(in); err != nil {
		return zero, err
	}
	if err := checkRefs(in); err != nil {
		return zero, err
	}

	codeArtifactHash := ""
	if in.Artifact != nil {
		codeArtifactHash = in.Artifact.ArtifactHash
	}

	d := contractsstrategy.StrategyDefinition{
		StrategyID:       in.StrategyID,
		Version:          in.Version,
		ProtocolRef:      in.ProtocolRef,
		UniverseRef:      in.UniverseRef,
		LabelRef:         in.LabelRef,
		SignalRefs:       append([]contractsstrategy.SignalRef(nil), in.SignalRefs...),
		PortfolioRef:     in.PortfolioRef,
		RiskPolicyRef:    cloneStringPtr(in.RiskPolicyRef),
		ExecutionRef:     in.ExecutionRef,
		CostModelRef:     in.CostModelRef,
		CodeArtifactHash: codeArtifactHash,
		VersionHash:      in.AssetVersion.VersionHash,
		ConfigHash:       in.ConfigHash,
	}
	// 形状后盾：上面已逐条给出专属哨兵，这里兜住漏判（不静默放行）。
	if err := d.Validate(); err != nil {
		return zero, fmt.Errorf("definition: 装配结果未通过形状校验：%w", err)
	}
	return Seal(d)
}

// CanonicalBytes 返回参与 hash 的 canonical bytes（不含 definition_hash）。
//
// 字段序 = `contracts/strategy.StrategyDefinition` 的声明序，逐字段写出，
// 一个都不能少、不能多（设计 §2 冻结；改它必须改设计文档并换 hash 语义）。
// 编码只调 `canonical` 原语，本包只持字段序；全字段是字符串/数组，无浮点。
func CanonicalBytes(d contractsstrategy.StrategyDefinition) ([]byte, error) {
	strategyID, err := canonString("strategy_id", d.StrategyID)
	if err != nil {
		return nil, err
	}
	version, err := canonString("version", d.Version)
	if err != nil {
		return nil, err
	}
	protocolRef, err := canonProtocolRef(d.ProtocolRef)
	if err != nil {
		return nil, err
	}
	universeRef, err := canonSpecRef("universe_ref", d.UniverseRef)
	if err != nil {
		return nil, err
	}
	labelRef, err := canonSpecRef("label_ref", d.LabelRef)
	if err != nil {
		return nil, err
	}
	signalRefs, err := canonSignalRefs(d.SignalRefs)
	if err != nil {
		return nil, err
	}
	portfolioRef, err := canonPolicyRef(d.PortfolioRef)
	if err != nil {
		return nil, err
	}
	// nil ⇒ 写 null，不省键（设计 §3.2 规则 6）。
	riskPolicyRef := "null"
	if d.RiskPolicyRef != nil {
		riskPolicyRef, err = canonString("risk_policy_ref", *d.RiskPolicyRef)
		if err != nil {
			return nil, err
		}
	}
	executionRef, err := canonString("execution_ref", d.ExecutionRef)
	if err != nil {
		return nil, err
	}
	costModelRef, err := canonString("cost_model_ref", d.CostModelRef)
	if err != nil {
		return nil, err
	}
	codeArtifactHash, err := canonString("code_artifact_hash", d.CodeArtifactHash)
	if err != nil {
		return nil, err
	}
	versionHash, err := canonString("version_hash", d.VersionHash)
	if err != nil {
		return nil, err
	}
	configHash, err := canonString("config_hash", d.ConfigHash)
	if err != nil {
		return nil, err
	}

	// 13 项，按声明序；`definition_hash` 自身**不入** canonical（写进去立刻自指）。
	object := canonical.Object([]canonical.Field{
		{Key: "strategy_id", Value: strategyID},
		{Key: "version", Value: version},
		{Key: "protocol_ref", Value: protocolRef},
		{Key: "universe_ref", Value: universeRef},
		{Key: "label_ref", Value: labelRef},
		{Key: "signal_refs", Value: signalRefs},
		{Key: "portfolio_ref", Value: portfolioRef},
		{Key: "risk_policy_ref", Value: riskPolicyRef},
		{Key: "execution_ref", Value: executionRef},
		{Key: "cost_model_ref", Value: costModelRef},
		{Key: "code_artifact_hash", Value: codeArtifactHash},
		{Key: "version_hash", Value: versionHash},
		{Key: "config_hash", Value: configHash},
	})
	return []byte(object), nil
}

// Seal 计算并写入 `definition_hash`，然后跑 `ValidateSealed`。
func Seal(d contractsstrategy.StrategyDefinition) (contractsstrategy.StrategyDefinition, error) {
	bytes, err := CanonicalBytes(d)
	if err != nil {
		return d, err
	}
	d.DefinitionHash = canonical.Hash(DomainStrategyDefinition, bytes)
	if err := d.ValidateSealed(); err != nil {
		return d, fmt.Errorf("definition: 密封后的定义未通过校验：%w", err)
	}
	return d, nil
}

// checkArtifact 校验 artifact 与资产版本的身份一致性。
//
// builtin（nil）不是缺口：它的语义就是「无独立字节码」，canonical 写空串。
func checkArtifact(in Input) error {
	if in.Artifact == nil {
		return nil
	}
	if in.Artifact.StrategyID != in.StrategyID {
		return fmt.Errorf("%w: artifact.strategy_id=%q，装配输入 strategy_id=%q",
			ErrDefinitionArtifactMismatch, in.Artifact.StrategyID, in.StrategyID)
	}
	if in.AssetVersion.StrategyID != "" && in.Artifact.StrategyID != in.AssetVersion.StrategyID {
		return fmt.Errorf("%w: artifact.strategy_id=%q，asset.Version.StrategyID=%q",
			ErrDefinitionArtifactMismatch, in.Artifact.StrategyID, in.AssetVersion.StrategyID)
	}
	if in.Artifact.VersionHash != in.AssetVersion.VersionHash {
		return fmt.Errorf("%w: artifact.version_hash=%q，asset.Version.VersionHash=%q",
			ErrDefinitionArtifactMismatch, in.Artifact.VersionHash, in.AssetVersion.VersionHash)
	}
	if !isLowerHex64(in.Artifact.ArtifactHash) {
		return fmt.Errorf("%w: artifact_hash=%q 不是 64 位小写 hex",
			ErrDefinitionArtifactMismatch, in.Artifact.ArtifactHash)
	}
	return nil
}

// checkRefs 校验各引用：形状判定复用 contracts 的 `Validate`，这里只补 wrap。
func checkRefs(in Input) error {
	if err := in.ProtocolRef.Validate(); err != nil {
		return fmt.Errorf("%w: protocol_ref：%v", ErrDefinitionRefMissing, err)
	}
	if err := in.UniverseRef.Validate(); err != nil {
		return fmt.Errorf("%w: universe_ref：%v", ErrDefinitionRefMissing, err)
	}
	if err := in.LabelRef.Validate(); err != nil {
		return fmt.Errorf("%w: label_ref：%v", ErrDefinitionRefMissing, err)
	}
	if len(in.SignalRefs) == 0 {
		return fmt.Errorf("%w: signal_refs 至少需要一项", ErrDefinitionRefMissing)
	}
	if err := in.PortfolioRef.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrDefinitionRefMissing, err)
	}
	if in.RiskPolicyRef != nil && strings.TrimSpace(*in.RiskPolicyRef) == "" {
		return fmt.Errorf("%w: risk_policy_ref 非 nil 时不能是空白（未绑定请写 null）",
			ErrDefinitionRefMissing)
	}
	if strings.TrimSpace(in.ExecutionRef) == "" {
		return fmt.Errorf("%w: execution_ref 缺失", ErrDefinitionRefMissing)
	}
	if strings.TrimSpace(in.CostModelRef) == "" {
		return fmt.Errorf("%w: cost_model_ref 缺失", ErrDefinitionRefMissing)
	}
	return nil
}

// canonString 编码一个字符串字段并带上字段名。
func canonString(field, value string) (string, error) {
	encoded, err := canonical.String(value)
	if err != nil {
		return "", fmt.Errorf("definition: %s 无法编码：%w", field, err)
	}
	return encoded, nil
}

// canonProtocolRef 按 `research.ProtocolRef` 的声明序嵌套三元组。
func canonProtocolRef(ref research.ProtocolRef) (string, error) {
	protocolID, err := canonString("protocol_ref.protocol_id", ref.ProtocolID)
	if err != nil {
		return "", err
	}
	version, err := canonString("protocol_ref.version", ref.Version)
	if err != nil {
		return "", err
	}
	contentHash, err := canonString("protocol_ref.content_hash", ref.ContentHash)
	if err != nil {
		return "", err
	}
	return canonical.Object([]canonical.Field{
		{Key: "protocol_id", Value: protocolID},
		{Key: "version", Value: version},
		{Key: "content_hash", Value: contentHash},
	}), nil
}

// canonSpecRef 按 `research.SpecRef` 的声明序嵌套三元组。
func canonSpecRef(field string, ref research.SpecRef) (string, error) {
	id, err := canonString(field+".id", ref.ID)
	if err != nil {
		return "", err
	}
	version, err := canonString(field+".version", ref.Version)
	if err != nil {
		return "", err
	}
	contentHash, err := canonString(field+".content_hash", ref.ContentHash)
	if err != nil {
		return "", err
	}
	return canonical.Object([]canonical.Field{
		{Key: "id", Value: id},
		{Key: "version", Value: version},
		{Key: "content_hash", Value: contentHash},
	}), nil
}

// canonSignalRefs 按 `factor_id` 升序排序后编码：同一输入换顺序必须同 hash。
//
// 本函数不修改入参切片；重复 `factor_id` 在 `Build` 阶段已由 `Validate` 拒绝。
func canonSignalRefs(refs []contractsstrategy.SignalRef) (string, error) {
	sorted := append([]contractsstrategy.SignalRef(nil), refs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].FactorID < sorted[j].FactorID })

	objects := make([]string, 0, len(sorted))
	for i, ref := range sorted {
		factorID, err := canonString(fmt.Sprintf("signal_refs[%d].factor_id", i), ref.FactorID)
		if err != nil {
			return "", err
		}
		version, err := canonString(fmt.Sprintf("signal_refs[%d].version", i), ref.Version)
		if err != nil {
			return "", err
		}
		objects = append(objects, canonical.Object([]canonical.Field{
			{Key: "factor_id", Value: factorID},
			{Key: "version", Value: version},
		}))
	}
	return canonical.ObjectArray(objects), nil
}

// canonPolicyRef 按 `strategy.PolicyRef` 的声明序嵌套三元组。
func canonPolicyRef(ref contractsstrategy.PolicyRef) (string, error) {
	policyID, err := canonString("portfolio_ref.policy_id", ref.PolicyID)
	if err != nil {
		return "", err
	}
	version, err := canonString("portfolio_ref.version", ref.Version)
	if err != nil {
		return "", err
	}
	contentHash, err := canonString("portfolio_ref.content_hash", ref.ContentHash)
	if err != nil {
		return "", err
	}
	return canonical.Object([]canonical.Field{
		{Key: "policy_id", Value: policyID},
		{Key: "version", Value: version},
		{Key: "content_hash", Value: contentHash},
	}), nil
}

// cloneStringPtr 复制指针，避免调用方在 Seal 之后改写入参。
func cloneStringPtr(value *string) *string {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

// isLowerHex64 判断是否是 64 位小写 hex（与 contracts 同口径）。
func isLowerHex64(s string) bool {
	if len(s) != hex64Len {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return false
	}
	return true
}
