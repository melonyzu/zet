# Verification record

## Part 1 — Design and research

The original design documents and Git probe script are retained in
the Part 1 archive. Current design documents incorporate subsequent
changes.

The temporary Git repository probe passed: shared worktree
metadata, independent clone divergence without mutation of the
source checkout, real merge conflict detection, and worktree
cleanup. No full Zet implementation was present at that stage.

## Part 2 — Backend foundation

Environment: Linux amd64, verified Go 1.27.5 distribution,
Git 2.56.1. The direct dependency versions are locked by go.mod
and go.sum. No provider accounts or secrets were used.

Executed checks:

- go mod verify: all modules verified.
- gofmt check: passed.
- go vet ./...: passed.
- go test ./...: passed all four tested packages.
- go test -json ./...: 26 passing named test entries, including
  parent tests and subtests (14 config, 4 store, 5 API, 3 auth).

The tests cover Argon2id salt and verification behavior,
rejection of malformed hash parameters, one-time account setup,
session rotation and revocation, expiry and persistence after
database reopen, migration integrity, SQLite WAL and foreign
keys, permissions and database symlink rejection, origin and
CSRF enforcement, valid cookie attributes, unknown/oversized
JSON rejection, login rate limits, refusal of spoofed forwarding
headers, and health/method/route behavior.

The GitHub Actions workflow is included and pinned to the
official releases of checkout v7.0.1 and setup-go v7.1.0. The
workflow itself has not been run on GitHub.

- make check: exited successfully, including the compiled
  controller build with VCS stamping disabled for source
  archives and trimpath enabled.
- make smoke: passed with the compiled controller. The
  script proved initial setup is compulsory, duplicate
  setup is refused, a real HTTP login and CSRF rejection
  work, the session survives a graceful process restart,
  and logout revokes it.
- bash scripts/probe-git.sh: passed again in Part 2.
- go test -race ./...: passed API, authentication,
  configuration and storage packages (no race reported).

Remaining limitations: production TLS and Debian 13 deployment
have not yet been exercised. No frontend, Docker isolation,
agent subprocesses, or task/Git HTTP endpoints are implemented
in this milestone. Provider credentials were not used.

## Part 3 — Sources and workspace management

Environment: Linux amd64, Go 1.27.5, Git 2.56.1.

Executed checks:

- make check: formatting, vet, all package tests and controller
  build passed.
- make race: all five tested packages passed.
- make smoke: initial setup, authenticated HTTP, CSRF rejection,
  session persistence on restart and logout passed.
- go mod verify: all modules verified.
- bash scripts/probe-git.sh: all four checks passed.
- go test -json ./...: 35 passing named test entries (including
  parent tests and subtests); one opt-in remote test skipped.

Additional integration tests use real temporary local repositories
and folders. They cover independent workspace copies, original source
preservation, blank/folder operation with no Git on PATH, Git pins
and fetch, conflict detection, added/deleted/modified file detection,
text and binary review, path and source validation, symlink rejection,
confirmed cleanup, database reopen, and authenticated workspace API
requests.

The opt-in public remote test was also explicitly attempted using
`ZET_TEST_REMOTE=https://github.com/octocat/Hello-World.git go test ./internal/workspace -run TestApprovedPublicGitRemote -v -count=1`.
It failed during DNS lookup because the execution environment's
network was unreachable. Remote HTTPS import is implemented but
has not been verified against a live remote. No provider accounts
or keys have been used. Agent, container and frontend tests remain
for later milestones.

## Part 4 — CLI adapters and execution

Environment: Linux amd64, Go 1.27.5, Git 2.56.1. No Docker
executable or daemon was available. No external agent CLI was
installed or authenticated in the execution environment.

Executed checks:

- make check: formatting, vet, all package tests and controller
  build passed.
- make race: all seven tested packages passed.
- make smoke: account setup, authenticated HTTP, CSRF rejection,
  persisted sessions and logout passed.
- make smoke-runner: the compiled Zet command launched a real
  deterministic local test program in a blank workspace, captured
  its output and exit code, released the reservation, and exposed
  the actual file diff through authenticated HTTP. The command
  rejected host execution without confirmation and refused to run
  concurrently with the server.
