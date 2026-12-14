package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"APP_HOST", "APP_PORT", "APP_ENV", "WEB_DIST", "UPLOAD_DIR", "LOG_DIR", "LOG_LEVEL",
		"DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD", "DB_SCHEMA", "DB_SSLMODE", "DB_MAX_CONNS",
		"APP_SECRET", "SESSION_TTL", "COOKIE_SECURE", "TRUSTED_PROXIES", "TZ", "AI_WORKERS", "AI_DEBOUNCE",
		"AI_MAX_ATTEMPTS", "AI_TIMEOUT"} {
		t.Setenv(k, "")
	}
}

func writeEnv(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadFileValid(t *testing.T) {
	clearEnv(t)
	secret := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	path := writeEnv(t, "DB_NAME=dev_db\nDB_USER=dev_db\nDB_SCHEMA=bard_dev\nAPP_SECRET="+secret+"\nAPP_PORT=16892\nAI_DEBOUNCE=20\n")
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DB.Schema != "bard_dev" || cfg.Port != "16892" || cfg.AIDebounce.Seconds() != 20 || len(cfg.AppSecret) != 32 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.SessionTTL.Hours() != 168 || cfg.AIWorkers != 2 || cfg.LogLevel != "info" {
		t.Fatalf("defaults wrong: %+v", cfg)
	}
	t.Setenv("DB_SCHEMA", "override_schema")
	cfg2, err := LoadFile(path)
	if err != nil || cfg2.DB.Schema != "override_schema" {
		t.Fatalf("environment must override file: %+v %v", cfg2, err)
	}
}

func TestLoadFileRejectsBadConfig(t *testing.T) {
	clearEnv(t)
	secret := base64.StdEncoding.EncodeToString([]byte("short"))
	cases := []string{
		"DB_NAME=db\nDB_USER=u\n",
		"DB_NAME=db\nDB_USER=u\nDB_SCHEMA=Bad-Schema\nAPP_SECRET=" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
		"DB_NAME=db\nDB_USER=u\nAPP_SECRET=" + secret,
		"DB_NAME=db\nDB_USER=u\nAI_WORKERS=0\nAPP_SECRET=" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
	}
	for i, c := range cases {
		path := writeEnv(t, c+"\n")
		if _, err := LoadFile(path); err == nil {
			t.Errorf("case %d should fail", i)
		} else if !strings.Contains(err.Error(), "config:") {
			t.Errorf("case %d error = %v", i, err)
		}
	}
}
