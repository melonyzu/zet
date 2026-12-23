package workspace

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"zet/internal/config"
)

func includes(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolve uses an exact configured alias for local paths and an exact URL
// for external Git. The source path is not taken from the request.
func (m *Manager) resolve(ctx context.Context, kind, location string) (string, string, error) {
	switch kind {
	case "blank":
		if location != "" {
			return "", "", ErrInvalid
		}
		return "", "", nil
	case "folder", "git":
	default:
		return "", "", ErrInvalid
	}
	if local, ok := m.cfg.LocalSources[location]; ok {
		if local.Kind != kind {
			return "", "", ErrDenied
		}
		p, err := filepath.EvalSymlinks(local.Path)
		if err != nil {
			return "", "", err
		}
		if p != filepath.Clean(local.Path) {
			return "", "", ErrDenied
		}
		data, err := filepath.EvalSymlinks(m.cfg.DataDir)
		if err != nil {
			return "", "", err
		}
		if p == "/" || includes(p, data) || includes(data, p) {
			return "", "", ErrDenied
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return "", "", err
		}
		if !fi.IsDir() {
			return "", "", ErrDenied
		}
		if kind == "git" {
			if err := validateLocalGit(ctx, p); err != nil {
				return "", "", err
			}
		}
		return p, "file", nil
	}
	if kind != "git" {
		return "", "", ErrDenied
	}
	if err := config.ValidateGitURL(location); err != nil {
		return "", "", ErrDenied
	}
	for _, approved := range m.cfg.RemoteGitURLs {
		if approved != location {
			continue
		}
		u, _ := url.Parse(location)
		addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
		if err != nil {
			return "", "", err
		}
		if len(addrs) == 0 {
			return "", "", ErrDenied
		}
		for _, a := range addrs {
			if !publicIP(a) {
				return "", "", ErrDenied
			}
		}
		// DNS checks are defense in depth, not pinning. Deployment still
		// requires an egress policy preventing DNS rebinding/private access.
		return location, "https", nil
	}
	return "", "", ErrDenied
}

var reserved = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func publicIP(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() {
		return false
	}
	for _, p := range reserved {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// This is a post-operation size check, not a hard quota during Git fetch.
// Production must enforce bounded disk storage outside the process.
func checkGitSize(ctx context.Context, dir string) error {
	const maxMetadata int64 = 512 << 20
	var total int64
	count := 0
	return filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		count++
		if count > 100000 {
			return ErrTreeLimit
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("Git metadata contains an unsupported entry")
		}
		if info.Size() > maxMetadata-total {
			return ErrTreeLimit
		}
		total += info.Size()
		return nil
	})
}

// A linked worktree .git file, alternate object database, or external
// common directory can point outside the explicitly authorized source.
func validateLocalGit(ctx context.Context, dir string) error {
	metadata := filepath.Join(dir, ".git")
	fi, err := os.Lstat(metadata)
	if errors.Is(err, os.ErrNotExist) {
		metadata = dir
	} else if err != nil {
		return err
	} else if !fi.IsDir() {
		return ErrDenied
	}
	for _, name := range []string{"objects", "refs"} {
		fi, err := os.Lstat(filepath.Join(metadata, name))
		if err != nil || !fi.IsDir() {
			return ErrDenied
		}
	}
	fi, err = os.Lstat(filepath.Join(metadata, "HEAD"))
	if err != nil || !fi.Mode().IsRegular() {
		return ErrDenied
	}
	for _, name := range []string{"commondir", "objects/info/alternates", "objects/info/http-alternates"} {
		if _, err := os.Lstat(filepath.Join(metadata, name)); !errors.Is(err, os.ErrNotExist) {
			return ErrDenied
		}
	}
	return checkGitSize(ctx, metadata)
}
