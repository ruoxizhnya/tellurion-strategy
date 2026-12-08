// Command assetservice 是策略资产服务的进程入口。
//
// 生产装配是 PG Store：启动时先连库并执行 strategy schema 的幂等 DDL，再开始
// 监听。DSN 为空时退到内存 Store（只用于本地演示/测试），日志里明确标出——
// 不把「重启即丢」伪装成持久化。编译端口不在此进程内（D 裁决：cmd/compiler
// 独立进程，经内部端点登记）。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/ruoxizhnya/tellurion-kit/auth"
	kithttp "github.com/ruoxizhnya/tellurion-kit/auth/httpadapter"

	"tellurion-strategy/internal/asset"
	"tellurion-strategy/internal/compilerclient"
	"tellurion-strategy/internal/httpapi"
	"tellurion-strategy/internal/lifecycle"
	"tellurion-strategy/internal/registry"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "assetservice: %v\n", err)
		os.Exit(1)
	}
}

type repeatableFlag []string

func (f *repeatableFlag) String() string { return strings.Join(*f, " ") }

func (f *repeatableFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:8090", "listen address")
	dsn := flag.String("dsn", os.Getenv("STRATEGY_DATABASE_URL"),
		"PostgreSQL DSN; empty selects the in-memory store (non-persistent)")
	cacheDir := flag.String("cache-dir", defaultCacheDir(),
		"local content-addressed cache directory for artifact bytes; empty disables the disk tier")
	cacheMemory := flag.Int64("cache-memory-bytes", asset.DefaultMemoryCacheBytes, "in-memory artifact cache capacity in bytes")
	cacheDisk := flag.Int64("cache-disk-bytes", asset.DefaultDiskCacheBytes, "on-disk artifact cache capacity in bytes")
	latestTTL := flag.Duration("latest-ttl", asset.DefaultLatestTTL, "TTL for resolve?ref=latest results")

	// 外部编译进程（QT-41c）：-compiler-bin 为空 = disabled，build 端点保持
	// 503 compile_unavailable；非空但必填项缺失 = 启动期 fail-loud。
	compilerBin := flag.String("compiler-bin", "", "path to the cmd/compiler executable; empty disables external compilation")
	compilerAssetURL := flag.String("compiler-asset-url", "", "base URL of this asset service as seen by the compiler process (required with -compiler-bin)")
	compilerName := flag.String("compiler-toolchain-name", "", "external toolchain name, e.g. tinygo (required with -compiler-bin)")
	compilerVersion := flag.String("compiler-toolchain-version", "", "pinned external toolchain version (required with -compiler-bin)")
	compilerPath := flag.String("compiler-toolchain-path", "", "absolute path to the external toolchain binary (required with -compiler-bin)")
	compilerLock := flag.String("compiler-toolchain-lock", "", "path to toolchains.lock (required with -compiler-bin)")
	compilerTimeout := flag.Duration("compiler-timeout", 5*time.Minute, "per-attempt compile timeout for the external compiler")
	compilerProcessTimeout := flag.Duration("compiler-process-timeout", compilerclient.DefaultProcessTimeout,
		"hard upper bound on one cmd/compiler child process (SVC-STRAT-G4); over the bound the job is failed with error_code=compile_timeout")
	compilerAttempts := flag.Int("compiler-max-attempts", 3, "attempts per external compile job (1 disables retries)")
	compilerBackoff := flag.Duration("compiler-retry-backoff", 2*time.Second, "delay between attempts of one external compile job")
	var compilerArgs repeatableFlag
	var compilerEnv repeatableFlag
	flag.Var(&compilerArgs, "compiler-arg", "toolchain argument template passed to cmd/compiler (repeatable)")
	flag.Var(&compilerEnv, "compiler-env", "environment variable passed through to the external toolchain (repeatable)")

	// 鉴权（SVC-STRAT-G1 + STRAT-WRITE-AUTH-ROLLOUT）：八条写端点受保护。
	// 三态口径（与 risk / analytics 等服务同口径）：
	//   1. 有 secret ⇒ 全闸；
	//   2. 无 secret + 未显式声明 + 回环 ⇒ 进程可起，受保护路由 503；
	//   3. 无 secret + 显式 AUTH_INSECURE_EXPOSURE=loopback-published ⇒ 任何绑定
	//      都放开，受保护路由走业务（启动 WARN 点名写面无鉴权与实际绑定地址）。
	// 无 secret + 非回环 + 未声明 ⇒ 拒绝启动。
	jwtSecret := flag.String("jwt-secret", envFirst("JWT_SECRET", "AUTH_JWT_SECRET"),
		"JWT secret shared with core (empty = protected endpoints answer 503 auth_unavailable)")
	exposure := flag.String("insecure-exposure", os.Getenv("AUTH_INSECURE_EXPOSURE"),
		"explicit exposure declaration that opens protected (write) endpoints without a secret on any bind (only loopback-published is accepted)")
	flag.Parse()

	startup := kithttp.DecideStartup(*jwtSecret, true, bindHost(*addr), *exposure)
	if startup.Refuse {
		return errors.New(startup.Reason)
	}
	openAccess := openAccessEnabled(startup, *exposure)
	tokens := auth.NewTokenService(auth.Config{JWTSecret: startup.Secret})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var (
		store        asset.Store
		storage      string
		closeDB      func()
		readiness    func(context.Context) error
		promotionLog asset.PromotionLog
		registryPool *pgxpool.Pool
	)
	if *dsn == "" {
		store = asset.NewMemory()
		storage = "memory (non-persistent)"
		promotionLog = asset.NewMemoryPromotionLog()
		slog.Warn("STRATEGY_DATABASE_URL is empty; using the in-memory store")
	} else {
		pg, err := asset.OpenPG(ctx, *dsn)
		if err != nil {
			return err
		}
		if err := pg.Migrate(ctx); err != nil {
			pg.Close()
			return fmt.Errorf("migrate: %w", err)
		}
		store = pg
		storage = "postgres"
		closeDB = pg.Close
		readiness = pg.Ready
		promotionLog = pg
		registryPool = pg.Pool()
	}
	if closeDB != nil {
		defer closeDB()
	}

	// 缓存是读路径的优化；构造失败（目录不可写等）在启动期就报，不做静默降级。
	cache, err := asset.NewCache(asset.CacheConfig{
		Dir:         *cacheDir,
		MemoryBytes: *cacheMemory,
		DiskBytes:   *cacheDisk,
		LatestTTL:   *latestTTL,
	})
	if err != nil {
		return err
	}

	compiler, err := newExternalCompiler(externalCompilerConfig{
		Bin:              *compilerBin,
		AssetURL:         *compilerAssetURL,
		ToolchainName:    *compilerName,
		ToolchainVersion: *compilerVersion,
		ToolchainPath:    *compilerPath,
		ToolchainLock:    *compilerLock,
		ToolchainArgs:    compilerArgs,
		EnvAllowlist:     compilerEnv,
		Timeout:          *compilerTimeout,
		ProcessTimeout:   *compilerProcessTimeout,
		MaxAttempts:      *compilerAttempts,
		RetryBackoff:     *compilerBackoff,
	})
	if err != nil {
		return fmt.Errorf("configure compiler: %w", err)
	}

	svc, err := asset.New(asset.Options{
		Store: store, Compiler: compiler, Cache: cache, PromotionLog: promotionLog,
	})
	if err != nil {
		return err
	}
	// G 裁决：内置策略保留 core 的 init 注册，这里在启动时同步登记
	// 「定义 + 出厂版本 + 版本级激活」（carrier=builtin、无 artifact）。
	// 幂等：已存在且有人动过只核对形状、不覆盖；F6 修复见 ADR-0007。
	registered, err := svc.RegisterBuiltins(ctx)
	if err != nil {
		return fmt.Errorf("register builtins: %w", err)
	}
	slog.Info("builtin strategies seeded", "count", registered, "seed_version", asset.FactorySeedVersion)

	// V3 M2 T4：定义聚合登记读面 + 冠军冻结节（frozen_champions 归本仓）。
	// 两种存储形态都装配；PG 腿复用同一连接池（DDL 已由 pg.Migrate 执行）。
	registryStore := registry.Store(registry.NewMemory())
	if registryPool != nil {
		pgRegistry, err := registry.NewPG(registryPool)
		if err != nil {
			return err
		}
		registryStore = pgRegistry
	}
	defRegistry, err := registry.NewService(registryStore, svc)
	if err != nil {
		return err
	}

	// V3 M3c T12：退役生命周期账（append-only 迁移行 + 读面）。
	// PG 腿复用同一连接池（DDL 已由 pg.Migrate 执行）；内存腿没有 frozen_champions，
	// 因此退役 / 取代的冻结点校验在无库形态下必然 fail-closed（这是有意的）。
	lifecycleStore := lifecycle.Store(lifecycle.NewMemory())
	if registryPool != nil {
		pgLifecycle, err := lifecycle.NewPG(registryPool)
		if err != nil {
			return err
		}
		lifecycleStore = pgLifecycle
	}
	lifecycleSvc, err := lifecycle.NewService(lifecycleStore)
	if err != nil {
		return err
	}

	// 三态装配：第 3 态（显式 loopback-published）用开放闸；第 1/2 态都走 kit
	// 闸（有 secret ⇒ 全闸；无 secret ⇒ 受保护路由 503、读端点公开）。
	authorizer := httpapi.NewAuthorizer(tokens)
	if openAccess {
		authorizer = httpapi.NewOpenAccessAuthorizer()
	}
	api, err := httpapi.New(svc,
		httpapi.WithAuthorizer(authorizer),
		httpapi.WithReadiness(readiness),
		httpapi.WithPromotionLog(promotionLog),
		httpapi.WithDefinitionRegistry(defRegistry),
		httpapi.WithLifecycle(lifecycleSvc),
	)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	// WARN 必须在监听成功后用**实际绑定地址**打印：容器里 `-addr 0.0.0.0:8090`
	// 才是真实暴露面，配置串可能被端口 0 / 别名掩盖。
	logAuthPosture(ln.Addr().String(), openAccess, startup.Insecure)
	logMode := "disabled"
	if compiler != nil {
		logMode = "external (cmd/compiler)"
	}
	slog.Info("strategy asset service listening", "addr", ln.Addr().String(),
		"storage", storage, "compiler", logMode, "auth", tokens.Enabled(),
		"drain", shutdownDrainTimeout.String())
	return serve(ln, srv, shutdownDrainTimeout)
}

