// Package backup handles offline copies of the private controller data tree.
// Callers must hold the controller lock and verify that no run is active.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
)

const (
	maxEntries       = 500000
	maxBytes   int64 = 64 << 30
)

func validName(name string) bool {
	return name != "." && fs.ValidPath(name) && !strings.Contains(name, "\\") &&
		strings.IndexFunc(name, unicode.IsControl) == -1 && name != "controller.lock"
}
func privateMode(mode fs.FileMode) fs.FileMode {
	if mode&0111 != 0 {
		return 0700
	}
	return 0600
}
func reserved(name string) bool {
	p := strings.Split(name, "/")
	return len(p) == 3 && p[0] == "workspaces" && p[2] == "active-run"
}

// Write creates a new private archive. Existing files are never overwritten.
func Write(ctx context.Context, dir, output string) (err error) {
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(output))
	if err != nil {
		return err
	}
	output = filepath.Join(parent, filepath.Base(output))
	rel, err := filepath.Rel(dir, output)
	if err != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return errors.New("backup output must be outside the data directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			_ = os.Remove(output)
		}
	}()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	count := 0
	var total int64
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if name == "." || name == "controller.lock" {
			return nil
		}
		if !validName(name) || reserved(name) {
			return fmt.Errorf("unsafe path or unresolved reservation: %q", name)
		}
		count++
		if count > maxEntries {
			return errors.New("backup entry limit exceeded")
		}
		fi, e := d.Info()
		if e != nil {
			return e
		}
		h := &tar.Header{Name: name, Mode: int64(privateMode(fi.Mode())), ModTime: fi.ModTime()}
		if fi.IsDir() {
			h.Typeflag = tar.TypeDir
			h.Mode = 0700
			return tw.WriteHeader(h)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("backup does not support non-regular file %q", name)
		}
		if fi.Size() > maxBytes-total {
			return errors.New("backup size limit exceeded")
		}
		total += fi.Size()
		src, e := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if e != nil {
			return e
		}
		defer src.Close()
		opened, e := src.Stat()
		if e != nil {
			return e
		}
		if !os.SameFile(fi, opened) || !opened.Mode().IsRegular() || opened.Size() != fi.Size() {
			return errors.New("file changed during backup")
		}
		h.Typeflag = tar.TypeReg
		h.Size = fi.Size()
		if e = tw.WriteHeader(h); e != nil {
			return e
		}
		if _, e = io.CopyN(tw, src, h.Size); e != nil {
			return e
		}
		after, e := src.Stat()
		if e != nil {
			return e
		}
		if after.Size() != fi.Size() || !after.ModTime().Equal(fi.ModTime()) {
			return errors.New("file changed during backup")
		}
		return nil
	})
	if e := tw.Close(); err == nil {
		err = e
	}
	if e := gz.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = f.Sync()
	}
	return err
}

// Restore extracts only regular files and directories into a new private
// directory. The validation callback runs before the restore is accepted.
func Restore(ctx context.Context, archive, dir string, validate func(string) error) (err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if dir == string(filepath.Separator) {
		return errors.New("restore target cannot be the filesystem root")
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errors.New("archive must be a regular file")
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	if err = os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("restore requires a new directory: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(gz)
	seen := map[string]bool{".": true}
	count := 0
	var total int64
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		count++
		if count > maxEntries || !validName(h.Name) || reserved(h.Name) || h.Size < 0 || h.Size > maxBytes-total {
			return errors.New("unsafe or oversized backup entry")
		}
		if _, ok := seen[h.Name]; ok || !seen[path.Dir(h.Name)] {
			return errors.New("duplicate entry or missing parent directory")
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if h.Size != 0 {
				return errors.New("invalid directory entry")
			}
			if err = root.Mkdir(h.Name, 0700); err != nil {
				return err
			}
			seen[h.Name] = true
		case tar.TypeReg:
			total += h.Size
			dst, e := root.OpenFile(h.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, privateMode(fs.FileMode(h.Mode)))
			if e != nil {
				return e
			}
			_, e = io.CopyN(dst, tr, h.Size)
			if closeErr := dst.Close(); e == nil {
				e = closeErr
			}
			if e != nil {
				return e
			}
			seen[h.Name] = false
		default:
			return errors.New("links and special archive entries are not supported")
		}
	}
	// Consume the gzip trailer so its checksum is actually verified.
	// A valid tar stream has no additional nonempty payload after EOF.
	if n, e := io.Copy(io.Discard, io.LimitReader(gz, 1)); e != nil || n != 0 {
		return errors.New("invalid backup trailer")
	}
	if isDir, ok := seen["zet.db"]; !ok || isDir {
		return errors.New("backup does not contain zet.db")
	}
	return validate(dir)
}
