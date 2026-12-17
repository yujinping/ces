// Package config loads and writes the minimal ces client configuration.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

var (
	ErrConfigExists = errors.New("config already exists")
	ErrInvalid      = errors.New("invalid config")
)

type Config struct {
	Server  ServerConfig  `toml:"server"`
	Machine MachineConfig `toml:"machine"`
	Tools   DirOverride   `toml:"tools"`
	Install DirOverride   `toml:"install"`
}

type ServerConfig struct {
	URL   string `toml:"url"`
	Token string `toml:"token"`
}

type MachineConfig struct {
	Name string `toml:"name"`
}

type DirOverride struct {
	Dir string `toml:"dir"`
}

// DefaultPath returns ~/.config/ces/config.toml, honoring XDG_CONFIG_HOME.
func DefaultPath(lookup func(string) (string, bool), home string) (string, error) {
	if lookup != nil {
		if dir, ok := lookup("XDG_CONFIG_HOME"); ok && strings.TrimSpace(dir) != "" {
			return filepath.Join(dir, "ces", "config.toml"), nil
		}
	}
	if strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("%w: cannot determine home directory", ErrInvalid)
	}
	return filepath.Join(home, ".config", "ces", "config.toml"), nil
}

// Load reads and validates a configuration file. Unknown sections or keys are
// rejected so legacy [repository] configs fail loudly.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return Config{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return Config{}, fmt.Errorf("%w: unknown config keys: %s", ErrInvalid, undecoded)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks required fields and directory overrides.
func (c Config) Validate() error {
	raw := strings.TrimSpace(c.Server.URL)
	if raw == "" {
		return fmt.Errorf("%w: server.url is required", ErrInvalid)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: server.url must be an http(s) URL", ErrInvalid)
	}
	if strings.TrimSpace(c.Server.Token) == "" {
		return fmt.Errorf("%w: server.token is required", ErrInvalid)
	}
	if c.Tools.Dir != "" && !filepath.IsAbs(c.Tools.Dir) {
		return fmt.Errorf("%w: tools.dir must be an absolute path", ErrInvalid)
	}
	if c.Install.Dir != "" && !filepath.IsAbs(c.Install.Dir) {
		return fmt.Errorf("%w: install.dir must be an absolute path", ErrInvalid)
	}
	return nil
}

// WriteNew atomically writes cfg to path. It refuses to overwrite an existing
// file unless force is true. The file mode is always 0600.
func WriteNew(path string, cfg Config, force bool) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if !force {
		if _, err := os.Lstat(path); err == nil {
			return ErrConfigExists
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data := render(cfg)
	tmp, err := os.CreateTemp(dir, ".config-*.toml")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func render(cfg Config) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "[server]\nurl = %s\ntoken = %s\n", quote(cfg.Server.URL), quote(cfg.Server.Token))
	if strings.TrimSpace(cfg.Machine.Name) != "" {
		fmt.Fprintf(&b, "\n[machine]\nname = %s\n", quote(cfg.Machine.Name))
	}
	if cfg.Tools.Dir != "" {
		fmt.Fprintf(&b, "\n[tools]\ndir = %s\n", quote(cfg.Tools.Dir))
	}
	if cfg.Install.Dir != "" {
		fmt.Fprintf(&b, "\n[install]\ndir = %s\n", quote(cfg.Install.Dir))
	}
	return b.Bytes()
}

func quote(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}
