package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultAddr           = "127.0.0.1:8080"
	DefaultDBPath         = "ces-server.db"
	DefaultAdminTokenFile = "ces-server.admin-token"
	DefaultCheckInterval  = 6 * time.Hour
	DefaultTimeout        = 30 * time.Minute
	DefaultSessionTTL     = 12 * time.Hour
)

// Config is the server's runtime configuration. AdminToken holds a plaintext
// token supplied via CES_SERVER_ADMIN_TOKEN; it is never logged or persisted.
type Config struct {
	Addr           string
	DBPath         string
	AdminToken     string
	AdminTokenFile string
	PublicURL      string
	CheckInterval  time.Duration
	Timeout        time.Duration
	SessionTTL     time.Duration
	SecureCookies  bool
}

func Default() Config {
	return Config{
		Addr:           DefaultAddr,
		DBPath:         DefaultDBPath,
		AdminTokenFile: DefaultAdminTokenFile,
		CheckInterval:  DefaultCheckInterval,
		Timeout:        DefaultTimeout,
		SessionTTL:     DefaultSessionTTL,
	}
}

// ApplyEnv overlays CES_SERVER_* environment variables on top of cfg.
func ApplyEnv(cfg Config, getenv func(string) string) (Config, error) {
	if v := strings.TrimSpace(getenv("CES_SERVER_ADDR")); v != "" {
		cfg.Addr = v
	}
	if v := strings.TrimSpace(getenv("CES_SERVER_DB")); v != "" {
		cfg.DBPath = v
	}
	if v := strings.TrimSpace(getenv("CES_SERVER_ADMIN_TOKEN_FILE")); v != "" {
		cfg.AdminTokenFile = v
	}
	if v := strings.TrimSpace(getenv("CES_SERVER_ADMIN_TOKEN")); v != "" {
		cfg.AdminToken = v
	}
	if v := strings.TrimSpace(getenv("CES_SERVER_PUBLIC_URL")); v != "" {
		cfg.PublicURL = v
	}
	if v := strings.TrimSpace(getenv("CES_SERVER_CHECK_INTERVAL")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return cfg, fmt.Errorf("invalid CES_SERVER_CHECK_INTERVAL %q: %w", v, err)
		}
		cfg.CheckInterval = d
	}
	if v := strings.TrimSpace(getenv("CES_SERVER_TIMEOUT")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return cfg, fmt.Errorf("invalid CES_SERVER_TIMEOUT %q: %w", v, err)
		}
		cfg.Timeout = d
	}
	if v := strings.TrimSpace(getenv("CES_SERVER_SECURE_COOKIES")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return cfg, fmt.Errorf("invalid CES_SERVER_SECURE_COOKIES %q: %w", v, err)
		}
		cfg.SecureCookies = b
	}
	return cfg, nil
}

// Validate checks the configuration structure. It does not read the admin
// token file (see ResolveAdminToken for that).
func (c Config) Validate() error {
	if strings.TrimSpace(c.Addr) == "" {
		return errors.New("listen address is required")
	}
	_, port, err := net.SplitHostPort(c.Addr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", c.Addr, err)
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 0 || p > 65535 {
		return fmt.Errorf("invalid listen port %q", port)
	}
	if strings.TrimSpace(c.DBPath) == "" {
		return errors.New("database path is required")
	}
	if c.CheckInterval < 0 {
		return errors.New("check interval must not be negative")
	}
	if c.Timeout < 0 {
		return errors.New("sync timeout must not be negative")
	}
	if c.SessionTTL < 0 {
		return errors.New("session ttl must not be negative")
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid public url %q", c.PublicURL)
		}
	}
	return nil
}

// ResolveAdminToken returns the configured admin token. An explicitly supplied
// env token wins; otherwise the token file must exist, be mode 0600 and hold a
// non-empty token.
func ResolveAdminToken(envToken, tokenFile string) (string, error) {
	if token := strings.TrimSpace(envToken); token != "" {
		return token, nil
	}
	path := strings.TrimSpace(tokenFile)
	if path == "" {
		return "", errors.New("admin token is not configured: set CES_SERVER_ADMIN_TOKEN or run ces-server init")
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("admin token file %s does not exist: run ces-server init or set CES_SERVER_ADMIN_TOKEN", path)
		}
		return "", fmt.Errorf("stat admin token file: %w", err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("admin token file %s is a directory", path)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		return "", fmt.Errorf("admin token file %s has mode %04o, want 0600", path, perm)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read admin token file: %w", err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", fmt.Errorf("admin token file %s is empty", path)
	}
	return token, nil
}

// WriteAdminTokenFile writes a freshly generated admin token with mode 0600.
// It refuses to overwrite an existing file.
func WriteAdminTokenFile(path, token string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("admin token file path is required")
	}
	if strings.TrimSpace(token) == "" {
		return errors.New("admin token is empty")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create admin token dir: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("admin token file %s already exists", path)
		}
		return fmt.Errorf("create admin token file: %w", err)
	}
	if _, err := f.WriteString(token + "\n"); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return fmt.Errorf("write admin token file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("close admin token file: %w", err)
	}
	// OpenFile's perm is masked by umask on some systems; enforce 0600.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("chmod admin token file: %w", err)
	}
	return nil
}
