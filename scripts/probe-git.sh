#!/usr/bin/env bash
# Research probe; not a test of Zet's as-yet-unimplemented Git engine.
set -euo pipefail
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

git init -q --initial-branch=main "$tmp/source"
git -C "$tmp/source" config user.name 'Zet test'
git -C "$tmp/source" config user.email 'zet@example.invalid'
printf 'base\n' > "$tmp/source/file.txt"
git -C "$tmp/source" add file.txt
git -C "$tmp/source" commit -qm base
base=$(git -C "$tmp/source" rev-parse HEAD)

git -C "$tmp/source" worktree add -q -b linked "$tmp/linked" "$base"
source_dir=$(git -C "$tmp/source" rev-parse --path-format=absolute --git-common-dir)
linked_dir=$(git -C "$tmp/linked" rev-parse --path-format=absolute --git-common-dir)
test "$source_dir" = "$linked_dir"
echo "PASS: linked worktree shares source Git common directory"

for d in agent-a agent-b; do
  git clone -q --no-local --no-hardlinks "$tmp/source" "$tmp/$d"
  git -C "$tmp/$d" config user.name 'Zet test'
  git -C "$tmp/$d" config user.email 'zet@example.invalid'
  git -C "$tmp/$d" remote remove origin
  git -C "$tmp/$d" switch -qc candidate "$base"
  test ! -f "$tmp/$d/.git/objects/info/alternates"
done

printf 'a\n' > "$tmp/agent-a/file.txt"
git -C "$tmp/agent-a" commit -qam 'A changes'
printf 'b\n' > "$tmp/agent-b/file.txt"
git -C "$tmp/agent-b" commit -qam 'B changes'
test "$(cat "$tmp/source/file.txt")" = base
test "$(cat "$tmp/agent-a/file.txt")" = a
test "$(cat "$tmp/agent-b/file.txt")" = b
test "$(git -C "$tmp/source" rev-parse HEAD)" = "$base"
test "$(git -C "$tmp/agent-a" rev-parse HEAD)" != "$(git -C "$tmp/agent-b" rev-parse HEAD)"
echo "PASS: independent clones diverge; original checkout unchanged; no alternates"

git -C "$tmp/source" fetch -q "$tmp/agent-a" candidate:refs/heads/result-a
git -C "$tmp/source" fetch -q "$tmp/agent-b" candidate:refs/heads/result-b
code=0
git -C "$tmp/source" merge-tree --write-tree refs/heads/result-a refs/heads/result-b > "$tmp/conflict" || code=$?
test "$code" = 1
grep -qi conflict "$tmp/conflict"
test "$(cat "$tmp/source/file.txt")" = base
git -C "$tmp/source" diff --exit-code
echo "PASS: conflict detected without modifying original checkout"

git -C "$tmp/source" worktree remove "$tmp/linked"
test ! -e "$tmp/linked"
echo "PASS: controller worktree removed"
