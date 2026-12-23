# Security model

Design requirements for v0.1; not evidence of implemented
or independently audited controls. Current implementation details
are in [workspace management](workspaces.md) and the
[backend foundation](backend-foundation.md).

## Threat model and deployment boundary

The authenticated operator and server administrator are
trusted. Repository content, generated code, agent output,
provider responses, and test commands are potentially
hostile. The application is not an anonymous code execution
service or a multi-tenant sandbox.

Docker shares the host kernel. Use a patched personal computer and local Docker Engine or
Docker Desktop. Prefer a dedicated rootless daemon where
compatible with workspace ownership. Verify cgroup v2 and resource
delegation before accepting executions. The trusted controller
is the sole component permitted to reach the runner daemon;
never mount its socket in agents, tests or finalizers. Socket
access controls the daemon's resources and is still a powerful
capability. Prefer a separate host/VM for genuinely hostile
code or stronger isolation needs. A standard rootful Docker
socket is effectively privileged; do not present it as safe.

## Execution policy

The current runner implements the Docker flags described in
[CLI profiles](agents.md), not verified enforcement on a daemon.
Its optional trusted-local mode is explicitly unsandboxed.
Network defaults to none; bridge access requires explicit
configuration and is not a deny-private-network policy.
The following stronger controls remain first-release targets.

- Admin selects prebuilt, digest-pinned images. No browser
  input to mount paths, images, host commands, entrypoints,
  capabilities, Docker arguments or secret environment names.
- Non-root containers, fixed UID/GID, read-only root filesystem
  where compatible, bounded tmpfs, dropped capabilities,
  no-new-privileges, default seccomp and applicable LSM profile.
  No privileged, host-network, host-PID, device or Docker socket
  access. Per-run workspace is the only writable persistent
  mount. Never mount host home, DB, keys or source repository.
- Validate CPU, memory, swap, PIDs, runtime and output caps,
  global/per-provider concurrency, repo size and workspace
  storage headroom. Docker bind mounts do not automatically
  provide hard disk quotas; use quotas/dedicated bounded storage
  when needed and stop admitting jobs on low space. Never claim
  a quota exists unless enforced.
- Test and finalization containers default to no network and
  no provider secrets. Agent containers need provider access:
  use a separate internal network for each run and a policy-enforcing egress
  proxy or equivalent verified firewall rules, with explicit
  provider host allowlists and administrator-approved package
  hosts. Deny direct egress, host/private/link-local and cloud
  metadata targets including IPv6. Validate DNS/redirect policy
  and prevent bypass; no controller or peer-container network
  access. Fail closed if the isolation policy is not available.
  Integration tests must exercise both permitted API endpoints
  and denied internal targets before declaring this enforced.
- API keys are administrator-provisioned outside UI prompts and
  DB. Grant the minimum scope; use separate provider keys with
  spend limits when available. Inject only into their designated
  process, not a full environment or credential directory.
  A CLI process and its tools can potentially read its own key;
  log redaction does not prevent deliberate exfiltration. Do
  not run untrusted repositories with sensitive, broad credentials.
  OAuth session forwarding is not supported initially.

## HTTP and accounts

- First account created by an authenticated local setup CLI,
  using a password prompt; no default credentials, public setup
  page or public signup. Store Argon2id password hashes with
  per-password random salts and bounded parameters.
- Random, opaque session token; database holds token digest,
  user ID and expiry. Rotate on login; revoke on logout and
  expiry. Secure, HttpOnly, SameSite cookies in HTTPS deployments;
  explicit loopback-only development mode can use HTTP.
- Require session on every protected route and authorize each
  resource. Validate configured public Origin and a session-bound
  CSRF token on unsafe requests, including login protections (pre-auth origin and CSRF checks).
  WebSocket handshake checks session/origin; client proves CSRF
  in first message before receiving data, not a URL token.
  Revalidate sockets and close on logout/expiry.
- Request body and field size limits, strict JSON input, rate
  limits on authentication, mutations and sockets, bounded socket
  queues and timeouts. Never trust forwarded headers unless
  request came through a configured trusted proxy.
- No arbitrary CORS origins. Restrictive CSP; HTML, logs, ANSI
  control sequences and diff contents are untrusted. Render as
  escaped text, not executable markup/links. Do not expose raw
  agent artifacts as same-origin active content.

## Git and filesystem

Plain folders and blank sources use independent file copies,
with an immutable baseline outside the run tree. A browser
can import only configured directory aliases or exact approved
HTTPS URLs; it cannot grant itself host filesystem access.
A copied directory is not a sandbox.

- Administratively approved source origins and local roots.
  No user-supplied transport commands, raw SSH configuration,
  arbitrary path, URL credentials, ext/file protocols for
  remote import, automatic redirects to unapproved hosts,
  recursive submodules or host credential-helper access.
  Validate actual network destination, not merely URL text.
