package middleware

import (
	"time"

	"github.com/gin-gonic/gin"

	"github.com/great-magician-01/bard/internal/logger"
)

type statusWriter struct {
	gin.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	return w.ResponseWriter.Write(b)
}

// Logging records method, path (without query), status, duration and client IP.
// It never logs request or response bodies.
func Logging(log *logger.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: c.Writer}
		c.Writer = sw
		c.Next()
		status := sw.status
		if status == 0 {
			status = 200
		}
		log.Info("http request",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
			"ip", c.ClientIP(),
		)
	}
}
