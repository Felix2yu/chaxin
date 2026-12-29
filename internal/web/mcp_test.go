package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Felix2yu/chaxin/internal/monitor"
	"github.com/Felix2yu/chaxin/internal/store"
)

// 本文件走真实 MCP 协议栈（内存传输 + tools/resources/prompts）与 HTTP 鉴权路径，
// 锁住读写工具清单、confirm 确认语义与双令牌权限边界。

var wantReadMCPTools = []string{
	"repos_list", "releases_latest", "notifications_list", "translate_text", "settings_get",
}

var wantWriteMCPTools = []string{
	"repo_add", "repo_update", "repo_remove", "repos_sync_stars", "monitor_run", "notification_retry",
}

func newMCPTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st := newTestStore(t)
	mon := monitor.New(st, discardLogger())
	s := NewServer(st, mon, discardLogger())
	return s, st
}

func connectMCP(t *testing.T, srv *sdkmcp.Server) *sdkmcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	clientT, serverT := sdkmcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatalf("服务端连接失败: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	c := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "chaxin-test", Version: "0.0.1"}, nil)
	cs, err := c.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("客户端连接失败: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callMCPTool(t *testing.T, cs *sdkmcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", name, err)
	}
	var text string
	if len(res.Content) > 0 {
		if tc, ok := res.Content[0].(*sdkmcp.TextContent); ok {
			text = tc.Text
		}
	}
	return text, res.IsError
}

func mcpToolSet(t *testing.T, cs *sdkmcp.ClientSession) map[string]bool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("tools/list 失败: %v", err)
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	return got
}

func TestMCPToolList(t *testing.T) {
	s, _ := newMCPTestServer(t)

	readSet := mcpToolSet(t, connectMCP(t, s.mcpReadOnly))
	if len(readSet) != len(wantReadMCPTools) {
		t.Errorf("只读实例工具数 = %d，期望 %d: %v", len(readSet), len(wantReadMCPTools), readSet)
	}
	for _, name := range wantReadMCPTools {
		if !readSet[name] {
			t.Errorf("只读实例缺少工具 %s", name)
		}
	}
	for _, name := range wantWriteMCPTools {
		if readSet[name] {
			t.Errorf("只读实例不应暴露写工具 %s", name)
		}
	}

	fullSet := mcpToolSet(t, connectMCP(t, s.mcpFull))
	if len(fullSet) != len(wantReadMCPTools)+len(wantWriteMCPTools) {
		t.Errorf("读写实例工具数 = %d，期望 %d", len(fullSet), len(wantReadMCPTools)+len(wantWriteMCPTools))
	}
	for _, name := range wantWriteMCPTools {
		if !fullSet[name] {
			t.Errorf("读写实例缺少写工具 %s", name)
		}
	}
}