- go mod verify: all modules verified.
- bash scripts/probe-git.sh: all four checks passed.
- bash -n scripts/build-agent-image.sh: passed shell syntax check.
- go test -json ./...: 59 passing named test entries (including
  parent tests and subtests); two opt-in integration tests skipped
  (live remote Git and live Docker).

New tests cover documented provider argv construction, model
selection, custom prompt delivery and profile validation, real local
subprocess exit status and output, known secret redaction across
chunks, UTF-8 output boundaries, output truncation, process-group
cancellation, timeout, concurrent processing limits, Docker creation
arguments and fail-closed handling when Docker is absent. Persistent
workspace reservation behavior is also tested. Local execution uses
only deterministic fixtures, not simulated successful AI responses.

The smoke-runner test initially used the wrong login-cookie name.
This was corrected; subsequent standalone and full checks passed.

The Docker runner, offline container smoke and CLI image recipes
are implemented but unexecuted against a real daemon. The CI
workflow includes the offline Docker test using an official BusyBox
image resolved to its local ID; GitHub Actions has not been run here.
Live provider commands and authentication could not be exercised.
Current trusted-local mode is deliberately not a sandbox; container
bridge networking does not enforce a private-network deny policy.
Persistent jobs, WebSocket logs, restart reconciliation and result
finalization remain Part 5 or later work.

## Part 5 — Durable jobs and streaming

Environment: Linux amd64, Go 1.27.5, Git 2.56.1. The new WebSocket
dependency is github.com/coder/websocket v1.8.17, checked against
its official release and Go package documentation. SQLite uses
immediate transactions for atomic queue claims and state events.
Docker recovery uses the official container label-filtered listing
and exact name check.

Executed checks:

- make check: formatting, vet, package tests and compiled binary build passed.
- make race: all eight tested packages passed with no race reports.
- make smoke: initial setup, authenticated HTTP, CSRF rejection,
  session persistence after process restart and logout passed.
- make smoke-runner: real custom CLI diagnostic execution, explicit
  local opt-in, exclusive controller lock and actual diff passed.
- make smoke-jobs: compiled server ran two custom CLI variants,
  returned different file diffs, and replayed their actual stdout,
  stderr and terminal states after a process restart.
- bash scripts/probe-git.sh: all four checks passed.
- go mod verify: all modules verified.
- go test -json -count=1 ./...: 66 passing named test entries,
  including parent tests and subtests; two opt-in tests skipped
  (live remote Git and Docker).

New integration tests cover two concurrent real processes in
independent directories, active reservation restrictions, distinct
stdout/stderr, sequence ordering, separate test copies, queued and
running cancellation, timeout, graceful shutdown, recovery from
an abandoned reservation, SQLite reopen, profile changes and
validation, concurrent transactional claims and log truncation.
A real loopback WebSocket rejects invalid origins, absent sessions
and wrong CSRF tokens, then streams and replays persisted events.
A Git test force-updates the imported base branch after task
submission and confirms the queued run still uses the pinned SHA.

The fixtures are deterministic executable test programs, not
simulated provider successes. Live external provider authentication,
remote HTTPS Git and Docker isolation/recovery still require an
environment with the corresponding tools, credentials and network.
The newly added CI smoke step has not been exercised on GitHub.
No frontend, immutable Git candidate import, approved merge or
folder export is included in this checkpoint.

## Part 6 — Browser workspace and result approval

Environment: Linux amd64, Go 1.27.5, Git 2.56.1, Node 24.24.0,
npm 11.21.3. React 19.3.1, Vite 8.4.5, TypeScript 7.1.2 and
Playwright 1.66.1 were checked against official releases and locked
through npm. Built assets are embedded in the Go binary.

Executed checks:

- make check: Go formatting, vet, package tests, strict TypeScript,
  frontend unit tests and production builds passed.
- go test -json -count=1 ./...: 68 passing named test entries
  (parent tests and subtests included), two opt-in tests skipped.
- make race: all eight tested Go packages passed.
- go test -tags webui ./internal/api: passed, including static asset
  route/CSP and authenticated capture/export coverage.
