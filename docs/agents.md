# CLI profiles and execution

Zet runs installed CLI programs, not a substitute agent or simulated
provider. A profile selects a CLI, model (where supported), execution
mode, credential mappings and limits. The runner supports a local diagnostic command, scheduled jobs and
durable live output. See [tasks and execution](jobs.md) and the [browser workspace](frontend.md).

The catalog is based on official provider documentation reviewed in
December 2026. Commands are not version-independent contracts; use
an installed release whose help matches the documented flags.
No live provider account has been tested in this environment.

## Built-in adapters

| Provider ID | Executable | Non-interactive invocation | Credentials/configuration |
| --- | --- | --- | --- |
| codex | codex | exec, JSON, stdin; workspace-write, no Git required | CODEX_API_KEY or OPENAI_API_KEY; local sign-in |
| claude | claude | print mode, streaming JSON, stdin; acceptEdits | ANTHROPIC_API_KEY or CLAUDE_CODE_OAUTH_TOKEN; local sign-in |
| gemini | gemini | prompt, stream-json, auto_edit | GEMINI_API_KEY; configured Gemini authentication |
| opencode | opencode | run --standalone, optional model | provider environment key or configured account; current standalone-capable CLI |
| aider | aider | one message; no Git or automatic commits | selected model's provider API key |
| copilot | copilot | prompt with assisted approval | COPILOT_GITHUB_TOKEN, GH_TOKEN or GITHUB_TOKEN; eligible token |
| qwen | qwen | prompt, stream-json, auto-edit | configured Qwen provider and its key |
| amp | amp | execute mode, stdin | AMP_API_KEY; local sign-in |
| kiro | kiro-cli | chat --v3 --no-interactive, stdin | KIRO_API_KEY or configured account |
| grok | grok | single prompt, streaming JSON | XAI_API_KEY |
| droid | droid | exec with low autonomy, stream-json | FACTORY_API_KEY |
| kimi | kimi | single prompt | configured Kimi API/provider or local sign-in |
| cline | cline | JSON one-shot | run the CLI's own authentication/setup first |
| goose | goose | run -t | configured Goose provider; optional GOOSE_MODEL |
| custom | configured | argv or stdin | explicit credential environment mappings |

The model flag is optional. Amp, Kiro and Cline use the selected
model in their own configuration rather than an assumed run-time
model flag. That is not a restriction on which models the providers
can offer. Provider-generated output is streamed as text, including
JSON lines when emitted. Zet does not yet parse business-specific
events or count tokens. Some CLIs may refuse edits, commands or
network calls under their own permission policies; Zet does not
automatically change those policies or bypass a refusal.

Read the provider's current help/installation guide and sign in
outside Zet. For tools requiring a chosen provider or persistent
config (e.g. Kimi, Cline, Goose, Qwen), the trusted-local mode can
use their normal configuration directory when explicitly enabled.
For containers, prepare a trusted image with non-secret config or
a reviewed executable wrapper that initializes its own ephemeral
home. Avoid baking credentials into an image. There is no universal
OAuth session import or headless login automation.

Use `zet providers` for the full machine-readable catalog and
official documentation links. A configured profile is not a claim
that its executable is installed, authenticated or compatible.

## Default: Docker

Install a local Docker Engine or Docker Desktop with its Linux
container engine. Build or obtain a trusted image containing the
CLI and desired development tools. The controller runs on the
host as a normal user, not in the agent container.

Image recipes are provided for Node-based CLIs and Aider. Build
them with an exact stable CLI version and a digest-pinned base
image. For example, after pulling a reviewed Node LTS image:

```sh
docker pull node:24-bookworm
BASE_IMAGE=$(docker image inspect --format '{{index .RepoDigests 0}}' node:24-bookworm)
CLI_VERSION=$(npm view @openai/codex version)
./scripts/build-agent-image.sh codex "$CLI_VERSION" "$BASE_IMAGE"
```

The script requests the installed version using the CLI and prints
the resulting image ID. Set the profile image to that full ID
(or a registry digest). The tool never downloads a CLI or image
at run time. The recipes are build inputs; transitive package
downloads are not reproducibly locked and builds have not been
executed in this environment.

Add an entry to the existing configuration's `agents` object
(replace the illustrative digest with the actual image ID):

```json
{
  "max_concurrent": 2,
  "allow_container_egress": true,
  "profiles": [
    {
      "id": "codex-container",
      "provider": "codex",
      "name": "Codex",
      "image": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "network": "bridge",
      "credentials": {"CODEX_API_KEY": "ZET_CODEX_API_KEY"},
      "timeout": "30m",
      "cpus": 2,
      "memory_mib": 2048,
      "pids": 256
    }
  ]
}
```

Export the named secret in the launching shell without placing its
value in the configuration or prompt. Only explicitly mapped values
are given to a child process. A missing mapping value fails before
the process starts. Set an appropriate model using the optional
`model` property. Multiple profiles of the same CLI are supported.

Default network is `none`; an online provider needs explicit
`allow_container_egress: true` and profile `network: "bridge"`.
Bridge mode does **not** prevent access to the LAN, the host's
reachable services, other bridge containers or cloud metadata.
Use it only for trusted projects on a personal computer with
separately configured network restrictions. This is not the
policy-enforced egress design in the original security plan.
No network ports are published. Firewalls and stronger egress
isolation are pending.

