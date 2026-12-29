package web

import (
	"context"
	"encoding/json"

	"github.com/Felix2yu/chaxin/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerMCPResources 暴露两个只读资源：受监控仓库的最新版本清单与失败通知列表。
func (s *Server) registerMCPResources(srv *sdkmcp.Server) {
	srv.AddResource(&sdkmcp.Resource{
		URI:         "chaxin://repos/monitored",
		Name:        "repos_monitored",
		Title:       "受监控仓库清单",
		Description: "所有开启监控的仓库及其最新版本缓存（版本、链接、发布时间、更新日志）",
		MIMEType:    "application/json",
	}, func(_ context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
		repos, err := s.store.ListMonitoredRepos()
		if err != nil {
			return nil, err
		}
		return mcpJSONResource(req.Params.URI, map[string]any{"items": repos, "total": len(repos)})
	})

	srv.AddResource(&sdkmcp.Resource{
		URI:         "chaxin://notifications/failed",
		Name:        "notifications_failed",
		Title:       "失败的通知记录",
		Description: "发送失败的通知记录（最近 100 条），含失败原因与仓库/版本信息",
		MIMEType:    "application/json",
	}, func(_ context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
		items, err := s.store.ListNotifications(store.NotificationFilter{Status: "failed", Limit: 100})
		if err != nil {
			return nil, err
		}
		return mcpJSONResource(req.Params.URI, map[string]any{"items": items, "total": len(items)})
	})
}

func mcpJSONResource(uri string, v any) (*sdkmcp.ReadResourceResult, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return &sdkmcp.ReadResourceResult{
		Contents: []*sdkmcp.ResourceContents{{
			URI: uri, MIMEType: "application/json", Text: string(b),
		}},
	}, nil
}
