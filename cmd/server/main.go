package main

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Felix2yu/chaxin/internal/monitor"
	"github.com/Felix2yu/chaxin/internal/store"
	"github.com/Felix2yu/chaxin/internal/web"
)

func main() {
	// 外部备份工具（docker-db-auto-backup 等）经 docker exec 调用 `chaxin backup`，
	// 在进程内把 SQLite 一致性快照写到 stdout。必须放在最前面：早于 flag 解析、
	// 存储初始化与迁移，导出进程不建目录、不改 schema、不起后台任务和 HTTP 服务。
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		if err := runBackup(os.Stdout); err != nil {
			log.Fatalf("备份导出失败: %v", err)
		}
		return
	}

	level := parseLogLevel(envValue("LOG_LEVEL"))
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	dataDir := envOr("DATA_DIR", "/app/data")
	addr := envOr("LISTEN_ADDR", ":8080")

	st, err := store.Open(dataDir)
	if err != nil {
		logger.Error("初始化存储失败", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	if err := applyEnvDefaults(st); err != nil {
		logger.Error("应用环境变量默认配置失败", "err", err)
		os.Exit(1)
	}

	mon := monitor.New(st, logger)
	srv := web.NewServer(st, mon, logger)
	// 访问令牌属于基础设施配置，不落库：CHAXIN_TOKEN 只读，CHAXIN_WRITE_TOKEN 读写；
	// 未设读写专用令牌时写操作沿用只读令牌（单令牌模式）；都未设时不鉴权。
	token := envValue("TOKEN")
	writeToken := envValue("WRITE_TOKEN")
	srv.SetAuthTokens(token, writeToken)
	switch {
	case token == "" && writeToken == "":
		logger.Warn("未设置 CHAXIN_TOKEN，API 与 MCP 不做任何鉴权——请勿直接暴露到公网")
	case token != "" && writeToken == "":
		logger.Info("API 与 MCP 已启用单令牌鉴权（CHAXIN_TOKEN）")
	default:
		logger.Info("API 与 MCP 已启用读写分离鉴权",
			"read_token_set", token != "", "write_token_set", writeToken != "")
	}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go mon.Run(ctx)

	logger.Info("察新已启动", "addr", addr, "data_dir", dataDir, "log_level", level)

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpSrv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("HTTP 服务异常退出", "err", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		logger.Info("收到退出信号，正在优雅关闭...")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("HTTP 服务关闭异常", "err", err)
	}
}

// runBackup 实现 `chaxin backup`：把一份 SQLite 一致性快照（VACUUM INTO）写到 w
// （由调用方给 os.Stdout），供外部备份工具经 docker exec 直接落盘。
//
// 以只读语义打开数据库：不创建目录、不跑迁移，数据文件不存在直接报错，
// 导出进程绝不产生空库。日志一律走 stderr（由调用方输出），stdout 只承载快照字节。
// 数据库路径沿用应用自身口径（DATA_DIR，默认 /app/data），无需额外配置。
func runBackup(w io.Writer) error {
	st, err := store.OpenForExport(envOr("DATA_DIR", "/app/data"))
	if err != nil {
		return err
	}
	defer st.Close()
	return st.WriteSQLiteSnapshot(w)
}

func parseLogLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// applyEnvDefaults 将环境变量作为首次启动的默认配置写入数据库（不覆盖已有值）。
func applyEnvDefaults(st *store.Store) error {
	defaults := map[string]string{
		store.KeyGitHubToken:      envValue("GITHUB_TOKEN"),
		store.KeyNotifyURL:        envValue("NOTIFY_URL"),
		store.KeyPollInterval:     envValue("POLL_INTERVAL"),
		store.KeyGitHubAPIBaseURL: envValue("GITHUB_API_BASE_URL"),
	}
	if v := envValue("NOTIFY_ON_FIRST_RUN"); v == "1" || v == "true" {
		defaults[store.KeyNotifyFirstRun] = "1"
	}
	if v := envValue("MONITOR_NEW_STARS"); v == "1" || v == "true" {
		defaults[store.KeyMonitorNewStars] = "1"
	}
	for k, v := range defaults {
		if v == "" {
			continue
		}
		existing, err := st.GetSetting(k)
		if err != nil {
			return err
		}
		if existing == "" {
			if err := st.SetSetting(k, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// envValue 读取环境变量：优先 CHAXIN_<KEY>，兼容无前缀旧名称 <KEY>。
func envValue(key string) string {
	if v := os.Getenv("CHAXIN_" + key); v != "" {
		return v
	}
	return os.Getenv(key)
}

func envOr(key, def string) string {
	if v := envValue(key); v != "" {
		return v
	}
	return def
}
