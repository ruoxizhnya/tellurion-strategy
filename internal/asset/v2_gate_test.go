package asset

// I-V43.P2 判据：`go test ./internal/asset -run TestV2GateUndecidable -v`。
//
// 设计对这条门禁只写了一句「无参数包 ⇒ 不可判，保持原级」，所以本用例钉的是
// **不可判定的形状**，而不是判定分支（判定分支要等 I-V42.P1~P3 的口径）：
//  1. 参数包缺席 ⇒ `undecidable`，理由点名 `v2_parameter_pack`；
//  2. 只有身份、没有判定口径 ⇒ 仍是 `undecidable`，理由点名 `v2_gate_criteria`
//     （身份在场不等于判过）；
//  3. **不可判定不得长得像通过**：两条可达路径的 `Promote()` 都必须为 false。

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestV2GateUndecidable(t *testing.T) {
	t.Run("参数包缺席：不可判、保持原级", func(t *testing.T) {
		result := EvaluateV2Gate(nil)
		assert.Equal(t, V2GateUndecidable, result.Decision)
		assert.False(t, result.Promote(), "不可判定不得被当成「可以晋级」")
		require.NotEmpty(t, result.Reasons)
		assert.True(t, strings.Contains(result.Reasons[0], "v2_parameter_pack"),
			"理由必须点名缺的是参数包，实际 %q", result.Reasons[0])
	})

	t.Run("没有身份 hash 的参数包同样是不可判", func(t *testing.T) {
		result := EvaluateV2Gate(&V2ParameterPackRef{Ref: "evidence:E-V43-1/pack-001"})
		assert.Equal(t, V2GateUndecidable, result.Decision)
		assert.False(t, result.Promote())
		require.NotEmpty(t, result.Reasons)
		assert.Contains(t, result.Reasons[0], "v2_parameter_pack")
	})

	t.Run("身份在场但判定口径未落地：仍不可判，不是通过", func(t *testing.T) {
		result := EvaluateV2Gate(&V2ParameterPackRef{
			IdentityHash: "sha256:" + strings.Repeat("a", 64),
			Ref:          "evidence:E-V43-1/pack-001",
		})
		assert.Equal(t, V2GateUndecidable, result.Decision,
			"身份在场不等于判过：口径未落地前必须保持不可判")
		assert.False(t, result.Promote(), "不可判定不得长得像通过")
		require.NotEmpty(t, result.Reasons)
		assert.Contains(t, result.Reasons[0], "v2_gate_criteria",
			"理由必须点名缺的是判定口径，实际 %q", result.Reasons[0])
	})

	t.Run("结论词表只有三态，且 Promote 只认 passed", func(t *testing.T) {
		assert.False(t, V2GateResult{Decision: V2GateRejected}.Promote())
		assert.False(t, V2GateResult{Decision: V2GateUndecidable}.Promote())
		assert.True(t, V2GateResult{Decision: V2GatePassed}.Promote())
	})
}
