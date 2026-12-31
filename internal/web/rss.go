package web

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Felix2yu/chaxin/internal/textutil"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/parser"
)

// rssItem 单条发布条目。
type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
	Description string `xml:"description"`
}

// rssChannel RSS 2.0 频道。
type rssChannel struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Channel channel  `xml:"channel"`
}

type channel struct {
	Title         string    `xml:"title"`
	Link          string    `xml:"link"`
	Description   string    `xml:"description"`
	LastBuildDate string    `xml:"lastBuildDate"`
	Items         []rssItem `xml:"item"`
}

// feedBodyRunes 是 RSS 列表查询从数据库读取的正文上限。比 feedDescription 的
// 1000 字符截断阈值多 1（用于判定是否发生截断），并预留空白余量避免前导空白误判。
const (
	feedDescMaxRunes = 1000
	feedBodyRunes    = 4096
)

// handleFeed 输出聚合所有被监控仓库最新版本的 RSS 订阅源。
func (s *Server) handleFeed(w http.ResponseWriter, r *http.Request) {
	// 只查被监控且已有最新版本的仓库，并在 SQL 侧截断正文，避免读取全量 Release Notes。
	repos, err := s.store.ListFeedRepos(feedBodyRunes)
	if err != nil {
		writeInternalErr(w, err)
		return
	}

	items := make([]rssItem, 0, len(repos))
	for _, repo := range repos {
		if !repo.Monitored || repo.LatestTag == "" {
			continue
		}
		title := fmt.Sprintf("%s 发布 %s", repo.FullName, repo.LatestTag)
		link := repo.LatestReleaseURL
		if link == "" {
			link = repo.HTMLURL
		}
		desc := repo.LatestReleaseBody
		if desc == "" {
			desc = repo.Description
		}
		item := rssItem{
			Title:       title,
			Link:        link,
			GUID:        fmt.Sprintf("%s@%s", repo.FullName, repo.LatestTag),
			Description: feedDescription(desc),
		}
		if !repo.LatestReleaseAt.IsZero() {
			item.PubDate = repo.LatestReleaseAt.UTC().Format(time.RFC1123Z)
		}
		items = append(items, item)
	}

	// 按发布时间倒序
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].PubDate > items[j].PubDate
	})

	// 自引用地址（供阅读器补全订阅）
	base := feedBaseURL(r)

	out := rssChannel{
		Version: "2.0",
		Channel: channel{
			Title:         "察新 · GitHub Release 监控",
			Link:          base,
			Description:   "聚合所有被监控仓库的最新版本发布",
			LastBuildDate: time.Now().UTC().Format(time.RFC1123Z),
			Items:         items,
		},
	}

	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(out)
}

// feedBaseURL 从请求推导站点根地址。
func feedBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.HasPrefix(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost:8080"
	}
	return scheme + "://" + host
}

// md 用于将更新日志 markdown 渲染为 HTML（RSS description 使用）。
var md = goldmark.New(goldmark.WithParserOptions(
	parser.WithAutoHeadingID(),
))

// dangerousAttrRe 匹配指向危险协议的 href/src 属性，渲染后移除，防止 XSS。
var dangerousAttrRe = regexp.MustCompile(`(?i)\s+(?:href|src)="\s*(?:javascript|vbscript|data):[^"]*"`)

// renderMarkdown 将 markdown 渲染为 HTML；空文本返回空，危险链接属性被移除。
func renderMarkdown(body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	var buf bytes.Buffer
	if err := md.Convert([]byte(body), &buf); err != nil {
		return body
	}
	return dangerousAttrRe.ReplaceAllString(buf.String(), "")
}

// feedDescription 截断更新日志并渲染为 HTML 作为 RSS 描述，避免超长条目。
func feedDescription(body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return "暂无更新日志"
	}
	if cut, truncated := textutil.TruncateRunesAtLine(body, feedDescMaxRunes); truncated {
		body = cut + "\n\n…（更新日志过长已截断，完整内容见链接）"
	}
	var buf bytes.Buffer
	if err := md.Convert([]byte(body), &buf); err != nil {
		return body
	}
	return buf.String()
}
