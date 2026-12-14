// Package system serves health, metadata, uploads and static SPA files.
package system

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/config"
	"github.com/great-magician-01/bard/internal/editor"
	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/handler/httputil"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/middleware"
)

// Pinger is satisfied by *db.DB.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Handler serves non-domain endpoints.
type Handler struct {
	pinger Pinger
	pool   *pgxpool.Pool
	cfg    config.Config
	log    *logger.Logger
}

// New builds the system handler.
func New(pinger Pinger, pool *pgxpool.Pool, cfg config.Config, log *logger.Logger) *Handler {
	return &Handler{pinger: pinger, pool: pool, cfg: cfg, log: log}
}

func (h *Handler) Health(c *gin.Context) {
	if h.pinger != nil {
		if err := h.pinger.Ping(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (h *Handler) Meta(c *gin.Context) {
	novel, _ := entity.SpecFor(entity.ProjectNovel)
	game, _ := entity.SpecFor(entity.ProjectGame)
	c.JSON(http.StatusOK, gin.H{
		"project_kinds": []entity.KindSpec{novel, game},
		"purposes":      entity.Purposes,
	})
}

const maxUploadBytes = 5 << 20

var uploadNamePattern = regexp.MustCompile("^[a-f0-9]{32}\\.(png|jpg|webp|gif)$")

var extByMime = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/webp": ".webp",
	"image/gif":  ".gif",
}

func (h *Handler) ownProject(c *gin.Context, projectID uuid.UUID) bool {
	user := middleware.MustUser(c)
	var exists bool
	if err := h.pool.QueryRow(c.Request.Context(),
		"SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL)",
		projectID, user.ID).Scan(&exists); err != nil {
		httputil.Error(c, h.log, err)
		return false
	}
	if !exists {
		httputil.Fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return false
	}
	return true
}

// Upload stores one reference image under UPLOAD_DIR/<project>/.
func (h *Handler) Upload(c *gin.Context) {
	projectID, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	if !h.ownProject(c, projectID) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadBytes+(1<<20))
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		httputil.Fail(c, http.StatusBadRequest, "invalid_file", "请上传图片文件（不超过 5MB）")
		return
	}
	defer file.Close()
	if header.Size > maxUploadBytes {
		httputil.Fail(c, http.StatusRequestEntityTooLarge, "payload_too_large", "图片不能超过 5MB")
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
	if err != nil || len(data) > maxUploadBytes {
		httputil.Fail(c, http.StatusRequestEntityTooLarge, "payload_too_large", "图片不能超过 5MB")
		return
	}
	ext, allowed := extByMime[http.DetectContentType(data)]
	if !allowed {
		httputil.Fail(c, http.StatusBadRequest, "invalid_file", "只支持 PNG、JPEG、WebP、GIF 图片")
		return
	}
	dir := filepath.Join(h.cfg.UploadDir, projectID.String())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	name := editor.RandomToken(16) + ext
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"url": fmt.Sprintf("/api/v1/uploads/%s/%s", projectID.String(), name), "name": name})
}

// ServeUpload serves an uploaded image to the owning user.
func (h *Handler) ServeUpload(c *gin.Context) {
	projectID, ok := httputil.PathUUID(c, "project_id")
	if !ok {
		return
	}
	if !h.ownProject(c, projectID) {
		return
	}
	name := c.Param("name")
	if !uploadNamePattern.MatchString(name) {
		httputil.Fail(c, http.StatusNotFound, "not_found", "文件不存在")
		return
	}
	path := filepath.Join(h.cfg.UploadDir, projectID.String(), name)
	data, err := os.ReadFile(path)
	if err != nil {
		httputil.Fail(c, http.StatusNotFound, "not_found", "文件不存在")
		return
	}
	ctype := mime.TypeByExtension(filepath.Ext(name))
	if ctype == "" {
		ctype = http.DetectContentType(data)
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, max-age=3600")
	c.Data(http.StatusOK, ctype, data)
}

var _ = strings.TrimSpace
