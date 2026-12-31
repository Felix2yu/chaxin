# AGENTS.md（chaxin）

跨仓库契约以 `Felix2yu/.github` 为准，尤其是 `docs/api-contract.md`、`docs/backup.md`、
`docs/makefile.md`、`docs/build-script.md`。

## 项目概览

察新（chaxin）监控 GitHub 仓库 Release 发布，发现新版本时通过 apprise 发送通知，
提供 Web 管理界面与 RSS 订阅。Go 1.27 单二进制（标准库 `net/http` + modernc SQLite
纯 Go 驱动），前端为原生 JavaScript/CSS（Vue 构建产物 `go:embed` 进二进制）。

## 目录

- `cmd/server/`：唯一 main 包，含 `backup` 子命令入口
- `internal/web/`：HTTP 服务与页面接口
- `internal/monitor/`：轮询检查与通知调度
- `internal/githubx/`：GitHub API 客户端与限流处理
- `internal/notifier/`、`internal/translate/`：apprise 通知与更新日志翻译
- `internal/store/`：SQLite 存储（设置、仓库、通知记录）
- `web/`：前端源码与构建脚本（`web/build.sh` 产物进 `go:embed`）

## 命令

```bash
make build   # 构建前端并编译后端
make dev     # 一键构建并运行
make run     # 构建并启动
make test    # 运行测试
make lint    # vet / 静态检查
make fmt     # gofmt
make docker  # 构建镜像
```

## HTTP 与运维契约

- 存量路径统一 `/api` 前缀，`GET /api/health` 保留为别名；必须保留免鉴权 `GET /healthz`。
- 错误响应保持本仓既有格式；5xx 不回传内部错误细节。
- `GET /api/repos` 默认省略 `latest_release_body`（该字段用 `omitempty`），需要完整正文时显式传
  `body=1`；`GET /api/notifications` 传 `light=1` 只返回元数据，正文与渲染 HTML 通过
  `GET /api/notifications/{id}` 获取。
- `backup` 子命令必须在 `main()` 最前面拦截，只读打开 SQLite，`VACUUM INTO` 后把快照写
  stdout，日志只走 stderr；不建目录、不跑迁移。
- 环境变量统一 `CHAXIN_` 前缀（`CHAXIN_DATA_DIR`、`CHAXIN_LISTEN_ADDR`、
  `CHAXIN_GITHUB_TOKEN`、`CHAXIN_NOTIFY_URL`、`CHAXIN_POLL_INTERVAL` 等），
  无前缀旧名仍兼容回退；备份子命令同样读取 `CHAXIN_DATA_DIR`。

## 改动后自查

1. `gofmt -l ./cmd ./internal` 无输出
2. `go vet ./...`
3. `go test ./...`
4. 前端改动运行 `bash web/build.sh` 确认产物可嵌入

## 不要做

- 不要把数据库或 GitHub API 原始错误直接拼进 5xx 响应体。
- 不要在 `backup` 路径初始化目录、迁移或启动后台任务。
- 不要改动存量 API 路径与响应信封。
