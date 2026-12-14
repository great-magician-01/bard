package app

import (
	"context"
	"fmt"
	"io"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/service/auth"
)

// ensureInitialAdmin creates admin with a random password when no
// administrator exists. The raw password is printed to stdout exactly once.
func ensureInitialAdmin(ctx context.Context, authSvc *auth.Service, out io.Writer) error {
	exists, err := authSvc.AdminExists(ctx)
	if err != nil {
		return fmt.Errorf("app: check administrator: %w", err)
	}
	if exists {
		return nil
	}
	password, err := entity.GeneratePassword(24)
	if err != nil {
		return fmt.Errorf("app: generate admin password: %w", err)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("app: hash admin password: %w", err)
	}
	username, displayName := auth.BootstrapAdmin()
	_, created, err := authSvc.CreateInitialAdmin(ctx, username, displayName, hash)
	if err != nil {
		return fmt.Errorf("app: create initial administrator: %w", err)
	}
	if !created {
		return nil
	}
	fmt.Fprintf(out, "\n============================================================\n")
	fmt.Fprintf(out, "bard: 已创建初始管理员账号\n")
	fmt.Fprintf(out, "  用户名: %s\n", username)
	fmt.Fprintf(out, "  密码:   %s\n", password)
	fmt.Fprintf(out, "此密码只显示这一次，请立即登录并修改。\n")
	fmt.Fprintf(out, "============================================================\n\n")
	return nil
}