The runner uses only a local Unix Docker socket, default
`unix:///var/run/docker.sock`. For Docker Desktop or rootless
deployments set `docker_host` to the correct local socket.
The rootful bind mount uses the controller's numeric UID/GID.
For rootless Docker, a same-user daemon with systemd and cgroup v2
uses namespace UID/GID 0, which maps to the unprivileged daemon user.
The runner checks memory, swap, CPU quota, PID and seccomp support
before creating a container. It rejects unsupported userns-remap and
daemon configurations instead of dropping resource limits or
falling back to local execution. Rootless and Desktop behavior still
require live validation; providers may reject namespace-root execution.
See [installation](install.md).

Container restrictions include a read-only root filesystem,
non-root user, dropped capabilities, no-new-privileges,
CPU/memory/swap/PID limits, ephemeral home/tmp directories,
only the run tree bind-mounted, no Docker socket, default
seccomp, no auto-pull or auto-restart, and image volume
rejection. Actual compatibility and cgroup enforcement need
verification on the user's computer. Container filesystem writes
are not subject to a hard disk quota.

## Trusted local mode (explicit opt-in)

For an existing CLI installed on a personal computer, use
`config.trusted-local.example.json` as a starting point. Set
`agents.allow_trusted_local: true` and the profile's
`execution: "local"`. Add `use_host_home: true` only to reuse
existing login and CLI config; the default is a temporary home.

**Trusted local mode is not a sandbox.** An agent or its tools
can read or alter any file the OS user can access, use the
network, discover local credentials and spawn detached processes.
Independent workspaces protect against accidental edits, not a
malicious program. CPU, memory and PID restrictions apply only
to Docker. The process-group cancellation is best-effort for
ordinary local descendants, not a guarantee against processes
that deliberately detach. Never use this mode for untrusted
repositories, unknown scripts or unknown executables. Zet does
not silently fall back to it when Docker is unavailable.

## Custom CLI

Example for an administrator-installed trusted command:

```json
{
  "id": "my-cli",
  "provider": "custom",
  "name": "My CLI",
  "execution": "local",
  "executable": "/usr/local/bin/my-cli",
  "args": ["run", "--prompt", "{prompt}", "--model", "{model}"],
  "prompt_mode": "arg",
  "model": "my-model",
  "timeout": "10m"
}
```

For stdin-based tools use `"prompt_mode":"stdin"` and omit the
prompt placeholder; the runner sends the prompt then closes stdin.
For argv mode one entire arg must be `{prompt}`. An optional
`{model}` argument is replaced as a single value. No templated
shell strings or direct shell interpreters are accepted. The
program must have a one-shot/noninteractive interface and use
the working directory for its task. A custom program can still
interpret arguments as code; the administrator must review its
behavior. Any unverified or niche CLI (including other versions
of Cursor, Pi, Crush and OpenHands) can be configured following
its own verified headless documentation; Zet does not claim
built-in compatibility with them.

## Try one real run

Build Zet and configure a profile. Stop the controller before
running the diagnostic command (it acquires the same exclusive
data-directory lock as the server). Send a prompt over stdin:

```sh
printf '%s\n' 'Create hello.txt containing a short greeting.' |
  ./bin/zet run-once --config zet.json --profile codex-container
```

For trusted local profiles explicitly pass `--confirm-local`.
Use `--source <source-id>` to start from an existing approved
source; for Git add `--branch main --commit <full-sha>`. Omit
the source to prepare a blank source. This command is sequential;
parallel persistent task scheduling is provided by the jobs service.

The command prints a workspace ID and random run ID. It streams
actual stdout/stderr with configured credential values redacted,
then prints a JSON result with actual exit code (when known),
timestamps, stop confirmation and reason. A failed run can still
have modified files; success refers only to process termination,
not a validated or merge-approved solution. Logs are capped at
16 MiB per run. Redaction matches exact explicitly injected secrets
across chunks in each stream; credentials loaded from host config,
encoded/transformed secrets and credentials written into files
are not reliably detectable. The Docker daemon can inspect injected
environment values until the container is removed.

After a confirmed stop, start the server again and inspect the
workspace through the authenticated workspace API. The run-once
command persists the workspace, not run records or logs; use scheduled jobs for history. It retains a reservation marker
outside the agent's tree on unconfirmed stop or controller crash.
Do not manually remove that marker until you have verified the
specific process/container has stopped. If needed, the marker is
under data/workspaces/<workspace-id>/active-run; do not edit it
while Zet is running. The marker stores its run
ID (container name `zet-<run-id>`, label `io.zet.run=<run-id>`).
Diagnostic run-once attempts are not automatically reconciled;
scheduled attempts have their own [recovery flow](jobs.md).

## Provider documentation

The adapter catalog includes the official links. Additional
references:

- [OpenCode model selection and standalone automation](https://github.com/anomalyco/opencode/blob/dev/services/site/src/docs/content/cli/commands.mdx).
- [Aider configuration options](https://aider.chat/docs/config/options.html).
- [Qwen authentication](https://qwenlm.github.io/qwen-code-docs/en/users/configuration/auth/).
- [Gemini authentication](https://geminicli.com/docs/get-started/authentication/).
- [Copilot credential and permission reference](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-command-reference).
- [Kiro authentication](https://kiro.dev/docs/cli/authentication/).
- [Goose command reference](https://github.com/aaif-goose/goose/blob/main/documentation/docs/guides/goose-cli-commands.md).
- [Docker create options](https://docs.docker.com/reference/cli/docker/container/create/).
