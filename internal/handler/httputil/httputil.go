// Package httputil contains shared HTTP transport helpers.
package httputil

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/logger"
)

// Fail writes the unified error envelope.
func Fail(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"error": gin.H{"code": code, "message": message}})
}

// Error maps service and store errors to the unified envelope. Unexpected
// errors are logged and hidden from the client.
func Error(c *gin.Context, log *logger.Logger, err error) {
	var apiErr *entity.APIError
	if errors.As(err, &apiErr) {
		Fail(c, apiErr.Status, apiErr.Code, apiErr.Message)
		return
	}
	switch {
	case errors.Is(err, entity.ErrNotFound):
		Fail(c, http.StatusNotFound, "not_found", "资源不存在")
	case errors.Is(err, entity.ErrForbidden):
		Fail(c, http.StatusForbidden, "forbidden", "无权限访问")
	case errors.Is(err, entity.ErrUnauthorized):
		Fail(c, http.StatusUnauthorized, "unauthorized", "请先登录")
	case errors.Is(err, entity.ErrConflict):
		Fail(c, http.StatusConflict, "conflict", "资源状态冲突")
	default:
		if log != nil {
			log.Error("request failed", "error", err, "path", c.Request.URL.Path)
		}
		Fail(c, http.StatusInternalServerError, "internal_error", "服务器内部错误")
	}
}

// BindJSON decodes the request body or writes a 400/413 response.
func BindJSON(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			Fail(c, http.StatusRequestEntityTooLarge, "payload_too_large", "请求内容过大")
			return false
		}
		Fail(c, http.StatusBadRequest, "invalid_request", "请求格式不正确")
		return false
	}
	return true
}

// PathUUID parses a UUID path parameter.
func PathUUID(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		Fail(c, http.StatusBadRequest, "invalid_id", "无效的资源 ID")
		return uuid.Nil, false
	}
	return id, true
}

// QueryInt parses an optional integer query parameter within [min, max].
func QueryInt(c *gin.Context, name string, fallback, min, max int) int {
	raw := c.Query(name)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return fallback
	}
	return n
}
