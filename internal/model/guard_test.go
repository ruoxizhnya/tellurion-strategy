package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// 本文件的守卫钉住「设计说了必须成立、但只能靠结构保证」的两件事：
//
//  1. append-only：Store / Service **没有** Update / Delete 方法（DDL 层没有 REVOKE 可用，
//     单角色部署下那是装饰）；
//  2. 实现里**没有**破坏性 SQL / 集合写：非测试源码不出现 `DELETE FROM`、`UPDATE strategy.`、
//     `delete(`、`Truncate` —— 「再训练顺手删旧行」这类实现会被当场拦下。
//
// 两条都必须能真红（docs/TASKS.md 的破坏验证 ①/②），否则就是假护栏。

// destructiveMethodNames 是 append-only 语义的禁用动词（命中即红）。
var destructiveMethodNames = []string{"Update", "Delete", "Remove", "Purge", "Truncate", "Drop"}

// destructiveTokens 是实现里禁止出现的破坏性写法（非测试源码）。
var destructiveTokens = []string{"DELETE FROM", "UPDATE strategy.", "delete(", "TRUNCATE"}

// TestModelStoreHasNoUpdateOrDelete 用反射钉住「接口形状上不可违反」。
func TestModelStoreHasNoUpdateOrDelete(t *testing.T) {
	storeType := reflect.TypeOf((*Store)(nil)).Elem()
	require.Positive(t, storeType.NumMethod(), "Store must expose append + read ports")
	for _, label := range []struct {
		name string
		typ  reflect.Type
	}{
		{"Store", storeType},
		{"*Service", reflect.TypeOf(&Service{})},
	} {
		for i := 0; i < label.typ.NumMethod(); i++ {
			name := label.typ.Method(i).Name
			for _, verb := range destructiveMethodNames {
				require.NotContains(t, name, verb,
					"%s exposes %q: the model ledger is append-only (no %s path is allowed)", label.name, name, verb)
			}
		}
	}

	// 反向自证：守卫必须能看见真实方法名（否则「名字里没 Delete」可能只是没扫）。
	require.True(t, hasMethod(storeType, "InsertArtifact"), "reflection must see Store.InsertArtifact")
	require.True(t, hasMethod(storeType, "Artifacts"))
}

func hasMethod(t reflect.Type, name string) bool {
	for i := 0; i < t.NumMethod(); i++ {
		if t.Method(i).Name == name {
			return true
		}
	}
	return false
}

// TestModelPackageHasNoDestructiveWrite 扫本包非测试源码，钉住「没有删 / 没有覆盖写」。
func TestModelPackageHasNoDestructiveWrite(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	scanned := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		// 本文件自身承载禁令词表，跳过它以保持「词表只在测试里」。
		if name == "guard_test.go" {
			continue
		}
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		scanned++
		for _, token := range destructiveTokens {
			require.NotContains(t, string(src), token,
				"%s contains %q: model artifacts/calibrations/serving configs are append-only (no rewrite, no removal)",
				name, token)
		}
	}
	require.Positive(t, scanned, "guard must scan the package sources; zero files means it is vacuous")
}

// autoMigrationVerbs 是生命周期三个动词：它们只允许被**人类显式请求**的入口调用。
var autoMigrationVerbs = []string{"Retrain", "Rollback", "Retire"}

// TestModelLifecycleVerbsAreNotAutoInvoked 钉住「没有任何自动迁移」：
//
//   - 本包非测试源码里没有对 `Retrain` / `Rollback` / `Retire` 的调用点（启动装配、
//     store 构造、读面都不许顺手迁一次）；
//   - 本包没有 ticker / timer / 常驻 goroutine（任何「发现漂移就自动回退」都要其中之一）。
//
// 与 `internal/lifecycle` 的 `TestLifecycleAppendOnlyReachableFromHTTP` 配对：那边允许
// 本包是 `Append` 的调用点之一，这边保证那个调用点自身不会自己跑起来。
func TestModelLifecycleVerbsAreNotAutoInvoked(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	forbiddenTokens := []string{"time.NewTicker", "time.Tick(", "time.AfterFunc", "time.NewTimer", "go func("}

	var (
		callSites []string
		defines   int
		fset      = token.NewFileSet()
	)
	scanned := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		scanned++
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		for _, token := range forbiddenTokens {
			require.NotContains(t, string(src), token,
				"%s contains %q: retrain/rollback/retire must be human-triggered (no background loop)", name, token)
		}
		file, err := parser.ParseFile(fset, name, src, 0)
		require.NoError(t, err)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil {
				continue
			}
			for _, verb := range autoMigrationVerbs {
				if fn.Name.Name == verb {
					defines++
				}
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			for _, verb := range autoMigrationVerbs {
				if sel.Sel.Name == verb {
					callSites = append(callSites, name+" → "+verb)
				}
			}
			return true
		})
	}
	require.Positive(t, scanned, "guard must scan the package sources; zero files means it is vacuous")
	require.Equal(t, len(autoMigrationVerbs), defines,
		"reverse self-proof: the three verbs must be defined here, otherwise the empty call-site list is vacuous")
	require.Empty(t, callSites,
		"retrain/rollback/retire must not be invoked internally: the ledger may only move on an explicit human request")
}