func TestMCPReadToolsResourcesAndPrompts(t *testing.T) {
	gh := mockGitHub(t)
	s, st := newMCPTestServer(t)
	if err := st.SaveSettings(store.Settings{
		GitHubToken: "ghp_supersecret", NotifyURL: "tgram://bot-token/chat",
		GitHubAPIBaseURL: gh.URL, PollInterval: "30m", TranslateTargetLang: "zh-CN",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertRepo(store.Repo{
		FullName: "owner/repo", Owner: "owner", Name: "repo",
		Description: "演示仓库", Language: "Go", Stargazers: 10,
		HTMLURL: "https://github.com/owner/repo",
	}, false); err != nil {
		t.Fatal(err)
	}
	repos, _ := st.ListRepos(store.RepoFilter{})
	if len(repos) != 1 {
		t.Fatalf("预置仓库失败: %+v", repos)
	}
	repo := repos[0]
	if err := st.SetRepoMonitored(repo.ID, true); err != nil {
		t.Fatal(err)
	}
	releasedAt := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	if err := st.SetLatestRelease(repo.ID, "v1.2.3", "https://github.com/owner/repo/releases/v1.2.3", "## 更新\n- 修复若干问题", releasedAt); err != nil {
		t.Fatal(err)
	}
	if err := st.AddNotification(store.Notification{
		RepoID: repo.ID, FullName: "owner/repo", Tag: "v1.2.3",
		ReleaseURL:  "https://github.com/owner/repo/releases/v1.2.3",
		ReleaseBody: "## 更新\n- 修复若干问题", ReleasedAt: releasedAt,
		Status: "failed", Error: "apprise 发送超时",
	}); err != nil {
		t.Fatal(err)
	}

	cs := connectMCP(t, s.mcpFull)

	text, isErr := callMCPTool(t, cs, "repos_list", map[string]any{"query": "owner"})
	if isErr || !strings.Contains(text, "owner/repo") {
		t.Fatalf("repos_list 应返回仓库: isErr=%v text=%s", isErr, text)
	}
	text, isErr = callMCPTool(t, cs, "releases_latest", map[string]any{})
	if isErr || !strings.Contains(text, "v1.2.3") {
		t.Errorf("releases_latest 应返回最新版本: isErr=%v text=%s", isErr, text)
	}
	text, isErr = callMCPTool(t, cs, "notifications_list", map[string]any{"status": "failed"})
	if isErr || !strings.Contains(text, "apprise 发送超时") {
		t.Errorf("notifications_list 应返回失败记录: isErr=%v text=%s", isErr, text)
	}
	text, isErr = callMCPTool(t, cs, "settings_get", map[string]any{})
	if isErr {
		t.Fatalf("settings_get 失败: %s", text)
	}
	if strings.Contains(text, "ghp_supersecret") || strings.Contains(text, "bot-token") {
		t.Errorf("settings_get 泄露了凭据原文: %s", text)
	}
	if !strings.Contains(text, `"github_token_set": true`) || !strings.Contains(text, "••••cret") {
		t.Errorf("settings_get 应返回脱敏提示: %s", text)
	}
	// 未配置翻译引擎时 translate_text 应给出明确错误。
	if _, isErr := callMCPTool(t, cs, "translate_text", map[string]any{"text": "hello"}); !isErr {
		t.Errorf("未配置翻译引擎时 translate_text 应报错")
	}

	// 资源。
	ctx := context.Background()
	rr, err := cs.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: "chaxin://repos/monitored"})
	if err != nil || len(rr.Contents) == 0 || !strings.Contains(rr.Contents[0].Text, "owner/repo") {
		t.Errorf("受监控仓库资源内容不符: err=%v", err)
	}
	rf, err := cs.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: "chaxin://notifications/failed"})
	if err != nil || len(rf.Contents) == 0 || !strings.Contains(rf.Contents[0].Text, "v1.2.3") {
		t.Errorf("失败通知资源内容不符: err=%v", err)
	}

	// 提示词。
	pl, err := cs.ListPrompts(ctx, nil)
	if err != nil || len(pl.Prompts) != 2 {
		t.Fatalf("prompts/list 应返回 2 个提示词: err=%v", err)
	}
	gp, err := cs.GetPrompt(ctx, &sdkmcp.GetPromptParams{
		Name: "whats_new", Arguments: map[string]string{"days": "14"},
	})
	if err != nil || len(gp.Messages) == 0 || !strings.Contains(gp.Messages[0].Content.(*sdkmcp.TextContent).Text, "14") {
		t.Fatalf("whats_new 提示词异常: %v", err)
	}
	if _, err := cs.GetPrompt(ctx, &sdkmcp.GetPromptParams{
		Name: "add_release_watch", Arguments: map[string]string{"repo": "owner/repo"},
	}); err != nil {
		t.Fatalf("add_release_watch 提示词异常: %v", err)
	}
}

