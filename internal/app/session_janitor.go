package app

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/logger"
)

// runSessionJanitor periodically deletes expired or long-revoked sessions.
func runSessionJanitor(ctx context.Context, pool *pgxpool.Pool, log *logger.Logger) {
	clean := func() {
		bg, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := pool.Exec(bg, `DELETE FROM sessions
			WHERE expires_at < now() - interval '1 day'
			   OR (revoked_at IS NOT NULL AND revoked_at < now() - interval '1 day')`); err != nil {
			log.Warn("session cleanup failed", "error", err)
		}
	}
	clean()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			clean()
		}
	}
}
