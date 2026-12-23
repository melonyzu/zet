# Installation and maintenance

Zet runs on the computer that owns the workspaces. The controller is a
single executable with embedded browser assets. Linux amd64 was tested.
A Linux VM or WSL2 may work; native Windows, macOS and ARM installations
have not been verified. Do not open the controller to the internet.

## Prerequisites

On Debian 13 and similar distributions, install Git (for Git sources),
GNU diffutils and CA certificates:

```sh
sudo apt update
sudo apt install git diffutils ca-certificates
```

Use a supported local Docker Engine installation for container execution.
Follow the [official Debian instructions](https://docs.docker.com/engine/install/debian/).
The controller runs as a normal user. Membership in the rootful Docker
group gives effectively root-level access to the daemon; grant it only
to an administrator you trust. Never expose a TCP Docker endpoint.

A same-user rootless daemon is supported by the runner's UID mapping and
policy checks, but has not been exercised in the release environment.
Follow [Docker's rootless setup](https://docs.docker.com/engine/security/rootless/)
and [resource control requirements](https://docs.docker.com/engine/security/rootless/tips/).
Configure the actual socket URL in `agents.docker_host`, for example
`unix:///run/user/1000/docker.sock` for user ID 1000. Resource controls
for memory, swap, CPU quota and PIDs, plus default seccomp, must be
available. Rootless also requires systemd and cgroup v2. Zet rejects
userns-remap configurations rather than changing ownership of private
workspace files. CLI behavior as namespace root can differ; verify your
chosen image.

Windows users can try a Linux distribution under
[WSL2](https://learn.microsoft.com/windows/wsl/install), with an
appropriate Linux Docker daemon and private data directory inside
the Linux filesystem. WSL and Desktop bind-mount behavior has not been
tested; do not assume container execution works without a local check.

## Install an existing build

Extract the matching release archive to a new directory. Run the
installer as your normal account from inside the extracted directory:

```sh
bash scripts/install.sh
~/.local/bin/zet version
~/.local/bin/zet init-user --config ~/.config/zet/zet.json --username admin
```

The installer honors `XDG_CONFIG_HOME`, and accepts `--prefix` and
`--config-dir` for explicit absolute paths. Use the printed paths.
The executable and configuration are separate. A new config is mode
0600 and the server creates its data directory with mode 0700.

To build instead, install Go 1.27.5, Node 24 LTS and Make. In the
source directory run:

```sh
make build
bash scripts/install.sh
```

The optional Dockerfile builds the static Linux artifact, not a hosted
controller. With Docker BuildKit:

```sh
docker build --output type=local,dest=bin .
bash scripts/install.sh
```

`docker compose --profile build build` builds the same artifact image.
It does not expose a service or mount the host Docker socket. The host
controller starts the individual execution containers itself.

## Configure and run

The default `zet.json` is deliberately empty of CLI profiles and sources.
Relative `data_dir` paths are relative to the configuration file, not the
launch directory. Add authorized sources and profiles as described in
[workspaces](workspaces.md) and [agents](agents.md).
Keep credentials in the launching environment, and map only required
variable names. Prefer ephemeral, limited-scope credentials. Do not
commit a real configuration or secret environment file.

```sh
~/.local/bin/zet doctor --config ~/.config/zet/zet.json
~/.local/bin/zet serve --config ~/.config/zet/zet.json
```

Open the exact `public_origin` (default http://127.0.0.1:8080).
The controller binds only to loopback and rejects an unrecognized Host
header. Health endpoints:
 
```sh
curl --fail http://127.0.0.1:8080/healthz
curl --fail http://127.0.0.1:8080/readyz
```

Stop with Ctrl+C. Graceful shutdown requests stop for active runs;
unexpected termination results in recovery on restart. Unconfirmed
process termination blocks further scheduling until explicitly resolved.
Read [recovery](jobs.md#recovery) before manually confirming a stop.

## Optional background service

Use a user systemd unit, if available. Initialize the account and
configure profiles first. The supplied unit assumes the default
installation paths; adjust them if you used a custom configuration.
Set an appropriate `PATH` if a trusted-local executable is installed
outside the standard user-service environment.

```sh
mkdir -p ~/.config/systemd/user
install -m 0644 scripts/zet.service ~/.config/systemd/user/zet.service
systemctl --user daemon-reload
systemctl --user enable --now zet.service
journalctl --user -u zet.service
```

The unit optionally reads `~/.config/zet/credentials.env`; create it
with mode 0600 if needed. Environment values are not a secret vault.
To stop: `systemctl --user stop zet.service`. To disable future starts:
`systemctl --user disable zet.service`. The installer does not enable it.

## Optional local HTTPS

Loopback HTTP uses explicit development mode. If you prefer HTTPS,
run a local reverse proxy with a trusted certificate. For example Caddy:

```caddyfile
https://localhost:8443 {
    bind 127.0.0.1
    tls internal
    reverse_proxy 127.0.0.1:8080
}
```

Set `public_origin` to `https://localhost:8443` and
`development_http` to false; leave `listen` as `127.0.0.1:8080`.
The proxy must preserve the original Host, Origin and WebSocket upgrade.
Trust the proxy's local CA in your browser according to Caddy's
[local HTTPS guide](https://caddyserver.com/docs/automatic-https#local-https).
The HTTPS proxy configuration is an example, not a tested public
deployment. Do not forward the port or change the bind to all interfaces.

## Offline backup and restore

Backups contain the private database, job history, workspaces, managed
Git objects and captured results. They can include sensitive source
files, prompts and logs. Store them in a private encrypted location.
The archive is not itself encrypted. Configuration, provider credentials
and Docker images outside the data directory are not included.

1. Stop Zet, including any systemd user service. Resolve unconfirmed
   processes/containers first. The backup refuses active database runs
   and unresolved workspace reservations.
2. Create a fresh archive outside the data directory:
   
   ```sh
   ~/.local/bin/zet backup --config ~/.config/zet/zet.json \
     --output "$HOME/zet-backup.tar.gz"
   ```

   Keep your config separately; never include provider tokens in it.
3. Restore into a **new, nonexistent** directory whose parent exists,
   using an archive you created and trust:

   ```sh
   ~/.local/bin/zet restore --archive "$HOME/zet-backup.tar.gz" \
     --data-dir "$HOME/.config/zet/restored-data"
   ```

   Restore validates the database, rejects links, unsafe paths,
   duplicate names and unresolved reservations, and revokes old
   sessions. An existing target will not be overwritten. A failed
   restore removes the incomplete target it created.
4. Edit `data_dir` to the restored directory, check source authorization
   and image availability, run `doctor`, then start Zet and sign in.
   Retain the original until you have inspected the restored result.

Archives are bounded to 64 GiB of file contents and 500,000 entries.
Special files and symbolic links in the data tree are rejected. No
online SQLite snapshot or incremental backup is implemented.

## Upgrade and remove

Stop Zet, produce a backup, extract the new version, and run
`bash scripts/install.sh --upgrade`. The existing configuration is
not overwritten. Migration compatibility is checked on startup; read
the changelog before downgrading. If you uninstall, first stop and
disable any user service, then remove the executable. Configuration
and data are intentionally retained. Delete them only after inspecting
their contents and making a backup.

## Publish the source

Extract the source ZIP, not the binary bundle. Create an empty
repository on GitHub, then run the following in the extracted `zet`
directory:

```sh
git init -b main
git add .
git diff --cached --stat
git commit -m "Initial Zet release"
git remote add origin https://github.com/YOUR_USERNAME/zet.git
git push -u origin main
```

Authenticate using your own GitHub account. Inspect staged files and
ensure no `zet.json`, credentials, databases, binaries, or test output
are included before pushing. No GitHub repository or release has been
created by the installer. Attach the matching binary and checksums
to a GitHub release if you choose to publish them. Keep the MIT license.
