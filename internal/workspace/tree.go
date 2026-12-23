package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

const (
	maxTreeBytes int64 = 128 << 20
	maxEntries         = 10000
	maxDiffBytes int64 = 512 << 10
)

var (
	ErrUnsafeTree        = errors.New("workspace contains a symlink, special file or unsupported path")
	ErrTreeLimit         = errors.New("workspace exceeds the file count or byte limit")
	ErrChangedDuringCopy = errors.New("source changed during snapshot; retry with files stopped")
)

type fileRecord struct {
	Hash       string
	Size       int64
	Executable bool
}

func validPath(name string) bool {
	if name == "." || !fs.ValidPath(name) || len(name) > 1024 || !utf8.ValidString(name) || strings.Contains(name, "\\") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".git" {
			return false
		}
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Open only a regular file from a root. Root prevents traversal outside it;
// the lstat/open/stat checks also avoid reading a replaced special file.
func openRegular(root *os.Root, name string, info fs.FileInfo) (*os.File, error) {
	if !info.Mode().IsRegular() {
		return nil, ErrUnsafeTree
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	actual, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		f.Close()
		return nil, ErrChangedDuringCopy
	}
	return f, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// scan copies (when dest is non-nil) and hashes regular files. Git metadata
// is never part of the snapshot. No hardlinks or executable privilege bits
// are copied. Empty directories are preserved.
func scan(ctx context.Context, source string, dest *os.Root) (map[string]fileRecord, error) {
	root, err := os.OpenRoot(source)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out := make(map[string]fileRecord)
	var total int64
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		count++
		if count > maxEntries {
			return ErrTreeLimit
		}
		if path.Base(name) == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !validPath(name) {
			return ErrUnsafeTree
		}
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if dest != nil {
				return dest.Mkdir(name, 0700)
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return ErrUnsafeTree
		}
		if info.Size() > maxTreeBytes-total {
			return ErrTreeLimit
		}
		f, err := openRegular(root, name, info)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		var writer io.Writer = h
		var dst *os.File
		if dest != nil {
			mode := fs.FileMode(0600)
			if info.Mode()&0100 != 0 {
				mode = 0700
			}
			dst, err = dest.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			writer = io.MultiWriter(h, dst)
		}
		n, copyErr := io.Copy(writer, io.LimitReader(contextReader{ctx, f}, maxTreeBytes-total+1))
		if dst != nil {
			if err := dst.Close(); copyErr == nil {
				copyErr = err
			}
		}
		if copyErr != nil {
			return copyErr
		}
		if n > maxTreeBytes-total {
			return ErrTreeLimit
		}
		final, err := f.Stat()
		if err != nil {
			return err
		}
		if n != info.Size() || final.Size() != info.Size() || !final.ModTime().Equal(info.ModTime()) {
			return ErrChangedDuringCopy
		}
		total += n
		out[name] = fileRecord{hex.EncodeToString(h.Sum(nil)), n, info.Mode()&0100 != 0}
		return nil
	})
	return out, err
}

func copyTree(ctx context.Context, src, dst string) error {
	if err := os.Mkdir(dst, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	_, err = scan(ctx, src, root)
	return err
}

type Change struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	BeforeSize *int64 `json:"before_size,omitempty"`
	AfterSize  *int64 `json:"after_size,omitempty"`
}

func compare(before, after map[string]fileRecord) []Change {
	out := []Change{}
	for k, old := range before {
		current, ok := after[k]
		if !ok {
			out = append(out, Change{k, "deleted", &old.Size, nil})
			continue
		}
		if old != current {
			out = append(out, Change{k, "modified", &old.Size, &current.Size})
		}
	}
	for k, current := range after {
		if _, ok := before[k]; !ok {
			out = append(out, Change{k, "added", nil, &current.Size})
		}
	}
	sortChanges(out)
	return out
}

// readSmall rejects path traversal and symlink components. Missing files are
// distinguished from unsafe or unreadable ones.
func readSmall(ctx context.Context, dir, name string) ([]byte, bool, error) {
	if !validPath(name) {
		return nil, false, ErrUnsafeTree
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false, err
	}
	defer root.Close()
	parts := strings.Split(name, "/")
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		info, err := root.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				if info.Mode().IsRegular() {
					return nil, false, nil
				}
				return nil, false, ErrUnsafeTree
			}
			continue
		}
		if info.IsDir() {
			return nil, false, nil
		}
		if !info.Mode().IsRegular() {
			return nil, false, ErrUnsafeTree
		}
		if info.Size() > maxDiffBytes {
			return nil, false, ErrTreeLimit
		}
		f, err := openRegular(root, p, info)
		if err != nil {
			return nil, false, err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(contextReader{ctx, f}, maxDiffBytes+1))
		if err != nil {
			return nil, false, err
		}
		if int64(len(b)) > maxDiffBytes {
			return nil, false, ErrTreeLimit
		}
		if int64(len(b)) != info.Size() {
			return nil, false, ErrChangedDuringCopy
		}
		return b, true, nil
	}
	return nil, false, fmt.Errorf("invalid file path")
}
