# Research and compatibility notes

Reviewed 2026-12-23. These are design references, not code
dependencies. Commands below are documented interfaces;
they have not been exercised against live accounts.

## Reference projects

- [Open Agents](https://github.com/vercel-labs/open-agents):
  separates the web application, durable agent workflow and
  sandbox runtime. Zet adopts the separation of orchestration
  from execution, but runs installed agent CLIs in its own
  containers rather than implementing a model tool loop.
  [Architecture notes](https://github.com/vercel-labs/open-agents/blob/main/docs/agents/architecture.md).
- [agent-browser](https://github.com/vercel-labs/agent-browser):
  its client/daemon model keeps browser sessions separate from
  individual commands. Zet similarly gives work an identity
  independent from a browser connection. It does not need to
  embed browser automation.
- [Cloudflare Agents](https://github.com/cloudflare/agents):
  durable identity and persisted state distinguish recoverable
  work from process-local state.
  [Runtime](https://developers.cloudflare.com/agents/runtime/).
  Zet uses a local SQLite queue rather than Durable Objects.
- [Agent Skills](https://github.com/agentskills/agentskills):
  a portable format for packaged agent instructions and
  resources. [Specification](https://agentskills.io/specification).
  Executable skills are untrusted code. Zet need not implement
  a skill registry in v0.1; configured CLIs retain their own
  documented behavior within the selected permissions.
- [Codex](https://github.com/openai/codex) exposes a
  noninteractive command, SDK and app server. Noninteractive
  execution is sufficient for a bounded first-release run.
- [Claude Code](https://github.com/anthropics/claude-code)
  publishes a print mode and structured output contract.
- [Vibe Kanban workflow](https://github.com/BloopAI/vibe-kanban/blob/main/docs/getting-started.mdx):
  separate task workspaces, review and explicit merge are
  useful comparisons. Zet goes further than linked worktrees
  for the execution boundary by using independent object stores.

## Provider contracts

Commands are shown as CLI examples, not strings to pass to
a shell. The adapter supplies fixed argument vectors and
writes a prompt to stdin. Recheck the installed versions'
help and run a smoke test when pinning the images.

### Codex

Proposed invocation in an isolated repository:

    codex --ask-for-approval never exec --json --sandbox workspace-write --ignore-user-config -

Add the documented model option only when configured.
Use an ephemeral Codex home; default automation authentication
is a scoped API key in CODEX_API_KEY, supplied only for the
invocation. Do not copy a host home or ChatGPT login cache.
Device login is documented but not an initial release contract.
No automatic trust of repository configuration or MCP servers.

Codex emits newline-delimited events with the JSON option.
Capture stderr, exit status and structured terminal events.
Handle unknown event types without silently dropping logs.
Older full-auto examples are obsolete under the current docs.
Nested sandbox support must be tested in the hardened image;
do not weaken Docker to make it work.

Sources:
- https://developers.openai.com/codex/noninteractive
- https://developers.openai.com/codex/cli/reference
- https://github.com/openai/codex/releases

### Claude Code

Proposed noninteractive invocation in the run directory;
prompt is supplied via stdin, which must be tested against the
pinned release:

    claude --bare -p --output-format stream-json --verbose --permission-mode dontAsk --allowedTools Read,Edit,Write,Glob,Grep,Bash

Add the documented model option when requested. The selected
tools must be explicitly approved in administrator config.
Bare mode avoids automatic discovery of repository hooks,
MCP servers and other extensions, but settings still apply.
Provide a controlled home/settings environment.
Use a scoped ANTHROPIC_API_KEY in bare mode; subscription login
and OAuth are intentionally outside the first-release contract.
Capture both streams and exit code; interpret terminal result
events and report permission denials. A missing explicit
success/failure result is not independently proof of success.

Sources:
- https://code.claude.com/docs/en/headless
- https://code.claude.com/docs/en/cli-reference
- https://code.claude.com/docs/en/authentication
- https://github.com/anthropics/claude-code/releases

### Custom CLI

Admin-defined image and executable/argv; prompt via stdin by
default. No shell evaluation, interpolation, browser-defined
commands, arbitrary environment variables, or CLI-provided
Docker flags. A custom process's exit code is its only generic
completion signal; its produced Git snapshot is still verified.
Provider-specific events are optional.

The deterministic mock is a test binary, disabled in production
builds/configuration.

## Platform research

- [Git worktrees](https://git-scm.com/docs/git-worktree) share
  most refs and repository configuration; they are not a
  trust boundary.
- [Git clone](https://git-scm.com/docs/git-clone/) supports
  non-local transport to avoid shared hardlinks/alternates.
- [Git merge-tree](https://git-scm.com/docs/git-merge-tree)
  computes a merge without populating a working tree or index.
  This is suitable for previewing a candidate in a managed repo.
- [SQLite WAL](https://sqlite.org/wal.html) permits concurrent
  readers with a single writer. Keep transactions short and
  use a local filesystem; the queue does not need Redis.
- [Docker resource limits](https://docs.docker.com/engine/containers/resource_constraints/),
  [security](https://docs.docker.com/engine/security/),
  [rootless mode](https://docs.docker.com/engine/security/rootless/),
  and [Debian installation](https://docs.docker.com/engine/install/debian/):
  operate a dedicated daemon, verify cgroup support and
  restrict mounts, capabilities and networking.
- [OWASP WebSocket Security](https://cheatsheetseries.owasp.org/cheatsheets/WebSocket_Security_Cheat_Sheet.html):
  enforce origin, authentication, connection lifetime and
  bounded payload/queue sizes separately from HTTP routes.

## Dependency policy

Official release pages reviewed on 2026-12-23 report Go
1.27.5, React 19.3, Vite 8.4.5, TypeScript 7.1.2, and Node 26
as an LTS line. These are candidates, not an installed or
tested lockfile. Verify package availability, peer dependency
compatibility and security fixes at the relevant milestone;
pin resolved versions and image digests. Prefer an LTS Node
build toolchain, strict TypeScript, and the Go standard library
for HTTP, process launch, JSON and crypto primitives.

- https://go.dev/doc/devel/release
- https://react.dev/versions
- https://github.com/vitejs/vite/releases
- https://github.com/microsoft/TypeScript/releases
- https://nodejs.org/en/about/previous-releases

Candidate Go dependencies: modernc.org/sqlite (pure Go SQLite
driver), github.com/coder/websocket (maintained WebSocket
transport), and golang.org/x/crypto/argon2 (password hashing).
Review exact tagged releases, licenses and transitive
dependencies before creating go.mod. Native Git and the
Docker CLI offer smaller integration surfaces than reimplementing
Git or container management. Use npm lockfiles for frontend
reproducibility, including testing dependencies.

## Current verification limits

The available workspace reported Git 2.56.1, Node 24.24.0 and
npm 11.21.3. A usable Go compiler was not confirmed (`go version`
failed); Docker and Claude Code were not found on PATH.
Codex was found on PATH but no provider credentials were
requested or exercised. No implementation or integration
test has been run in this design milestone.

### Local Git probe

Ran `bash scripts/probe-git.sh` against temporary repositories
using Git 2.56.1. Verified:

- A linked worktree shares its source Git common directory.
- Two independent clones based on the same commit diverge
  without altering the source checkout and have no alternates.
- merge-tree reports an actual conflicting change without
  modifying the original checkout.
- Removing a controller worktree removes its directory.

The probe exited successfully. It exercises Git primitives,
not Zet's future Git engine, container isolation or API.

## Part 3: source snapshots

The workspace implementation uses Go's traversal-resistant
filesystem APIs. See [Traversal-resistant file APIs](https://go.dev/blog/osroot)
for the behavior and limitations of os.Root. This is a path
safety mechanism, not an isolation boundary against malicious
mounts or host processes.

Git independent copies use the transport clone options documented
in [git-clone](https://git-scm.com/docs/git-clone). The controller
restricts transport and configuration according to
[git-config](https://git-scm.com/docs/git-config) and
[git-upload-pack](https://git-scm.com/docs/git-upload-pack).
For plain-folder and blank workspaces, unified diffs are generated
from private regular-file copies with GNU diff, without a Git
repository or Git config. No Git provider credentials are used.

## Part 4: CLI programmatic modes

CLI APIs are version-sensitive. Where a tool exposes a one-shot
command Zet uses its documented non-interactive entry point.
The core adapter returns a process specification; the runner
streams the real output without a provider SDK or internal
model calls. See the [provider catalog](agents.md) and its links.
Amp and OpenCode have changed their CLI behavior across releases;
Zet targets the current documented execute/standalone modes, not
a guessed legacy flag set. Provider binaries and credentials
were unavailable for runtime testing.

Docker security flags are described in the official
[docker create reference](https://docs.docker.com/reference/cli/docker/container/create/).
The default network is none. For personal-PC online execution,
bridge networking is a separate explicit setting; it is not a
verified outbound firewall. Local mode intentionally opts out
of container isolation and must not be used for untrusted code.
