package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestStreamContextCancelsWithBase(t *testing.T) {
	gin.SetMode(gin.TestMode)
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	started := make(chan struct{})
	done := make(chan error, 1)
	r := gin.New()
	r.Use(StreamContext(base))
	r.GET("/stream", func(c *gin.Context) {
		close(started)
		<-c.Request.Context().Done()
		done <- c.Request.Context().Err()
		c.Status(http.StatusOK)
	})

	go r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/stream", nil))
	<-started
	cancelBase()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("request context error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceling the stream context must cancel the request context")
	}
}

func TestStreamContextKeepsOrdinaryRequestContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(StreamContext(context.Background()))
	var ctxErr error
	r.GET("/stream", func(c *gin.Context) {
		ctxErr = c.Request.Context().Err()
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if w.Code != http.StatusOK || ctxErr != nil {
		t.Fatalf("code = %d context error = %v, a live base must not cancel", w.Code, ctxErr)
	}
}

func TestStreamContextNilBasePassesThrough(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(StreamContext(nil))
	reached := false
	r.GET("/stream", func(c *gin.Context) {
		reached = true
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if !reached || w.Code != http.StatusOK {
		t.Fatalf("nil base must pass through, code = %d", w.Code)
	}
}