func TestMCPWriteToolsConfirm(t *testing.T) {
	gh := mockGitHub(t)
	s, st := newMCPTestServer(t)
	if err := st.SaveSettings(store.Settings{
		GitHubToken: "ghp_test", NotifyURL: "logger://", GitHubAPIBaseURL: gh.URL,
	}); err != nil {
		t.Fatal(err)
	}
	cs := connectMCP(t, s.mcpFull)

	// repo_add：未确认只预览，确认后写入。
	text, isErr := callMCPTool(t, cs, "repo_add", map[string]any{"full_name": "owner/repo"})
	if isErr || !strings.Contains(text, `"dryRun": true`) {
		t.Fatalf("repo_add 未确认应返回 dryRun: isErr=%v text=%s", isErr, text)
	}
	text, isErr = callMCPTool(t, cs, "repo_add", map[string]any{"full_name": "owner/repo", "confirm": true})
	if isErr || !strings.Contains(text, `"added": true`) {
		t.Fatalf("repo_add 确认后应添加: isErr=%v text=%s", isErr, text)
	}
	// 重复添加应报错。
	if _, isErr := callMCPTool(t, cs, "repo_add", map[string]any{"full_name": "owner/repo", "confirm": true}); !isErr {
		t.Errorf("重复添加应报错")
	}

	repos, _ := st.ListRepos(store.RepoFilter{})
	if len(repos) != 1 {
		t.Fatalf("仓库应有 1 个，实际 %d", len(repos))
	}
	repoID := repos[0].ID

	// repo_update：预览 → 确认。
	text, isErr = callMCPTool(t, cs, "repo_update", map[string]any{"id": repoID, "monitored": true, "ignore_pattern": "^v0\\."})
	if isErr || !strings.Contains(text, `"dryRun": true`) {
		t.Fatalf("repo_update 未确认应返回 dryRun: isErr=%v text=%s", isErr, text)
	}
	text, isErr = callMCPTool(t, cs, "repo_update", map[string]any{
		"id": repoID, "monitored": true, "ignore_pattern": "^v0\\.", "confirm": true,
	})
	if isErr || !strings.Contains(text, `"monitored": true`) || !strings.Contains(text, "v0") {
		t.Fatalf("repo_update 确认后应更新: isErr=%v text=%s", isErr, text)
	}

	// repos_sync_stars：未确认只预览。
	text, isErr = callMCPTool(t, cs, "repos_sync_stars", map[string]any{})
	if isErr || !strings.Contains(text, `"dryRun": true`) {
		t.Errorf("repos_sync_stars 未确认应返回 dryRun: isErr=%v text=%s", isErr, text)
	}

	// notification_retry：预览 → 确认用 logger:// 发送成功 → 已发送不可再重发。
	if err := st.AddNotification(store.Notification{
		RepoID: repoID, FullName: "owner/repo", Tag: "v1.2.3",
		ReleaseURL: "https://github.com/owner/repo/releases/v1.2.3",
		ReleasedAt: time.Now(), Status: "failed", Error: "超时",
	}); err != nil {
		t.Fatal(err)
	}
	items, _ := st.ListNotifications(store.NotificationFilter{Limit: 5})
	if len(items) != 1 {
		t.Fatalf("预置通知失败")
	}
	notifID := items[0].ID
	text, isErr = callMCPTool(t, cs, "notification_retry", map[string]any{"id": notifID})
	if isErr || !strings.Contains(text, `"dryRun": true`) {
		t.Fatalf("notification_retry 未确认应返回 dryRun: isErr=%v text=%s", isErr, text)
	}
	text, isErr = callMCPTool(t, cs, "notification_retry", map[string]any{"id": notifID, "confirm": true})
	if isErr || !strings.Contains(text, `"status": "sent"`) {
		t.Fatalf("notification_retry 确认后应发送成功: isErr=%v text=%s", isErr, text)
	}
	if _, isErr := callMCPTool(t, cs, "notification_retry", map[string]any{"id": notifID, "confirm": true}); !isErr {
		t.Errorf("已发送的通知不应允许再次重发")
	}

	// monitor_run：预览 → 确认（无受监控仓库时为空跑成功）。
	text, isErr = callMCPTool(t, cs, "monitor_run", map[string]any{})
	if isErr || !strings.Contains(text, `"dryRun": true`) {
		t.Errorf("monitor_run 未确认应返回 dryRun: isErr=%v text=%s", isErr, text)
	}
	// 先把已监控仓库关掉，避免检查走真实 GitHub Release 分页。
	if _, isErr := callMCPTool(t, cs, "repo_update", map[string]any{"id": repoID, "monitored": false, "confirm": true}); isErr {
		t.Fatalf("关闭监控失败")
	}
	text, isErr = callMCPTool(t, cs, "monitor_run", map[string]any{"confirm": true})
	if isErr || !strings.Contains(text, `"status": "done"`) {
		t.Errorf("monitor_run 确认后应完成: isErr=%v text=%s", isErr, text)
	}

	// repo_remove：预览 → 确认（会调 GitHub 取消星标，mock 返回 204）。
	text, isErr = callMCPTool(t, cs, "repo_remove", map[string]any{"id": repoID})
	if isErr || !strings.Contains(text, `"dryRun": true`) {
		t.Fatalf("repo_remove 未确认应返回 dryRun: isErr=%v text=%s", isErr, text)
	}
	text, isErr = callMCPTool(t, cs, "repo_remove", map[string]any{"id": repoID, "confirm": true})
	if isErr || !strings.Contains(text, `"deleted": true`) {
		t.Fatalf("repo_remove 确认后应删除: isErr=%v text=%s", isErr, text)
	}
	if _, err := st.GetRepoByID(repoID); err == nil {
		t.Errorf("repo_remove 后仓库应不存在")
	}
	// 删除不存在的仓库应报错。
	if _, isErr := callMCPTool(t, cs, "repo_remove", map[string]any{"id": repoID, "confirm": true}); !isErr {
		t.Errorf("删除不存在的仓库应报错")
	}
}

