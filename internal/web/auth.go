package web

import (
	"crypto/subtle"
	"net/http"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// bearerToken 依次从 X-Auth-Token、Authorization: Bearer 与查询参数 ?token= 取令牌。
// 最后一路是给 <a href> 下载与 RSS/脚本拼接使用的兜底。
func bearerToken(r *http.Request) string {
	if v := r.Header.Get("X-Auth-Token"); v != "" {
		return v
	}
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		return strings.TrimSpace(h[len(prefix):])
	}
	return r.URL.Query().Get("token")
}

func subtleCompare(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// authorize 判断请求是否放行。受保护范围是 /api/*（/api/health 除外）与 /mcp；
// /healthz、/feed、/rss、静态资源与前端页面保持开放。
//
// 规则：
//   - 两个令牌都未配置：不鉴权；
//   - 写方法（非 GET/HEAD/OPTIONS）的 /api/*：要求 writeToken，未配置时沿用 token；
//     仅持只读 token 时返回 403，缺令牌或令牌错误返回 401；
//   - 其余（读 /api/* 与 /mcp 的 HTTP 层）：token 或 writeToken 任一命中即可，
//     /mcp 的写工具权限由选用的 MCP 服务实例在工具级控制（见 mcpServerFor）。
func (s *Server) authorize(r *http.Request) (bool, int, string) {
	if s.token == "" && s.writeToken == "" {
		return true, 0, ""
	}
	path := r.URL.Path
	protected := path == "/mcp" || (strings.HasPrefix(path, "/api/") && path != "/api/health")
	if !protected {
		return true, 0, ""
	}
	tok := bearerToken(r)
	isWrite := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
	if path != "/mcp" && isWrite {
		want := s.writeToken
		if want == "" {
			want = s.token
		}
		if want != "" && subtleCompare(tok, want) {
			return true, 0, ""
		}
		if s.writeToken != "" && s.token != "" && subtleCompare(tok, s.token) {
			return false, http.StatusForbidden, "写操作需要读写令牌"
		}
		return false, http.StatusUnauthorized, "缺少或无效的访问令牌"
	}
	if (s.token != "" && subtleCompare(tok, s.token)) ||
		(s.writeToken != "" && subtleCompare(tok, s.writeToken)) {
		return true, 0, ""
	}
	return false, http.StatusUnauthorized, "缺少或无效的访问令牌"
}

// mcpServerFor 按请求所持令牌选择 MCP 服务实例：配置了双令牌时，只读令牌只能
// 看到只读工具，读写令牌才拿到全部工具。单令牌或无令牌模式统一用完整实例。
func (s *Server) mcpServerFor(r *http.Request) *sdkmcp.Server {
	if s.token != "" && s.writeToken != "" && !subtleCompare(bearerToken(r), s.writeToken) {
		return s.mcpReadOnly
	}
	return s.mcpFull
}