- npm test: four frontend model tests passed.
- npm run e2e: three browser tests passed on the final rebuild.
  The installed Chromium wrapper had no executable and the normal
  Playwright browser download was blocked (HTTP 403). A temporary
  portable Chromium 158.0.8127.0 from the @sparticuz/chromium npm
  package was used via CHROMIUM_PATH; it is not a Zet dependency.
  Initial browser attempts exposed exact select-label and short
  assertion-timeout failures. The selectors/accessibility labels
  and timeouts were corrected. Both subsequent full runs passed.
- make smoke, make smoke-runner, make smoke-jobs: passed using
  the compiled controller with the embedded UI.
- go mod verify and scripts/probe-git.sh: passed.

Browser tests use fresh temporary accounts and deterministic actual
local subprocesses. They exercise source import, login, local-consent
checks, concurrent execution, live output, diff inspection, comparative
review, capture, ZIP download, separate test execution, Git merge
preview and explicit confirmation, and a 390-pixel-wide viewport
with a page reload. Desktop and mobile screenshots were inspected;
the mobile test checked for document-level horizontal overflow.

New Git tests exercise controller capture without reading modified
agent Git configuration, stale approval rejection, conflicting second
candidate, immutable folder capture, unsafe symlink rejection,
archive bytes and preservation of the original checkout. Captured
history intentionally contains one controller commit and the base
ancestry, rather than importing agent-authored intermediate commits.

Live provider authentication and Docker runtime tests remain unverified
in this environment, as does external remote Git. The CI workflow is
configured for browser and offline Docker tests but has not run on
GitHub. Native Windows/macOS operation, full installation and deployment
security verification remain separate work. No live agent success is
claimed from the deterministic fixtures.

## Release — v0.1.0 (Parts 7 and 8)

Environment: Linux amd64; Go 1.27.5, Git 2.56.1, Node 24.24.0,
npm 11.21.3; the portable Chromium 158 browser described above.

Executed checks on the release implementation:

- `make check`: formatting, Go vet/tests, strict TypeScript, four
  frontend unit tests and embedded production build passed.
- `go test -json -count=1 ./...`: 85 passing named test entries
  (including parent tests and subtests); two opt-in tests skipped.
- `go test -tags webui ./internal/api`: passed.
- `make race`: all ten tested Go packages passed.
- `make smoke`, `make smoke-runner`, `make smoke-jobs`: passed
  against the compiled controller.
- `make smoke-release`: verified local installation, explicit upgrade
  preserving configuration, controller lock, Host rejection, backup
  refusal while the controller is running, offline backup, restore
  to a fresh directory, restored login, and old-session revocation.
- `go mod verify` and `bash scripts/probe-git.sh`: passed.
- `npm run e2e`: all three real browser workflows passed, including
  390-pixel-wide mobile review and reload. A screenshot-helper syntax
  error was corrected before the successful run. Screenshots were
  captured from the actual compiled app and inspected.
- The Linux amd64 executable was inspected with `file`: statically
  linked ELF binary with the embedded frontend.

Release fixes include acquiring the exclusive controller lock before
opening SQLite, binding before starting scheduling, exact HTTP Host
checking, daemon capability policy and a configuration file permission
check. New automated cases cover controller lock exclusion, hostile
Host headers, archive traversal/links/duplicate entries, reservation
refusal, executable bit preservation, non-overwriting backups/restores
and rootless/rootful daemon mapping policy.

Docker was unavailable in the environment. The container build,
opt-in real container launch, actual resource enforcement, rootless
and Desktop daemon mapping, external Git network access, and provider
authentication or paid execution have not been verified here. The
Dockerfile build and offline container check are included in CI, but
the GitHub workflow has not been run on GitHub. No security audit or
native Windows/macOS support is claimed.

Release installation references (checked December 2026):

- [Docker Engine for Debian](https://docs.docker.com/engine/install/debian/)
- [Docker rootless mode](https://docs.docker.com/engine/security/rootless/)
- [Docker rootless resource control](https://docs.docker.com/engine/security/rootless/tips/)
- [Docker artifact export](https://docs.docker.com/build/exporters/local-tar/)
- [Official Go image tags](https://hub.docker.com/_/golang)
- [Official Node image tags](https://hub.docker.com/_/node)
- [Microsoft WSL setup](https://learn.microsoft.com/windows/wsl/install)