// shutdownDrainTimeout 是有界 drain 窗口：SIGTERM/SIGINT 之后给在途请求的最长
// 宽限时间。与探针/编排侧 10s 级别的超时同口径；超时不无限等待，Close 兜底后
// 以非零码退出。
const shutdownDrainTimeout = 10 * time.Second

// serve 在已绑定的 listener 上跑 HTTP，并在收到 SIGINT/SIGTERM 时排空在途请求。
func serve(ln net.Listener, srv *http.Server, drain time.Duration) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serveWithContext(ctx, ln, srv, drain)
}

// serveWithContext 是 serve 的可测内核：ctx 取消等价于收到终止信号。
// 正常收到信号并排空完成返回 nil（退出码 0）；drain 超时则 Close 后返回错误
// （非零退出），不把「掐断在途请求」伪装成正常退出。
func serveWithContext(ctx context.Context, ln net.Listener, srv *http.Server, drain time.Duration) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	slog.Info("termination signal received; draining in-flight requests", "drain", drain.String())
	drainCtx, cancel := context.WithTimeout(context.Background(), drain)
	defer cancel()
	if err := srv.Shutdown(drainCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("drain exceeded %s: %w", drain, err)
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// bindHost 从 -addr 取绑定主机；取不到端口时原样当主机比（空 = 全网卡）。
func bindHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

// isLoopbackBind 判断监听地址是否只在本机（空主机 = 0.0.0.0，按非回环处理）。
func isLoopbackBind(addr string) bool {
	return kithttp.IsLoopbackHost(bindHost(addr))
}

// openAccessEnabled 只在启动闸已允许「无 secret 启动」、且逐字声明了
// `AUTH_INSECURE_EXPOSURE=loopback-published` 时返回 true（第 3 态）。逐字匹配，
// 不做大小写/别名宽容：拼错就是没声明，宁可 503 也不猜运维意图。
func openAccessEnabled(startup kithttp.Startup, exposure string) bool {
	return startup.Insecure && strings.TrimSpace(exposure) == kithttp.InsecureExposureLoopbackPublished
}

// logAuthPosture 用实际绑定地址报告无鉴权启动的姿态（只在 startup.Insecure 时调用）：
//   - 第 3 态：显式声明 ⇒ 受保护/写面无鉴权；非回环再加「已对外暴露」；
//   - 第 2 态：未声明 ⇒ 受保护路由 503（非回环已被启动闸拒绝，走到这里必是回环）。
func logAuthPosture(addr string, openAccess, insecure bool) {
	switch {
	case openAccess && isLoopbackBind(addr):
		slog.Warn("authentication is not configured: all protected (write) endpoints accept unauthenticated requests (open access declared via AUTH_INSECURE_EXPOSURE="+kithttp.InsecureExposureLoopbackPublished+"); bind address is loopback-only",
			"addr", addr)
	case openAccess:
		slog.Warn("authentication is not configured: all protected (write) endpoints accept unauthenticated requests (open access declared via AUTH_INSECURE_EXPOSURE="+kithttp.InsecureExposureLoopbackPublished+"); bind address is not loopback: exposed beyond this host",
			"addr", addr)
	case insecure:
		slog.Warn("authentication is not configured: all protected (write) endpoints answer 503 auth_unavailable; bind address must be loopback or loopback-published",
			"addr", addr)
	}
}

// envFirst 按顺序取第一个非空环境变量（core 历史用法 JWT_SECRET、配置口径 AUTH_JWT_SECRET）。
func envFirst(names ...string) string {
	for _, name := range names {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

// defaultCacheDir 给磁盘二级缓存一个跨重启稳定的位置；拿不到用户缓存目录时
// 退回空串（只开内存一级），而不是写当前工作目录。
func defaultCacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "tellurion-strategy", "artifacts")
}
