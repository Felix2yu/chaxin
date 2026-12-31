# 察新 · GitHub Release 监控

监控你 Star 的 GitHub 仓库（或手动添加的任意仓库）的 Release 发布，发现新版本时通过 [apprise-go](https://github.com/unraid/apprise-go) 发送通知。自带现代化 Web 管理界面，前后端打包为单个 Docker 容器。

## 功能特性

- **GitHub 认证**：使用 Personal Access Token（PAT）接入 GitHub API
- **同步 Star 仓库**：一键异步拉取认证用户 Star 的全部仓库并做差异同步——新增 / 信息更新 / 无变化分别统计，前端实时显示进度条；已取消 Star 的仓库自动移除（手动添加的仓库保留）
- **批量监控**：支持多选仓库批量开启 / 取消监控，也支持手动添加任意 `owner/repo`
 - **版本发布监控**：自动轮询仓库最新正式版（忽略 draft / prerelease），检测到新版本立即通知；支持按仓库配置忽略规则（正则）跳过特定版本
 - **多平台感知**：识别 `iOS-` / `mac-` / `cli-` 等平台前缀的版本 tag（如 NetNewsWire 按平台独立发版），各平台独立跟踪、独立通知，不再互相误报；无平台前缀的仓库按单版本跟踪
 - **更新日志**：通知消息与记录中同时携带 Release 更新日志（超长自动截断），前端可展开查看全文
- **更新日志翻译**：检测日志语言，已是目标语言时直接使用（多语言日志自动提取目标语言段落），否则通过 DLX / 必应 / Google / 有道 / OpenAI 兼容接口自动翻译；通知与记录页均展示译文，记录页可临时切换语言
- **通知**：通过 apprise-go 支持 Telegram / Discord / Slack / 邮件等 100+ 服务；发送失败自动退避重试，失败记录可手动重发
- **首轮基线**：默认首次监控只建立基线不通知，避免大量历史通知刷屏（可在设置中开启）
- **并发检查**：单轮检查并发请求并感知 GitHub API 限流，大量监控仓库时显著提速
- **通知记录**：支持按仓库/版本关键词与状态筛选；可按条数自动清理旧记录
- **RSS 订阅**：提供 `/feed`（或 `/rss`）RSS 2.0 订阅源，聚合所有被监控仓库的最新版本发布，可在任意 RSS 阅读器中订阅
- **配置备份**：一键导出/导入全部配置与仓库列表，便于迁移
- **现代 Web UI**：概览仪表盘、仓库管理、通知记录、设置页，亮色/暗色自动跟随系统
- **单容器部署**：Vue 前端构建产物由 Go 二进制内嵌（`go:embed`），一个容器即可运行

## 技术栈

| 层 | 技术 |
| --- | --- |
| 后端 | Go 1.26 · go-github v89 · apprise-go v0.3 · SQLite（纯 Go 无 CGO） |
| 前端 | 原生 JavaScript（ES Modules）· 零运行时依赖 · 无打包器 · 现代 CSS |
| 部署 | 多阶段 Docker 构建（node:26-alpine + golang:1.26-alpine + alpine） |

## 快速开始（Docker Compose）

### 从 GHCR 拉取镜像

GitHub Actions 会自动构建多架构（amd64 / arm64）镜像并推送到 GHCR：

```bash
docker compose up -d
```

`docker-compose.yml` 默认使用 `ghcr.io/felix2yu/chaxin:latest`，如需本地自行构建再运行：

```bash
docker compose up -d --build
```

访问 <http://localhost:8080>，在「设置」页完成配置：

1. **GitHub Token**：在 GitHub [Settings → Developer settings → Personal access tokens](https://github.com/settings/tokens) 创建，勾选 `repo` 与 `read:user` 权限
2. **通知 URL**：填通知目标地址，例如 Telegram：

   ```
   tgram://bot-token/chatid
   ```

   其他服务格式见 [apprise-go 文档](https://github.com/unraid/apprise-go)
3. 设置检查间隔，保存后点击「发送测试通知」验证
4. （可选）在「更新日志翻译」区块启用翻译：选择引擎（DLX / 必应 / Google / 有道 / OpenAI 兼容）并指定目标语言

然后在「仓库」页点击「同步我的 Star」，或手动添加仓库，打开对应仓库的监控开关即可。

### 更新日志翻译引擎

在「设置」页的「更新日志翻译」区块配置：

| 引擎 | 配置 | 说明 |
| --- | --- | --- |
| **DLX**（推荐） | 服务地址 | 自托管 DeepL 兼容翻译服务（[OwO-Network/DLX](https://github.com/OwO-Network/DLX)），免费无限，填 `http://localhost:1188` 即可 |
| **Google 网页翻译** | 接口地址（可选） | 免费网页接口（`translate.googleapis.com/translate_a/single`），免密钥，可填自定义镜像/代理地址，稳定性受网络影响 |
| **有道** | 无需配置 | 有道官方公开演示接口（`aidemo.youdao.com/trans`），免密钥，长文本自动分段翻译，质量一般，适合无 Google 访问的环境 |
| **必应** | 无需配置 | 依赖 Azure Translator 订阅密钥，`api-edge.cognitive.microsofttranslator.com` 已不再免密钥开放 |
| **OpenAI 兼容** | Base URL / API Key / 模型 | 兼容任意 `/v1/chat/completions` 接口（OpenAI、本地网关等） |

翻译采用「先检测后翻译」策略：更新日志已是目标语言时不调用接口直接使用；包含多语言时自动提取目标语言段落；仅当日志主体为其他语言时才请求翻译引擎。日志语言通过字符特征启发式识别（中/英/日/韩），无需额外检测接口。

### RSS 订阅

`http://<你的地址>/feed`（别名 `/rss`）提供 RSS 2.0 订阅源，内容为所有被监控仓库的最新版本（含更新日志摘要），按发布时间倒序排列。在设置页可查看并复制订阅地址，将其添加到任意 RSS 阅读器（如 Feedly、Inoreader 或自建 Miniflux 等）即可。订阅源基于监控检查时缓存的最新版本数据，不会额外请求 GitHub API。

### 数据备份

整库一致性快照可由应用自身导出（`VACUUM INTO`，WAL 模式下也不漏已提交数据），一行命令即可：

```bash
docker exec chaxin /app/chaxin backup > chaxin-$(date +%F).db
```

恢复时把备份文件放回数据目录（`CHAXIN_DATA_DIR`，容器内默认 `/app/data` 下的 `chaxin.db`）重启容器即可。镜像里的二进制在 `/app/chaxin`，而 `/app` 不在 `PATH` 上，所以 `docker exec` 要写绝对路径。该命令也是 [docker-db-auto-backup](https://github.com/Felix2yu/docker-db-auto-backup) 经 `docker exec` 自动备份的入口（见 `docker-compose.yml` 的 `BACKUP_SQLITE_CMD`）。注意与设置里的「配置备份」（HTTP `/api/backup`）不同：前者导出完整 SQLite 数据库文件，后者只导出配置与仓库列表的 JSON、用于在应用实例间迁移。

## 环境变量

首次启动时，以下环境变量会作为数据库默认值写入（**仅在数据库尚无该值时生效**，之后以 Web 设置页为准）。

> 环境变量统一使用 `CHAXIN_` 前缀；无前缀旧名称（`DATA_DIR`、`GITHUB_TOKEN` 等）仍作为兼容回退读取，新部署请使用新名称。备份子命令同样读取 `CHAXIN_DATA_DIR`（回退 `DATA_DIR`）。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `CHAXIN_DATA_DIR` | `/app/data` | 数据目录（SQLite 存放于此，容器内挂载卷） |
| `CHAXIN_LISTEN_ADDR` | `:8080` | HTTP 监听地址 |
| `CHAXIN_LOG_LEVEL` | `info` | 日志级别：`debug` / `info` / `warn` / `error` |
| `GOMEMLIMIT` | `256MiB` | Go 运行时软内存上限（非 `CHAXIN_` 前缀，Go 标准环境变量）；建议设为容器内存限制的 70%–80%，SQLite 堆外内存不受其约束 |
| `CHAXIN_GITHUB_TOKEN` | - | 首次启动默认的 GitHub PAT |
| `CHAXIN_NOTIFY_URL` | - | 首次启动默认的通知 URL |
| `CHAXIN_POLL_INTERVAL` | - | 轮询间隔，如 `5m`、`30m`、`1h` |
| `CHAXIN_NOTIFY_ON_FIRST_RUN` | - | 是否在首次监控时通知历史最新版（`true`/`1`） |
| `CHAXIN_MONITOR_NEW_STARS` | - | 是否监控新星标（`true`/`1`） |
| `CHAXIN_GITHUB_API_BASE_URL` | - | GitHub Enterprise 的 API Base URL（默认官方 `https://api.github.com/`） |
| `CHAXIN_TOKEN` | - | 访问令牌（只读）：设置后 `/api/*`（`/api/health` 除外）与 `/mcp` 需携带 `Authorization: Bearer <token>`、`X-Auth-Token` 或 `?token=`；留空不鉴权 |
| `CHAXIN_WRITE_TOKEN` | - | 读写令牌：设置后写接口（`POST`/`PUT`/`PATCH`/`DELETE`）与 MCP 写工具只认此令牌，`CHAXIN_TOKEN` 降为只读；两者都留空不鉴权；只设写令牌时读接口也用它 |

## MCP 接入

服务在 `/mcp` 暴露 MCP 的 Streamable HTTP 端点（Stateless、JSON 响应），可让 AI 客户端查询/管理仓库监控、查看发布与通知、调用翻译。

鉴权与 REST 共用 `CHAXIN_TOKEN` / `CHAXIN_WRITE_TOKEN`：`/healthz`、`/api/health`、`/feed`、`/rss` 与页面保持开放；`/api/*` 与 `/mcp` 受令牌保护。

```json
{
  "mcpServers": {
    "chaxin": {
      "type": "http",
      "url": "http://localhost:8080/mcp",
      "headers": { "Authorization": "Bearer <CHAXIN_TOKEN 或 CHAXIN_WRITE_TOKEN>" }
    }
  }
}
```

**只读工具（5 个，只读令牌可见）**

| 工具 | 说明 |
| --- | --- |
| `repos_list` | 仓库列表，支持 `query`、`language`、`monitored` 筛选 |
| `releases_latest` | 被监控仓库最新版本与更新日志（按发布时间倒序，`limit` 默认 30 最大 200） |
| `notifications_list` | 通知记录，支持 `limit`（最大 500）、`query`、`status=sent/failed` |
| `translate_text` | 按设置里的翻译引擎翻译文本，可覆盖 `engine` 与 `target_lang` |
| `settings_get` | 读取设置，GitHub Token / 通知 URL / 翻译 API Key 脱敏为是否已配置与末位提示 |

**写工具（6 个，仅读写令牌可见；均需 `confirm=true` 才执行，否则返回 `dryRun` 预览）**：`repo_add`、`repo_update`、`repo_remove`、`repos_sync_stars`、`monitor_run`、`notification_retry`。

**资源**：`chaxin://repos/monitored`（受监控仓库与最新版本清单）、`chaxin://notifications/failed`（最近 100 条失败通知）。**提示词**：`whats_new`（最近 N 天发布汇总，参数 `days` 可选）、`add_release_watch`（为新仓库建立监控，参数 `repo`）。

## REST API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/health` | 健康检查 |
| GET/PUT | `/api/settings` | 读取 / 保存配置（保存时校验 token） |
| POST | `/api/repos/sync-stars` | 异步同步 Star 仓库（立即返回 `{"started": true}`；已在同步返回 409） |
| GET | `/api/repos/sync-stars/status` | 同步进度状态（`running`/`page`/`total`/`progress`/`repos`/`added`/`updated`/`skipped`/`removed`/`error`） |
| GET | `/api/repos` | 仓库列表（支持 `query`/`language`/`monitored` 过滤；默认不返回 `latest_release_body`，传 `body=1` 返回完整正文） |
| POST | `/api/repos` | 手动添加仓库 |
| PATCH | `/api/repos/{id}` | 更新监控状态或忽略版本规则（`{"monitored": true}` / `{"ignore_pattern": "^v0."}`） |
| POST | `/api/repos/batch-monitor` | 批量设置监控（`{"ids": [1,2], "monitored": true}`） |
| DELETE | `/api/repos/{id}` | 在 GitHub 上取消星标并从本地移除 |
| GET | `/api/notifications` | 通知记录（`limit`/`query`/`status` 过滤；`light=1` 仅返回元数据，不读取与渲染正文） |
| GET | `/api/notifications/{id}` | 单条通知详情（含原文、译文与渲染后的 HTML） |
| POST | `/api/notifications/{id}/retry` | 重新发送一条失败的通知记录 |
| POST | `/api/translate` | 按需翻译文本（`{"text","target_lang","engine"?}`，返回 `{"translated","extracted","text"}`） |
| GET | `/feed`（或 `/rss`） | RSS 2.0 订阅源，聚合被监控仓库的最新版本发布 |
| POST | `/api/test-notification` | 发送测试通知 |
| POST | `/api/monitor/run` | 立即执行一轮检查 |
| GET | `/api/backup` | 导出配置与仓库列表（JSON） |
| POST | `/api/restore` | 导入备份并覆盖当前配置 |

## 本地开发

前端为纯静态资源（HTML/CSS/JS），**无需 Node、npm 或打包器**，由构建脚本直接复制到 `internal/web/dist` 供 Go 内嵌。

```bash
# 1. 构建前端静态资源并编译后端（二合一）
make build

# 2. 启动（:8080 同时托管前端与 API）
CHAXIN_DATA_DIR=./data CHAXIN_LISTEN_ADDR=:8080 ./bin/chaxin
```

访问 <http://localhost:8080>。前端源码位于 `web/`（`index.html` / `styles.css` / `js/`），修改后重新执行 `bash web/build.sh` 再启动即可生效。也可直接用 `make dev` 一键构建并运行。

## 项目结构

```
├── cmd/server/            # 入口
├── internal/
│   ├── store/             # SQLite 存储层
│   ├── githubx/           # GitHub 客户端封装
│   ├── monitor/           # 轮询调度器
│   ├── translate/         # 更新日志翻译（语言检测/提取 + 多引擎）
│   ├── notifier/          # Apprise 通知封装
│   └── web/               # REST API + go:embed 静态服务
│       └── dist/          # 前端构建产物（自动生成）
├── web/                   # 原生 JS 前端（index.html / styles.css / js/）
├── Dockerfile             # 单阶段构建（golang:1.27 / alpine）
└── docker-compose.yml
```

## 许可证

MIT
