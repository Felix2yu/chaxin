package web

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerMCPPrompts 提供两个工作流提示词：最近发布汇总与新增仓库监控。
func (s *Server) registerMCPPrompts(srv *sdkmcp.Server) {
	srv.AddPrompt(&sdkmcp.Prompt{
		Name:        "whats_new",
		Title:       "最近发布汇总",
		Description: "汇总近期被监控仓库发布的版本与更新日志摘要",
		Arguments: []*sdkmcp.PromptArgument{
			{Name: "days", Description: "回看天数，默认 7 天", Required: false},
		},
	}, func(_ context.Context, req *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
		days := 7
		if v := strings.TrimSpace(req.Params.Arguments["days"]); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("days 需为正整数")
			}
			days = n
		}
		return mcpPromptResult("最近发布汇总", fmt.Sprintf(
			"请汇总我监控的仓库在最近 %d 天内的版本发布：\n"+
				"1. 调用 releases_latest（必要时把 limit 调大）拿到被监控仓库的最新版本、链接、发布时间与更新日志；\n"+
				"2. 只保留 latest_release_at 在最近 %d 天内的条目；若需要看失败的通知可读取资源 chaxin://notifications/failed；\n"+
				"3. 按仓库分组，每条给出一句话要点（更新日志太长时先读摘要，必要时调用 translate_text 翻译成中文）。\n"+
				"只陈述数据里有的内容，不要编造版本号或功能。", days, days))
	})

	srv.AddPrompt(&sdkmcp.Prompt{
		Name:        "add_release_watch",
		Title:       "新增仓库监控",
		Description: "为指定 owner/repo 建立正式版监控：检查是否已存在、添加并开启监控",
		Arguments: []*sdkmcp.PromptArgument{
			{Name: "repo", Description: "仓库全名，格式 owner/repo", Required: true},
		},
	}, func(_ context.Context, req *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
		repo := strings.TrimSpace(req.Params.Arguments["repo"])
		if repo == "" || !strings.Contains(repo, "/") {
			return nil, fmt.Errorf("repo 需为 owner/repo 格式")
		}
		return mcpPromptResult("新增仓库监控", fmt.Sprintf(
			"请为 %s 建立正式版发布监控：\n"+
				"1. 先调用 repos_list（query=%s）确认该仓库是否已在列表中；\n"+
				"2. 如不存在：先调用 repo_add 但不带 confirm，把预览与影响说明给用户确认后再带 confirm=true 添加；\n"+
				"3. 添加后调用 repo_update 开启 monitored（同样先预览、经用户确认后带 confirm=true）；\n"+
				"4. 如需限制忽略版本，可用 repo_update 设置 ignore_pattern 正则。\n"+
				"注意：添加与开启监控需要服务端配置了 GitHub Token；若 settings_get 显示 github_token_set=false，请先提示用户到设置页配置。", repo, repo))
	})
}

func mcpPromptResult(desc, text string) (*sdkmcp.GetPromptResult, error) {
	return &sdkmcp.GetPromptResult{
		Description: desc,
		Messages: []*sdkmcp.PromptMessage{{
			Role:    "user",
			Content: &sdkmcp.TextContent{Text: text},
		}},
	}, nil
}
