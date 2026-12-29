package web

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Felix2yu/chaxin/internal/githubx"
	"github.com/Felix2yu/chaxin/internal/notifier"
	"github.com/Felix2yu/chaxin/internal/store"
	"github.com/Felix2yu/chaxin/internal/translate"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerMCPTools 注册工具。write=false 时只注册只读工具（5 个）；
// write=true 时追加 6 个写工具（均需 confirm=true 才执行）。
func (s *Server) registerMCPTools(srv *sdkmcp.Server, write bool) {
	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "repos_list",
		Description: "列出仓库，可按关键词、语言与监控状态筛选，返回开关状态、忽略规则与最新版本缓存",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.mcpReposList)

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "releases_latest",
		Description: "列出被监控仓库的最新版本与更新日志（复用监控缓存的发布数据，按发布时间倒序）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.mcpReleasesLatest)

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "notifications_list",
		Description: "查询通知记录，支持按仓库/版本关键词与状态（sent/failed）筛选",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.mcpNotificationsList)

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "translate_text",
		Description: "按配置的翻译引擎翻译一段文本（缺省沿用设置里的引擎与目标语言）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.mcpTranslateText)

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "settings_get",
		Description: "读取设置（GitHub Token、通知 URL、翻译 API Key 已脱敏，仅返回是否已配置与末位提示）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.mcpSettingsGet)

	if !write {
		return
	}

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "repo_add",
		Description: "添加一个 owner/repo 到仓库列表（会调用 GitHub API 校验并判断 Star 状态）。必须传 confirm=true 才执行，否则只返回预览。【写操作】",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: mcpBoolPtr(false)},
	}, s.mcpRepoAdd)

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "repo_update",
		Description: "修改仓库的监控开关、忽略版本正则或 tag 监控开关。必须传 confirm=true 才执行，否则只返回预览。【写操作】",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: mcpBoolPtr(false)},
	}, s.mcpRepoUpdate)

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "repo_remove",
		Description: "移除一个仓库，配置了 GitHub Token 时同时取消 GitHub 星标。必须传 confirm=true 才执行，否则只返回预览。【写操作】",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: mcpBoolPtr(true)},
	}, s.mcpRepoRemove)

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "repos_sync_stars",
		Description: "异步同步 GitHub Star 仓库（新增/更新/移除，后台执行）。必须传 confirm=true 才启动，否则只返回预览。【写操作】",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: mcpBoolPtr(true)},
	}, s.mcpSyncStars)

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "monitor_run",
		Description: "立即执行一轮监控检查（拉取 GitHub Release，发现新版本会发送通知）。必须传 confirm=true 才执行，否则只返回预览。【写操作】",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: mcpBoolPtr(false)},
	}, s.mcpMonitorRun)

	addMCPTool(s, srv, &sdkmcp.Tool{
		Name:        "notification_retry",
		Description: "重新发送一条失败的通知记录。必须传 confirm=true 才发送，否则只返回预览。【写操作】",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: mcpBoolPtr(false)},
	}, s.mcpNotificationRetry)
}

// ---------- 只读工具 ----------

type reposListIn struct {
	Query     string `json:"query,omitempty" jsonschema:"按仓库名或描述搜索的关键词"`
	Language  string `json:"language,omitempty" jsonschema:"按语言精确筛选，如 Go"`
	Monitored *bool  `json:"monitored,omitempty" jsonschema:"true 只看已监控 / false 只看未监控；不传看全部"`
}

func (s *Server) mcpReposList(_ context.Context, in reposListIn) (any, error) {
	repos, err := s.store.ListRepos(store.RepoFilter{
		Query: in.Query, Language: in.Language, Monitored: in.Monitored,
	})
	if err != nil {
		s.logger.Error("mcp repos_list 失败", "err", err)
		return nil, errors.New("读取仓库列表失败")
	}
	return map[string]any{"items": repos, "total": len(repos)}, nil
}

type releasesIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"返回条数，默认 30，最大 200"`
}

type latestRelease struct {
	FullName          string    `json:"full_name"`
	Description       string    `json:"description,omitempty"`
	LatestTag         string    `json:"latest_tag"`
	LatestReleaseURL  string    `json:"latest_release_url,omitempty"`
	LatestReleaseAt   time.Time `json:"latest_release_at"`
	LatestReleaseBody string    `json:"latest_release_body,omitempty"`
	BodyTruncated     bool      `json:"body_truncated,omitempty"`
}

func (s *Server) mcpReleasesLatest(_ context.Context, in releasesIn) (any, error) {
	repos, err := s.store.ListRepos(store.RepoFilter{})
	if err != nil {
		s.logger.Error("mcp releases_latest 失败", "err", err)
		return nil, errors.New("读取仓库列表失败")
	}
	released := make([]latestRelease, 0, len(repos))
	for _, r := range repos {
		if !r.Monitored || r.LatestTag == "" {
			continue
		}
		body, truncated := truncateRunes(r.LatestReleaseBody, 4000)
		released = append(released, latestRelease{
			FullName:          r.FullName,
			Description:       r.Description,
			LatestTag:         r.LatestTag,
			LatestReleaseURL:  r.LatestReleaseURL,
			LatestReleaseAt:   r.LatestReleaseAt,
			LatestReleaseBody: body,
			BodyTruncated:     truncated,
		})
	}
	sort.SliceStable(released, func(i, j int) bool {
		return released[i].LatestReleaseAt.After(released[j].LatestReleaseAt)
	})
	total := len(released)
	limit := clampInt(in.Limit, 30, 200)
	if len(released) > limit {
		released = released[:limit]
	}
	return map[string]any{"items": released, "total": total}, nil
}

type notificationsListIn struct {
	Limit  int    `json:"limit,omitempty" jsonschema:"返回条数，默认 50，最大 500"`
	Query  string `json:"query,omitempty" jsonschema:"按仓库名或版本 tag 搜索"`
	Status string `json:"status,omitempty" jsonschema:"发送状态：sent 或 failed；不传看全部"`
}

type notificationBrief struct {
	ID                    int64     `json:"id"`
	RepoID                int64     `json:"repo_id"`
	FullName              string    `json:"full_name"`
	Tag                   string    `json:"tag"`
	ReleaseURL            string    `json:"release_url,omitempty"`
	ReleaseBody           string    `json:"release_body,omitempty"`
	ReleaseBodyTruncated  bool      `json:"release_body_truncated,omitempty"`
	ReleaseBodyTranslated string    `json:"release_body_translated,omitempty"`
	ReleasedAt            time.Time `json:"released_at"`
	SentAt                time.Time `json:"sent_at"`
	Status                string    `json:"status"`
	Error                 string    `json:"error,omitempty"`
}

func (s *Server) mcpNotificationsList(_ context.Context, in notificationsListIn) (any, error) {
	items, err := s.store.ListNotifications(store.NotificationFilter{
		Limit: clampInt(in.Limit, 50, 500), Query: in.Query, Status: in.Status,
	})
	if err != nil {
		s.logger.Error("mcp notifications_list 失败", "err", err)
		return nil, errors.New("读取通知记录失败")
	}
	out := make([]notificationBrief, 0, len(items))
	for _, it := range items {
		body, truncated := truncateRunes(it.ReleaseBody, 2000)
		trans, transTrunc := truncateRunes(it.ReleaseBodyTranslated, 2000)
		if transTrunc {
			trans += "…"
		}
		out = append(out, notificationBrief{
			ID: it.ID, RepoID: it.RepoID, FullName: it.FullName, Tag: it.Tag,
			ReleaseURL: it.ReleaseURL, ReleaseBody: body, ReleaseBodyTruncated: truncated,
			ReleaseBodyTranslated: trans, ReleasedAt: it.ReleasedAt, SentAt: it.SentAt,
			Status: it.Status, Error: it.Error,
		})
	}
	return map[string]any{"items": out, "total": len(out)}, nil
}

type translateIn struct {
	Text       string `json:"text" jsonschema:"待翻译文本"`
	TargetLang string `json:"target_lang,omitempty" jsonschema:"目标语言代码，如 zh-CN；缺省用设置里的目标语言"`
	Engine     string `json:"engine,omitempty" jsonschema:"翻译引擎：dlx / google / youdao / openai / bing；缺省用设置里的引擎"`
}

func (s *Server) mcpTranslateText(ctx context.Context, in translateIn) (any, error) {
	if strings.TrimSpace(in.Text) == "" {
		return nil, errors.New("缺少待翻译文本")
	}
	st, err := s.store.GetSettings()
	if err != nil {
		s.logger.Error("mcp translate_text 读取设置失败", "err", err)
		return nil, errors.New("读取设置失败")
	}
	engine := in.Engine
	if engine == "" {
		engine = st.TranslateEngine
	}
	if engine == "" || engine == "off" {
		return nil, errors.New("请先在设置中配置翻译引擎")
	}
	target := in.TargetLang
	if target == "" {
		target = st.TranslateTargetLang
	}
	cfg := translate.Config{
		Engine: engine, URL: st.TranslateURL, APIKey: st.TranslateAPIKey,
		Model: st.TranslateModel, Target: target,
	}
	tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	res, err := translate.Prepare(tctx, cfg, translate.Clean(in.Text))
	if err != nil {
		s.logger.Error("mcp translate_text 翻译失败", "err", err)
		return nil, errors.New("翻译失败，请检查翻译引擎配置与网络")
	}
	return map[string]any{
		"translated": res.Translated,
		"extracted":  res.Extracted,
		"text":       res.Text,
	}, nil
}

type settingsGetIn struct{}

func (s *Server) mcpSettingsGet(_ context.Context, _ settingsGetIn) (any, error) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.logger.Error("mcp settings_get 失败", "err", err)
		return nil, errors.New("读取设置失败")
	}
	return map[string]any{
		"github_token_set":       strings.TrimSpace(st.GitHubToken) != "",
		"github_token_hint":      tokenHint(st.GitHubToken),
		"notify_url_set":         strings.TrimSpace(st.NotifyURL) != "",
		"notify_url_hint":        tokenHint(st.NotifyURL),
		"poll_interval":          st.PollInterval,
		"notify_on_first_run":    st.NotifyOnFirstRun,
		"monitor_new_stars":      st.MonitorNewStars,
		"github_api_base_url":    st.GitHubAPIBaseURL,
		"max_notifications":      st.MaxNotifications,
		"translate_engine":       st.TranslateEngine,
		"translate_target_lang":  st.TranslateTargetLang,
		"translate_url":          st.TranslateURL,
		"translate_model":        st.TranslateModel,
		"translate_api_key_set":  strings.TrimSpace(st.TranslateAPIKey) != "",
		"translate_api_key_hint": tokenHint(st.TranslateAPIKey),
	}, nil
}

// ---------- 写工具（需 confirm=true） ----------

type repoAddIn struct {
	FullName string `json:"full_name" jsonschema:"仓库全名，格式 owner/repo"`
	Confirm  bool   `json:"confirm,omitempty" jsonschema:"确认执行；不传或为 false 时只返回预览"`
}

func (s *Server) mcpRepoAdd(ctx context.Context, in repoAddIn) (any, error) {
	fullName := strings.TrimSpace(in.FullName)
	parts := strings.Split(fullName, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, errors.New("仓库格式应为 owner/repo")
	}
	exists, err := s.store.RepoExists(fullName)
	if err != nil {
		s.logger.Error("mcp repo_add 查询仓库失败", "err", err)
		return nil, errors.New("查询仓库失败")
	}
	if exists {
		return nil, errors.New("该仓库已存在")
	}
	if !in.Confirm {
		return dryRun("未执行添加：确认后会调用 GitHub API 校验仓库信息、判断 Star 状态，再写入仓库列表。"+
			"确认后带 confirm=true 再次调用 repo_add。", map[string]any{"full_name": fullName}), nil
	}
	st, err := s.store.GetSettings()
	if err != nil {
		s.logger.Error("mcp repo_add 读取设置失败", "err", err)
		return nil, errors.New("读取设置失败")
	}
	client, err := githubx.NewClient(st.GitHubToken, st.GitHubAPIBaseURL)
	if err != nil {
		s.logger.Error("mcp repo_add 创建 GitHub 客户端失败", "err", err)
		return nil, errors.New("创建 GitHub 客户端失败，请检查设置中的 GitHub Token")
	}
	gctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	info, err := client.RepoInfo(gctx, parts[0], parts[1])
	if err != nil {
		s.logger.Warn("mcp repo_add 获取仓库信息失败", "repo", fullName, "err", err)
		return nil, errors.New("无法获取仓库信息，请检查仓库名与网络")
	}
	starred, err := client.IsStarred(gctx, info.Owner, info.Name)
	if err != nil {
		s.logger.Error("mcp repo_add 查询 Star 状态失败", "err", err)
		return nil, errors.New("无法确认仓库 Star 状态，添加未执行")
	}
	source := store.SourceManual
	pinned := true
	if starred {
		source = store.SourceStar
		pinned = false
	}
	if err := s.store.AddRepo(store.Repo{
		FullName: info.FullName, Owner: info.Owner, Name: info.Name,
		Description: info.Description, Language: info.Language,
		Stargazers: info.Stargazers, HTMLURL: info.HTMLURL,
	}, source, pinned); err != nil {
		s.logger.Error("mcp repo_add 写入失败", "err", err)
		return nil, errors.New("写入仓库列表失败")
	}
	return map[string]any{
		"added": true, "full_name": info.FullName, "source": source,
		"pinned": pinned, "monitored": false,
	}, nil
}

type repoUpdateIn struct {
	ID            int64   `json:"id" jsonschema:"仓库 ID"`
	Monitored     *bool   `json:"monitored,omitempty" jsonschema:"是否开启监控"`
	IgnorePattern *string `json:"ignore_pattern,omitempty" jsonschema:"忽略版本的正则，留空字符串表示清除"`
	TrackTags     *bool   `json:"track_tags,omitempty" jsonschema:"无 Release 时是否回退用 tag 作为版本来源"`
	Confirm       bool    `json:"confirm,omitempty" jsonschema:"确认执行；不传或为 false 时只返回预览"`
}

func (s *Server) mcpRepoUpdate(_ context.Context, in repoUpdateIn) (any, error) {
	if in.ID <= 0 {
		return nil, errors.New("id 需为正整数")
	}
	if in.Monitored == nil && in.IgnorePattern == nil && in.TrackTags == nil {
		return nil, errors.New("至少需要提供 monitored、ignore_pattern、track_tags 之一")
	}
	repo, err := s.store.GetRepoByID(in.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("仓库 %d 不存在", in.ID)
		}
		s.logger.Error("mcp repo_update 查询仓库失败", "err", err)
		return nil, errors.New("查询仓库失败")
	}
	if !in.Confirm {
		return dryRun("未执行修改：确认下面的变更后带 confirm=true 再次调用 repo_update。", map[string]any{
			"id": repo.ID, "full_name": repo.FullName,
			"current": map[string]any{
				"monitored": repo.Monitored, "ignore_pattern": repo.IgnorePattern, "track_tags": repo.TrackTags,
			},
			"changes": map[string]any{
				"monitored": in.Monitored, "ignore_pattern": in.IgnorePattern, "track_tags": in.TrackTags,
			},
		}), nil
	}
	if in.Monitored != nil {
		if err := s.store.SetRepoMonitored(in.ID, *in.Monitored); err != nil {
			s.logger.Error("mcp repo_update 更新 monitored 失败", "err", err)
			return nil, errors.New("更新监控状态失败")
		}
	}
	if in.IgnorePattern != nil {
		if err := s.store.SetRepoIgnorePattern(in.ID, *in.IgnorePattern); err != nil {
			s.logger.Error("mcp repo_update 更新 ignore_pattern 失败", "err", err)
			return nil, errors.New("更新忽略规则失败")
		}
	}
	if in.TrackTags != nil {
		if err := s.store.SetRepoTracksTags(in.ID, *in.TrackTags); err != nil {
			s.logger.Error("mcp repo_update 更新 track_tags 失败", "err", err)
			return nil, errors.New("更新 tag 监控开关失败")
		}
	}
	updated, err := s.store.GetRepoByID(in.ID)
	if err != nil {
		s.logger.Error("mcp repo_update 读取更新结果失败", "err", err)
		return nil, errors.New("更新成功但读取结果失败")
	}
	return updated, nil
}

type repoRemoveIn struct {
	ID      int64 `json:"id" jsonschema:"仓库 ID"`
	Confirm bool  `json:"confirm,omitempty" jsonschema:"确认执行；不传或为 false 时只返回预览"`
}

func (s *Server) mcpRepoRemove(ctx context.Context, in repoRemoveIn) (any, error) {
	if in.ID <= 0 {
		return nil, errors.New("id 需为正整数")
	}
	repo, err := s.store.GetRepoByID(in.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("仓库 %d 不存在", in.ID)
		}
		s.logger.Error("mcp repo_remove 查询仓库失败", "err", err)
		return nil, errors.New("查询仓库失败")
	}
	if !in.Confirm {
		return dryRun("未执行移除：确认后会从本地仓库列表删除该仓库；若设置中已配置 GitHub Token，"+
			"还会同时在 GitHub 上取消对该仓库的 Star。确认后带 confirm=true 再次调用 repo_remove。",
			map[string]any{"id": repo.ID, "full_name": repo.FullName, "source": repo.Source}), nil
	}
	st, err := s.store.GetSettings()
	if err != nil {
		s.logger.Error("mcp repo_remove 读取设置失败", "err", err)
		return nil, errors.New("读取设置失败")
	}
	parts := strings.SplitN(repo.FullName, "/", 2)
	if len(parts) != 2 {
		return nil, errors.New("仓库名格式异常")
	}
	if st.GitHubToken != "" {
		client, err := githubx.NewClient(st.GitHubToken, st.GitHubAPIBaseURL)
		if err != nil {
			s.logger.Error("mcp repo_remove 创建 GitHub 客户端失败", "err", err)
			return nil, errors.New("创建 GitHub 客户端失败，仓库未移除")
		}
		gctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := client.Unstar(gctx, parts[0], parts[1]); err != nil {
			s.logger.Error("mcp repo_remove 取消星标失败", "err", err)
			return nil, errors.New("取消 GitHub 星标失败，仓库未移除")
		}
	}
	if err := s.store.DeleteRepo(in.ID); err != nil {
		s.logger.Error("mcp repo_remove 删除仓库失败", "err", err)
		return nil, errors.New("删除仓库失败")
	}
	return map[string]any{"deleted": true, "id": in.ID, "full_name": repo.FullName}, nil
}

type confirmIn struct {
	Confirm bool `json:"confirm,omitempty" jsonschema:"确认执行；不传或为 false 时只返回预览"`
}

func (s *Server) mcpSyncStars(_ context.Context, in confirmIn) (any, error) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.logger.Error("mcp repos_sync_stars 读取设置失败", "err", err)
		return nil, errors.New("读取设置失败")
	}
	if st.GitHubToken == "" {
		return nil, errors.New("请先在设置中配置 GitHub Token")
	}
	s.syncMu.Lock()
	running := s.sync != nil && s.sync.Running
	s.syncMu.Unlock()
	if running {
		return nil, errors.New("同步正在进行中")
	}
	if !in.Confirm {
		return dryRun("未执行同步：确认后会调用 GitHub API 拉取你的 Star 仓库并增量更新本地列表，已取消 Star 的仓库会被移除（手动添加的仓库保留）。"+
			"确认后带 confirm=true 再次调用 repos_sync_stars；进度可用 REST 接口 GET /api/repos/sync-stars/status 查看。", map[string]any{}), nil
	}
	s.syncMu.Lock()
	if s.sync != nil && s.sync.Running {
		s.syncMu.Unlock()
		return nil, errors.New("同步正在进行中")
	}
	s.sync = &SyncState{Running: true}
	s.syncMu.Unlock()
	go s.runSync(st)
	return map[string]any{"started": true}, nil
}

func (s *Server) mcpMonitorRun(ctx context.Context, in confirmIn) (any, error) {
	if !in.Confirm {
		return dryRun("未执行检查：确认后会立即拉取所有受监控仓库的最新 GitHub Release，"+
			"发现新版本会按当前通知配置发送通知。确认后带 confirm=true 再次调用 monitor_run。", map[string]any{}), nil
	}
	mctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if err := s.monitor.CheckAll(mctx); err != nil {
		s.logger.Error("mcp monitor_run 执行失败", "err", err)
		return nil, errors.New("监控检查执行失败，详情见服务端日志")
	}
	return map[string]any{"status": "done"}, nil
}

type notificationRetryIn struct {
	ID      int64 `json:"id" jsonschema:"通知记录 ID"`
	Confirm bool  `json:"confirm,omitempty" jsonschema:"确认执行；不传或为 false 时只返回预览"`
}

func (s *Server) mcpNotificationRetry(_ context.Context, in notificationRetryIn) (any, error) {
	if in.ID <= 0 {
		return nil, errors.New("id 需为正整数")
	}
	target, err := s.store.GetNotificationByID(in.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("通知记录 %d 不存在", in.ID)
		}
		s.logger.Error("mcp notification_retry 查询失败", "err", err)
		return nil, errors.New("查询通知记录失败")
	}
	if target.Status == "sent" {
		return nil, errors.New("该通知已发送成功，无需重发")
	}
	if !in.Confirm {
		return dryRun("未发送：确认后会按当前通知配置重新发送这条失败通知，成功后记录状态会改为 sent。"+
			"确认后带 confirm=true 再次调用 notification_retry。", map[string]any{
			"id": target.ID, "full_name": target.FullName, "tag": target.Tag,
			"status": target.Status, "error": target.Error,
		}), nil
	}
	st, err := s.store.GetSettings()
	if err != nil {
		s.logger.Error("mcp notification_retry 读取设置失败", "err", err)
		return nil, errors.New("读取设置失败")
	}
	if st.NotifyURL == "" {
		return nil, errors.New("请先配置通知 URL")
	}
	n, err := notifier.New(st.NotifyURL)
	if err != nil {
		return nil, errors.New("通知配置无效，请检查通知 URL")
	}
	title := fmt.Sprintf("%s 发布新版本 %s", target.FullName, target.Tag)
	msg := fmt.Sprintf("仓库: %s\n版本: %s\n链接: %s", target.FullName, target.Tag, target.ReleaseURL)
	body := strings.TrimSpace(target.ReleaseBodyTranslated)
	if body == "" {
		body = strings.TrimSpace(target.ReleaseBody)
	}
	if body != "" {
		msg += fmt.Sprintf("\n\n更新日志:\n%s", body)
	}
	if err := n.Send(title, msg); err != nil {
		s.logger.Error("mcp notification_retry 重发失败", "err", err)
		return nil, errors.New("重发失败，请检查通知配置与服务端日志")
	}
	if err := s.store.MarkNotificationSent(in.ID); err != nil {
		s.logger.Error("mcp notification_retry 标记已发送失败", "err", err)
		return nil, errors.New("通知已发送但更新记录状态失败")
	}
	return map[string]any{"status": "sent", "id": in.ID}, nil
}

// ---------- 小工具 ----------

func clampInt(v, def, max int) int {
	if v <= 0 {
		return def
	}
	if v > max {
		return max
	}
	return v
}

// truncateRunes 按字符截断（不是按字节），返回截断后的文本与是否发生截断。
func truncateRunes(s string, max int) (string, bool) {
	runes := []rune(s)
	if len(runes) <= max {
		return s, false
	}
	return string(runes[:max]), true
}

func mcpBoolPtr(b bool) *bool { return &b }
