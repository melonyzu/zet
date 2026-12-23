package config

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// LocalSource authorizes one exact directory. Its path never comes from a
// browser request. Folder and Git imports have different semantics.
type LocalSource struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

var (
	aliasPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	gitPath      = regexp.MustCompile(`^/[A-Za-z0-9._~/-]+$`)
)

func validateSources(c Config) error {
	if len(c.LocalSources) > 64 || len(c.RemoteGitURLs) > 64 {
		return fmt.Errorf("source allowlists may contain at most 64 entries each")
	}
	for alias, source := range c.LocalSources {
		if !aliasPattern.MatchString(alias) {
			return fmt.Errorf("invalid local source alias %q", alias)
		}
		if source.Kind != "folder" && source.Kind != "git" {
			return fmt.Errorf("local source %q must be folder or git", alias)
		}
		if !filepath.IsAbs(source.Path) || filepath.Clean(source.Path) == "/" || source.Path != filepath.Clean(source.Path) {
			return fmt.Errorf("local source %q needs a clean absolute non-root path", alias)
		}
	}
	for _, raw := range c.RemoteGitURLs {
		if err := ValidateGitURL(raw); err != nil {
			return err
		}
	}
	return nil
}

// ValidateGitURL permits an exact HTTPS repository URL, not Git's more
// expressive URL syntax (which can invoke remote helpers).
func ValidateGitURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		u.Host == "" || u.Host != strings.ToLower(u.Host) ||
		u.Port() != "" || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.RawPath != "" || u.Opaque != "" ||
		!strings.Contains(u.Hostname(), ".") || net.ParseIP(u.Hostname()) != nil ||
		strings.HasSuffix(u.Hostname(), ".") ||
		!gitPath.MatchString(u.Path) || path.Clean(u.Path) != u.Path ||
		raw != "https://"+u.Host+u.Path {
		return fmt.Errorf("remote source must be a plain HTTPS repository URL on a named host, without credentials, query, fragment or custom port")
	}
	return nil
}
