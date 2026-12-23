# Review, capture and approval

An agent's exit code describes its process, not the correctness of its
changes. Inspect output, changed files and tests before choosing a result.

## Capture

In the run's Result tab, select Freeze result after the agent stops.
Zet copies regular files into a controller-owned directory and records
a SHA-256 digest of the file manifest (relative name, byte hash, size and
owner execute bit). Symlinks, special files and oversized trees are
rejected. Git metadata is excluded. Empty directories are preserved in
the ZIP but are not represented in the file-manifest digest or Git trees.

The capture is idempotent. Subsequent file previews, diffs, tests and
exports use the frozen tree, not the old writable directory. Tests queued
before capture use the tree available when they start; earlier test
outcomes are not retroactively certified against the capture. Run tests
after freezing when the exact bytes matter. The capture is immutable to
isolated Docker agents, not to a malicious host user or trusted-local CLI.

For Git sources, Zet writes unfiltered blobs from the frozen files into
the managed repository, builds a temporary index and creates one commit
whose parent is the pinned base. It deliberately does not execute Git
against the agent's .git directory, import its history, hooks, filters,
alternates or config. Agent-authored intermediate commits are therefore
not preserved in the captured history. The capture and base history are
available in the Result tab. This avoids importing untrusted Git metadata
and is a first-release tradeoff.

## Explicit merge

Preview merge computes a three-way merge with Git merge-tree. The target
is refs/zet/integration/<source branch> in the managed bare repository,
or the current imported source branch tip if no integration ref exists.
This is separate from fetched refs/heads; fetching cannot prune it.

The preview displays the candidate, target and conflict result. It does
not update any ref. Approve merge requires explicit confirmation of the
candidate, target and merged tree. Zet recomputes the preview, rejects
a stale target/candidate or conflict and uses Git's update-ref transaction
to record the integration commit and refs/zet/approvals/<run UUID> together.
It verifies the candidate ref and expected target in that transaction.
A repeated approval is rejected; refreshing the preview displays the
stored approval commit. No merge modifies the original repository or
pushes remotely.

The integration ref can be fetched explicitly by the operator, from
their local Zet data directory. Substitute the actual source UUID and
branch:

```sh
git fetch /path/to/zet/data/sources/SOURCE_UUID/repo.git refs/zet/integration/main
git log FETCH_HEAD
git diff HEAD FETCH_HEAD
```

Any subsequent modification or push in the original repository is
the user's own Git operation, outside Zet. The downloaded result ZIP
contains the captured candidate, not a subsequent integration merge.

## Folder and blank sources

There is no Git requirement. Freeze result, review the files, then
download the ZIP. It contains only the captured tree, never controller
state or Git metadata. No write-back or automatic extraction is performed.
Treat generated content as untrusted code.

Explicit workspace cleanup deletes the working directory and capture
(including its ZIP availability). Execution logs and managed Git refs
remain. The application currently does not expose captured metadata
after cleanup; inspect retained Git refs locally if needed.

## API

All routes are under /api/v1/runs/:id and require an authenticated session.
POST requests additionally require the same-origin session CSRF header.

| Method | Suffix | Purpose |
| --- | --- | --- |
| GET | /result | Capture digest, commit, file count, time (404 if not captured) |
| POST | /capture | Freeze a stopped agent run |
| GET | /commits | Git capture commit and up to 49 ancestors |
| POST | /merge-preview | Current merge candidate, target ref, target SHA, merged tree or conflict |
| POST | /approve | Confirm exact preview |
| GET | /export | Download a captured ZIP |

Approval request:

```json
{"confirm":true,"candidate":"<full SHA>","target":"<full SHA>","tree":"<full tree SHA>"}
```

The preview is recomputed rather than storing a time-limited token; the
exact commit and tree comparison prevents stale approval. Git refs are
the durable source of truth for approval. SQLite stores task/run history;
capture metadata is stored with the protected tree. An interrupted
capture may leave unreferenced Git objects or an incomplete staging
directory; no approval is issued automatically on restart.

References: [git hash-object](https://git-scm.com/docs/git-hash-object),
[git update-index](https://git-scm.com/docs/git-update-index),
[git merge-tree](https://git-scm.com/docs/git-merge-tree),
[git update-ref](https://git-scm.com/docs/git-update-ref).
