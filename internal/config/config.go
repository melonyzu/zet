// Package config loads the controller's local, administrator-owned configuration.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"zet/internal/agent"
)

type Config struct {
	Listen        string                 `json:"listen"`
	PublicOrigin  string                 `json:"public_origin"`
	DataDir       string                 `json:"data_dir"`
	SessionTTL    string                 `json:"session_ttl"`
	DevHTTP       bool                   `json:"development_http"`
	LocalSources  map[string]LocalSource `json:"local_sources,omitempty"`
	Agents        agent.Settings         `json:"agents,omitempty"`
	RemoteGitURLs []string               `json:"remote_git_urls,omitempty"`
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("open config: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Config{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return Config{}, errors.New("configuration must be a regular file not writable by other users")
	}
	const maxConfig = 64 << 10
	b, err := io.ReadAll(io.LimitReader(f, maxConfig+1))
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	if len(b) > maxConfig {
		return Config{}, errors.New("config exceeds 64 KiB")
	}

	c := Config{Listen: "127.0.0.1:8080", DataDir: "./data", SessionTTL: "12h"}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return Config{}, errors.New("config must contain one JSON object")
	}
	if strings.TrimSpace(c.DataDir) == "" {
		return Config{}, errors.New("data_dir must not be empty")
	}
	if !filepath.IsAbs(c.DataDir) {
		c.DataDir = filepath.Join(filepath.Dir(path), c.DataDir)
	}
	c.DataDir, err = filepath.Abs(c.DataDir)
	if err != nil {
		return Config{}, fmt.Errorf("resolve data directory: %w", err)
	}
	return c, c.Validate()
}

func (c Config) Validate() error {
	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil || !isLoopback(host) || !validPort(port) {
		return errors.New("listen must be a loopback address with a valid port")
	}

	origin, err := url.Parse(c.PublicOrigin)
	if err != nil || origin.Hostname() == "" || origin.User != nil ||
		origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" ||
		origin.ForceQuery || origin.Opaque != "" ||
		c.PublicOrigin != origin.Scheme+"://"+origin.Host ||
		origin.Host != strings.ToLower(origin.Host) {
		return errors.New("public_origin must be an exact lowercase scheme://host[:port], without a path")
	}
	if p := origin.Port(); p != "" && !validPort(p) {
		return errors.New("public_origin has an invalid port")
	}
	switch origin.Scheme {
	case "https":
		if c.DevHTTP {
			return errors.New("development_http must be false with an HTTPS origin")
		}
	case "http":
		if !c.DevHTTP || !isLoopback(origin.Hostname()) || origin.Port() != port {
			return errors.New("HTTP requires development_http and a loopback origin on the listen port")
		}
	default:
		return errors.New("public_origin must use https (or explicit loopback development http)")
	}
	if c.DataDir == "" || !filepath.IsAbs(c.DataDir) || c.DataDir == string(filepath.Separator) {
		return errors.New("data_dir must be a non-root absolute path")
	}
	ttl, err := time.ParseDuration(c.SessionTTL)
	if err != nil || ttl < 5*time.Minute || ttl > 7*24*time.Hour {
		return errors.New("session_ttl must be between 5m and 168h")
	}
	if err := c.Agents.Validate(); err != nil {
		return err
	}
	return validateSources(c)
}

func (c Config) TTL() time.Duration {
	d, _ := time.ParseDuration(c.SessionTTL) // Validate runs at startup.
	return d
}

func (c Config) SecureCookies() bool { return !c.DevHTTP }

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	return net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}

func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == port
}
