package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Felix2yu/chaxin/internal/githubx"
	"github.com/Felix2yu/chaxin/internal/notifier"
	"github.com/Felix2yu/chaxin/internal/store"
	"github.com/Felix2yu/chaxin/internal/translate"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeInternalErr 记录内部错误原文，对外只回通用文案，避免把上游 / 数据库细节带给前端。
func writeInternalErr(w http.ResponseWriter, err error) {
	log.Printf("[web] internal error: %v", err)
	writeErr(w, http.StatusInternalServerError, "服务器内部错误，请稍后重试")
}

func writeBadGatewayErr(w http.ResponseWriter, err error) {
	log.Printf("[web] upstream error: %v", err)
	writeErr(w, http.StatusBadGateway, "上游服务暂不可用，请稍后重试")
}

const (
	// defaultJSONLimit 普通接口请求体上限；restoreJSONLimit 备份恢复接口上限。
	defaultJSONLimit int64 = 1 << 20
	restoreJSONLimit int64 = 32 << 20
)

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	return decodeJSONLimit(w, r, v, defaultJSONLimit)
}

func decodeJSONLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func isBodyTooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// writeDecodeErr 统一处理请求体解码失败：超限返回 413，其余返回 400。
func writeDecodeErr(w http.ResponseWriter, err error, msg string) {
	if isBodyTooLarge(err) {
		writeErr(w, http.StatusRequestEntityTooLarge, "请求体过大")
		return
	}
	writeErr(w, http.StatusBadRequest, msg)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"time":   time.Now().Format(time.RFC3339),
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in store.Settings
	if err := decodeJSON(w, r, &in); err != nil {
		writeDecodeErr(w, err, "请求体不是合法 JSON")
		return
	}
	if err := s.store.SaveSettings(in); err != nil {
		writeInternalErr(w, err)
		return
	}

	// 保存后校验 GitHub token（可选，仅当填写了 token）
	verify := map[string]any{"token_valid": true}
	if in.GitHubToken != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		client, err := githubx.NewClient(in.GitHubToken, in.GitHubAPIBaseURL)
		if err == nil {
			username, err := client.VerifyToken(ctx)
			if err != nil {
				verify["token_valid"] = false
				verify["token_error"] = err.Error()
			} else {
				verify["username"] = username
			}
		} else {
			verify["token_valid"] = false
			verify["token_error"] = err.Error()
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"settings": in,
		"verify":   verify,
	})
}

// publicSettings 是给原生客户端的安全视图：绝不回显 GitHub Token 原文。
type publicSettings struct {
	GitHubTokenSet   bool   `json:"github_token_set"`
	GitHubTokenHint  string `json:"github_token_hint"`
	NotifyURL        string `json:"notify_url"`
	PollInterval     string `json:"poll_interval"`
	NotifyOnFirstRun bool   `json:"notify_on_first_run"`
	MonitorNewStars  bool   `json:"monitor_new_stars"`
	MaxNotifications int    `json:"max_notifications"`
}

func tokenHint(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	if len(token) <= 4 {
		return "••••"
	}
	return "••••" + token[len(token)-4:]
}

func (s *Server) handleGetPublicSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, publicSettings{
		GitHubTokenSet:   strings.TrimSpace(st.GitHubToken) != "",
		GitHubTokenHint:  tokenHint(st.GitHubToken),
		NotifyURL:        st.NotifyURL,
		PollInterval:     st.PollInterval,
		NotifyOnFirstRun: st.NotifyOnFirstRun,
		MonitorNewStars:  st.MonitorNewStars,
		MaxNotifications: st.MaxNotifications,
	})
}

