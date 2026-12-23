package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupRoundTrip(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "data")
	if err := os.MkdirAll(filepath.Join(data, "workspaces", "abc", "tree"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{"zet.db": "database", "controller.lock": "lock", "workspaces/abc/tree/run.sh": "echo hi"} {
		if err := os.WriteFile(filepath.Join(data, name), []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(base, "backup.tar.gz")
	if err := Write(context.Background(), data, archive); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(archive); fi.Mode().Perm() != 0600 {
		t.Fatal("backup exposed")
	}
	if err := Write(context.Background(), data, archive); err == nil {
		t.Fatal("overwrote backup")
	}
	if err := Write(context.Background(), data, filepath.Join(data, "inside.tar.gz")); err == nil {
		t.Fatal("recursive backup")
	}
	target := filepath.Join(base, "restored")
	if err := Restore(context.Background(), archive, target, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(target, "workspaces", "abc", "tree", "run.sh"))
	if err != nil || string(b) != "echo hi" {
		t.Fatalf("bad contents: %q %v", b, err)
	}
	if fi, _ := os.Stat(filepath.Join(target, "workspaces", "abc", "tree", "run.sh")); fi.Mode().Perm() != 0700 {
		t.Fatal("executable bit lost")
	}
	if _, err := os.Stat(filepath.Join(target, "controller.lock")); !os.IsNotExist(err) {
		t.Fatal("lock restored")
	}
	if err = Restore(context.Background(), archive, target, func(string) error { return nil }); err == nil {
		t.Fatal("overwrote restored directory")
	}
}
func TestBackupRejectsReservationAndSymlink(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "data")
	if err := os.MkdirAll(filepath.Join(data, "workspaces", "abc"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"workspaces/abc/active-run", "link"} {
		path := filepath.Join(data, name)
		if name == "link" {
			if err := os.Symlink("/etc/passwd", path); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		output := filepath.Join(base, "backup.tar.gz")
		if err := Write(context.Background(), data, output); err == nil {
			t.Fatalf("accepted %s", name)
		}
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Fatal("partial archive left")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
func TestRestoreRejectsMaliciousEntries(t *testing.T) {
	for _, name := range []string{"../escaped", "/absolute", "a\\b", "zet.db", "link", "workspaces"} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, "bad.tar.gz")
			f, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			gz := gzip.NewWriter(f)
			tw := tar.NewWriter(gz)
			h := tar.Header{Name: "zet.db", Typeflag: tar.TypeReg, Mode: 0600}
			if err = tw.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			h.Name = name
			if name == "link" {
				h.Typeflag = tar.TypeSymlink
				h.Linkname = "/etc/passwd"
			}
			if name == "workspaces" {
				h.Typeflag = tar.TypeDir
			}
			if err = tw.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			if name == "workspaces" {
				if err = tw.WriteHeader(&tar.Header{Name: "workspaces/x", Typeflag: tar.TypeDir, Mode: 0700}); err != nil {
					t.Fatal(err)
				}
				if err = tw.WriteHeader(&tar.Header{Name: "workspaces/x/active-run", Typeflag: tar.TypeReg, Mode: 0600}); err != nil {
					t.Fatal(err)
				}
			}
			if err = tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err = gz.Close(); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(base, "restored")
			if err = Restore(context.Background(), archive, target, func(string) error { return nil }); err == nil {
				t.Fatal("accepted unsafe archive")
			}
			if _, err = os.Stat(target); !os.IsNotExist(err) {
				t.Fatal("partial restore left")
			}
		})
	}
}