func TestMCPAuthTokensAndScope(t *testing.T) {
	st := newTestStore(t)
	mon := monitor.New(st, discardLogger())
	s := NewServer(st, mon, discardLogger())
	s.SetAuthTokens("read-token", "write-token")

	req := func(method, path, token, body string) *httptest.ResponseRecorder {
		var rdr *strings.Reader
		if body == "" {
			rdr = strings.NewReader("")
		} else {
			rdr = strings.NewReader(body)
		}
		r := httptest.NewRequest(method, path, rdr)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		return rec
	}
	toolsList := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	// 探活与公开资源不受鉴权影响。
	if code := req(http.MethodGet, "/api/health", "", "").Code; code != http.StatusOK {
		t.Errorf("/api/health 应 200，实际 %d", code)
	}
	if code := req(http.MethodGet, "/healthz", "", "").Code; code != http.StatusOK {
		t.Errorf("/healthz 应 200，实际 %d", code)
	}
	if code := req(http.MethodGet, "/feed", "", "").Code; code != http.StatusOK {
		t.Errorf("/feed 应保持开放，实际 %d", code)
	}

	// /api/* 读接口：无令牌 401，只读令牌 200；写接口只读令牌 403，读写令牌通过。
	if code := req(http.MethodGet, "/api/repos", "", "").Code; code != http.StatusUnauthorized {
		t.Errorf("无令牌 GET /api/repos 应 401，实际 %d", code)
	}
	if code := req(http.MethodGet, "/api/repos", "read-token", "").Code; code != http.StatusOK {
		t.Errorf("只读令牌 GET /api/repos 应 200，实际 %d", code)
	}
	if code := req(http.MethodPost, "/api/repos", "read-token", `{"full_name":"a/b"}`).Code; code != http.StatusForbidden {
		t.Errorf("只读令牌 POST /api/repos 应 403，实际 %d", code)
	}
	if code := req(http.MethodPost, "/api/repos", "write-token", `{"full_name":"bad"}`).Code; code != http.StatusBadRequest {
		t.Errorf("读写令牌 POST /api/repos 应通过鉴权并因参数非法返回 400，实际 %d", code)
	}

	// /mcp：无令牌 401；只读令牌可用 tools/list 但只看到只读工具；读写令牌可见写工具。
	if code := req(http.MethodPost, "/mcp", "", toolsList).Code; code != http.StatusUnauthorized {
		t.Errorf("无令牌 POST /mcp 应 401，实际 %d", code)
	}
	readRes := req(http.MethodPost, "/mcp", "read-token", toolsList)
	if readRes.Code != http.StatusOK || !strings.Contains(readRes.Body.String(), "repos_list") {
		t.Fatalf("只读令牌 /mcp tools/list 应 200: code=%d body=%s", readRes.Code, readRes.Body.String())
	}
	if strings.Contains(readRes.Body.String(), "repo_add") {
		t.Errorf("只读令牌不应看到写工具: %s", readRes.Body.String())
	}
	writeRes := req(http.MethodPost, "/mcp", "write-token", toolsList)
	if writeRes.Code != http.StatusOK || !strings.Contains(writeRes.Body.String(), "repo_add") {
		t.Fatalf("读写令牌 /mcp tools/list 应包含写工具: code=%d body=%s", writeRes.Code, writeRes.Body.String())
	}

	// 单令牌模式：writeToken 为空时 token 同时覆盖读写。
	s2 := NewServer(st, mon, discardLogger())
	s2.SetAuthTokens("solo-token", "")
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(toolsList))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("X-Auth-Token", "solo-token")
	rec := httptest.NewRecorder()
	s2.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "repo_add") {
		t.Errorf("单令牌模式 /mcp 应可用全部工具: code=%d", rec.Code)
	}
	// 单令牌模式写接口：token 即写令牌。
	req2 := httptest.NewRequest(http.MethodPost, "/api/repos", strings.NewReader(`{"full_name":"bad"}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Authorization", "Bearer solo-token")
	rec2 := httptest.NewRecorder()
	s2.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusBadRequest {
		t.Errorf("单令牌模式写接口应通过鉴权，实际 %d", rec2.Code)
	}
}

func TestMCPResultJSONRoundTrip(t *testing.T) {
	// 确保工具输出始终是合法 JSON，便于客户端解析。
	s := &Server{logger: discardLogger()}
	_, out, _ := s.mcpResult(map[string]any{"ok": true}, nil)
	var m map[string]any
	if err := json.Unmarshal([]byte(out.Text), &m); err != nil || m["ok"] != true {
		t.Fatalf("mcpResult 输出不是合法 JSON: %v %s", err, out.Text)
	}
}