- Git invoked with argv via Go, never shell concatenation.
  Use a controlled Git environment/config, fixed paths, ref
  validation and generated run IDs. Reject option-like inputs
  and separate options from path arguments; resolve commit IDs
  against server-owned refs.
- Normalize local import roots and reject symlink escape.
  Untrusted run paths are never traversed by the controller
  using user strings. Validate artifact type, size, paths,
  symlinks, Gitlinks and object graph in quarantine.
- Disallow host execution of repository hooks, filters, diff
  tools and submodule commands. Inspect candidate content with
  safe Git plumbing; do not source config from result .git.
- Run approved test commands only inside new containers.
  Approval of a merge is not permission to push or overwrite
  the original repo. Require exact commit-bound merge approval
  and explicit confirmation for destructive deletion.

## Logs and operations

Redact known credentials before logs are written or streamed,
including secrets crossing chunk boundaries. Redact headers
and common token forms; do not promise detection of transformed
secrets. Apply retention/size caps and show truncation.
Do not log request passwords, session tokens, provider keys
or prompt/body contents in routine HTTP access logs.

Bind the controller to loopback by default. Do not publish
the execution service on LAN or the public internet. The first
release targets the local machine rather than a reverse proxy
or public HTTPS deployment. Backup
SQLite consistently (online backup or quiesced process, not
copying only the main DB file while WAL is active), managed
candidate refs/repos and configuration. Store secrets separately
in restricted backups. Restore into a stopped deployment and
reconcile before scheduling. Rotate provider keys after exposure.

## Residual risks

Container escapes, denial of service through storage or API
spend, prompt injection, supply-chain attacks and provider-key
exposure within a run remain possible. Security depends on
actual daemon, cgroup, firewall/proxy, image, kernel and Git
configuration. Third-party provider auth and networking behavior
must be tested. No claim of perfect isolation or production
security certification is made.

## Scheduled attempts

Task submission pins the chosen Git commit and records queued attempts
before launching a process. The worker mounts only its own writable
tree; a protected baseline and reservation are outside that tree.
Test runs use independent copies and fixed administrator-configured
arguments without provider credential mappings. Trusted local mode
still has host permissions and must be confirmed on every submission.

Authenticated WebSockets enforce the configured exact Origin, a session
cookie and a bounded first-message CSRF proof before sending data.
The server caps subscriptions, sends bounded persisted events, checks
session liveness regularly and terminates streams on server shutdown.
Raw output is redacted before database storage; redaction cannot
identify every secret or protect files written by an agent.

Unconfirmed stop prevents inspection and cleanup of the reserved tree
and pauses new scheduled executions. Restart reconciliation does not
guess local process IDs. Only the operator can confirm stop manually,
after independently verifying that the attempt is gone. See
[job recovery](jobs.md#recovery). This is not a containment guarantee
for malicious trusted-local tools or a compromised Docker daemon.


## Captured results and browser boundary

The browser does not render agent output as HTML and does not serve
workspace files as executable content. The UI assets and API share the
configured origin, with a restrictive content security policy and no
external scripts. Downloaded ZIPs may contain untrusted executable files;
Zet does not extract or execute them automatically.

Explicit freeze copies regular files into a controller-owned tree outside
the agent mount. Git capture uses unfiltered blobs and a temporary index;
agent-owned .git data, hooks, config and alternates are never inspected.
Approval recomputes the merge and checks the expected candidate, target and
tree, then atomically updates controller-managed refs. No original checkout
or remote ref is updated. The local administrator and trusted-local CLI
remain outside the container isolation boundary; they can alter controller
files and Git refs. See [result review](results.md).

## Controller and offline maintenance

All controller commands that open the live store acquire an exclusive
private lock before SQLite is opened. The HTTP listener is reserved
before execution workers start; requests must use the configured Host.
These checks are in addition to session and Origin/CSRF controls.
A controller lock is advisory to cooperating Zet processes, not a
barrier against other programs running as the same host user.

Docker runs fail closed when the daemon does not report support for
CPU quotas, memory, swap, PID limits or seccomp. Rootless requires
a same-user Unix socket and systemd/cgroup v2. The runner uses namespace
root only for rootless Docker, never host root. The administrator must
trust the daemon; the policy probe is not an independent attestation.

Offline archives are private, bounded and non-overwriting; restore
only creates a new directory and revokes prior sessions after database
validation. Keep backups encrypted separately and restore only
operator-created, trusted archives. The backup parser rejects traversal,
links, special files and unresolved workspace reservations. Neither
backups nor the local data directory are a defense against hostile
same-user tools.
