package web

import (
	"context"
	"encoding/json"
	"net/http"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// 本文件是察新的 MCP 服务装配：把仓库监控、通知记录、翻译与设置查询暴露为
// MCP 工具/资源/提示词。实现直接复用 Server 的 store / monitor / githubx / notifier
// / translate 能力，与 REST 接口同口径，不在 MCP 层另开数据通道。

// Result 是工具的文本输出。
type Result struct {
	Text string `json:"text"`
}

// newMCPServer 构造 MCP 服务。write=false 时只注册只读工具，供只读令牌使用。
func newMCPServer(s *Server, write bool) *sdkmcp.Server {
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "chaxin", Version: "1.0.0"}, nil)
	s.registerMCPTools(srv, write)
	s.registerMCPResources(srv)
	s.registerMCPPrompts(srv)
	return srv
}

// mcpHTTPHandler 以 Streamable HTTP 暴露 MCP，按请求令牌选用只读或读写实例。
// 无状态 + JSON 响应：不保存会话，重启不掉线；纯 application/json 避免
// 反向代理对 SSE 的缓冲问题。
func (s *Server) mcpHTTPHandler() http.Handler {
	return sdkmcp.NewStreamableHTTPHandler(
		func(r *http.Request) *sdkmcp.Server { return s.mcpServerFor(r) },
		&sdkmcp.StreamableHTTPOptions{
			Stateless:                  true,
			JSONResponse:               true,
			DisableLocalhostProtection: true,
		},
	)
}

func addMCPTool[In any](s *Server, srv *sdkmcp.Server, tool *sdkmcp.Tool, fn func(context.Context, In) (any, error)) {
	sdkmcp.AddTool(srv, tool, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in In) (*sdkmcp.CallToolResult, Result, error) {
		v, err := fn(ctx, in)
		return s.mcpResult(v, err)
	})
}

// mcpResult 把领域层返回值编码为 JSON 文本；错误折叠为 IsError 结果，
// 让模型能读到失败原因并自我纠正，而不是只拿到协议层报错。
func (s *Server) mcpResult(v any, err error) (*sdkmcp.CallToolResult, Result, error) {
	if err != nil {
		msg := err.Error()
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "操作失败: " + msg}},
			IsError: true,
		}, Result{Text: msg}, nil
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		msg := "序列化结果失败: " + err.Error()
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: msg}},
			IsError: true,
		}, Result{Text: msg}, nil
	}
	text := string(b)
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: text}},
	}, Result{Text: text}, nil
}

// dryRun 返回未执行的预览结果。
func dryRun(msg string, preview map[string]any) map[string]any {
	out := map[string]any{"dryRun": true, "message": msg}
	for k, v := range preview {
		out[k] = v
	}
	return out
}