// handlePutGitHubToken 只改 GitHub Token：读取完整设置后覆盖单个字段，避免全量 PUT
// 让客户端必须回传其它敏感项（翻译 API Key 等）。
func (s *Server) handlePutGitHubToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GitHubToken string `json:"github_token"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeDecodeErr(w, err, "请求体不是合法 JSON")
		return
	}
	st, err := s.store.GetSettings()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	st.GitHubToken = strings.TrimSpace(body.GitHubToken)
	if err := s.store.SaveSettings(st); err != nil {
		writeInternalErr(w, err)
		return
	}
	verify := map[string]any{"token_valid": true}
	if st.GitHubToken != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		client, err := githubx.NewClient(st.GitHubToken, st.GitHubAPIBaseURL)
		if err == nil {
			username, err := client.VerifyToken(ctx)
			if err != nil {
				verify["token_valid"] = false
				verify["token_error"] = err.Error()
			} else {
				verify["username"] = username
			}
		} else {
			verify["token_valid"] = false
			verify["token_error"] = err.Error()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"github_token_set":  st.GitHubToken != "",
		"github_token_hint": tokenHint(st.GitHubToken),
		"verify":            verify,
	})
}

func (s *Server) handleSyncStars(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if st.GitHubToken == "" {
		writeErr(w, http.StatusBadRequest, "请先在设置中配置 GitHub Token")
		return
	}

	s.syncMu.Lock()
	if s.sync != nil && s.sync.Running {
		s.syncMu.Unlock()
		writeErr(w, http.StatusConflict, "同步正在进行中")
		return
	}
	s.sync = &SyncState{Running: true}
	s.syncMu.Unlock()

	go s.runSync(st)

	writeJSON(w, http.StatusOK, map[string]bool{"started": true})
}

func (s *Server) handleSyncStarsStatus(w http.ResponseWriter, r *http.Request) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if s.sync == nil {
		writeJSON(w, http.StatusOK, SyncState{})
		return
	}
	writeJSON(w, http.StatusOK, *s.sync)
}

// runSync 在后台执行 star 仓库同步，实时更新进度状态。
func (s *Server) runSync(st store.Settings) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	client, err := githubx.NewClient(st.GitHubToken, st.GitHubAPIBaseURL)
	if err != nil {
		s.finishSync(&SyncState{Error: err.Error()})
		return
	}

	keep := map[string]struct{}{}
	monitorNew := st.MonitorNewStars
	_, err = client.ListStarredReposPaged(ctx, func(page []githubx.StarredRepo, pageNum, totalPages int) error {
		added, updated, skipped := 0, 0, 0
		for _, sr := range page {
			keep[sr.FullName] = struct{}{}
			res, err := s.store.UpsertRepo(store.Repo{
				FullName:    sr.FullName,
				Owner:       sr.Owner,
				Name:        sr.Name,
				Description: sr.Description,
				Language:    sr.Language,
				Stargazers:  sr.Stargazers,
				HTMLURL:     sr.HTMLURL,
			}, monitorNew)
			if err != nil {
				return err
			}
			switch res {
			case store.UpsertInserted:
				added++
			case store.UpsertUpdated:
				updated++
			case store.UpsertSkipped:
				skipped++
			}
		}
		s.syncMu.Lock()
		if s.sync != nil {
			s.sync.Page = pageNum
			s.sync.Total = totalPages
			s.sync.Progress = float64(pageNum) / float64(totalPages)
			if s.sync.Progress > 1 {
				s.sync.Progress = 1
			}
			s.sync.Repos += len(page)
			s.sync.Added += added
			s.sync.Updated += updated
			s.sync.Skipped += skipped
		}
		s.syncMu.Unlock()
		return nil
	})

	if err != nil {
		s.finishSync(&SyncState{Error: err.Error()})
		return
	}

	// 清理已取消 Star 的仓库：保留手动添加（pinned）或仍在监控中的仓库，其余移除
	removed, err := s.store.DeleteStarReposNotIn(keep)
	if err != nil {
		s.finishSync(&SyncState{Error: err.Error()})
		return
	}
	s.finishSync(&SyncState{Removed: int(removed)})
}

func (s *Server) finishSync(state *SyncState) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if s.sync == nil {
		return
	}
	if state != nil {
		s.sync.Error = state.Error
		s.sync.Removed += state.Removed
	}
	if s.sync.Progress == 0 {
		s.sync.Progress = 1
	}
	s.sync.Running = false
}

func (s *Server) handleBatchMonitor(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs       []int64 `json:"ids"`
		Monitored *bool   `json:"monitored"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeDecodeErr(w, err, "无效的请求体")
		return
	}
	if in.Monitored == nil {
		writeErr(w, http.StatusBadRequest, "缺少 monitored 字段")
		return
	}
	if len(in.IDs) == 0 {
		writeErr(w, http.StatusBadRequest, "缺少 ids 字段")
		return
	}
	updated, err := s.store.SetReposMonitored(in.IDs, *in.Monitored)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated, "monitored": *in.Monitored})
}

func (s *Server) handleListRepos(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.RepoFilter{
		Query:    q.Get("query"),
		Language: q.Get("language"),
		// 默认不读取 latest_release_body：列表页、脚本等通常只需要元数据，
		// 需要完整正文时显式传 body=1/true。
		OmitBody: true,
	}
	switch strings.ToLower(q.Get("body")) {
	case "1", "true":
		f.OmitBody = false
	}
	switch q.Get("monitored") {
	case "1":
		t := true
		f.Monitored = &t
	case "0":
		t := false
		f.Monitored = &t
	}
	repos, err := s.store.ListRepos(f)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if repos == nil {
		repos = []store.Repo{}
	}
	writeJSON(w, http.StatusOK, repos)
}

