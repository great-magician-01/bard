package system

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/great-magician-01/bard/internal/handler/httputil"
	"github.com/great-magician-01/bard/web"
)

var staticTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".ttf":   "font/ttf",
	".map":   "application/json",
}

func contentTypeFor(name string) string {
	if ct, ok := staticTypes[strings.ToLower(path.Ext(name))]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// NoRoute serves the embedded (or dev-tag disk) SPA for non-API GET requests.
func (h *Handler) NoRoute(c *gin.Context) {
	requestPath := c.Request.URL.Path
	if requestPath == "/api" || strings.HasPrefix(requestPath, "/api/") {
		httputil.Fail(c, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		httputil.Fail(c, http.StatusNotFound, "not_found", "页面不存在")
		return
	}
	if strings.ContainsAny(requestPath, "\\\x00") {
		httputil.Fail(c, http.StatusNotFound, "not_found", "页面不存在")
		return
	}
	for _, seg := range strings.Split(requestPath, "/") {
		if seg == ".." {
			httputil.Fail(c, http.StatusNotFound, "not_found", "页面不存在")
			return
		}
	}
	dist, ok := web.Dist(h.cfg.WebDist)
	if !ok {
		httputil.Fail(c, http.StatusNotFound, "not_found", "前端资源未构建，请先在 web/ 执行 npm run build")
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+requestPath), "/")
	if clean == "" || clean == "." {
		clean = "index.html"
	}
	if serveDistFile(c, dist, clean) {
		return
	}
	if strings.HasPrefix(clean, "assets/") || path.Ext(clean) != "" {
		httputil.Fail(c, http.StatusNotFound, "not_found", "页面不存在")
		return
	}
	if !serveDistFile(c, dist, "index.html") {
		httputil.Fail(c, http.StatusNotFound, "not_found", "页面不存在")
	}
}

func serveDistFile(c *gin.Context, dist fs.FS, name string) bool {
	data, err := fs.ReadFile(dist, name)
	if err != nil {
		return false
	}
	c.Header("X-Content-Type-Options", "nosniff")
	switch {
	case name == "index.html":
		c.Header("Cache-Control", "no-cache")
	case strings.HasPrefix(name, "assets/"):
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	default:
		c.Header("Cache-Control", "public, max-age=3600")
	}
	c.Data(http.StatusOK, contentTypeFor(name), data)
	return true
}
