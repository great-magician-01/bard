// Command bard is the companion CLI: migrate, admin reset-password, eval.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/great-magician-01/bard/internal/ai"
	"github.com/great-magician-01/bard/internal/config"
	"github.com/great-magician-01/bard/internal/db"
	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/service/auth"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	timeout := 60 * time.Second
	if os.Args[1] == "eval" {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var err error
	switch os.Args[1] {
	case "migrate":
		err = runMigrate(ctx)
	case "admin":
		if len(os.Args) < 3 || os.Args[2] != "reset-password" {
			usage()
			os.Exit(2)
		}
		username := "admin"
		if len(os.Args) >= 4 {
			username = os.Args[3]
		}
		err = runResetPassword(ctx, username)
	case "eval":
		err = runEval(ctx, os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bard:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage:")
	fmt.Fprintln(os.Stderr, "  bard migrate")
	fmt.Fprintln(os.Stderr, "  bard admin reset-password [username]")
	fmt.Fprintln(os.Stderr, "  bard eval extract [cases-dir] [--profile name]")
}

func openDB(ctx context.Context) (*db.DB, config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, cfg, err
	}
	database, err := db.Open(ctx, cfg)
	if err != nil {
		return nil, cfg, err
	}
	return database, cfg, nil
}

func runMigrate(ctx context.Context) error {
	database, cfg, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer database.Close()
	counts, err := database.Counts(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("migrations applied in schema %s (users=%d projects=%d documents=%d)\n",
		cfg.DB.Schema, counts.Users, counts.Projects, counts.Documents)
	return nil
}

func runResetPassword(ctx context.Context, username string) error {
	database, _, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer database.Close()
	pool := database.Pool()
	var id string
	err = pool.QueryRow(ctx, `SELECT id::text FROM users WHERE lower(username) = lower($1)`, username).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("user %q not found", username)
	}
	if err != nil {
		return err
	}
	password, err := entity.GeneratePassword(24)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2, must_change_password = true, updated_at = now() WHERE id = $1::uuid`, id, hash); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1::uuid AND revoked_at IS NULL`, id); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Printf("\n============================================================\n")
	fmt.Printf("bard: 已重置账号 %s 的密码\n", username)
	fmt.Printf("  新密码: %s\n", password)
	fmt.Printf("此密码只显示这一次，登录后需要立即修改。\n")
	fmt.Printf("============================================================\n\n")
	return nil
}

func runEval(ctx context.Context, args []string) error {
	if len(args) < 1 || args[0] != "extract" {
		usage()
		return fmt.Errorf("unknown eval task")
	}
	dir := "internal/ai/testdata/extract"
	profileName := ""
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "--profile" || a == "-p":
			if i+1 >= len(rest) {
				return fmt.Errorf("%s 需要一个模型档案名称", a)
			}
			profileName = rest[i+1]
			i++
		case strings.HasPrefix(a, "--profile="):
			profileName = strings.TrimPrefix(a, "--profile=")
		default:
			dir = a
		}
	}
	database, cfg, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer database.Close()
	svc := ai.New(database.Pool(), nil, nil, nil, nil, cfg.AppSecret, cfg.AITimeout, nil)
	profile, apiKey, err := svc.ResolveEvalProfile(ctx, profileName)
	if err != nil {
		return err
	}
	return ai.RunExtractEval(ctx, ai.NewOpenAIClient(), profile, apiKey, dir, cfg.AITimeout, os.Stdout)
}
