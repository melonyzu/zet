package workspace

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"unicode/utf8"
)

type Diff struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Binary bool   `json:"binary"`
	Patch  string `json:"patch"`
}

func sortChanges(c []Change) { sort.Slice(c, func(i, j int) bool { return c[i].Path < c[j].Path }) }

func diffFile(ctx context.Context, beforeDir, afterDir, name string) (Diff, error) {
	before, hasBefore, err := readSmall(ctx, beforeDir, name)
	if err != nil {
		return Diff{}, err
	}
	after, hasAfter, err := readSmall(ctx, afterDir, name)
	if err != nil {
		return Diff{}, err
	}
	if !hasBefore && !hasAfter {
		return Diff{}, os.ErrNotExist
	}
	result := Diff{Path: name, Kind: "modified"}
	if !hasBefore {
		result.Kind = "added"
	} else if !hasAfter {
		result.Kind = "deleted"
	} else if bytes.Equal(before, after) {
		result.Kind = "unchanged"
	}
	if bytes.IndexByte(before, 0) >= 0 || bytes.IndexByte(after, 0) >= 0 || !utf8.Valid(before) || !utf8.Valid(after) {
		result.Binary = true
		return result, nil
	}
	if result.Kind == "unchanged" {
		return result, nil
	}
	// Compare safe copies outside the run tree. Neither repository config nor
	// a symlink supplied by an agent can cause the diff tool to read other files.
	tmp, err := os.MkdirTemp("", "zet-diff-")
	if err != nil {
		return Diff{}, err
	}
	defer os.RemoveAll(tmp)
	a, b := filepath.Join(tmp, "before"), filepath.Join(tmp, "after")
	if err := os.WriteFile(a, before, 0600); err != nil {
		return Diff{}, err
	}
	if err := os.WriteFile(b, after, 0600); err != nil {
		return Diff{}, err
	}
	oldLabel, newLabel := "a/"+name, "b/"+name
	if !hasBefore {
		oldLabel = "/dev/null"
	}
	if !hasAfter {
		newLabel = "/dev/null"
	}
	cmd := exec.CommandContext(ctx, "diff", "-u", "--label", oldLabel, "--label", newLabel, "--", a, b)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
	raw, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 1 {
			return Diff{}, err
		}
	}
	result.Patch = string(raw)
	return result, nil
}