func (s *Server) handleAddRepo(w http.ResponseWriter, r *http.Request) {
	var in struct {
		FullName string `json:"full_name"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeDecodeErr(w, err, "无效的请求体")
		return
	}
	in.FullName = strings.TrimSpace(in.FullName)
	parts := strings.Split(in.FullName, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		writeErr(w, http.StatusBadRequest, "仓库格式应为 owner/repo")
		return
	}
	if exists, err := s.store.RepoExists(in.FullName); err != nil {
		writeInternalErr(w, err)
		return
	} else if exists {
		writeErr(w, http.StatusConflict, "该仓库已存在")
		return
	}

	st, _ := s.store.GetSettings()
	client, err := githubx.NewClient(st.GitHubToken, st.GitHubAPIBaseURL)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	info, err := client.RepoInfo(ctx, parts[0], parts[1])
	if err != nil {
		writeErr(w, http.StatusBadRequest, "无法获取仓库信息，请检查仓库名与网络")
		return
	}
	starred, err := client.IsStarred(ctx, info.Owner, info.Name)
	if err != nil {
		writeInternalErr(w, fmt.Errorf("无法确认仓库 Star 状态: %w", err))
		return
	}
	source := store.SourceManual
	pinned := true
	if starred {
		source = store.SourceStar
		pinned = false
	}
	if err := s.store.AddRepo(store.Repo{
		FullName:    info.FullName,
		Owner:       info.Owner,
		Name:        info.Name,
		Description: info.Description,
		Language:    info.Language,
		Stargazers:  info.Stargazers,
		HTMLURL:     info.HTMLURL,
	}, source, pinned); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"full_name": info.FullName})
}

func (s *Server) handlePatchRepo(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "无效的仓库 id")
		return
	}
	var in struct {
		Monitored     *bool   `json:"monitored"`
		IgnorePattern *string `json:"ignore_pattern"`
		TrackTags     *bool   `json:"track_tags"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeDecodeErr(w, err, "无效的请求体")
		return
	}
	if in.Monitored == nil && in.IgnorePattern == nil && in.TrackTags == nil {
		writeErr(w, http.StatusBadRequest, "缺少要更新的字段")
		return
	}
	if _, err := s.store.GetRepoByID(id); err != nil {
		writeErr(w, http.StatusNotFound, "仓库不存在")
		return
	}
	if in.Monitored != nil {
		if err := s.store.SetRepoMonitored(id, *in.Monitored); err != nil {
			writeInternalErr(w, err)
			return
		}
	}
	if in.IgnorePattern != nil {
		if err := s.store.SetRepoIgnorePattern(id, *in.IgnorePattern); err != nil {
			writeInternalErr(w, err)
			return
		}
	}
	if in.TrackTags != nil {
		if err := s.store.SetRepoTracksTags(id, *in.TrackTags); err != nil {
			writeInternalErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"monitored": in.Monitored, "ignore_pattern": in.IgnorePattern, "track_tags": in.TrackTags})
}

func (s *Server) handleDeleteRepo(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "无效的仓库 id")
		return
	}
	repo, err := s.store.GetRepoByID(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "仓库不存在")
		return
	}

	// 同时在 GitHub 上取消星标
	st, err := s.store.GetSettings()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	parts := strings.SplitN(repo.FullName, "/", 2)
	if len(parts) != 2 {
		writeErr(w, http.StatusInternalServerError, "仓库名格式异常")
		return
	}
	if st.GitHubToken != "" {
		client, err := githubx.NewClient(st.GitHubToken, st.GitHubAPIBaseURL)
		if err != nil {
			writeInternalErr(w, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := client.Unstar(ctx, parts[0], parts[1]); err != nil {
			writeBadGatewayErr(w, fmt.Errorf("取消星标失败: %w", err))
			return
		}
	}
	if err := s.store.DeleteRepo(id); err != nil {
		writeInternalErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// notificationView 通知记录视图：附加 markdown 渲染后的 HTML 供前端展示。
type notificationView struct {
	store.Notification
	ReleaseBodyHTML           string `json:"release_body_html"`
	ReleaseBodyTranslatedHTML string `json:"release_body_translated_html"`
}

func makeNotificationView(it store.Notification, withHTML bool) notificationView {
	v := notificationView{Notification: it}
	if withHTML {
		v.ReleaseBodyHTML = renderMarkdown(it.ReleaseBody)
		v.ReleaseBodyTranslatedHTML = renderMarkdown(it.ReleaseBodyTranslated)
	}
	return v
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	f := store.NotificationFilter{Limit: limit, Query: q.Get("query"), Status: q.Get("status")}
	light := false
	switch strings.ToLower(q.Get("light")) {
	case "1", "true":
		// 轻量列表：不读取正文、不同步渲染 Markdown，详情由 GET /api/notifications/{id} 按需获取。
		light = true
		f.OmitBody = true
	}
	items, err := s.store.ListNotifications(f)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	views := make([]notificationView, 0, len(items))
	for _, it := range items {
		views = append(views, makeNotificationView(it, !light))
	}
	writeJSON(w, http.StatusOK, views)
}

// handleGetNotification 按 ID 返回单条通知的完整正文与渲染结果（列表轻量加载后的按需详情）。
func (s *Server) handleGetNotification(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "无效的通知 id")
		return
	}
	it, err := s.store.GetNotificationByID(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "通知记录不存在")
			return
		}
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, makeNotificationView(it, true))
}

