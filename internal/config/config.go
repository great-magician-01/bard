package config

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "time/tzdata"
)

var (
	schemaPattern = regexp.MustCompile("^[a-z_][a-z0-9_]*$")
	envPattern    = regexp.MustCompile("^(dev|prod)$")
)

// DB holds PostgreSQL connection settings.
type DB struct {
	Host     string
	Port     string
	Name     string
	User     string
	Password string
	Schema   string
	SSLMode  string
}

// Config is the runtime configuration of the bard server.
type Config struct {
	Host           string
	Port           string
	Env            string
	WebDist        string
	UploadDir      string
	LogDir         string
	LogLevel       string
	DB             DB
	DBMaxConns     int32
	AppSecret      []byte
	SessionTTL     time.Duration
	CookieSecure   bool
	TrustedProxies []string
	Location       *time.Location
	AIWorkers      int
	AIDebounce     time.Duration
	AIMaxAttempts  int
	AITimeout      time.Duration
}

// Load reads the repository .env file (if present) and lets real environment
// variables take precedence over its values.
func Load() (Config, error) {
	return LoadFile(".env")
}

// LoadFile reads an explicit env file. Tests use it to load repository
// configuration independently of the package working directory.
func LoadFile(path string) (Config, error) {
	file, err := parseEnvFile(path)
	if err != nil {
		return Config{}, err
	}
	return build(file, os.LookupEnv)
}

func build(file map[string]string, lookup func(string) (string, bool)) (Config, error) {
	get := func(key, fallback string) string {
		if v, ok := lookup(key); ok {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
		if v := strings.TrimSpace(file[key]); v != "" {
			return v
		}
		return fallback
	}

	schema := get("DB_SCHEMA", "public")
	if !schemaPattern.MatchString(schema) {
		return Config{}, fmt.Errorf("config: DB_SCHEMA must match [a-z_][a-z0-9_]*")
	}
	env := get("APP_ENV", "dev")
	if !envPattern.MatchString(env) {
		return Config{}, fmt.Errorf("config: APP_ENV must be dev or prod")
	}
	port := get("APP_PORT", "16892")
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return Config{}, fmt.Errorf("config: APP_PORT must be a port number")
	}
	maxConns, err := strconv.Atoi(get("DB_MAX_CONNS", "10"))
	if err != nil || maxConns < 1 || maxConns > 200 {
		return Config{}, fmt.Errorf("config: DB_MAX_CONNS must be an integer between 1 and 200")
	}
	secretRaw := get("APP_SECRET", "")
	if secretRaw == "" {
		return Config{}, fmt.Errorf("config: APP_SECRET is required (32 bytes, base64 encoded)")
	}
	secret, err := base64.StdEncoding.DecodeString(secretRaw)
	if err != nil || len(secret) != 32 {
		return Config{}, fmt.Errorf("config: APP_SECRET must be 32 bytes base64 encoded")
	}
	sessionTTL, err := time.ParseDuration(get("SESSION_TTL", "168h"))
	if err != nil || sessionTTL <= 0 {
		return Config{}, fmt.Errorf("config: SESSION_TTL must be a positive duration such as 168h")
	}
	cookieSecure, err := strconv.ParseBool(get("COOKIE_SECURE", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("config: COOKIE_SECURE must be a boolean")
	}
	trustedProxies, err := parseTrustedProxies(get("TRUSTED_PROXIES", ""))
	if err != nil {
		return Config{}, err
	}
	loc, err := time.LoadLocation(get("TZ", "Asia/Shanghai"))
	if err != nil {
		return Config{}, fmt.Errorf("config: invalid TZ: %w", err)
	}
	logLevel := strings.ToLower(get("LOG_LEVEL", "info"))
	switch logLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("config: LOG_LEVEL must be debug, info, warn or error")
	}
	workers, err := strconv.Atoi(get("AI_WORKERS", "2"))
	if err != nil || workers < 1 || workers > 32 {
		return Config{}, fmt.Errorf("config: AI_WORKERS must be an integer between 1 and 32")
	}
	debounce, err := strconv.Atoi(get("AI_DEBOUNCE", "20"))
	if err != nil || debounce < 0 || debounce > 3600 {
		return Config{}, fmt.Errorf("config: AI_DEBOUNCE must be a number of seconds between 0 and 3600")
	}
	maxAttempts, err := strconv.Atoi(get("AI_MAX_ATTEMPTS", "3"))
	if err != nil || maxAttempts < 1 || maxAttempts > 10 {
		return Config{}, fmt.Errorf("config: AI_MAX_ATTEMPTS must be an integer between 1 and 10")
	}
	timeout, err := time.ParseDuration(get("AI_TIMEOUT", "60s"))
	if err != nil || timeout <= 0 {
		return Config{}, fmt.Errorf("config: AI_TIMEOUT must be a positive duration such as 60s")
	}

	name := get("DB_NAME", "")
	user := get("DB_USER", "")
	if name == "" || user == "" {
		return Config{}, fmt.Errorf("config: DB_NAME and DB_USER are required")
	}

	return Config{
		Host:           get("APP_HOST", "127.0.0.1"),
		Port:           port,
		Env:            env,
		WebDist:        get("WEB_DIST", "web/dist"),
		UploadDir:      get("UPLOAD_DIR", "data/uploads"),
		LogDir:         get("LOG_DIR", "data/logs"),
		LogLevel:       logLevel,
		CookieSecure:   cookieSecure,
		SessionTTL:     sessionTTL,
		TrustedProxies: trustedProxies,
		Location:       loc,
		DBMaxConns:     int32(maxConns),
		AppSecret:      secret,
		AIWorkers:      workers,
		AIDebounce:     time.Duration(debounce) * time.Second,
		AIMaxAttempts:  maxAttempts,
		AITimeout:      timeout,
		DB: DB{
			Host:     get("DB_HOST", "127.0.0.1"),
			Port:     get("DB_PORT", "5432"),
			Name:     name,
			User:     user,
			Password: get("DB_PASSWORD", ""),
			Schema:   schema,
			SSLMode:  get("DB_SSLMODE", "disable"),
		},
	}, nil
}

func parseTrustedProxies(raw string) ([]string, error) {
	var proxies []string
	for _, part := range strings.Split(raw, ",") {
		value := strings.TrimSpace(part)
		if value == "" {
			continue
		}
		if strings.Contains(value, "/") {
			if _, _, err := net.ParseCIDR(value); err != nil {
				return nil, fmt.Errorf("config: invalid TRUSTED_PROXIES entry %q: %w", value, err)
			}
		} else if net.ParseIP(value) == nil {
			return nil, fmt.Errorf("config: invalid TRUSTED_PROXIES entry %q", value)
		}
		proxies = append(proxies, value)
	}
	return proxies, nil
}

func parseEnvFile(path string) (map[string]string, error) {
	values := make(map[string]string)
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return values, nil
		}
		return nil, fmt.Errorf("config: open %s: %w", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		values[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	return values, nil
}
