package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

const (
	// CSRFHeader and CSRFValue are required on every non-GET API request.
	CSRFHeader = "X-Requested-With"
	CSRFValue  = "bard"
)

// RequireClientHeader rejects unsafe requests that lack the custom header.
// Combined with SameSite=Lax cookies this blocks cross-site form posts.
func RequireClientHeader() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}
		if c.GetHeader(CSRFHeader) != CSRFValue {
			abortJSON(c, http.StatusForbidden, "csrf_failed", "请求缺少校验头")
			return
		}
		c.Next()
	}
}
