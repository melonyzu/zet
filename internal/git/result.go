package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var ErrStale = errors.New("merge target or candidate changed")
var ErrConflict = errors.New("merge has conflicts")

type SnapshotFile struct {
	Path       string
	Executable bool
}

func objectID(raw []byte, err error) (string, error) {
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(raw))
	if !validOID(oid) {
		return "", ErrRef
	}
	return oid, nil
}

// Capture builds a commit from validated bytes, not agent-owned Git metadata.
// The temporary index and object writes are controller-owned.
func Capture(ctx context.Context, repo, tree, base, id string, files []SnapshotFile) (string, error) {
	if !validOID(base) || len(id) != 36 {
		return "", ErrRef
	}
	var paths strings.Builder
	for _, f := range files {
		if strings.ContainsAny(f.Path, "\x00\r\n\t") || filepath.IsAbs(f.Path) || filepath.Clean(f.Path) != f.Path {
			return "", ErrTree
		}
		paths.WriteString(filepath.Join(tree, f.Path) + "\n")
	}
	var hashes []string
	if len(files) > 0 {
		raw, err := runInput(ctx, repo, "", strings.NewReader(paths.String()), "", "hash-object", "-w", "--no-filters", "--stdin-paths")
		if err != nil {
			return "", err
		}
		hashes = strings.Fields(string(raw))
		if len(hashes) != len(files) {
			return "", ErrRef
		}
	}
	tmp, err := os.MkdirTemp("", "zet-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	index := filepath.Join(tmp, "index")
	if _, err := runInput(ctx, repo, "", nil, index, "read-tree", "--empty"); err != nil {
		return "", err
	}
	var entries strings.Builder
	for i, f := range files {
		if !validOID(hashes[i]) {
			return "", ErrRef
		}
		mode := "100644"
		if f.Executable {
			mode = "100755"
		}
		fmt.Fprintf(&entries, "%s %s\t%s\x00", mode, hashes[i], f.Path)
	}
	if len(files) > 0 {
		if _, err := runInput(ctx, repo, "", strings.NewReader(entries.String()), index, "update-index", "-z", "--index-info"); err != nil {
			return "", err
		}
	}
	oid, err := objectID(runInput(ctx, repo, "", nil, index, "write-tree"))
	if err != nil {
		return "", err
	}
	commit, err := commitTree(ctx, repo, oid, "Capture Zet result "+id, base)
	if err != nil {
		return "", err
	}
	if _, err := run(ctx, repo, "", "update-ref", "refs/zet/results/"+id, commit); err != nil {
		return "", err
	}
	return commit, nil
}

func commitTree(ctx context.Context, repo, tree, message string, parents ...string) (string, error) {
	if !validOID(tree) {
		return "", ErrRef
	}
	args := []string{"-c", "user.name=Zet", "-c", "user.email=zet@localhost", "commit-tree", tree, "-m", message}
	for _, p := range parents {
		if !validOID(p) {
			return "", ErrRef
		}
		args = append(args, "-p", p)
	}
	return objectID(run(ctx, repo, "", args...))
}

type MergePreview struct {
	Candidate      string `json:"candidate"`
	Target         string `json:"target"`
	TargetRef      string `json:"target_ref"`
	Tree           string `json:"tree,omitempty"`
	Conflict       bool   `json:"conflict"`
	ApprovedCommit string `json:"approved_commit,omitempty"`
}

// The integration ref is outside refs/heads: fetch --prune cannot overwrite it.
func optionalRef(ctx context.Context, repo, ref string) (string, error) {
	raw, err := run(ctx, repo, "", "show-ref", "--verify", "--hash", ref)
	if exitCode(err, 128) || exitCode(err, 1) {
		// show-ref --exists distinguishes a missing ref from a broken repository.
		_, existsErr := run(ctx, repo, "", "show-ref", "--exists", ref)
		if exitCode(existsErr, 2) {
			return "", nil
		}
		return "", err
	}
	return objectID(raw, err)
}

func PreviewMerge(ctx context.Context, repo, branch, candidate, id string) (MergePreview, error) {
	if !validOID(candidate) || len(id) != 36 {
		return MergePreview{}, ErrRef
	}
	if _, err := run(ctx, repo, "", "check-ref-format", "refs/heads/"+branch); err != nil {
		return MergePreview{}, ErrRef
	}
	ref := "refs/zet/integration/" + branch
	target, err := optionalRef(ctx, repo, ref)
	if err != nil {
		return MergePreview{}, err
	}
	if target == "" {
		target, err = resolveBranch(ctx, repo, branch)
		if err != nil {
			return MergePreview{}, err
		}
	}
	approved, err := optionalRef(ctx, repo, "refs/zet/approvals/"+id)
	if err != nil {
		return MergePreview{}, err
	}
	out := MergePreview{Candidate: candidate, Target: target, TargetRef: ref, ApprovedCommit: approved}
	if approved != "" {
		return out, nil
	}
	// Verify the candidate is exactly the controller-protected capture.
	actual, err := optionalRef(ctx, repo, "refs/zet/results/"+id)
	if err != nil || actual != candidate {
		return MergePreview{}, ErrStale
	}
	raw, err := run(ctx, repo, "", "merge-tree", "--write-tree", target, candidate)
	if exitCode(err, 1) {
		out.Conflict = true
		return out, nil
	}
	if err != nil {
		return MergePreview{}, err
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	out.Tree = strings.TrimSpace(line)
	if !validOID(out.Tree) {
		return MergePreview{}, ErrRef
	}
	if err := supportedTree(ctx, repo, out.Tree); err != nil {
		return MergePreview{}, err
	}
	return out, nil
}

// Approve recomputes the preview and atomically records the result and its
// approval ref. The original checkout and remote refs are never touched.
func Approve(ctx context.Context, repo, branch, candidate, id, expectedTarget, expectedTree string) (string, error) {
	if !validOID(expectedTarget) || !validOID(expectedTree) {
		return "", ErrRef
	}
	p, err := PreviewMerge(ctx, repo, branch, candidate, id)
	if err != nil {
		return "", err
	}
	if p.ApprovedCommit != "" {
		return "", ErrStale
	}
	if p.Conflict {
		return "", ErrConflict
	}
	if p.Target != expectedTarget || p.Tree != expectedTree {
		return "", ErrStale
	}
	merge, err := commitTree(ctx, repo, p.Tree, "Approve Zet result "+id, p.Target, p.Candidate)
	if err != nil {
		return "", err
	}
	existing, err := optionalRef(ctx, repo, p.TargetRef)
	if err != nil {
		return "", err
	}
	var commands strings.Builder
	commands.WriteString("start\n")
	if existing == "" {
		fmt.Fprintf(&commands, "verify refs/heads/%s %s\ncreate %s %s\n", branch, p.Target, p.TargetRef, merge)
	} else {
		fmt.Fprintf(&commands, "update %s %s %s\n", p.TargetRef, merge, p.Target)
	}
	fmt.Fprintf(&commands, "verify refs/zet/results/%s %s\ncreate refs/zet/approvals/%s %s\nprepare\ncommit\n", id, candidate, id, merge)
	_, err = runInput(ctx, repo, "", strings.NewReader(commands.String()), "", "update-ref", "--stdin")
	if err != nil {
		return "", err
	}
	return merge, nil
}
