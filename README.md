# Zet

Zet runs coding agents and other configured CLI tools in
separate workspaces. Start with a Git repository, a local
folder, or an empty directory. Inspect changes, compare
implementations, and decide which result to keep.

The controller is written in Go, with a React/TypeScript interface,
SQLite storage and live execution output. It runs on your computer,
not on a hosted execution service.

![Zet workspace with two fixture runs and a file diff](docs/images/workspace.png)

*The screenshot was captured from a browser integration test running
two deterministic local CLI fixtures.*

## What it does

- Run several configured CLI profiles concurrently on independent copies.
- Stream stdout, stderr and execution state, and replay persisted output.
- Inspect file changes, unified diffs and Git history; test each result separately.
- Freeze and export a result, or explicitly approve a Git integration commit.
- Recover interrupted jobs without guessing whether a process is still alive.

Git is optional. Original files, checkouts and remotes are never
automatically overwritten or pushed.

## Install

Linux amd64 is the verified platform. Install Git (if using Git sources),
GNU diffutils and Docker Engine for isolated execution. For source builds
you also need Go 1.27.5, Node 24 LTS and Make.

Download the Linux release archive if available, or build from source:

```sh
make build
bash scripts/install.sh
```

The installer copies the embedded executable to `~/.local/bin` and creates
a private configuration if one does not exist. No root permissions,
background services or public network exposure are required.

```sh
~/.local/bin/zet init-user --config ~/.config/zet/zet.json --username admin
~/.local/bin/zet serve --config ~/.config/zet/zet.json
```

The setup command prompts for a password (at least 12 bytes) without
echoing it. Open [127.0.0.1:8080](http://127.0.0.1:8080) and sign in.
If `XDG_CONFIG_HOME` is set, use the path printed by the installer.

The default configuration permits blank sources and has no agent profiles
or host-directory permissions. Configure the CLI profiles and sources you
want, then restart Zet. See [installation](docs/install.md).

## CLI profiles

Zet includes adapters for Codex, Claude Code, Gemini CLI, OpenCode,
Aider, GitHub Copilot CLI, Qwen Code, Amp, Kiro, Grok CLI, Factory Droid,
Kimi CLI, Cline and Goose. Other one-shot executables can be configured
with the custom adapter. Several profiles may use the same CLI with
different models or settings.

```sh
~/.local/bin/zet providers
~/.local/bin/zet doctor --config ~/.config/zet/zet.json
```

Profiles are configured locally; agents are not downloaded or authenticated
on demand. See [CLI profiles](docs/agents.md) for the supported invocation,
authentication requirements and container image recipes. The example
`config.trusted-local.example.json` illustrates using already-installed
Codex and Claude Code with their own local authentication. Trusted local
execution is **not sandboxed** and needs explicit consent.

## Sources and review

Blank sources need no additional configuration. For folder and local Git
sources, authorize specific directories. For HTTPS Git cloning, authorize
the exact URLs. A Git task pins a base commit before entering the queue.
Folder tasks use a stable imported snapshot.

The browser displays the individual attempts and test runs. Freeze a
completed attempt to keep a stable result outside its writable workspace.
Download its ZIP or preview a merge into a managed Git integration ref.
Approval checks the exact candidate and target; it never pushes or modifies
your original repository.

See [workspaces](docs/workspaces.md), [execution](docs/jobs.md) and
[result review](docs/results.md).

## Security and limitations

Zet is for a trusted operator, not multi-tenant hosting. Docker is the
default execution mode, networking is off by default, and no agent
receives a Docker socket. The controller itself needs access to a trusted
local daemon. Online bridge networking does not enforce destination
restrictions, and provider secrets can be accessed by the receiving agent.
Do not run untrusted projects or expose Zet to the internet based on these
controls alone.

Real provider authentication, live Docker execution, external Git
cloning and Windows/macOS compatibility have not been verified in the
release environment. Intermediate agent Git commits are not imported;
capture creates a controller-authored commit of the reviewed tree.
The initial queue and history are bounded. There is no generic
interactive PTY, automatic push, automatic secret discovery or remote
account recovery. See the [security model](docs/security-model.md)
and [verification record](docs/verification.md).

## Development

```sh
make check
make race
make smoke
make smoke-runner
make smoke-jobs
make smoke-release
cd web && npx playwright install chromium && npm run e2e
```

The UI is embedded into the Go binary by `make build`. SQLite migrations
are embedded and applied when opening the store. Rebuild and restart the
controller after changing its configuration or frontend.

## Documentation

- [Installation, backup, restore and upgrades](docs/install.md)
- [CLI profiles and execution](docs/agents.md)
- [Browser workspace](docs/frontend.md)
- [Workspace management](docs/workspaces.md)
- [Lifecycle and live API](docs/jobs.md)
- [Result capture and approval](docs/results.md)
- [Architecture](docs/architecture.md)
- [Database and HTTP contracts](docs/contracts.md)
- [Security model](docs/security-model.md)
- [Research notes](docs/research.md)
- [Verification](docs/verification.md)
- [Release scope](docs/roadmap.md)

MIT; see [LICENSE](LICENSE).