// handleRetryNotification 重新发送一条失败的通知记录。
func (s *Server) handleRetryNotification(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "无效的通知 id")
		return
	}
	items, err := s.store.ListNotifications(store.NotificationFilter{Limit: 1})
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	var target *store.Notification
	for i := range items {
		if items[i].ID == id {
			target = &items[i]
			break
		}
	}
	if target == nil {
		writeErr(w, http.StatusNotFound, "通知记录不存在")
		return
	}
	if target.Status == "sent" {
		writeErr(w, http.StatusBadRequest, "该通知已发送成功，无需重发")
		return
	}

	st, err := s.store.GetSettings()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if st.NotifyURL == "" {
		writeErr(w, http.StatusBadRequest, "请先配置通知 URL")
		return
	}
	n, err := notifier.New(st.NotifyURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	title := fmt.Sprintf("%s 发布新版本 %s", target.FullName, target.Tag)
	msg := fmt.Sprintf("仓库: %s\n版本: %s\n链接: %s", target.FullName, target.Tag, target.ReleaseURL)
	// 重发优先使用已存译文，无译文则用原文
	body := strings.TrimSpace(target.ReleaseBodyTranslated)
	if body == "" {
		body = strings.TrimSpace(target.ReleaseBody)
	}
	if body != "" {
		msg += fmt.Sprintf("\n\n更新日志:\n%s", body)
	}
	if err := n.Send(title, msg); err != nil {
		writeInternalErr(w, fmt.Errorf("重发失败: %w", err))
		return
	}
	if err := s.store.MarkNotificationSent(id); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
}

func (s *Server) handleTestNotification(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	_ = decodeJSON(w, r, &in)
	if in.Title == "" {
		in.Title = "察新 测试通知"
	}
	if in.Message == "" {
		in.Message = "如果你收到这条消息，说明通知配置已生效。"
	}

	st, err := s.store.GetSettings()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if st.NotifyURL == "" {
		writeErr(w, http.StatusBadRequest, "请先在设置中配置通知 URL")
		return
	}
	n, err := notifier.New(st.NotifyURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := n.Send(in.Title, in.Message); err != nil {
		writeInternalErr(w, fmt.Errorf("发送失败: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
}

// handleTranslate 按需翻译一段文本（前端语言切换时调用）。
func (s *Server) handleTranslate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text       string `json:"text"`
		TargetLang string `json:"target_lang"`
		Engine     string `json:"engine"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		writeDecodeErr(w, err, "请求体不是合法 JSON")
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		writeErr(w, http.StatusBadRequest, "缺少待翻译文本")
		return
	}

	st, err := s.store.GetSettings()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	engine := in.Engine
	if engine == "" {
		engine = st.TranslateEngine
	}
	if engine == "" || engine == "off" {
		writeErr(w, http.StatusBadRequest, "请先在设置中配置翻译引擎")
		return
	}
	target := in.TargetLang
	if target == "" {
		target = st.TranslateTargetLang
	}

	cfg := translate.Config{
		Engine: engine,
		URL:    st.TranslateURL,
		APIKey: st.TranslateAPIKey,
		Model:  st.TranslateModel,
		Target: target,
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := translate.Prepare(ctx, cfg, translate.Clean(in.Text))
	if err != nil {
		writeBadGatewayErr(w, fmt.Errorf("翻译失败: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"translated": res.Translated,
		"extracted":  res.Extracted,
		"text":       res.Text,
		"html":       renderMarkdown(res.Text),
	})
}

func (s *Server) handleRunMonitor(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	if err := s.monitor.CheckAll(ctx); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "done"})
}

// Backup 导出的完整配置结构。
type Backup struct {
	Version  int            `json:"version"`
	Settings store.Settings `json:"settings"`
	Repos    []store.Repo   `json:"repos"`
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	repos, err := s.store.ListRepos(store.RepoFilter{})
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if repos == nil {
		repos = []store.Repo{}
	}
	writeJSON(w, http.StatusOK, Backup{Version: 1, Settings: st, Repos: repos})
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	var in Backup
	if err := decodeJSONLimit(w, r, &in, restoreJSONLimit); err != nil {
		writeDecodeErr(w, err, "备份数据不是合法 JSON")
		return
	}
	if in.Version < 1 {
		writeErr(w, http.StatusBadRequest, "备份数据格式不正确")
		return
	}
	if err := s.store.Restore(in.Settings, in.Repos); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "restored"})
}
