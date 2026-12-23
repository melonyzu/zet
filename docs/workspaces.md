# Workspace management

Source and workspace APIs are shared by the diagnostic command,
scheduled execution and browser workspace.

## Source types

- `blank`: create an empty private source. Git is not needed.
- `folder`: import a snapshot of an approved directory, whether
  or not it happens to contain a Git repository. Git metadata
  is excluded; uncommitted regular files are included.
- `git`: clone committed content into a managed bare repository
  and choose a reachable commit from a managed branch. Uncommitted
  local changes are not imported by this mode.

Edit the controller's JSON configuration before startup:

```json
{
  "local_sources": {
    "notes": {"kind": "folder", "path": "/srv/projects/notes"},
    "app": {"kind": "git", "path": "/srv/projects/app"}
  },
  "remote_git_urls": ["https://github.com/example/project.git"]
}
```

This fragment extends the normal server configuration, not a
standalone config file. The directories must exist and be
readable by the controller user. Remote URLs must be exact,
plain HTTPS URLs without credentials, query, custom port or
fragment. Use local imports for private repositories; remote
credentials, SSH, private-network hosts and HTTP redirects are
not supported here.

The administrator should authorize narrowly scoped project
directories, not a home directory, system directory or directory
containing credentials. Folder imports copy regular source files,
not merely files tracked by Git. Stop other writes to a source
while it is being imported; this is not an atomic filesystem
snapshot. Re-import a folder to capture newer contents.

An imported folder and each workspace have separate file copies.
The workspace baseline is outside the writable working tree.
Git workspaces are independent normal clones, with no remote,
alternates or shared hardlinks. Git sources are optional;
the controller does not require Git to start.

## HTTP requests

Requests use the authenticated session from the
[foundation API](backend-foundation.md). For writes, also send
the configured exact Origin, X-CSRF-Token and JSON content type.
Responses use the existing data/error envelope.

| Method | Path under /api/v1 | Purpose |
| --- | --- | --- |
| GET | /source-options | Approved aliases, URLs and blank option |
| GET, POST | /sources | List sources or import one |
| GET | /sources/{id}/branches | Managed Git branches |
| GET | /sources/{id}/commits?branch=main | Bounded Git commit history |
| POST | /sources/{id}/fetch | Fetch authorized Git source |
| GET, POST | /sources/{id}/workspaces | List or prepare private copies |
| GET | /workspaces/{id} | Workspace record |
| GET | /workspaces/{id}/changes | Changed-file metadata against baseline |
| GET | /workspaces/{id}/files?offset=0 | File metadata, up to 200 entries per page |
| GET | /workspaces/{id}/file?path=README.md | Bounded text or binary indicator |
| GET | /workspaces/{id}/diff?path=README.md | Unified file diff |
| POST | /workspaces/{id}/cleanup | Confirmed deletion of workspace files |

Example source import bodies:

```json
{"kind":"blank","name":"Scratch"}
```

```json
{"kind":"folder","name":"Notes","location":"notes"}
```

```json
{"kind":"git","name":"Application","location":"app"}
```

A remote Git import uses its exact configured URL in location.

To prepare a blank or folder workspace, POST an empty JSON
object to the source's workspaces endpoint. For Git, use a
branch and full commit ID returned by the branch/commit APIs:

```
{"branch":"main","base_commit":"<full hash>"}
```

A workspace record includes its ID, source ID and, for Git,
its selected source branch and base commit. The Git working
branch is generated as `zet/<workspace ID>`. No absolute host paths
are returned. Repeat preparation to get independent copies.
Scheduled attempts use their run UUID as the workspace ID. A reserved workspace
returns 409 for inspection or cleanup until the runner releases
it after confirmed termination.

Cleanup requires `{"confirm":true}`. It removes the generated
workspace directory, not the original source, and retains the
database record. The controller has no push, write-back,
source deletion endpoint. Managed integration
approval and export are described in [results](results.md).

## Bounds and failure cases

- Up to 32 imported sources and 64 uncleaned workspaces.
  Source deletion and orphan reconciliation are future work.
- Each regular working tree is capped at 128 MiB and 10,000
  entries. Git metadata is checked against a 512 MiB limit
  after the Git operation; this check is not a hard disk quota.
- File previews and diffs accept files up to 512 KiB each.
  Binary/non-UTF-8 content is indicated rather than rendered.
  File changes include additions, deletions and modifications;
  mode-only changes may have no text patch.
- Symlinks, special files, unsafe paths, Git submodules and
  redirected local Git metadata are rejected. The controller
  uses traversal-resistant filesystem operations. Source
  directories must be administrator-trusted; this does not
  isolate malicious host users, mounts or devices.
- Import, fetch and workspace inspection are synchronous and
  bounded by a 90-second request deadline. Overlapping
  workspace operations may receive 409; retry shortly.
- Remote imports check DNS for public addresses before Git
  connects, and disable redirects and inherited credentials.
  The DNS check is not DNS pinning or a complete defense
  against rebinding; a verified egress policy is still needed.
  HTTP proxies are not inherited.
- An interrupted import/preparation can leave an orphan
  directory or protected ref. A failed oversized fetch can
  leave newly downloaded data. Restart/retention reconciliation
  and disk admission control remain pending.

Separate copies are not security boundaries. The Docker runner
mounts only the working tree. The optional local runner is for
trusted programs only and is not a sandbox. Result capture reads only validated
regular files. Scheduled execution reservations are reconciled on
restart; uncertain stops pause further execution.
