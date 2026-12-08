package lifecycle

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// 本文件的三个守卫钉住三件「设计说了必须成立、但只能靠结构保证」的事：
//
//  1. append-only：Store / Service **没有** Update / Delete 方法（DDL 层没有
//     REVOKE 可用，单角色部署下那是装饰）；
//  2. 没有自动迁移：`Append` 的调用点只有 HTTP handler 包（设计 §8.3「没有自动边」）；
//  3. 没有后台循环：本包非测试源码里没有 ticker / timer / goroutine 循环。
//
// 三条都必须能真红（docs/TASKS.md 的破坏验证 ①/②），否则就是假护栏。

// destructiveMethodNames 是 append-only 语义的禁用动词（命中即红）。
var destructiveMethodNames = []string{"Update", "Delete", "Remove", "Purge", "Truncate", "Drop"}

// TestLifecycleStoreHasNoUpdateOrDelete 用反射钉住「接口形状上不可违反」。
func TestLifecycleStoreHasNoUpdateOrDelete(t *testing.T) {
	storeType := reflect.TypeOf((*Store)(nil)).Elem()
	require.Positive(t, storeType.NumMethod(), "Store must expose read/append ports")
	assertNoDestructiveMethod(t, "Store", storeType)

	svcType := reflect.TypeOf(&Service{})
	assertNoDestructiveMethod(t, "*Service", svcType)

	// 反向自证：这条守卫必须能看见真实方法名（否则「名字里没 Delete」可能只是没扫）。
	require.True(t, hasMethodNamed(storeType, "AppendIfCurrent"),
		"reflection must see Store.AppendIfCurrent; otherwise the guard is vacuous")
	require.True(t, hasMethodNamed(storeType, "History"))
}

func hasMethodNamed(t reflect.Type, name string) bool {
	for i := 0; i < t.NumMethod(); i++ {
		if t.Method(i).Name == name {
			return true
		}
	}
	return false
}

// assertNoDestructiveMethod 是该守卫的可复用内核（PG 腿的 append-only 用例也调用它）。
func assertNoDestructiveMethod(t *testing.T, label string, typ reflect.Type) {
	t.Helper()
	for i := 0; i < typ.NumMethod(); i++ {
		name := typ.Method(i).Name
		for _, verb := range destructiveMethodNames {
			if strings.Contains(name, verb) {
				t.Fatalf("%s exposes %q: the lifecycle ledger is append-only (no %s path is allowed)",
					label, name, verb)
			}
		}
	}
}

func reflectTypeOfStore() reflect.Type { return reflect.TypeOf((*Store)(nil)).Elem() }

func reflectTypeOfService() reflect.Type { return reflect.TypeOf(&Service{}) }

// TestLifecycleAppendOnlyReachableFromHTTP 用 AST 扫描全仓**非测试**源码：
// 方法 `Append` 的调用点只允许出现在两个**人类显式请求**的入口：
//
//   - `internal/httpapi/api.go`（唯一写路由的 handler）；
//   - `internal/model/model.go`（V3 M4 T2 起模型的再训练 / 回退 / 退役复用本账，
//     D-4 裁决「不建第二套状态机」；那三个动词是库 API，没有任何后台循环 /
//     启动期写行——本包 `TestLifecycleNoAutoMigrationLoop` 与 model 包的
//     `TestModelLifecycleVerbsAreNotAutoInvoked` 分别钉住两侧）。
//
// 它拦的是「把迁移写成自动的」：在 store 构造、`Current`、启动装配里顺手调一次
// `Append`，这条用例立刻红（设计 §8.3「没有自动边」/ T12 非目标「不做自动休眠」）。
func TestLifecycleAppendOnlyReachableFromHTTP(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := []string{"internal/httpapi/api.go", "internal/model/model.go"}
	var (
		callSites []string
		seen      = make(map[string]bool)
		fset      = token.NewFileSet()
	)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "vendor":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Append" {
				return true
			}
			// 按**文件**去重：一个允许的入口文件里可以有多处 `Append`（例如 model 包的
			// 再训练 / 回退 / 退役三个动词），但新出现一个文件就是红。
			if !seen[rel] {
				seen[rel] = true
				callSites = append(callSites, rel)
			}
			return true
		})
		return nil
	})
	require.NoError(t, err)

	sort.Strings(callSites)
	require.Equal(t, allowed, callSites,
		"lifecycle Append must be reachable only from the HTTP write handler and the model lifecycle verbs; "+
			"any other call site means the ledger can migrate without a human request")
}

// TestLifecycleNoAutoMigrationLoop 钉住本包没有后台循环：没有 ticker / timer /
// 常驻 goroutine（任何「发现超期就自动迁移」的实现都需要其中一样）。
func TestLifecycleNoAutoMigrationLoop(t *testing.T) {
	forbidden := []string{
		"time.NewTicker",
		"time.Tick(",
		"time.AfterFunc",
		"time.NewTimer",
		"go func(",
		"robfig/cron",
	}
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	scanned := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		scanned++
		for _, token := range forbidden {
			require.NotContains(t, string(src), token,
				"%s contains %q: lifecycle migration must be human-triggered only (T12 non-goal)", name, token)
		}
	}
	require.Positive(t, scanned, "guard must scan the package sources; zero files means it is vacuous")
}
