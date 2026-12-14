package middleware

import (
	"context"

	"github.com/gin-gonic/gin"
)

// StreamContext derives the request context of a long-lived streaming endpoint
// (SSE) from the server-wide stream context. Canceling that context during
// shutdown unblocks the stream handler so http.Server.Shutdown can drain, while
// ordinary requests keep their plain request context and are drained by
// Shutdown instead of being aborted mid-write.
func StreamContext(base context.Context) gin.HandlerFunc {
	return func(c *gin.Context) {
		if base == nil {
			c.Next()
			return
		}
		ctx, cancel := context.WithCancel(c.Request.Context())
		stop := context.AfterFunc(base, cancel)
		defer func() {
			stop()
			cancel()
		}()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
